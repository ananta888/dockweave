package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Embedder calls an OpenAI-compatible /embeddings endpoint. It is optional:
// without an endpoint embedded BM25 remains available.
type Embedder struct {
	URL     string
	Model   string
	APIKey  string
	Client  *http.Client
	Retries int
}

func NewEmbedder(url, model, keyFile string) (*Embedder, error) {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	model = strings.TrimSpace(model)
	if url == "" && model == "" {
		return nil, nil
	}
	if url == "" || model == "" {
		return nil, errors.New("RAG embeddings require both URL and model")
	}
	key := ""
	if keyFile != "" {
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, fmt.Errorf("read embeddings key file: %w", err)
		}
		key = strings.TrimSpace(string(b))
	}
	return &Embedder{URL: url, Model: model, APIKey: key, Client: &http.Client{Timeout: 90 * time.Second}, Retries: 2}, nil
}

type embedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float64 `json:"embedding"`
	} `json:"data"`
}

// EmbedBatch returns one vector per input text, requesting in bounded batches
// with retry/backoff and strict response validation.
func (e *Embedder) EmbedBatch(ctx context.Context, texts []string) ([][]float64, error) {
	if e == nil || e.URL == "" || e.Model == "" {
		return nil, errors.New("embeddings endpoint is not configured")
	}
	if len(texts) == 0 {
		return nil, nil
	}
	const batchSize = 32
	var out [][]float64
	for start := 0; start < len(texts); start += batchSize {
		end := start + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch := texts[start:end]
		vecs, err := e.embedOnce(ctx, batch)
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

func (e *Embedder) embedOnce(ctx context.Context, batch []string) ([][]float64, error) {
	endpoint := e.URL
	if !strings.HasSuffix(endpoint, "/embeddings") {
		endpoint += "/embeddings"
	}
	payload := map[string]any{"model": e.Model, "input": batch}
	data, _ := json.Marshal(payload)
	var lastErr error
	for attempt := 0; attempt <= e.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * 300 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "dockweave-rag/1.0")
		if e.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+e.APIKey)
		}
		resp, err := e.Client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("embeddings request: %w", err)
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			msg := strings.TrimSpace(string(raw))
			if len(msg) > 240 {
				msg = msg[:240]
			}
			lastErr = fmt.Errorf("embeddings endpoint HTTP %d: %s", resp.StatusCode, msg)
			if resp.StatusCode == 429 || resp.StatusCode >= 500 {
				continue
			}
			return nil, lastErr
		}
		var parsed embedResponse
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("invalid embeddings JSON: %w", err)
		}
		if len(parsed.Data) != len(batch) {
			return nil, fmt.Errorf("embeddings count mismatch: got %d want %d", len(parsed.Data), len(batch))
		}
		out := make([][]float64, len(batch))
		seen := make([]bool, len(batch))
		for _, item := range parsed.Data {
			if item.Index < 0 || item.Index >= len(batch) || len(item.Embedding) == 0 {
				return nil, errors.New("invalid embeddings item")
			}
			for _, v := range item.Embedding {
				if v != v { // NaN
					return nil, errors.New("embedding contains NaN")
				}
			}
			out[item.Index] = item.Embedding
			seen[item.Index] = true
		}
		for _, ok := range seen {
			if !ok {
				return nil, errors.New("incomplete embeddings response")
			}
		}
		return out, nil
	}
	return nil, lastErr
}
