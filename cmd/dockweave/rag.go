package main

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/rag"
)

func ragCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "rag", Short: "Manage the daemon RAG service"}

	status := &cobra.Command{Use: "status", Short: "Show RAG service status", Run: func(cmd *cobra.Command, args []string) {
		var out model.RAGStatus
		if err := client().DoWithHeaders(ctx(), http.MethodGet, "/api/v1/rag/status", nil, nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}

	var listJSON bool
	_ = listJSON
	collections := &cobra.Command{Use: "collections", Short: "List RAG collections", Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGCollection
		if err := client().DoWithHeaders(ctx(), http.MethodGet, "/api/v1/rag/collections", nil, nil, &out); err != nil {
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
		if err := client().DoWithHeaders(ctx(), http.MethodPost, "/api/v1/rag/collections", nil, req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	create.Flags().StringVar(&createBackend, "backend", "", "embedded|qdrant")
	create.Flags().StringVar(&createDesc, "description", "", "description")
	create.Flags().StringVar(&createModel, "embedding-model", "", "embedding model name")
	create.Flags().IntVar(&createChunk, "chunk-chars", 0, "chunk size in characters")
	create.Flags().IntVar(&createOverlap, "overlap", 0, "chunk overlap")

	delCol := &cobra.Command{Use: "delete-collection NAME", Short: "Delete a RAG collection", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		if err := client().DoWithHeaders(ctx(), http.MethodDelete, "/api/v1/rag/collections/"+args[0], nil, nil, nil); err != nil {
			fail(err)
		}
		fmt.Println("deleted")
	}}

	var sourceName, sourceInclude, sourceExclude, sourceTrust string
	sourceList := &cobra.Command{Use: "sources NAME", Short: "List sources of a collection", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGSource
		if err := client().DoWithHeaders(ctx(), http.MethodGet, "/api/v1/rag/collections/"+args[0]+"/sources", nil, nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	sourceAdd := &cobra.Command{Use: "add-source NAME PATH", Short: "Add a local file/directory source", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		req := rag.AddSourceRequest{Name: sourceName, Path: args[1], Include: sourceInclude, Exclude: sourceExclude, Trust: sourceTrust}
		var out model.RAGSource
		if err := client().DoWithHeaders(ctx(), http.MethodPost, "/api/v1/rag/collections/"+args[0]+"/sources", nil, req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	sourceAdd.Flags().StringVar(&sourceName, "name", "", "source name")
	sourceAdd.Flags().StringVar(&sourceInclude, "include", "", "include glob")
	sourceAdd.Flags().StringVar(&sourceExclude, "exclude", "", "exclude glob")
	sourceAdd.Flags().StringVar(&sourceTrust, "trust", "untrusted", "trust level")
	sourceDel := &cobra.Command{Use: "delete-source NAME SOURCE", Short: "Remove a source", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		if err := client().DoWithHeaders(ctx(), http.MethodDelete, "/api/v1/rag/collections/"+args[0]+"/sources/"+args[1], nil, nil, nil); err != nil {
			fail(err)
		}
		fmt.Println("deleted")
	}}

	index := &cobra.Command{Use: "index NAME", Short: "Start an asynchronous index job", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		var out model.RAGJob
		if err := client().DoWithHeaders(ctx(), http.MethodPost, "/api/v1/rag/collections/"+args[0]+"/index", nil, map[string]any{}, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}

	jobs := &cobra.Command{Use: "jobs", Short: "List recent RAG jobs", Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGJob
		if err := client().DoWithHeaders(ctx(), http.MethodGet, "/api/v1/rag/jobs", nil, nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	var jobID string
	jobGet := &cobra.Command{Use: "job", Short: "Show a RAG job", Run: func(cmd *cobra.Command, args []string) {
		if jobID == "" {
			fail(fmt.Errorf("--id is required"))
		}
		var out model.RAGJob
		if err := client().DoWithHeaders(ctx(), http.MethodGet, "/api/v1/rag/jobs/"+jobID, nil, nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	jobGet.Flags().StringVar(&jobID, "id", "", "job id")

	var query, mode, agentID string
	var top, maxChars int
	search := &cobra.Command{Use: "search NAME QUERY", Short: "Search a RAG collection", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		req := map[string]any{"query": args[1], "top": top, "mode": mode, "agent_id": agentID}
		var out struct {
			Query   string                  `json:"query"`
			Mode    string                  `json:"mode"`
			Results []model.RAGSearchResult `json:"results"`
		}
		if err := client().DoWithHeaders(ctx(), http.MethodPost, "/api/v1/rag/collections/"+args[0]+"/search", nil, req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	search.Flags().StringVar(&query, "query", "", "query (or positional)")
	search.Flags().StringVar(&mode, "mode", "", "auto|lexical|hybrid|vector")
	search.Flags().IntVar(&top, "top", 0, "maximum results")
	search.Flags().StringVar(&agentID, "agent", "", "optional agent id for ACL check")
	contextCmd := &cobra.Command{Use: "context NAME QUERY", Short: "Build prompt-ready RAG context", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		req := map[string]any{"query": args[1], "top": top, "mode": mode, "max_chars": maxChars, "agent_id": agentID}
		var out model.RAGContextResult
		if err := client().DoWithHeaders(ctx(), http.MethodPost, "/api/v1/rag/collections/"+args[0]+"/context", nil, req, &out); err != nil {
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
	contextCmd.Flags().StringVar(&agentID, "agent", "", "optional agent id for ACL check")

	var grantPerm string
	grantList := &cobra.Command{Use: "grants NAME", Short: "List collection grants", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		var out []model.RAGGrant
		if err := client().DoWithHeaders(ctx(), http.MethodGet, "/api/v1/rag/collections/"+args[0]+"/grants", nil, nil, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	grantAdd := &cobra.Command{Use: "grant NAME AGENT", Short: "Grant agent access to a collection", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		req := rag.AddGrantRequest{AgentID: args[1], Permission: grantPerm}
		var out model.RAGGrant
		if err := client().DoWithHeaders(ctx(), http.MethodPost, "/api/v1/rag/collections/"+args[0]+"/grants", nil, req, &out); err != nil {
			fail(err)
		}
		ragPrint(out)
	}}
	grantAdd.Flags().StringVar(&grantPerm, "permission", "read", "read|write|manage")
	grantRevoke := &cobra.Command{Use: "revoke NAME TARGET", Short: "Revoke a collection grant", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		if err := client().DoWithHeaders(ctx(), http.MethodDelete, "/api/v1/rag/collections/"+args[0]+"/grants/"+args[1], nil, nil, nil); err != nil {
			fail(err)
		}
		fmt.Println("revoked")
	}}

	cmd.AddCommand(status, collections, create, delCol, sourceList, sourceAdd, sourceDel, index, jobs, jobGet, search, contextCmd, grantList, grantAdd, grantRevoke)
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
