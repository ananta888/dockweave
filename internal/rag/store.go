package rag

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/ananta888/dockweave/internal/model"
)

// Store keeps RAG metadata, chunks and embedding cache in a dedicated SQLite DB.
// It is deliberately separate from the operator registry DB so RAG workloads
// can be backed up/removed independently without touching agents/grants.
type Store struct {
	db *sql.DB
}

const storeSchema = `
CREATE TABLE IF NOT EXISTS rag_collections (
 id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, description TEXT NOT NULL DEFAULT '',
 backend TEXT NOT NULL, embedding_model TEXT NOT NULL DEFAULT '',
 embedding_dim INTEGER NOT NULL DEFAULT 0, chunk_chars INTEGER NOT NULL,
 overlap INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rag_sources (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, name TEXT NOT NULL,
 path TEXT NOT NULL, include_glob TEXT NOT NULL DEFAULT '',
 exclude_glob TEXT NOT NULL DEFAULT '', trust TEXT NOT NULL DEFAULT 'untrusted',
 enabled INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 UNIQUE(collection_id, name)
);
CREATE TABLE IF NOT EXISTS rag_documents (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, source_id TEXT NOT NULL,
 path TEXT NOT NULL, sha256 TEXT NOT NULL, size INTEGER NOT NULL DEFAULT 0,
 mtime TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'indexed',
 error TEXT NOT NULL DEFAULT '', chunk_count INTEGER NOT NULL DEFAULT 0,
 page_count INTEGER NOT NULL DEFAULT 0, indexed_at TEXT NOT NULL,
 UNIQUE(collection_id, path)
);
CREATE INDEX IF NOT EXISTS idx_rag_documents_collection ON rag_documents(collection_id);
CREATE TABLE IF NOT EXISTS rag_chunks (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, document_id TEXT NOT NULL,
 source_id TEXT NOT NULL DEFAULT '', path TEXT NOT NULL,
 start_line INTEGER NOT NULL DEFAULT 0, end_line INTEGER NOT NULL DEFAULT 0,
 page INTEGER NOT NULL DEFAULT 0, heading TEXT NOT NULL DEFAULT '',
 kind TEXT NOT NULL DEFAULT '', text TEXT NOT NULL, embedding TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rag_chunks_collection ON rag_chunks(collection_id);
CREATE INDEX IF NOT EXISTS idx_rag_chunks_document ON rag_chunks(document_id);
CREATE TABLE IF NOT EXISTS rag_jobs (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, type TEXT NOT NULL,
 status TEXT NOT NULL, progress INTEGER NOT NULL DEFAULT 0,
 error TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, started_at TEXT NOT NULL DEFAULT '',
 finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_rag_jobs_collection ON rag_jobs(collection_id);
CREATE TABLE IF NOT EXISTS rag_grants (
 id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, agent_id TEXT NOT NULL,
 permission TEXT NOT NULL, created_by TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, revoked_at TEXT NOT NULL DEFAULT '',
 UNIQUE(collection_id, agent_id, permission)
);
CREATE TABLE IF NOT EXISTS rag_embedding_cache (
 model TEXT NOT NULL, hash TEXT NOT NULL, dim INTEGER NOT NULL DEFAULT 0,
 vector TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY(model, hash)
);
`

