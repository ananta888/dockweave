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
	"os"
	"strconv"
	"strings"
	"time"
)

// Embedder calls an OpenAI-compatible /embeddings endpoint. It is optional:
// without an endpoint embedded BM25 remains available.
type Embedder struct {
	URL               string
	Model             string
	APIKey            string
	Client            *http.Client
	Retries           int
	BatchSize         int
	RetryBase         time.Duration
	AllowInsecureHTTP bool
	TLSClient         *http.Client
}

// EmbedderOptions holds optional network/batch settings.
type EmbedderOptions struct {
	KeyFile           string
	AllowInsecureHTTP bool
	TLSCAFile         string
	Timeout           time.Duration
	Retries           int
	BatchSize         int
}

func NewEmbedder(url, model, keyFile string) (*Embedder, error) {
	return NewEmbedderWithOptions(url, model, EmbedderOptions{KeyFile: keyFile})
}

// NewEmbedderWithOptions validates the endpoint URL/TLS and builds an
// embedder. Without URL+model it returns (nil, nil) so embedded BM25 works.
func NewEmbedderWithOptions(rawURL, model string, opts EmbedderOptions) (*Embedder, error) {
	rawURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	model = strings.TrimSpace(model)
	if rawURL == "" && model == "" {
		return nil, nil
	}
	if rawURL == "" || model == "" {
		return nil, errors.New("RAG embeddings require both URL and model")
	}
	if err := ValidateEndpointURL(rawURL, opts.AllowInsecureHTTP); err != nil {
		return nil, fmt.Errorf("rag embeddings: %w", err)
	}
	key := ""
	if opts.KeyFile != "" {
		var err error
		key, err = ReadSecretFile(opts.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("read embeddings key file: %w", err)
		}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	hc, err := NewHTTPClient(timeout, opts.TLSCAFile, opts.AllowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("rag embeddings: %w", err)
	}
	retries := opts.Retries
	if retries < 0 {
		retries = 0
	}
	if optionsRetriesZero(opts) {
		retries = 2
	}
	batch := opts.BatchSize
	if batch <= 0 {
		batch = 32
	}
	if batch > 2048 {
		batch = 2048
	}
	return &Embedder{
		URL: rawURL, Model: model, APIKey: key, Client: hc, TLSClient: hc,
		Retries: retries, BatchSize: batch, RetryBase: 250 * time.Millisecond,
		AllowInsecureHTTP: opts.AllowInsecureHTTP,
	}, nil
}

func optionsRetriesZero(opts EmbedderOptions) bool { return opts.Retries == 0 }

// CacheKey identifies the embedding provider/model/dimension namespace used
// by the persistent embedding cache.
func (e *Embedder) CacheKey() string {
	if e == nil {
		return ""
	}
	h := sha256.Sum256([]byte(e.URL))
	return e.Model + "@" + hex.EncodeToString(h[:6])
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
	batchSize := e.BatchSize
	if batchSize <= 0 {
		batchSize = 32
	}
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
			delay := e.RetryBase * time.Duration(attempt*attempt)
			if delay <= 0 {
				delay = 300 * time.Millisecond
			}
			jitter := time.Duration(rand.Int63n(int64(delay/2 + 1)))
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay + jitter):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("embeddings request: %s", redactSecret(err.Error(), e.APIKey))
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "dockweave-rag/1.0")
		if e.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+e.APIKey)
		}
		resp, err := e.Client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("embeddings request: %s", redactSecret(err.Error(), e.APIKey))
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			msg := strings.TrimSpace(string(raw))
			if len(msg) > 240 {
				msg = msg[:240]
			}
			lastErr = fmt.Errorf("embeddings endpoint HTTP %d: %s", resp.StatusCode, redactSecret(msg, e.APIKey))
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
				if ra := resp.Header.Get("Retry-After"); ra != "" {
					if sec, err := strconv.Atoi(ra); err == nil && sec > 0 && sec <= 30 {
						select {
						case <-ctx.Done():
							return nil, ctx.Err()
						case <-time.After(time.Duration(sec) * time.Second):
						}
					}
				} else {
					continue
				}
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
	if lastErr == nil {
		lastErr = errors.New("embeddings request failed")
	}
	return nil, lastErr
}

// Ensure os import remains used if future key reading is moved here.
var _ = os.ErrNotExist
