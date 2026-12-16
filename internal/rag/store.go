package rag

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/ananta888/dockweave/internal/model"
)

// Store keeps RAG metadata, chunks and embedding cache in a dedicated SQLite DB.
// Chunk text, embeddings and cached vectors are AES-256-GCM encrypted when an
// encryption key is configured; paths/hashes remain queryable metadata.
type Store struct {
	db        *sql.DB
	path      string
	key       []byte
	encrypted bool
}

const storeSchemaVersion = "2"

const storeSchema = `
CREATE TABLE IF NOT EXISTS rag_meta (
 key TEXT PRIMARY KEY, value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rag_collections (
 id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, description TEXT NOT NULL DEFAULT '',
 backend TEXT NOT NULL, embedding_model TEXT NOT NULL DEFAULT '',
 embedding_dim INTEGER NOT NULL DEFAULT 0, chunk_chars INTEGER NOT NULL,
 overlap INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 index_version INTEGER NOT NULL DEFAULT 1, qdrant_collection TEXT NOT NULL DEFAULT '',
 stale INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS rag_sources (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, name TEXT NOT NULL,
 path TEXT NOT NULL, include_glob TEXT NOT NULL DEFAULT '',
 exclude_glob TEXT NOT NULL DEFAULT '', trust TEXT NOT NULL DEFAULT 'untrusted',
 enabled INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 scope TEXT NOT NULL DEFAULT '', tags TEXT NOT NULL DEFAULT '',
 UNIQUE(collection_id, name),
 FOREIGN KEY(collection_id) REFERENCES rag_collections(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS rag_documents (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, source_id TEXT NOT NULL,
 path TEXT NOT NULL, sha256 TEXT NOT NULL, size INTEGER NOT NULL DEFAULT 0,
 mtime TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'indexed',
 error TEXT NOT NULL DEFAULT '', chunk_count INTEGER NOT NULL DEFAULT 0,
 page_count INTEGER NOT NULL DEFAULT 0, indexed_at TEXT NOT NULL,
 extractor TEXT NOT NULL DEFAULT '',
 UNIQUE(collection_id, path),
 FOREIGN KEY(collection_id) REFERENCES rag_collections(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_rag_documents_collection ON rag_documents(collection_id);
CREATE INDEX IF NOT EXISTS idx_rag_documents_source ON rag_documents(collection_id, source_id);
CREATE TABLE IF NOT EXISTS rag_chunks (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, document_id TEXT NOT NULL,
 source_id TEXT NOT NULL DEFAULT '', path TEXT NOT NULL,
 start_line INTEGER NOT NULL DEFAULT 0, end_line INTEGER NOT NULL DEFAULT 0,
 page INTEGER NOT NULL DEFAULT 0, heading TEXT NOT NULL DEFAULT '',
 kind TEXT NOT NULL DEFAULT '', text TEXT NOT NULL, embedding TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, section TEXT NOT NULL DEFAULT '',
 trust TEXT NOT NULL DEFAULT '',
 FOREIGN KEY(collection_id) REFERENCES rag_collections(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_rag_chunks_collection ON rag_chunks(collection_id);
CREATE INDEX IF NOT EXISTS idx_rag_chunks_document ON rag_chunks(document_id);
CREATE INDEX IF NOT EXISTS idx_rag_chunks_collection_path ON rag_chunks(collection_id, path);
CREATE TABLE IF NOT EXISTS rag_jobs (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, type TEXT NOT NULL,
 status TEXT NOT NULL, progress INTEGER NOT NULL DEFAULT 0,
 error TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, started_at TEXT NOT NULL DEFAULT '',
 finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_rag_jobs_collection ON rag_jobs(collection_id);
CREATE INDEX IF NOT EXISTS idx_rag_jobs_status ON rag_jobs(status);
CREATE TABLE IF NOT EXISTS rag_grants (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, agent_id TEXT NOT NULL,
 permission TEXT NOT NULL, created_by TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, revoked_at TEXT NOT NULL DEFAULT '',
 UNIQUE(collection_id, agent_id, permission),
 FOREIGN KEY(collection_id) REFERENCES rag_collections(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS rag_embedding_cache (
 model TEXT NOT NULL, hash TEXT NOT NULL, dim INTEGER NOT NULL DEFAULT 0,
 vector TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY(model, hash)
);
CREATE INDEX IF NOT EXISTS idx_rag_cache_created ON rag_embedding_cache(created_at);
CREATE TABLE IF NOT EXISTS rag_aliases (
 alias TEXT PRIMARY KEY, collection_id TEXT NOT NULL, updated_at TEXT NOT NULL
);
`

