package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
}

func NewQdrantClient(url, collection, apiKey string) (*QdrantClient, error) {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	if url == "" {
		return nil, nil
	}
	if collection == "" {
		collection = "dockweave_rag"
	}
	return &QdrantClient{URL: url, Collection: collection, APIKey: apiKey, Client: &http.Client{Timeout: 60 * time.Second}}, nil
}

func (q *QdrantClient) do(ctx context.Context, method, path string, body any) (int, map[string]any, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rdr = bytes.NewReader(b)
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
		return 0, nil, fmt.Errorf("qdrant request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	var out map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, out, fmt.Errorf("qdrant HTTP %d: %s", resp.StatusCode, truncate(string(raw), 240))
	}
	return resp.StatusCode, out, nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) > n {
		return s[:n]
	}
	return s
}

// EnsureCollection creates the collection if missing and validates dimension.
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
			return fmt.Errorf("qdrant collection %q has vector size %d, want %d (use recreate)", q.Collection, size, dim)
		}
		return nil
	}
	if err != nil && st != 404 {
		return err
	}
	_, _, err = q.do(ctx, http.MethodPut, "/collections/"+q.Collection, map[string]any{
		"vectors": map[string]any{"size": dim, "distance": "Cosine"},
	})
	if err != nil {
		return err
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

type qdrantPoint struct {
	ID      any            `json:"id"`
	Vector  []float64      `json:"vector"`
	Payload map[string]any `json:"payload"`
}

func (q *QdrantClient) Upsert(ctx context.Context, chunks []*model.RAGChunk) error {
	points := make([]qdrantPoint, 0, len(chunks))
	for _, c := range chunks {
		points = append(points, qdrantPoint{
			ID:     c.ID,
			Vector: c.Embedding,
			Payload: map[string]any{
				"chunk_id": c.ID, "collection_id": c.CollectionID, "document_id": c.DocumentID,
				"source_id": c.SourceID, "path": c.Path, "start_line": c.StartLine,
				"end_line": c.EndLine, "page": c.Page, "heading": c.Heading, "kind": c.Kind,
				"text": c.Text,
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
	body := map[string]any{
		"vector": vector, "limit": limit, "with_payload": true, "with_vector": false,
		"filter": map[string]any{"must": []map[string]any{{"key": "collection_id", "match": map[string]any{"value": collectionID}}}},
	}
	st, data, err := q.do(ctx, http.MethodPost, "/collections/"+q.Collection+"/points/search", body)
	if err != nil && st == 404 {
		st, data, err = q.do(ctx, http.MethodPost, "/collections/"+q.Collection+"/points/query", map[string]any{
			"query": vector, "limit": limit, "with_payload": true,
			"filter": map[string]any{"must": []map[string]any{{"key": "collection_id", "match": map[string]any{"value": collectionID}}}},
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
			Path: stringVal(payload, "path"), Heading: stringVal(payload, "heading"),
			Kind: stringVal(payload, "kind"), Text: stringVal(payload, "text"),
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
