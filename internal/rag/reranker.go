package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/model"
)

// Reranker is an optional retrieval reranker adapter. Default operation
// (nil reranker) is local/offline: fused scores are used unchanged.
type Reranker interface {
	Rerank(ctx context.Context, query string, results []model.RAGSearchResult) ([]model.RAGSearchResult, error)
}

// HTTPReranker calls an optional operator-configured reranking endpoint.
type HTTPReranker struct {
	URL      string
	APIKey   string
	Client   *http.Client
	FailOpen bool
}

// NewHTTPReranker validates the endpoint and builds a reranker.
func NewHTTPReranker(rawURL, apiKey string, timeout time.Duration, failOpen, allowInsecureHTTP bool, caFile string) (*HTTPReranker, error) {
	rawURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if rawURL == "" {
		return nil, nil
	}
	if err := ValidateEndpointURL(rawURL, allowInsecureHTTP); err != nil {
		return nil, fmt.Errorf("rag reranker: %w", err)
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	hc, err := NewHTTPClient(timeout, caFile, allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("rag reranker: %w", err)
	}
	return &HTTPReranker{URL: rawURL, APIKey: apiKey, Client: hc, FailOpen: failOpen}, nil
}

// Rerank sends query+documents to the reranker and reorders by returned score.
// On error the caller applies FailOpen/FailClosed policy.
func (r *HTTPReranker) Rerank(ctx context.Context, query string, results []model.RAGSearchResult) ([]model.RAGSearchResult, error) {
	if r == nil || r.URL == "" || len(results) == 0 {
		return results, nil
	}
	docs := make([]map[string]any, len(results))
	for i, res := range results {
		docs[i] = map[string]any{"index": i, "id": res.ChunkID, "text": res.Text, "path": res.Path}
	}
	body, _ := json.Marshal(map[string]any{"query": query, "documents": docs, "top_n": len(results)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "dockweave-rag/1.0")
	if r.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.APIKey)
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reranker request: %s", redactSecret(err.Error(), r.APIKey))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("reranker HTTP %d: %s", resp.StatusCode, redactSecret(truncate(string(raw), 160), r.APIKey))
	}
	var parsed struct {
		Results []struct {
			Index int     `json:"index"`
			ID    string  `json:"id"`
			Score float64 `json:"score"`
		} `json:"results"`
		Data []struct {
			Index int     `json:"index"`
			Score float64 `json:"relevance_score"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("invalid reranker JSON: %w", err)
	}
	scored := make([]struct {
		idx int
		res model.RAGSearchResult
	}, len(results))
	for i, res := range results {
		scored[i] = struct {
			idx int
			res model.RAGSearchResult
		}{i, res}
	}
	found := false
	if len(parsed.Results) > 0 {
		found = true
		for _, p := range parsed.Results {
			if p.Index >= 0 && p.Index < len(results) {
				scored[p.Index].res.Score = p.Score
				scored[p.Index].res.VectorScore = 0
			}
		}
	}
	if len(parsed.Data) > 0 {
		found = true
		for _, p := range parsed.Data {
			if p.Index >= 0 && p.Index < len(results) {
				scored[p.Index].res.Score = p.Score
			}
		}
	}
	if !found {
		return nil, errors.New("reranker returned no scores")
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].res.Score > scored[j].res.Score })
	out := make([]model.RAGSearchResult, len(scored))
	for i, s := range scored {
		out[i] = s.res
	}
	return out, nil
}

// MMRSelect applies Maximal Marginal Relevance diversity selection using
// token-set Jaccard similarity (offline/deterministic). lambda=1 keeps pure
// relevance; lower values penalize redundant chunks.
func MMRSelect(queryTokens []string, results []model.RAGSearchResult, lambda float64, limit int) []model.RAGSearchResult {
	if len(results) <= 1 || lambda >= 1 || lambda <= 0 {
		if limit > 0 && len(results) > limit {
			return results[:limit]
		}
		return results
	}
	toks := make([][]string, len(results))
	for i, r := range results {
		toks[i] = Tokenize(r.Text)
	}
	// small boost for overlap with query so MMR still respects relevance
	qset := map[string]bool{}
	for _, t := range queryTokens {
		qset[t] = true
	}
	selected := make([]int, 0, len(results))
	used := make([]bool, len(results))
	simToSelected := func(i int) float64 {
		max := 0.0
		for _, j := range selected {
			s := jaccard(toks[i], toks[j])
			if s > max {
				max = s
			}
		}
		return max
	}
	for len(selected) < len(results) && (limit <= 0 || len(selected) < limit) {
		best := -1
		bestScore := -1e18
		for i, r := range results {
			if used[i] {
				continue
			}
			rel := r.Score
			if qset != nil && len(results) > 0 {
				// keep original fused relevance as primary signal
			}
			score := lambda*rel - (1-lambda)*simToSelected(i)
			if score > bestScore || (score == bestScore && best >= 0 && r.Path < results[best].Path) {
				best, bestScore = i, score
			}
		}
		if best < 0 {
			break
		}
		used[best] = true
		selected = append(selected, best)
	}
	out := make([]model.RAGSearchResult, 0, len(selected))
	for _, i := range selected {
		out = append(out, results[i])
	}
	return out
}

func jaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	sa := map[string]bool{}
	for _, t := range a {
		sa[t] = true
	}
	inter := 0
	seen := map[string]bool{}
	for _, t := range b {
		if seen[t] {
			continue
		}
		seen[t] = true
		if sa[t] {
			inter++
		}
	}
	union := len(sa) + len(seen) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}
