package rag

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/model"
)

// QdrantClient is a small optional Qdrant REST adapter (dense vectors).
type QdrantClient struct {
	URL        string
	Collection string
	APIKey     string
	Client     *http.Client
	Retries    int
	RetryBase  time.Duration
}

// QdrantOptions configures endpoint validation, TLS and retry behavior.
type QdrantOptions struct {
	AllowInsecureHTTP bool
	TLSCAFile         string
	Timeout           time.Duration
	Retries           int
}

// QdrantError classifies Qdrant failures while staying fail-closed.
type QdrantError struct {
	Status  int
	Message string
}

func (e *QdrantError) Error() string { return fmt.Sprintf("qdrant HTTP %d: %s", e.Status, e.Message) }

func IsQdrantNotFound(err error) bool {
	var qe *QdrantError
	return errors.As(err, &qe) && qe.Status == http.StatusNotFound
}

func NewQdrantClient(url, collection, apiKey string) (*QdrantClient, error) {
	return NewQdrantClientWithOptions(url, collection, apiKey, QdrantOptions{})
}

func NewQdrantClientWithOptions(rawURL, collection, apiKey string, opts QdrantOptions) (*QdrantClient, error) {
	rawURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if rawURL == "" {
		return nil, nil
	}
	if err := ValidateEndpointURL(rawURL, opts.AllowInsecureHTTP); err != nil {
		return nil, fmt.Errorf("rag qdrant: %w", err)
	}
	if collection == "" {
		collection = "dockweave_rag"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	hc, err := NewHTTPClient(timeout, opts.TLSCAFile, opts.AllowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("rag qdrant: %w", err)
	}
	retries := opts.Retries
	if retries <= 0 {
		retries = 2
	}
	return &QdrantClient{URL: rawURL, Collection: collection, APIKey: apiKey, Client: hc, Retries: retries, RetryBase: 250 * time.Millisecond}, nil
}

// ForCollection returns a shallow copy that targets a specific physical
// Qdrant collection (used for per-RAG-collection/blue-green collections).
func (q *QdrantClient) ForCollection(name string) *QdrantClient {
	if q == nil {
		return nil
	}
	cp := *q
	if name != "" {
		cp.Collection = name
	}
	return &cp
}

func (q *QdrantClient) do(ctx context.Context, method, path string, body any) (int, map[string]any, error) {
	var rawBody []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rawBody = b
	}
	var lastErr error
	for attempt := 0; attempt <= q.Retries; attempt++ {
		if attempt > 0 {
			delay := q.RetryBase * time.Duration(attempt*attempt)
			if delay <= 0 {
				delay = 250 * time.Millisecond
			}
			jitter := time.Duration(rand.Int63n(int64(delay/2 + 1)))
			select {
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			case <-time.After(delay + jitter):
			}
		}
		var rdr io.Reader
		if rawBody != nil {
			rdr = bytes.NewReader(rawBody)
		}
		req, err := http.NewRequestWithContext(ctx, method, q.URL+path, rdr)
		if err != nil {
			return 0, nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if q.APIKey != "" {
			req.Header.Set("api-key", q.APIKey)
		}
		req.Header.Set("User-Agent", "dockweave-rag/1.0")
		resp, err := q.Client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("qdrant request: %s", redactSecret(err.Error(), q.APIKey))
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		var out map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &out)
		}
		if resp.StatusCode >= 300 {
			lastErr = &QdrantError{Status: resp.StatusCode, Message: redactSecret(truncate(string(raw), 240), q.APIKey)}
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
				continue
			}
			return resp.StatusCode, out, lastErr
		}
		return resp.StatusCode, out, nil
	}
	if lastErr == nil {
		lastErr = errors.New("qdrant request failed")
	}
	return 0, nil, lastErr
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) > n {
		return s[:n]
	}
	return s
}

