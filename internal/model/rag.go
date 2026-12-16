package model

import "time"

// RAGCollection is a logical index with its own backend/model configuration.
type RAGCollection struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description,omitempty"`
	Backend          string    `json:"backend"`
	EmbeddingModel   string    `json:"embedding_model,omitempty"`
	EmbeddingDim     int       `json:"embedding_dim,omitempty"`
	ChunkChars       int       `json:"chunk_chars"`
	Overlap          int       `json:"overlap"`
	IndexVersion     int       `json:"index_version,omitempty"`
	QdrantCollection string    `json:"qdrant_collection,omitempty"`
	Stale            bool      `json:"stale,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// RAGSource is a registered file or directory source for a collection.
type RAGSource struct {
	ID           string    `json:"id"`
	CollectionID string    `json:"collection_id"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	Scope        string    `json:"scope,omitempty"` // e.g. docs, skill, plugin, knowledge
	Include      string    `json:"include,omitempty"`
	Exclude      string    `json:"exclude,omitempty"`
	Trust        string    `json:"trust,omitempty"`
	Tags         string    `json:"tags,omitempty"` // comma separated metadata tags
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
	Extractor    string    `json:"extractor,omitempty"`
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
	Section      string    `json:"section,omitempty"`
	Kind         string    `json:"kind,omitempty"`
	Trust        string    `json:"trust,omitempty"`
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

// RAGGrant authorizes an agent (or workspace:<name> subject) to access a collection.
type RAGGrant struct {
	ID           string     `json:"id"`
	CollectionID string     `json:"collection_id"`
	AgentID      string     `json:"agent_id"`
	Subject      string     `json:"subject,omitempty"` // optional normalized subject (agent id or workspace:<name>)
	Permission   string     `json:"permission"`        // read|write|manage
	CreatedBy    string     `json:"created_by,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
}

// RAGSearchResult is a ranked chunk returned to callers.
type RAGSearchResult struct {
	ChunkID      string  `json:"chunk_id"`
	CollectionID string  `json:"collection_id"`
	SourceID     string  `json:"source_id,omitempty"`
	Path         string  `json:"path"`
	StartLine    int     `json:"start_line"`
	EndLine      int     `json:"end_line"`
	Page         int     `json:"page,omitempty"`
	Heading      string  `json:"heading,omitempty"`
	Section      string  `json:"section,omitempty"`
	Kind         string  `json:"kind,omitempty"`
	Trust        string  `json:"trust,omitempty"`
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
	Enabled          bool           `json:"enabled"`
	Backend          string         `json:"backend"`
	Encrypted        bool           `json:"encrypted"`
	EmbeddingModel   string         `json:"embedding_model,omitempty"`
	QdrantURL        string         `json:"qdrant_url,omitempty"`
	QdrantCollection string         `json:"qdrant_collection,omitempty"`
	Collections      int            `json:"collections"`
	StaleCollections int            `json:"stale_collections"`
	Documents        int            `json:"documents"`
	Chunks           int            `json:"chunks"`
	JobsRunning      int            `json:"jobs_running"`
	JobsSucceeded    int            `json:"jobs_succeeded"`
	JobsFailed       int            `json:"jobs_failed"`
	AvgJobDurationMS int64          `json:"avg_job_duration_ms"`
	IndexBytes       int64          `json:"index_bytes"`
	Healthy          bool           `json:"healthy"`
	Error            string         `json:"error,omitempty"`
	Metrics          map[string]any `json:"metrics,omitempty"`
}

// RAGMetrics contains operation counters and latency information.
type RAGMetrics struct {
	Collections        int     `json:"collections"`
	Documents          int     `json:"documents"`
	Chunks             int     `json:"chunks"`
	IndexBytes         int64   `json:"index_bytes"`
	JobsRunning        int     `json:"jobs_running"`
	JobsSucceeded      int     `json:"jobs_succeeded"`
	JobsFailed         int     `json:"jobs_failed"`
	AvgJobDurationMS   int64   `json:"avg_job_duration_ms"`
	Searches           int64   `json:"searches"`
	SearchErrors       int64   `json:"search_errors"`
	SearchLatencyAvgMS float64 `json:"search_latency_avg_ms"`
	EmbeddingCacheHits int64   `json:"embedding_cache_hits"`
	EmbeddingRequests  int64   `json:"embedding_requests"`
	QdrantRequests     int64   `json:"qdrant_requests"`
	QdrantErrors       int64   `json:"qdrant_errors"`
	RateLimited        int64   `json:"rate_limited"`
	Encrypted          bool    `json:"encrypted"`
}

// RAGPurgeReport describes a retention/dry-run deletion.
type RAGPurgeReport struct {
	DryRun         bool     `json:"dry_run"`
	OlderThanDays  int      `json:"older_than_days"`
	Documents      int      `json:"documents"`
	Chunks         int      `json:"chunks"`
	CacheEntries   int      `json:"cache_entries"`
	RemovedPaths   []string `json:"removed_paths,omitempty"`
	VerifiedEmpty  bool     `json:"verified_empty"`
	QdrantFailures int      `json:"qdrant_failures,omitempty"`
}

// RAGSubjectReport is a metadata-only GDPR/data-subject export (no chunk text).
type RAGSubjectReport struct {
	GeneratedAt time.Time              `json:"generated_at"`
	Collections []RAGSubjectCollection `json:"collections"`
	AuditHint   string                 `json:"audit_hint,omitempty"`
}

// RAGSubjectCollection is one collection's metadata in a subject report.
type RAGSubjectCollection struct {
	Collection *RAGCollection `json:"collection"`
	Sources    []*RAGSource   `json:"sources"`
	Documents  []*RAGDocument `json:"documents"`
	Grants     []*RAGGrant    `json:"grants"`
	Chunks     int            `json:"chunks"`
}

// RAGReindexRequest describes a blue-green reindex into a new collection.
type RAGReindexRequest struct {
	NewName        string `json:"new_name,omitempty"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	ChunkChars     int    `json:"chunk_chars,omitempty"`
	Overlap        int    `json:"overlap,omitempty"`
	Activate       bool   `json:"activate,omitempty"`
}
