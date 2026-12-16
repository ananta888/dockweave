package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/rag"
	"github.com/ananta888/dockweave/pkg/sdk"
)

var ragTimeout time.Duration

func ragClient() *sdk.Client {
	if u := strings.TrimSpace(os.Getenv("DOCKWEAVE_RAG_URL")); u != "" {
		if strings.HasPrefix(u, "unix://") {
			return sdk.New(strings.TrimPrefix(u, "unix://"))
		}
		return sdk.NewHTTP(u)
	}
	return client()
}

func ragCtx() (context.Context, context.CancelFunc) {
	if ragTimeout > 0 {
		return context.WithTimeout(context.Background(), ragTimeout)
	}
	return context.WithCancel(context.Background())
}

func ragDo(method, path string, body, out any) error {
	c, cancel := ragCtx()
	defer cancel()
	return ragClient().DoWithHeaders(c, method, path, nil, body, out)
}

func ragEscape(s string) string { return url.PathEscape(s) }

func ragCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "rag", Short: "Manage the daemon RAG service"}
	cmd.PersistentFlags().DurationVar(&ragTimeout, "timeout", 0, "request timeout (0 = client default)")

	status := &cobra.Command{Use: "status", Short: "Show RAG service status", Run: func(cmd *cobra.Command, args []string) {
		var out model.RAGStatus
		if err := ragDo(http.MethodGet, "/api/v1/rag/status", nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	metrics := &cobra.Command{Use: "metrics", Short: "Show RAG metrics", Run: func(cmd *cobra.Command, args []string) {
		var out model.RAGMetrics
		if err := ragDo(http.MethodGet, "/api/v1/rag/metrics", nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}

	collections := &cobra.Command{Use: "collections", Short: "List RAG collections", Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGCollection
		if err := ragDo(http.MethodGet, "/api/v1/rag/collections", nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}

	var createBackend, createDesc, createModel string
	var createChunk, createOverlap int
	create := &cobra.Command{Use: "create NAME", Short: "Create a RAG collection", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		req := rag.CreateCollectionRequest{Name: args[0], Description: createDesc, Backend: createBackend,
			EmbeddingModel: createModel, ChunkChars: createChunk, Overlap: createOverlap}
		var out model.RAGCollection
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections", req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	create.Flags().StringVar(&createBackend, "backend", "", "embedded|qdrant")
	create.Flags().StringVar(&createDesc, "description", "", "description")
	create.Flags().StringVar(&createModel, "embedding-model", "", "embedding model name")
	create.Flags().IntVar(&createChunk, "chunk-chars", 0, "chunk size in characters")
	create.Flags().IntVar(&createOverlap, "overlap", 0, "chunk overlap")

	var delYes bool
	delCol := &cobra.Command{Use: "delete-collection NAME", Aliases: []string{"delete"}, Short: "Delete a RAG collection", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		if !delYes {
			fail(fmt.Errorf("refusing destructive operation without --yes"))
		}
		if err := ragDo(http.MethodDelete, "/api/v1/rag/collections/"+ragEscape(args[0])+"?confirm=true", nil, nil); err != nil {
			fail(err)
		}
		fmt.Println("deleted")
	}}
	delCol.Flags().BoolVar(&delYes, "yes", false, "confirm destructive deletion")

	var reindexNew, reindexModel string
	var reindexChunk, reindexOverlap int
	var reindexActivate bool
	reindex := &cobra.Command{Use: "reindex NAME", Short: "Build a new collection (blue-green) and optionally switch the alias", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		req := model.RAGReindexRequest{NewName: reindexNew, EmbeddingModel: reindexModel, ChunkChars: reindexChunk, Overlap: reindexOverlap, Activate: reindexActivate}
		var out struct {
			Collection model.RAGCollection `json:"collection"`
			Job        model.RAGJob        `json:"job"`
		}
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections/"+ragEscape(args[0])+"/reindex", req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	reindex.Flags().StringVar(&reindexNew, "new-name", "", "new collection name")
	reindex.Flags().StringVar(&reindexModel, "embedding-model", "", "new embedding model")
	reindex.Flags().IntVar(&reindexChunk, "chunk-chars", 0, "new chunk size")
	reindex.Flags().IntVar(&reindexOverlap, "overlap", 0, "new chunk overlap")
	reindex.Flags().BoolVar(&reindexActivate, "activate", false, "switch the old collection name alias after success")

	var sourceName, sourceInclude, sourceExclude, sourceTrust, sourceScope, sourceTags string
	sourceList := &cobra.Command{Use: "sources NAME", Short: "List sources of a collection", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGSource
		if err := ragDo(http.MethodGet, "/api/v1/rag/collections/"+ragEscape(args[0])+"/sources", nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	sourceAdd := &cobra.Command{Use: "add-source NAME PATH", Short: "Add a local file/directory source", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		req := rag.AddSourceRequest{Name: sourceName, Path: args[1], Scope: sourceScope, Include: sourceInclude, Exclude: sourceExclude, Trust: sourceTrust, Tags: sourceTags}
		var out model.RAGSource
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections/"+ragEscape(args[0])+"/sources", req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	sourceAdd.Flags().StringVar(&sourceName, "name", "", "source name")
	sourceAdd.Flags().StringVar(&sourceScope, "scope", "docs", "source scope (docs|skill|plugin|knowledge)")
	sourceAdd.Flags().StringVar(&sourceInclude, "include", "", "include glob(s), comma separated")
	sourceAdd.Flags().StringVar(&sourceExclude, "exclude", "", "exclude glob(s), comma separated")
	sourceAdd.Flags().StringVar(&sourceTrust, "trust", "untrusted", "trust level (trusted|internal|untrusted|quarantined)")
	sourceAdd.Flags().StringVar(&sourceTags, "tags", "", "comma-separated tags")
	var sourceDelYes bool
	sourceDel := &cobra.Command{Use: "delete-source NAME SOURCE", Short: "Remove a source", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		if !sourceDelYes {
			fail(fmt.Errorf("refusing destructive operation without --yes"))
		}
		if err := ragDo(http.MethodDelete, "/api/v1/rag/collections/"+ragEscape(args[0])+"/sources/"+ragEscape(args[1])+"?confirm=true", nil, nil); err != nil {
			fail(err)
		}
		fmt.Println("deleted")
	}}
	sourceDel.Flags().BoolVar(&sourceDelYes, "yes", false, "confirm destructive deletion")

	docs := &cobra.Command{Use: "documents NAME", Short: "List indexed documents", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGDocument
		if err := ragDo(http.MethodGet, "/api/v1/rag/collections/"+ragEscape(args[0])+"/documents", nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	var docDelYes bool
	docDel := &cobra.Command{Use: "delete-document NAME PATH", Short: "Delete an indexed document", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		if !docDelYes {
			fail(fmt.Errorf("refusing destructive operation without --yes"))
		}
		q := url.Values{"path": {args[1]}, "confirm": {"true"}}
		if err := ragDo(http.MethodDelete, "/api/v1/rag/collections/"+ragEscape(args[0])+"/documents?"+q.Encode(), nil, nil); err != nil {
			fail(err)
		}
		fmt.Println("deleted")
	}}
	docDel.Flags().BoolVar(&docDelYes, "yes", false, "confirm destructive deletion")

	index := &cobra.Command{Use: "index NAME", Short: "Start an asynchronous index job", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		var out model.RAGJob
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections/"+ragEscape(args[0])+"/index", map[string]any{}, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}

	var jobsCollection string
	jobs := &cobra.Command{Use: "jobs", Short: "List recent RAG jobs", Run: func(cmd *cobra.Command, args []string) {
		path := "/api/v1/rag/jobs"
		if jobsCollection != "" {
			path += "?collection=" + url.QueryEscape(jobsCollection)
		}
		var out []model.RAGJob
		if err := ragDo(http.MethodGet, path, nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	jobs.Flags().StringVar(&jobsCollection, "collection", "", "filter by collection")
	var jobID string
	jobGet := &cobra.Command{Use: "job", Short: "Show a RAG job", Run: func(cmd *cobra.Command, args []string) {
		if jobID == "" {
			fail(fmt.Errorf("--id is required"))
		}
		var out model.RAGJob
		if err := ragDo(http.MethodGet, "/api/v1/rag/jobs/"+ragEscape(jobID), nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	jobGet.Flags().StringVar(&jobID, "id", "", "job id")
	cancelJob := &cobra.Command{Use: "cancel-job ID", Short: "Cancel a queued/running RAG job", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		if err := ragDo(http.MethodPost, "/api/v1/rag/jobs/"+ragEscape(args[0])+"/cancel", map[string]any{}, nil); err != nil {
			fail(err)
		}
		fmt.Println("cancelled")
	}}

	var mode, agentID, workspace, filterSource, filterPath, filterKind, filterTrust, filterTag string
	var top, maxChars int
	search := &cobra.Command{Use: "search NAME QUERY", Short: "Search a RAG collection", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		req := map[string]any{"query": args[1], "top": top, "mode": mode, "agent_id": agentID, "workspace": workspace}
		filter := map[string]any{}
		if filterSource != "" {
			filter["source"] = filterSource
		}
		if filterPath != "" {
			filter["path"] = filterPath
		}
		if filterKind != "" {
			filter["kind"] = filterKind
		}
		if filterTrust != "" {
			filter["trust"] = filterTrust
		}
		if filterTag != "" {
			filter["tag"] = filterTag
		}
		if len(filter) > 0 {
			req["filter"] = filter
		}
		var out struct {
			Query   string                  `json:"query"`
			Mode    string                  `json:"mode"`
			Results []model.RAGSearchResult `json:"results"`
		}
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections/"+ragEscape(args[0])+"/search", req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	search.Flags().StringVar(&mode, "mode", "", "auto|lexical|hybrid|vector")
	search.Flags().IntVar(&top, "top", 0, "maximum results")
	search.Flags().StringVar(&agentID, "agent", "", "optional agent id/name for ACL check")
	search.Flags().StringVar(&workspace, "workspace", "", "optional workspace for ACL check")
	search.Flags().StringVar(&filterSource, "source", "", "filter by source id/name")
	search.Flags().StringVar(&filterPath, "path", "", "filter by path")
	search.Flags().StringVar(&filterKind, "kind", "", "filter by kind")
	search.Flags().StringVar(&filterTrust, "trust", "", "filter by trust level")
	search.Flags().StringVar(&filterTag, "tag", "", "filter by source tag")

	contextCmd := &cobra.Command{Use: "context NAME QUERY", Short: "Build prompt-ready RAG context", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		req := map[string]any{"query": args[1], "top": top, "mode": mode, "max_chars": maxChars, "agent_id": agentID, "workspace": workspace}
		var out model.RAGContextResult
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections/"+ragEscape(args[0])+"/context", req, &out); err != nil {
			fail(err)
		}
		if jsonOut {
			ragPrint(out)
			return
		}
		fmt.Println(out.Text)
	}}
	contextCmd.Flags().StringVar(&mode, "mode", "", "auto|lexical|hybrid|vector")
	contextCmd.Flags().IntVar(&top, "top", 0, "maximum chunks")
	contextCmd.Flags().IntVar(&maxChars, "max-chars", 6000, "maximum context characters")
	contextCmd.Flags().StringVar(&agentID, "agent", "", "optional agent id/name for ACL check")
	contextCmd.Flags().StringVar(&workspace, "workspace", "", "optional workspace for ACL check")

	var grantPerm, grantWorkspace string
	grantList := &cobra.Command{Use: "grants NAME", Short: "List collection grants", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGGrant
		if err := ragDo(http.MethodGet, "/api/v1/rag/collections/"+ragEscape(args[0])+"/grants", nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	grantAdd := &cobra.Command{Use: "grant NAME [AGENT]", Short: "Grant an agent or workspace access to a collection", Args: cobra.RangeArgs(1, 2), Run: func(cmd *cobra.Command, args []string) {
		req := rag.AddGrantRequest{Permission: grantPerm, Workspace: grantWorkspace}
		if len(args) > 1 {
			req.AgentID = args[1]
		}
		var out model.RAGGrant
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections/"+ragEscape(args[0])+"/grants", req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	grantAdd.Flags().StringVar(&grantPerm, "permission", "read", "read|write|manage")
	grantAdd.Flags().StringVar(&grantWorkspace, "workspace", "", "grant a workspace subject instead of an agent")
	grantRevoke := &cobra.Command{Use: "revoke NAME TARGET", Short: "Revoke a collection grant", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		if err := ragDo(http.MethodDelete, "/api/v1/rag/collections/"+ragEscape(args[0])+"/grants/"+ragEscape(args[1]), nil, nil); err != nil {
			fail(err)
		}
		fmt.Println("revoked")
	}}

	var purgeCollection string
	var purgeDays int
	var purgeDryRun bool
	purge := &cobra.Command{Use: "purge", Short: "Run retention/DSGVO purge (dry-run unless --dry-run false)", Run: func(cmd *cobra.Command, args []string) {
		req := rag.RetentionRequest{Collection: purgeCollection, OlderThanDays: purgeDays, DryRun: purgeDryRun}
		var out model.RAGPurgeReport
		if err := ragDo(http.MethodPost, "/api/v1/rag/retention/purge", req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	purge.Flags().StringVar(&purgeCollection, "collection", "", "limit to collection")
	purge.Flags().IntVar(&purgeDays, "older-than-days", 0, "retention age in days (default config)")
	purge.Flags().BoolVar(&purgeDryRun, "dry-run", true, "dry-run (set --dry-run=false to delete)")

	var subjectCollection string
	subject := &cobra.Command{Use: "subject-report", Short: "Metadata-only GDPR/data-subject export", Run: func(cmd *cobra.Command, args []string) {
		path := "/api/v1/rag/subject-report"
		if subjectCollection != "" {
			path += "?collection=" + url.QueryEscape(subjectCollection)
		}
		var out model.RAGSubjectReport
		if err := ragDo(http.MethodGet, path, nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	subject.Flags().StringVar(&subjectCollection, "collection", "", "limit to collection")

	var rotateKeyFile string
	rotate := &cobra.Command{Use: "rotate-key", Short: "Rotate the RAG encryption key using a new 0600 key file", Run: func(cmd *cobra.Command, args []string) {
		if rotateKeyFile == "" {
			fail(fmt.Errorf("--key-file is required"))
		}
		var out map[string]any
		if err := ragDo(http.MethodPost, "/api/v1/rag/encryption/rotate", map[string]any{"key_file": rotateKeyFile}, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	rotate.Flags().StringVar(&rotateKeyFile, "key-file", "", "path to new 0600 key file")

	var pruneModel string
	var pruneDays int
	pruneCache := &cobra.Command{Use: "prune-cache", Short: "Prune cached embeddings", Run: func(cmd *cobra.Command, args []string) {
		var out map[string]any
		if err := ragDo(http.MethodPost, "/api/v1/rag/cache/prune", map[string]any{"model": pruneModel, "older_than_days": pruneDays}, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	pruneCache.Flags().StringVar(&pruneModel, "model", "", "embedding model/cache namespace")
	pruneCache.Flags().IntVar(&pruneDays, "older-than-days", 0, "older than days (0 = all)")

	importJSON := &cobra.Command{Use: "import-json NAME FILE", Short: "Import a legacy rag-example v1 JSON index", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		raw, err := os.ReadFile(args[1])
		if err != nil {
			fail(err)
		}
		var payload any
		if err := json.Unmarshal(raw, &payload); err != nil {
			fail(fmt.Errorf("invalid JSON file: %w", err))
		}
		var out map[string]int
		if err := ragDo(http.MethodPost, "/api/v1/rag/collections/"+ragEscape(args[0])+"/import-json", payload, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}

	cmd.AddCommand(status, metrics, collections, create, delCol, reindex, sourceList, sourceAdd, sourceDel, docs, docDel,
		index, jobs, jobGet, cancelJob, search, contextCmd, grantList, grantAdd, grantRevoke,
		purge, subject, rotate, pruneCache, importJSON)
	return cmd
}

func ragPrint(v any) {
	if jsonOut {
		printJSON(v)
		return
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}