// EnsureCollection creates the collection if missing, validates dimension and
// creates payload indexes for filterable fields.
func (q *QdrantClient) EnsureCollection(ctx context.Context, dim int, recreate bool) error {
	if dim <= 0 {
		return fmt.Errorf("qdrant requires positive embedding dimension")
	}
	if recreate {
		_, _, _ = q.do(ctx, http.MethodDelete, "/collections/"+q.Collection, nil)
	}
	st, data, err := q.do(ctx, http.MethodGet, "/collections/"+q.Collection, nil)
	if err == nil && st == 200 {
		if size := qdrantVectorSize(data); size > 0 && size != dim {
			return fmt.Errorf("qdrant collection %q has vector size %d, want %d (create a reindex collection)", q.Collection, size, dim)
		}
		return q.EnsurePayloadIndexes(ctx)
	}
	if err != nil && !IsQdrantNotFound(err) {
		return err
	}
	_, _, err = q.do(ctx, http.MethodPut, "/collections/"+q.Collection, map[string]any{
		"vectors": map[string]any{"size": dim, "distance": "Cosine"},
	})
	if err != nil {
		return err
	}
	return q.EnsurePayloadIndexes(ctx)
}

// EnsurePayloadIndexes creates keyword indexes for collection/source/path/kind
// filters; existing indexes are accepted idempotently.
func (q *QdrantClient) EnsurePayloadIndexes(ctx context.Context) error {
	for _, field := range []string{"collection_id", "source_id", "path", "kind", "trust"} {
		st, _, err := q.do(ctx, http.MethodPut, "/collections/"+q.Collection+"/index?wait=true", map[string]any{
			"field_name": field, "field_schema": "keyword",
		})
		if err != nil {
			if st == http.StatusConflict {
				continue
			}
			if strings.Contains(strings.ToLower(err.Error()), "already exists") {
				continue
			}
			return err
		}
	}
	return nil
}

func qdrantVectorSize(data map[string]any) int {
	result, _ := data["result"].(map[string]any)
	config, _ := result["config"].(map[string]any)
	params, _ := config["params"].(map[string]any)
	vectors, _ := params["vectors"].(map[string]any)
	if f, ok := vectors["size"].(float64); ok {
		return int(f)
	}
	return 0
}

func (q *QdrantClient) CollectionExists(ctx context.Context) (bool, error) {
	st, _, err := q.do(ctx, http.MethodGet, "/collections/"+q.Collection, nil)
	if IsQdrantNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return st == 200, nil
}

func (q *QdrantClient) DeleteCollection(ctx context.Context) error {
	err := q.doDelete(ctx, "/collections/"+q.Collection)
	if IsQdrantNotFound(err) {
		return nil
	}
	return err
}

func (q *QdrantClient) doDelete(ctx context.Context, path string) error {
	_, _, err := q.do(ctx, http.MethodDelete, path, nil)
	return err
}

// SwitchAlias atomically points a Qdrant alias at target (blue-green switch).
func (q *QdrantClient) SwitchAlias(ctx context.Context, alias, target string) error {
	if alias == "" || target == "" {
		return errors.New("qdrant alias and target are required")
	}
	actions := []map[string]any{
		{"delete_alias": map[string]any{"alias_name": alias}},
		{"create_alias": map[string]any{"collection_name": target, "alias_name": alias}},
	}
	_, _, err := q.do(ctx, http.MethodPost, "/collections/aliases", map[string]any{"actions": actions})
	if err != nil {
		// Retry with create-only if delete_alias failed on missing alias.
		_, _, cerr := q.do(ctx, http.MethodPost, "/collections/aliases", map[string]any{
			"actions": []map[string]any{{"create_alias": map[string]any{"collection_name": target, "alias_name": alias}}},
		})
		if cerr == nil {
			return nil
		}
		if IsQdrantNotFound(err) {
			return cerr
		}
		return err
	}
	return nil
}

type qdrantPoint struct {
	ID      any            `json:"id"`
	Vector  []float64      `json:"vector"`
	Payload map[string]any `json:"payload"`
}

// qdrantPointID maps an internal chunk id to a deterministic Qdrant point UUID.
// Qdrant only accepts unsigned integer or UUID point IDs; the original chunk id
// stays in the payload for citations and payload-based deletion.
func qdrantPointID(chunkID string) string {
	if isUUID(chunkID) {
		return chunkID
	}
	h := sha256.Sum256([]byte("dockweave-rag-point:" + chunkID))
	b := h[:16]
	b[6] = (b[6] & 0x0f) | 0x40 // UUID v4 bits
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	hexs := hex.EncodeToString(b)
	return hexs[0:8] + "-" + hexs[8:12] + "-" + hexs[12:16] + "-" + hexs[16:20] + "-" + hexs[20:32]
}