func OpenStore(root string) (*Store, error) {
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
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(storeSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("init rag schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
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
	_, err := s.db.ExecContext(ctx, `INSERT INTO rag_collections
		(id,name,description,backend,embedding_model,embedding_dim,chunk_chars,overlap,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.Name, c.Description, c.Backend, c.EmbeddingModel, c.EmbeddingDim, c.ChunkChars, c.Overlap, ts(c.CreatedAt), ts(c.UpdatedAt))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("collection %q already exists: %w", c.Name, err)
		}
		return fmt.Errorf("create rag collection: %w", err)
	}
	return nil
}

func (s *Store) GetCollection(ctx context.Context, nameOrID string) (*model.RAGCollection, error) {
	c := &model.RAGCollection{}
	var ca, ua string
	err := s.db.QueryRowContext(ctx, `SELECT id,name,description,backend,embedding_model,embedding_dim,chunk_chars,overlap,created_at,updated_at
		FROM rag_collections WHERE id=? OR name=?`, nameOrID, nameOrID).
		Scan(&c.ID, &c.Name, &c.Description, &c.Backend, &c.EmbeddingModel, &c.EmbeddingDim, &c.ChunkChars, &c.Overlap, &ca, &ua)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get rag collection: %w", err)
	}
	c.CreatedAt, c.UpdatedAt = parseTS(ca), parseTS(ua)
	return c, nil
}

func (s *Store) ListCollections(ctx context.Context) ([]*model.RAGCollection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,description,backend,embedding_model,embedding_dim,chunk_chars,overlap,created_at,updated_at
		FROM rag_collections ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list rag collections: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGCollection
	for rows.Next() {
		c := &model.RAGCollection{}
		var ca, ua string
		if err := rows.Scan(&c.ID, &c.Name, &c.Description, &c.Backend, &c.EmbeddingModel, &c.EmbeddingDim, &c.ChunkChars, &c.Overlap, &ca, &ua); err != nil {
			return nil, err
		}
		c.CreatedAt, c.UpdatedAt = parseTS(ca), parseTS(ua)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCollection(ctx context.Context, c *model.RAGCollection) error {
	res, err := s.db.ExecContext(ctx, `UPDATE rag_collections SET description=?,backend=?,embedding_model=?,embedding_dim=?,chunk_chars=?,overlap=?,updated_at=? WHERE id=?`,
		c.Description, c.Backend, c.EmbeddingModel, c.EmbeddingDim, c.ChunkChars, c.Overlap, ts(time.Now().UTC()), c.ID)
	if err != nil {
		return fmt.Errorf("update rag collection: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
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
		(id,collection_id,name,path,include_glob,exclude_glob,trust,enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		src.ID, src.CollectionID, src.Name, src.Path, src.Include, src.Exclude, src.Trust, src.Enabled, ts(src.CreatedAt), ts(src.UpdatedAt))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("source %q already exists: %w", src.Name, err)
		}
		return fmt.Errorf("add rag source: %w", err)
	}
	return nil
}

func (s *Store) ListSources(ctx context.Context, collectionID string) ([]*model.RAGSource, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,name,path,include_glob,exclude_glob,trust,enabled,created_at,updated_at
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
		if err := rows.Scan(&src.ID, &src.CollectionID, &src.Name, &src.Path, &src.Include, &src.Exclude, &src.Trust, &enabled, &ca, &ua); err != nil {
			return nil, err
		}
		src.Enabled = enabled != 0
		src.CreatedAt, src.UpdatedAt = parseTS(ca), parseTS(ua)
		out = append(out, src)
	}
	return out, rows.Err()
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
		(id,collection_id,source_id,path,sha256,size,mtime,status,error,chunk_count,page_count,indexed_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.Document.ID, in.Document.CollectionID, in.Document.SourceID, in.Document.Path, in.Document.SHA256,
		in.Document.Size, ts(in.Document.ModTime), in.Document.Status, in.Document.Error, in.Document.ChunkCount,
		in.Document.PageCount, ts(in.Document.IndexedAt)); err != nil {
		return fmt.Errorf("insert document: %w", err)
	}
	for _, chunk := range in.Chunks {
		vec := ""
		if len(chunk.Embedding) > 0 {
			b, _ := json.Marshal(chunk.Embedding)
			vec = string(b)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rag_chunks
			(id,collection_id,document_id,source_id,path,start_line,end_line,page,heading,kind,text,embedding,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			chunk.ID, chunk.CollectionID, chunk.DocumentID, chunk.SourceID, chunk.Path, chunk.StartLine, chunk.EndLine,
			chunk.Page, chunk.Heading, chunk.Kind, chunk.Text, vec, ts(chunk.CreatedAt)); err != nil {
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
	err := s.db.QueryRowContext(ctx, `SELECT id,collection_id,source_id,path,sha256,size,mtime,status,error,chunk_count,page_count,indexed_at
		FROM rag_documents WHERE collection_id=? AND path=?`, collectionID, path).
		Scan(&d.ID, &d.CollectionID, &d.SourceID, &d.Path, &d.SHA256, &d.Size, &mt, &d.Status, &d.Error, &d.ChunkCount, &d.PageCount, &ia)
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
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,source_id,path,sha256,size,mtime,status,error,chunk_count,page_count,indexed_at
		FROM rag_documents WHERE collection_id=? ORDER BY path`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("list rag documents: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGDocument
	for rows.Next() {
		d := &model.RAGDocument{}
		var mt, ia string
		if err := rows.Scan(&d.ID, &d.CollectionID, &d.SourceID, &d.Path, &d.SHA256, &d.Size, &mt, &d.Status, &d.Error, &d.ChunkCount, &d.PageCount, &ia); err != nil {
			return nil, err
		}
		d.ModTime, d.IndexedAt = parseTS(mt), parseTS(ia)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ListChunks(ctx context.Context, collectionID string) ([]*model.RAGChunk, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,collection_id,document_id,source_id,path,start_line,end_line,page,heading,kind,text,embedding,created_at
		FROM rag_chunks WHERE collection_id=? ORDER BY path, start_line, id`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("list rag chunks: %w", err)
	}
	defer rows.Close()
	var out []*model.RAGChunk
	for rows.Next() {
		c := &model.RAGChunk{}
		var emb, ca string
		if err := rows.Scan(&c.ID, &c.CollectionID, &c.DocumentID, &c.SourceID, &c.Path, &c.StartLine, &c.EndLine,
			&c.Page, &c.Heading, &c.Kind, &c.Text, &emb, &ca); err != nil {
			return nil, err
		}
		if emb != "" {
			_ = json.Unmarshal([]byte(emb), &c.Embedding)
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
			return fmt.Errorf("rag grant already exists: %w", err)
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
	var v []float64
	if json.Unmarshal([]byte(raw), &v) != nil || len(v) == 0 {
		return nil, false
	}
	return v, true
}

func (s *Store) PutCachedEmbedding(ctx context.Context, modelName, hash string, v []float64) error {
	b, _ := json.Marshal(v)
	_, err := s.db.ExecContext(ctx, `INSERT INTO rag_embedding_cache(model,hash,dim,vector,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(model,hash) DO UPDATE SET dim=excluded.dim, vector=excluded.vector, created_at=excluded.created_at`,
		modelName, hash, len(v), string(b), ts(time.Now().UTC()))
	return err
}

// ErrNotFound is returned for missing RAG resources.
var ErrNotFound = errors.New("rag resource not found")
