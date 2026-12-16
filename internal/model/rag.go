package model

import "time"

// RAGCollection is a logical index with its own backend/model configuration.
type RAGCollection struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Description    string    `json:"description,omitempty"`
	Backend        string    `json:"backend"`
	EmbeddingModel string    `json:"embedding_model,omitempty"`
	EmbeddingDim   int       `json:"embedding_dim,omitempty"`
	ChunkChars     int       `json:"chunk_chars"`
	Overlap        int       `json:"overlap"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// RAGSource is a registered file or directory source for a collection.
type RAGSource struct {
	ID           string    `json:"id"`
	CollectionID string    `json:"collection_id"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	Include      string    `json:"include,omitempty"`
	Exclude      string    `json:"exclude,omitempty"`
	Trust        string    `json:"trust,omitempty"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// RAGDocument is an indexed source file with its content identity.
type RAGDocument struct {
	ID           string    `json:"id"`
	CollectionID string    `json:"collection_id"`
	SourceID     string    `json:"source_id"`
	Path         string    `json:"path"`
	SHA256       string    `json:"sha256"`
	Size         int64     `json:"size"`
	ModTime      time.Time `json:"mod_time"`
	Status       string    `json:"status"`
	Error        string    `json:"error,omitempty"`
	ChunkCount   int       `json:"chunk_count"`
	PageCount    int       `json:"page_count,omitempty"`
	IndexedAt    time.Time `json:"indexed_at"`
}

// RAGChunk is a retrievable text unit with a citation span and optional vector.
type RAGChunk struct {
	ID           string    `json:"id"`
	CollectionID string    `json:"collection_id"`
	DocumentID   string    `json:"document_id"`
	SourceID     string    `json:"source_id"`
	Path         string    `json:"path"`
	StartLine    int       `json:"start_line"`
	EndLine      int       `json:"end_line"`
	Page         int       `json:"page,omitempty"`
	Heading      string    `json:"heading,omitempty"`
	Kind         string    `json:"kind,omitempty"`
	Text         string    `json:"text"`
	Embedding    []float64 `json:"embedding,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// RAGJob is an asynchronous index/delete/reindex job.
type RAGJob struct {
	ID           string    `json:"id"`
	CollectionID string    `json:"collection_id"`
	Type         string    `json:"type"`
	Status       string    `json:"status"`
	Progress     int       `json:"progress_percent"`
	Error        string    `json:"error,omitempty"`
	Result       string    `json:"result,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	StartedAt    time.Time `json:"started_at,omitempty"`
	FinishedAt   time.Time `json:"finished_at,omitempty"`
}

// RAGGrant authorizes an agent to read or manage a collection.
type RAGGrant struct {
	ID           string     `json:"id"`
	CollectionID string     `json:"collection_id"`
	AgentID      string     `json:"agent_id"`
	Permission   string     `json:"permission"` // read|write|manage
	CreatedBy    string     `json:"created_by,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
}

// RAGSearchResult is a ranked chunk returned to callers.
type RAGSearchResult struct {
	ChunkID      string  `json:"chunk_id"`
	CollectionID string  `json:"collection_id"`
	Path         string  `json:"path"`
	StartLine    int     `json:"start_line"`
	EndLine      int     `json:"end_line"`
	Page         int     `json:"page,omitempty"`
	Heading      string  `json:"heading,omitempty"`
	Kind         string  `json:"kind,omitempty"`
	Text         string  `json:"text"`
	Score        float64 `json:"score"`
	LexicalScore float64 `json:"lexical_score,omitempty"`
	VectorScore  float64 `json:"vector_score,omitempty"`
}

// RAGContextResult is a prompt-ready retrieval result.
type RAGContextResult struct {
	Query   string            `json:"query"`
	Mode    string            `json:"mode"`
	Text    string            `json:"text"`
	Results []RAGSearchResult `json:"results"`
}

// RAGStatus reports daemon-wide RAG health and counts.
type RAGStatus struct {
	Enabled          bool   `json:"enabled"`
	Backend          string `json:"backend"`
	EmbeddingModel   string `json:"embedding_model,omitempty"`
	QdrantURL        string `json:"qdrant_url,omitempty"`
	QdrantCollection string `json:"qdrant_collection,omitempty"`
	Collections      int    `json:"collections"`
	Documents        int    `json:"documents"`
	Chunks           int    `json:"chunks"`
	JobsRunning      int    `json:"jobs_running"`
	Healthy          bool   `json:"healthy"`
	Error            string `json:"error,omitempty"`
}