func isUUID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	for i, r := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func (q *QdrantClient) Upsert(ctx context.Context, chunks []*model.RAGChunk) error {
	points := make([]qdrantPoint, 0, len(chunks))
	for _, c := range chunks {
		points = append(points, qdrantPoint{
			ID:     qdrantPointID(c.ID),
			Vector: c.Embedding,
			Payload: map[string]any{
				"chunk_id": c.ID, "collection_id": c.CollectionID, "document_id": c.DocumentID,
				"source_id": c.SourceID, "path": c.Path, "start_line": c.StartLine,
				"end_line": c.EndLine, "page": c.Page, "heading": c.Heading,
				"section": c.Section, "kind": c.Kind, "trust": c.Trust, "text": c.Text,
			},
		})
	}
	for start := 0; start < len(points); start += 64 {
		end := start + 64
		if end > len(points) {
			end = len(points)
		}
		if _, _, err := q.do(ctx, http.MethodPut, "/collections/"+q.Collection+"/points?wait=true", map[string]any{"points": points[start:end]}); err != nil {
			return err
		}
	}
	return nil
}

func (q *QdrantClient) DeleteByPayload(ctx context.Context, must map[string]any) error {
	cond := make([]map[string]any, 0, len(must))
	for key, value := range must {
		cond = append(cond, map[string]any{"key": key, "match": map[string]any{"value": value}})
	}
	_, _, err := q.do(ctx, http.MethodPost, "/collections/"+q.Collection+"/points/delete?wait=true",
		map[string]any{"filter": map[string]any{"must": cond}})
	return err
}

func (q *QdrantClient) Search(ctx context.Context, vector []float64, collectionID string, limit int) ([]model.RAGSearchResult, error) {
	return q.SearchFiltered(ctx, vector, collectionID, limit, nil)
}

// SearchFiltered performs dense vector search with optional additional payload
// filter conditions. It uses /points/search with /points/query fallback.
func (q *QdrantClient) SearchFiltered(ctx context.Context, vector []float64, collectionID string, limit int, extraMust []map[string]any) ([]model.RAGSearchResult, error) {
	must := []map[string]any{{"key": "collection_id", "match": map[string]any{"value": collectionID}}}
	must = append(must, extraMust...)
	body := map[string]any{
		"vector": vector, "limit": limit, "with_payload": true, "with_vector": false,
		"filter": map[string]any{"must": must},
	}
	st, data, err := q.do(ctx, http.MethodPost, "/collections/"+q.Collection+"/points/search", body)
	if err != nil && st == 404 {
		_, data, err = q.do(ctx, http.MethodPost, "/collections/"+q.Collection+"/points/query", map[string]any{
			"query": vector, "limit": limit, "with_payload": true,
			"filter": map[string]any{"must": must},
		})
		if err == nil {
			res, _ := data["result"].(map[string]any)
			data = map[string]any{"result": res["points"]}
		}
	}
	if err != nil {
		return nil, err
	}
	items, _ := data["result"].([]any)
	out := make([]model.RAGSearchResult, 0, len(items))
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		payload, _ := item["payload"].(map[string]any)
		score, _ := item["score"].(float64)
		res := model.RAGSearchResult{
			ChunkID: stringVal(payload, "chunk_id"), CollectionID: stringVal(payload, "collection_id"),
			SourceID: stringVal(payload, "source_id"),
			Path:     stringVal(payload, "path"), Heading: stringVal(payload, "heading"),
			Section: stringVal(payload, "section"), Kind: stringVal(payload, "kind"),
			Trust: stringVal(payload, "trust"), Text: stringVal(payload, "text"),
			StartLine: intVal(payload, "start_line"), EndLine: intVal(payload, "end_line"), Page: intVal(payload, "page"),
			Score: score, VectorScore: score,
		}
		out = append(out, res)
	}
	return out, nil
}

func stringVal(m map[string]any, k string) string {
	v, _ := m[k].(string)
	return v
}

func intVal(m map[string]any, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}