// StoreOptions controls encryption/backward-compatible opening.
type StoreOptions struct {
	// Key enables AES-256-GCM encryption for chunk text/embeddings/cache.
	Key []byte
	// AllowUnencrypted allows a fresh/existing plaintext RAG store (test/dev).
	AllowUnencrypted bool
}

func OpenStore(root string) (*Store, error) {
	return OpenStoreWithOptions(root, StoreOptions{AllowUnencrypted: true})
}

// OpenStoreWithOptions opens/creates the RAG SQLite store and enforces the
// encryption policy fail-closed.
func OpenStoreWithOptions(root string, opts StoreOptions) (*Store, error) {
	if root == "" {
		return nil, errors.New("rag root is required")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create rag root: %w", err)
	}
	path := filepath.Join(root, "rag.db")
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(on)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open rag sqlite: %w", err)
	}
	// Serialize access: SQLite is fast enough for local RAG and this avoids
	// SQLITE_BUSY races between indexing jobs and concurrent searches.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(storeSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("init rag schema: %w", err)
	}
	if err := ensureColumns(db); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, path: path}
	if _, err := db.Exec(`INSERT INTO rag_meta(key,value) VALUES('schema_version',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, storeSchemaVersion); err != nil {
		db.Close()
		return nil, fmt.Errorf("set rag schema version: %w", err)
	}
	encFlag := ""
	_ = db.QueryRow(`SELECT value FROM rag_meta WHERE key='encryption'`).Scan(&encFlag)
	hasKey := len(opts.Key) > 0
	if hasKey {
		derived := sha256.Sum256(opts.Key)
		s.key = derived[:]
		s.encrypted = true
		fp := keyFingerprint(s.key)
		stored := ""
		_ = db.QueryRow(`SELECT value FROM rag_meta WHERE key='key_fingerprint'`).Scan(&stored)
		if encFlag == "1" && stored != "" && stored != fp {
			db.Close()
			return nil, errors.New("rag encryption key does not match store key fingerprint")
		}
		if _, err := db.Exec(`INSERT INTO rag_meta(key,value) VALUES('encryption','1') ON CONFLICT(key) DO UPDATE SET value='1'`); err != nil {
			db.Close()
			return nil, err
		}
		if _, err := db.Exec(`INSERT INTO rag_meta(key,value) VALUES('key_fingerprint',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fp); err != nil {
			db.Close()
			return nil, err
		}
	} else if encFlag == "1" {
		db.Close()
		return nil, errors.New("rag store is encrypted: encryption key is required")
	} else {
		if !opts.AllowUnencrypted {
			db.Close()
			return nil, errors.New("rag encryption key is required (set RAG_ENCRYPTION_KEY_FILE or explicitly RAG_ALLOW_UNENCRYPTED=true for test/dev)")
		}
		if _, err := db.Exec(`INSERT INTO rag_meta(key,value) VALUES('encryption','0') ON CONFLICT(key) DO UPDATE SET value='0'`); err != nil {
			db.Close()
			return nil, err
		}
	}
	return s, nil
}

func ensureColumns(db *sql.DB) error {
	cols := []struct{ table, col, ddl string }{
		{"rag_collections", "index_version", "ALTER TABLE rag_collections ADD COLUMN index_version INTEGER NOT NULL DEFAULT 1"},
		{"rag_collections", "qdrant_collection", "ALTER TABLE rag_collections ADD COLUMN qdrant_collection TEXT NOT NULL DEFAULT ''"},
		{"rag_collections", "stale", "ALTER TABLE rag_collections ADD COLUMN stale INTEGER NOT NULL DEFAULT 0"},
		{"rag_sources", "scope", "ALTER TABLE rag_sources ADD COLUMN scope TEXT NOT NULL DEFAULT ''"},
		{"rag_sources", "tags", "ALTER TABLE rag_sources ADD COLUMN tags TEXT NOT NULL DEFAULT ''"},
		{"rag_documents", "extractor", "ALTER TABLE rag_documents ADD COLUMN extractor TEXT NOT NULL DEFAULT ''"},
		{"rag_chunks", "section", "ALTER TABLE rag_chunks ADD COLUMN section TEXT NOT NULL DEFAULT ''"},
		{"rag_chunks", "trust", "ALTER TABLE rag_chunks ADD COLUMN trust TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range cols {
		exists, err := tableHasColumn(db, c.table, c.col)
		if err != nil {
			return fmt.Errorf("inspect rag schema %s: %w", c.table, err)
		}
		if !exists {
			if _, err := db.Exec(c.ddl); err != nil {
				return fmt.Errorf("migrate rag schema %s.%s: %w", c.table, c.col, err)
			}
		}
	}
	return nil
}

func tableHasColumn(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

func keyFingerprint(key []byte) string {
	h := sha256.Sum256(append([]byte("dockweave-rag-key:"), key...))
	return hex.EncodeToString(h[:8])
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Encrypted reports whether chunk text/embeddings/cache are encrypted.
func (s *Store) Encrypted() bool { return s != nil && s.encrypted }

// SizeBytes returns the on-disk Rag DB size (best effort).
func (s *Store) SizeBytes() int64 {
	if s == nil || s.path == "" {
		return 0
	}
	fi, err := os.Stat(s.path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

const encPrefix = "enc:v1:"

func encryptWith(key []byte, plain string) (string, error) {
	if len(key) == 0 || plain == "" {
		return plain, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, nonce, []byte(plain), []byte("dockweave-rag-v1"))
	raw := append(nonce, ct...)
	return encPrefix + base64.RawStdEncoding.EncodeToString(raw), nil
}

func decryptWith(key []byte, val string) (string, error) {
	if !strings.HasPrefix(val, encPrefix) {
		return val, nil
	}
	if len(key) == 0 {
		return "", errors.New("rag value is encrypted but no key is configured")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(val, encPrefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted rag value: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("encrypted rag value too short")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, []byte("dockweave-rag-v1"))
	if err != nil {
		return "", fmt.Errorf("decrypt rag value: %w", err)
	}
	return string(plain), nil
}

func (s *Store) enc(plain string) (string, error) {
	if !s.encrypted || plain == "" {
		return plain, nil
	}
	return encryptWith(s.key, plain)
}

func (s *Store) dec(val string) (string, error) {
	if !s.encrypted {
		return val, nil
	}
	return decryptWith(s.key, val)
}

// RotateKey re-encrypts all sensitive fields with newKey and updates the
// stored key fingerprint. Existing values must decrypt with the old key.
func (s *Store) RotateKey(ctx context.Context, newKey []byte) error {
	if len(newKey) == 0 {
		return errors.New("new encryption key is required")
	}
	if !s.encrypted {
		return errors.New("store is unencrypted; enable RAG_ENCRYPTION_KEY_FILE before rotating")
	}
	newKeySum := sha256.Sum256(newKey)
	newDerived := newKeySum[:]
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id,text,embedding,heading,section FROM rag_chunks`)
	if err != nil {
		return err
	}
	type chunkRow struct{ id, text, emb, heading, section string }
	var chunks []chunkRow
	for rows.Next() {
		var r chunkRow
		if err := rows.Scan(&r.id, &r.text, &r.emb, &r.heading, &r.section); err != nil {
			rows.Close()
			return err
		}
		chunks = append(chunks, r)
	}
	rows.Close()
	for _, r := range chunks {
		vals := []string{r.text, r.emb, r.heading, r.section}
		for i, v := range vals {
			plain, err := decryptWith(s.key, v)
			if err != nil {
				return fmt.Errorf("rotate chunk %s: %w", r.id, err)
			}
			enc, err := encryptWith(newDerived, plain)
			if err != nil {
				return err
			}
			vals[i] = enc
		}
		if _, err := tx.ExecContext(ctx, `UPDATE rag_chunks SET text=?,embedding=?,heading=?,section=? WHERE id=?`, vals[0], vals[1], vals[2], vals[3], r.id); err != nil {
			return err
		}
	}
	crows, err := tx.QueryContext(ctx, `SELECT model,hash,vector FROM rag_embedding_cache`)
	if err != nil {
		return err
	}
	type cacheRow struct{ model, hash, vec string }
	var caches []cacheRow
	for crows.Next() {
		var r cacheRow
		if err := crows.Scan(&r.model, &r.hash, &r.vec); err != nil {
			crows.Close()
			return err
		}
		caches = append(caches, r)
	}
	crows.Close()
	for _, r := range caches {
		plain, err := decryptWith(s.key, r.vec)
		if err != nil {
			return fmt.Errorf("rotate cache %s: %w", r.hash, err)
		}
		enc, err := encryptWith(newDerived, plain)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE rag_embedding_cache SET vector=? WHERE model=? AND hash=?`, enc, r.model, r.hash); err != nil {
			return err
		}
	}
	fp := keyFingerprint(newDerived)
	if _, err := tx.ExecContext(ctx, `INSERT INTO rag_meta(key,value) VALUES('key_fingerprint',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fp); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.key = newDerived
	return nil
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func parseTS(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, v)
	if t.IsZero() {
		t, _ = time.Parse(time.RFC3339, v)
	}
	return t
}

func (s *Store) CreateCollection(ctx context.Context, c *model.RAGCollection) error {
	if c.IndexVersion == 0 {
		c.IndexVersion = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO rag_collections
		(id,name,description,backend,embedding_model,embedding_dim,chunk_chars,overlap,created_at,updated_at,index_version,qdrant_collection,stale)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.Name, c.Description, c.Backend, c.EmbeddingModel, c.EmbeddingDim, c.ChunkChars, c.Overlap,
		ts(c.CreatedAt), ts(c.UpdatedAt), c.IndexVersion, c.QdrantCollection, c.Stale)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("collection %q already exists: %w", c.Name, ErrConflict)
		}
		return fmt.Errorf("create rag collection: %w", err)
	}
	return nil
}

func (s *Store) GetCollection(ctx context.Context, nameOrID string) (*model.RAGCollection, error) {
	// A blue-green alias takes precedence so an activated reindex collection
	// transparently replaces the old collection name.
	var target string
	aerr := s.db.QueryRowContext(ctx, `SELECT collection_id FROM rag_aliases WHERE alias=?`, nameOrID).Scan(&target)
	if aerr == nil {
		return s.getCollectionDirect(ctx, target)
	}
	if !errors.Is(aerr, sql.ErrNoRows) {
		return nil, fmt.Errorf("resolve rag alias: %w", aerr)
	}
	return s.getCollectionDirect(ctx, nameOrID)
}

func (s *Store) getCollectionDirect(ctx context.Context, nameOrID string) (*model.RAGCollection, error) {
	c := &model.RAGCollection{}
	var ca, ua string
	var stale int
	err := s.db.QueryRowContext(ctx, `SELECT id,name,description,backend,embedding_model,embedding_dim,chunk_chars,overlap,created_at,updated_at,index_version,qdrant_collection,stale
		FROM rag_collections WHERE id=? OR name=?`, nameOrID, nameOrID).
		Scan(&c.ID, &c.Name, &c.Description, &c.Backend, &c.EmbeddingModel, &c.EmbeddingDim, &c.ChunkChars, &c.Overlap, &ca, &ua, &c.IndexVersion, &c.QdrantCollection, &stale)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get rag collection: %w", err)
	}
	c.CreatedAt, c.UpdatedAt = parseTS(ca), parseTS(ua)
	c.Stale = stale != 0
	return c, nil
}

func (s *Store) ListCollections(ctx context.Context) ([]*model.RAGCollection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,description,backend,embedding_model,embedding_dim,chunk_chars,overlap,created_at,updated_at,index_version,qdrant_collection,stale
		FROM rag_collections ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list rag collections: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGCollection
	for rows.Next() {
		c := &model.RAGCollection{}
		var ca, ua string
		var stale int
		if err := rows.Scan(&c.ID, &c.Name, &c.Description, &c.Backend, &c.EmbeddingModel, &c.EmbeddingDim, &c.ChunkChars, &c.Overlap, &ca, &ua, &c.IndexVersion, &c.QdrantCollection, &stale); err != nil {
			return nil, err
		}
		c.CreatedAt, c.UpdatedAt = parseTS(ca), parseTS(ua)
		c.Stale = stale != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCollection(ctx context.Context, c *model.RAGCollection) error {
	res, err := s.db.ExecContext(ctx, `UPDATE rag_collections SET description=?,backend=?,embedding_model=?,embedding_dim=?,chunk_chars=?,overlap=?,index_version=?,qdrant_collection=?,stale=?,updated_at=? WHERE id=?`,
		c.Description, c.Backend, c.EmbeddingModel, c.EmbeddingDim, c.ChunkChars, c.Overlap, c.IndexVersion, c.QdrantCollection, c.Stale, ts(time.Now().UTC()), c.ID)
	if err != nil {
		return fmt.Errorf("update rag collection: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) MarkCollectionStale(ctx context.Context, id string, stale bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE rag_collections SET stale=?, updated_at=? WHERE id=?`, stale, ts(time.Now().UTC()), id)
	if err != nil {
		return fmt.Errorf("mark rag collection stale: %w", err)
	}
	return nil
}

func (s *Store) SetAlias(ctx context.Context, alias, targetCollectionID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rag_aliases(alias,collection_id,updated_at) VALUES(?,?,?)
		ON CONFLICT(alias) DO UPDATE SET collection_id=excluded.collection_id, updated_at=excluded.updated_at`,
		alias, targetCollectionID, ts(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("set rag alias: %w", err)
	}
	return nil
}

func (s *Store) ResolveAlias(ctx context.Context, alias string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT collection_id FROM rag_aliases WHERE alias=?`, alias).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

func (s *Store) DeleteAlias(ctx context.Context, alias string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM rag_aliases WHERE alias=?`, alias)
	return err
}

func (s *Store) DeleteCollection(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM rag_chunks WHERE collection_id=?`,
		`DELETE FROM rag_documents WHERE collection_id=?`,
		`DELETE FROM rag_sources WHERE collection_id=?`,
		`DELETE FROM rag_jobs WHERE collection_id=?`,
		`DELETE FROM rag_grants WHERE collection_id=?`,
		`DELETE FROM rag_aliases WHERE collection_id=?`,
		`DELETE FROM rag_collections WHERE id=?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return fmt.Errorf("delete rag collection: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) AddSource(ctx context.Context, src *model.RAGSource) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rag_sources
		(id,collection_id,name,path,include_glob,exclude_glob,trust,enabled,created_at,updated_at,scope,tags)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		src.ID, src.CollectionID, src.Name, src.Path, src.Include, src.Exclude, src.Trust, src.Enabled, ts(src.CreatedAt), ts(src.UpdatedAt), src.Scope, src.Tags)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("source %q already exists: %w", src.Name, ErrConflict)
		}
		return fmt.Errorf("add rag source: %w", err)
	}
	return nil
}

func (s *Store) ListSources(ctx context.Context, collectionID string) ([]*model.RAGSource, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,name,path,include_glob,exclude_glob,trust,enabled,created_at,updated_at,scope,tags
		FROM rag_sources WHERE collection_id=? ORDER BY name`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("list rag sources: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGSource
	for rows.Next() {
		src := &model.RAGSource{}
		var enabled int
		var ca, ua string
		if err := rows.Scan(&src.ID, &src.CollectionID, &src.Name, &src.Path, &src.Include, &src.Exclude, &src.Trust, &enabled, &ca, &ua, &src.Scope, &src.Tags); err != nil {
			return nil, err
		}
		src.Enabled = enabled != 0
		src.CreatedAt, src.UpdatedAt = parseTS(ca), parseTS(ua)
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Store) GetSource(ctx context.Context, collectionID, idOrName string) (*model.RAGSource, error) {
	list, err := s.ListSources(ctx, collectionID)
	if err != nil {
		return nil, err
	}
	for _, src := range list {
		if src.ID == idOrName || src.Name == idOrName {
			return src, nil
		}
	}
	return nil, ErrNotFound
}

func (s *Store) DeleteSource(ctx context.Context, collectionID, idOrName string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM rag_sources WHERE collection_id=? AND (id=? OR name=?)`, collectionID, idOrName, idOrName)
	if err != nil {
		return fmt.Errorf("delete rag source: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type DocumentInput struct {
	Document *model.RAGDocument
	Chunks   []*model.RAGChunk
}

func (s *Store) ReplaceDocument(ctx context.Context, in DocumentInput) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM rag_chunks WHERE collection_id=? AND path=?`, in.Document.CollectionID, in.Document.Path); err != nil {
		return fmt.Errorf("delete old chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM rag_documents WHERE collection_id=? AND path=?`, in.Document.CollectionID, in.Document.Path); err != nil {
		return fmt.Errorf("delete old document: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO rag_documents
		(id,collection_id,source_id,path,sha256,size,mtime,status,error,chunk_count,page_count,indexed_at,extractor)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.Document.ID, in.Document.CollectionID, in.Document.SourceID, in.Document.Path, in.Document.SHA256,
		in.Document.Size, ts(in.Document.ModTime), in.Document.Status, in.Document.Error, in.Document.ChunkCount,
		in.Document.PageCount, ts(in.Document.IndexedAt), in.Document.Extractor); err != nil {
		return fmt.Errorf("insert document: %w", err)
	}
	for _, chunk := range in.Chunks {
		vec := ""
		if len(chunk.Embedding) > 0 {
			b, _ := json.Marshal(chunk.Embedding)
			vec, err = s.enc(string(b))
			if err != nil {
				return err
			}
		}
		text, err := s.enc(chunk.Text)
		if err != nil {
			return err
		}
		heading, err := s.enc(chunk.Heading)
		if err != nil {
			return err
		}
		section, err := s.enc(chunk.Section)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rag_chunks
			(id,collection_id,document_id,source_id,path,start_line,end_line,page,heading,kind,text,embedding,created_at,section,trust)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			chunk.ID, chunk.CollectionID, chunk.DocumentID, chunk.SourceID, chunk.Path, chunk.StartLine, chunk.EndLine,
			chunk.Page, heading, chunk.Kind, text, vec, ts(chunk.CreatedAt), section, chunk.Trust); err != nil {
			return fmt.Errorf("insert chunk: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteDocumentByPath(ctx context.Context, collectionID, path string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, _ := tx.ExecContext(ctx, `DELETE FROM rag_chunks WHERE collection_id=? AND path=?`, collectionID, path)
	n, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `DELETE FROM rag_documents WHERE collection_id=? AND path=?`, collectionID, path); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(n), nil
}

func (s *Store) GetDocumentByPath(ctx context.Context, collectionID, path string) (*model.RAGDocument, error) {
	d := &model.RAGDocument{}
	var mt, ia string
	err := s.db.QueryRowContext(ctx, `SELECT id,collection_id,source_id,path,sha256,size,mtime,status,error,chunk_count,page_count,indexed_at,extractor
		FROM rag_documents WHERE collection_id=? AND path=?`, collectionID, path).
		Scan(&d.ID, &d.CollectionID, &d.SourceID, &d.Path, &d.SHA256, &d.Size, &mt, &d.Status, &d.Error, &d.ChunkCount, &d.PageCount, &ia, &d.Extractor)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get rag document: %w", err)
	}
	d.ModTime, d.IndexedAt = parseTS(mt), parseTS(ia)
	return d, nil
}

func (s *Store) ListDocuments(ctx context.Context, collectionID string) ([]*model.RAGDocument, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,source_id,path,sha256,size,mtime,status,error,chunk_count,page_count,indexed_at,extractor
		FROM rag_documents WHERE collection_id=? ORDER BY path`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("list rag documents: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGDocument
	for rows.Next() {
		d := &model.RAGDocument{}
		var mt, ia string
		if err := rows.Scan(&d.ID, &d.CollectionID, &d.SourceID, &d.Path, &d.SHA256, &d.Size, &mt, &d.Status, &d.Error, &d.ChunkCount, &d.PageCount, &ia, &d.Extractor); err != nil {
			return nil, err
		}
		d.ModTime, d.IndexedAt = parseTS(mt), parseTS(ia)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ListDocumentsBySource(ctx context.Context, collectionID, sourceID string) ([]*model.RAGDocument, error) {
	all, err := s.ListDocuments(ctx, collectionID)
	if err != nil {
		return nil, err
	}
	var out []*model.RAGDocument
	for _, d := range all {
		if d.SourceID == sourceID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Store) ListChunks(ctx context.Context, collectionID string) ([]*model.RAGChunk, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,document_id,source_id,path,start_line,end_line,page,heading,section,kind,trust,text,embedding,created_at
		FROM rag_chunks WHERE collection_id=? ORDER BY path, start_line, id`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("list rag chunks: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGChunk
	for rows.Next() {
		c := &model.RAGChunk{}
		var emb, ca, text, heading, section string
		if err := rows.Scan(&c.ID, &c.CollectionID, &c.DocumentID, &c.SourceID, &c.Path, &c.StartLine, &c.EndLine,
			&c.Page, &heading, &section, &c.Kind, &c.Trust, &text, &emb, &ca); err != nil {
			return nil, err
		}
		var derr error
		if c.Text, derr = s.dec(text); derr != nil {
			return nil, derr
		}
		if c.Heading, derr = s.dec(heading); derr != nil {
			return nil, derr
		}
		if c.Section, derr = s.dec(section); derr != nil {
			return nil, derr
		}
		if emb != "" {
			raw, derr := s.dec(emb)
			if derr != nil {
				return nil, derr
			}
			_ = json.Unmarshal([]byte(raw), &c.Embedding)
		}
		c.CreatedAt = parseTS(ca)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CountDocuments(ctx context.Context, collectionID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rag_documents WHERE collection_id=?`, collectionID).Scan(&n)
	return n, err
}

func (s *Store) CountChunks(ctx context.Context, collectionID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rag_chunks WHERE collection_id=?`, collectionID).Scan(&n)
	return n, err
}

func (s *Store) CreateJob(ctx context.Context, j *model.RAGJob) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rag_jobs
		(id,collection_id,type,status,progress,error,result,created_at,started_at,finished_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.CollectionID, j.Type, j.Status, j.Progress, j.Error, j.Result, ts(j.CreatedAt), ts(j.StartedAt), ts(j.FinishedAt))
	if err != nil {
		return fmt.Errorf("create rag job: %w", err)
	}
	return nil
}

func (s *Store) UpdateJob(ctx context.Context, j *model.RAGJob) error {
	_, err := s.db.ExecContext(ctx, `UPDATE rag_jobs SET status=?,progress=?,error=?,result=?,started_at=?,finished_at=? WHERE id=?`,
		j.Status, j.Progress, j.Error, j.Result, ts(j.StartedAt), ts(j.FinishedAt), j.ID)
	if err != nil {
		return fmt.Errorf("update rag job: %w", err)
	}
	return nil
}

func (s *Store) GetJob(ctx context.Context, id string) (*model.RAGJob, error) {
	j := &model.RAGJob{}
	var ca, sa, fa string
	err := s.db.QueryRowContext(ctx, `SELECT id,collection_id,type,status,progress,error,result,created_at,started_at,finished_at
		FROM rag_jobs WHERE id=?`, id).Scan(&j.ID, &j.CollectionID, &j.Type, &j.Status, &j.Progress, &j.Error, &j.Result, &ca, &sa, &fa)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get rag job: %w", err)
	}
	j.CreatedAt, j.StartedAt, j.FinishedAt = parseTS(ca), parseTS(sa), parseTS(fa)
	return j, nil
}

func (s *Store) ListJobs(ctx context.Context, collectionID string, limit int) ([]*model.RAGJob, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,type,status,progress,error,result,created_at,started_at,finished_at
		FROM rag_jobs WHERE (?='' OR collection_id=?) ORDER BY created_at DESC LIMIT ?`, collectionID, collectionID, limit)
	if err != nil {
		return nil, fmt.Errorf("list rag jobs: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGJob
	for rows.Next() {
		j := &model.RAGJob{}
		var ca, sa, fa string
		if err := rows.Scan(&j.ID, &j.CollectionID, &j.Type, &j.Status, &j.Progress, &j.Error, &j.Result, &ca, &sa, &fa); err != nil {
			return nil, err
		}
		j.CreatedAt, j.StartedAt, j.FinishedAt = parseTS(ca), parseTS(sa), parseTS(fa)
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) AddGrant(ctx context.Context, g *model.RAGGrant) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO rag_grants
		(id,collection_id,agent_id,permission,created_by,created_at,revoked_at)
		VALUES(?,?,?,?,?,?,?)`,
		g.ID, g.CollectionID, g.AgentID, g.Permission, g.CreatedBy, ts(g.CreatedAt), ts(time.Time{}))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("rag grant already exists: %w", ErrConflict)
		}
		return fmt.Errorf("add rag grant: %w", err)
	}
	return nil
}

func (s *Store) ListGrants(ctx context.Context, collectionID string) ([]*model.RAGGrant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,agent_id,permission,created_by,created_at,revoked_at
		FROM rag_grants WHERE (?='' OR collection_id=?) ORDER BY agent_id, permission`, collectionID, collectionID)
	if err != nil {
		return nil, fmt.Errorf("list rag grants: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGGrant
	for rows.Next() {
		g := &model.RAGGrant{}
		var ca, ra string
		if err := rows.Scan(&g.ID, &g.CollectionID, &g.AgentID, &g.Permission, &g.CreatedBy, &ca, &ra); err != nil {
			return nil, err
		}
		g.CreatedAt = parseTS(ca)
		if ra != "" && parseTS(ra).Year() > 1 {
			t := parseTS(ra)
			g.RevokedAt = &t
		}
		if strings.HasPrefix(g.AgentID, "workspace:") {
			g.Subject = g.AgentID
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) RevokeGrant(ctx context.Context, collectionID, idOrAgent string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE rag_grants SET revoked_at=? WHERE collection_id=? AND (id=? OR agent_id=?) AND (revoked_at='' OR revoked_at LIKE '0001-%')`,
		ts(time.Now().UTC()), collectionID, idOrAgent, idOrAgent)
	if err != nil {
		return fmt.Errorf("revoke rag grant: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CanAccess(ctx context.Context, collectionID, agentID, need string) (bool, error) {
	if agentID == "" {
		return false, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT permission FROM rag_grants WHERE collection_id=? AND agent_id=? AND (revoked_at='' OR revoked_at LIKE '0001-%')`,
		collectionID, agentID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	rank := map[string]int{"read": 1, "write": 2, "manage": 3}
	want := rank[need]
	if want == 0 {
		want = 1
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return false, err
		}
		if rank[p] >= want {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) GetCachedEmbedding(ctx context.Context, modelName, hash string) ([]float64, bool) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT vector FROM rag_embedding_cache WHERE model=? AND hash=?`, modelName, hash).Scan(&raw)
	if err != nil || raw == "" {
		return nil, false
	}
	plain, err := s.dec(raw)
	if err != nil || plain == "" {
		return nil, false
	}
	var v []float64
	if json.Unmarshal([]byte(plain), &v) != nil || len(v) == 0 {
		return nil, false
	}
	return v, true
}

func (s *Store) PutCachedEmbedding(ctx context.Context, modelName, hash string, v []float64) error {
	b, _ := json.Marshal(v)
	raw, err := s.enc(string(b))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO rag_embedding_cache(model,hash,dim,vector,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(model,hash) DO UPDATE SET dim=excluded.dim, vector=excluded.vector, created_at=excluded.created_at`,
		modelName, hash, len(v), raw, ts(time.Now().UTC()))
	return err
}

func (s *Store) DeleteCachedEmbedding(ctx context.Context, modelName, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM rag_embedding_cache WHERE model=? AND hash=?`, modelName, hash)
	return err
}

// PruneEmbeddingCache removes cache entries older than cutoff; olderThan zero
// clears all entries. It returns the number of removed rows.
func (s *Store) PruneEmbeddingCache(ctx context.Context, modelName string, olderThan time.Time) (int, error) {
	q := `DELETE FROM rag_embedding_cache WHERE (?='' OR model=?)`
	args := []any{modelName, modelName}
	if !olderThan.IsZero() {
		q += ` AND created_at < ?`
		args = append(args, ts(olderThan))
	}
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, fmt.Errorf("prune embedding cache: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) CountEmbeddingCache(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rag_embedding_cache`).Scan(&n)
	return n, err
}

func (s *Store) JobStats(ctx context.Context) (succeeded, failed int, avgMS int64, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT status,started_at,finished_at FROM rag_jobs WHERE status IN ('succeeded','failed')`)
	if err != nil {
		return 0, 0, 0, err
	}
	defer rows.Close()
	var sum int64
	var timed int64
	for rows.Next() {
		var st, sa, fa string
		if err := rows.Scan(&st, &sa, &fa); err != nil {
			return 0, 0, 0, err
		}
		if st == "succeeded" {
			succeeded++
		} else {
			failed++
		}
		s0, f0 := parseTS(sa), parseTS(fa)
		if !s0.IsZero() && !f0.IsZero() && f0.After(s0) {
			sum += f0.Sub(s0).Milliseconds()
			timed++
		}
	}
	if timed > 0 {
		avgMS = sum / timed
	}
	return succeeded, failed, avgMS, rows.Err()
}

// ErrNotFound is returned for missing RAG resources.
var ErrNotFound = errors.New("rag resource not found")

// ErrConflict is returned for duplicate RAG resources.
var ErrConflict = errors.New("rag resource already exists")
