// Package configio exports and imports the complete DockWeave operator
// configuration as one JSON bundle: everything needed to recreate the
// agent setup on another machine (agent identities, workspaces, grants,
// memory bindings and paths) — and nothing else: no audit logs, no
// runtime mount state, no container state, no snapshots (memory data is
// carried with the memory paths / snapshots separately).
package configio

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/agents"
	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/persistence"
	"github.com/ananta888/dockweave/internal/rag"
	"github.com/ananta888/dockweave/internal/workspaces"
)

// Format identifies the bundle layout.
const Format = "dockweave-config-v1"

// Bundle is the portable operator configuration.
type Bundle struct {
	Format       string            `json:"format"`
	ExportedAt   time.Time         `json:"exported_at"`
	DaemonConfig map[string]string `json:"daemon_config,omitempty"` // informational for the target host
	Agents       []AgentSpec       `json:"agents"`
	Workspaces   []WorkspaceSpec   `json:"workspaces"`
	Grants       []GrantSpec       `json:"grants"`
	Memories     []MemorySpec      `json:"memories"`
	RAG          *RAGBundle        `json:"rag,omitempty"`
}

// RAGBundle is the portable RAG configuration metadata (no secrets/keys).
type RAGBundle struct {
	Collections []RAGCollectionSpec `json:"collections"`
}

// RAGCollectionSpec describes a RAG collection, its sources and ACL grants.
type RAGCollectionSpec struct {
	Name           string           `json:"name"`
	Description    string           `json:"description,omitempty"`
	Backend        string           `json:"backend"`
	EmbeddingModel string           `json:"embedding_model,omitempty"`
	ChunkChars     int              `json:"chunk_chars"`
	Overlap        int              `json:"overlap"`
	Sources        []RAGSourceSpec  `json:"sources,omitempty"`
	Grants         []RAGGAGrantSpec `json:"grants,omitempty"`
}

// RAGSourceSpec is a portable source registration (paths are host-specific).
type RAGSourceSpec struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Scope   string `json:"scope,omitempty"`
	Include string `json:"include,omitempty"`
	Exclude string `json:"exclude,omitempty"`
	Trust   string `json:"trust,omitempty"`
	Tags    string `json:"tags,omitempty"`
	Enabled bool   `json:"enabled"`
}

// RAGGAGrantSpec binds a collection to an agent name or workspace subject.
type RAGGAGrantSpec struct {
	Agent      string `json:"agent,omitempty"`
	Workspace  string `json:"workspace,omitempty"`
	Permission string `json:"permission"`
}

// AgentSpec is a portable agent identity (no runtime state).
type AgentSpec struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Image       string   `json:"image"`
	Command     []string `json:"command,omitempty"`
	Env         []string `json:"env,omitempty"`
	EnvFile     string   `json:"env_file,omitempty"`
	AgentRO     bool     `json:"agent_ro"`
	UID         int      `json:"uid,omitempty"`
	GID         int      `json:"gid,omitempty"`
	CPULimit    float64  `json:"cpu_limit,omitempty"`
	MemoryMB    int64    `json:"memory_mb,omitempty"`
	NetworkMode string   `json:"network_mode,omitempty"`
	Runtime     string   `json:"runtime,omitempty"`
	AgentDir    string   `json:"agent_dir,omitempty"`
	NotesDir    string   `json:"notes_dir,omitempty"`
}

// WorkspaceSpec is a registered shareable host directory.
type WorkspaceSpec struct {
	Name     string `json:"name"`
	HostPath string `json:"host_path"`
}

// GrantSpec binds a workspace to an agent (references by name).
type GrantSpec struct {
	Workspace string `json:"workspace"`
	Agent     string `json:"agent"`
	Mode      string `json:"mode"`
	Exclusive bool   `json:"exclusive,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"` // RFC3339; import keeps the remaining time
}

// MemorySpec is a memory identity and its store location. The store
// *contents* travel with the path (or via memory snapshots).
type MemorySpec struct {
	Owner string `json:"owner,omitempty"` // agent name; empty = unbound
	Path  string `json:"path,omitempty"`  // custom store dir; empty = default layout
}

// ImportResult reports what the import did, per entity.
type ImportResult struct {
	Created []string `json:"created"`
	Skipped []string `json:"skipped"`
	Errors  []string `json:"errors"`
	// ConfigHint lists the daemon settings the bundle recorded, for the
	// operator to apply on the target host (/etc/dockweave/dockweaved.conf).
	ConfigHint map[string]string `json:"config_hint,omitempty"`
}

// Service orchestrates export/import across the domain services.
type Service struct {
	Store        *persistence.Store
	Agents       *agents.Service
	Workspaces   *workspaces.Service
	RAG          *rag.Service
	DaemonConfig map[string]string // recorded into exports (informational)
}

// Export collects the complete operator configuration as JSON data.
func (s *Service) Export(ctx context.Context) (*Bundle, error) {
	b := &Bundle{
		Format:       Format,
		ExportedAt:   time.Now().UTC(),
		DaemonConfig: s.DaemonConfig,
	}
	agts, err := s.Store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{} // id -> name
	for _, a := range agts {
		names[a.ID] = a.Name
		b.Agents = append(b.Agents, AgentSpec{
			Name: a.Name, Type: a.Type, Image: a.Image,
			Command: a.Command, Env: a.Env, EnvFile: a.EnvFile,
			AgentRO: a.AgentRO, UID: a.UID, GID: a.GID,
			CPULimit: a.CPULimit, MemoryMB: a.MemoryMB,
			NetworkMode: a.NetworkMode, Runtime: string(a.Runtime),
			AgentDir: a.AgentDir, NotesDir: a.NotesDir,
		})
	}
	ws, err := s.Store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	wsNames := map[string]string{}
	for _, w := range ws {
		wsNames[w.ID] = w.Name
		b.Workspaces = append(b.Workspaces, WorkspaceSpec{Name: w.Name, HostPath: w.HostPath})
	}
	grants, err := s.Store.ListGrants(ctx, "", "", true)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		if g.RevokedAt != nil {
			continue // historical grants are not part of a setup
		}
		gs := GrantSpec{
			Workspace: wsNames[g.WorkspaceID], Agent: names[g.AgentID],
			Mode: string(g.Mode), Exclusive: g.Exclusive,
		}
		if g.ExpiresAt != nil {
			gs.ExpiresAt = g.ExpiresAt.UTC().Format(time.RFC3339)
		}
		b.Grants = append(b.Grants, gs)
	}
	mems, err := s.Store.ListMemories(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range mems {
		ms := MemorySpec{Owner: names[m.OwnerAgentID], Path: m.Path}
		if ms.Path == "" && s.Agents.Memory != nil {
			ms.Path = s.Agents.Memory.Path(m.ID) // resolved default store
		}
		b.Memories = append(b.Memories, ms)
	}
	if s.RAG != nil && s.RAG.Enabled() {
		rb := &RAGBundle{}
		cols, err := s.RAG.ListCollections(ctx)
		if err != nil {
			return nil, err
		}
		for _, c := range cols {
			spec := RAGCollectionSpec{
				Name: c.Name, Description: c.Description, Backend: c.Backend,
				EmbeddingModel: c.EmbeddingModel, ChunkChars: c.ChunkChars, Overlap: c.Overlap,
			}
			srcs, err := s.RAG.ListSources(ctx, c.Name)
			if err != nil {
				return nil, err
			}
			for _, so := range srcs {
				spec.Sources = append(spec.Sources, RAGSourceSpec{
					Name: so.Name, Path: so.Path, Scope: so.Scope, Include: so.Include,
					Exclude: so.Exclude, Trust: so.Trust, Tags: so.Tags, Enabled: so.Enabled,
				})
			}
			grants, err := s.RAG.ListGrants(ctx, c.Name)
			if err != nil {
				return nil, err
			}
			for _, g := range grants {
				if g.RevokedAt != nil {
					continue
				}
				gs := RAGGAGrantSpec{Permission: g.Permission}
				if strings.HasPrefix(g.AgentID, "workspace:") {
					gs.Workspace = strings.TrimPrefix(g.AgentID, "workspace:")
				} else if n, ok := names[g.AgentID]; ok {
					gs.Agent = n
				} else if g.AgentID != "" {
					gs.Agent = g.AgentID
				}
				spec.Grants = append(spec.Grants, gs)
			}
			rb.Collections = append(rb.Collections, spec)
		}
		b.RAG = rb
	}
	return b, nil
}

// Import recreates a configuration on this deployment. Missing entities
// are created; existing ones are skipped (idempotent). References use
// names; memory stores keep their host paths so the data directories can
// simply be copied.
func (s *Service) Import(ctx context.Context, b *Bundle) (*ImportResult, error) {
	if b.Format != Format {
		return nil, fmt.Errorf("unsupported bundle format %q (want %q)", b.Format, Format)
	}
	res := &ImportResult{ConfigHint: b.DaemonConfig}

	// Memories first: agents attach to them later. Existing stores (same
	// path) are reused so imports stay idempotent.
	memByName := map[string]string{} // owner name -> memory id
	existing, _ := s.Store.ListMemories(ctx)
	memByPath := map[string]string{}
	for _, m := range existing {
		if m.Path != "" {
			memByPath[m.Path] = m.ID
		}
	}
	for _, ms := range b.Memories {
		if id, ok := memByPath[ms.Path]; ok {
			if ms.Owner != "" {
				memByName[ms.Owner] = id
			}
			res.Skipped = append(res.Skipped, "memory "+ms.Path+" (already exists)")
			continue
		}
		mem := &model.Memory{ID: model.NewID("mem"), Path: ms.Path, CreatedAt: time.Now()}
		if err := s.Store.CreateMemory(ctx, mem); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("memory %s: %v", ms.Path, err))
			continue
		}
		if s.Agents.Memory != nil {
			s.Agents.Memory.SetPath(mem.ID, ms.Path)
		}
		if ms.Owner != "" {
			memByName[ms.Owner] = mem.ID
		}
		res.Created = append(res.Created, "memory "+ms.Path)
	}

	agentID := map[string]string{}
	for _, as := range b.Agents {
		a := &model.Agent{
			Name: as.Name, Type: as.Type, Image: as.Image,
			Command: as.Command, Env: as.Env, EnvFile: as.EnvFile,
			AgentRO: as.AgentRO, UID: as.UID, GID: as.GID,
			CPULimit: as.CPULimit, MemoryMB: as.MemoryMB,
			NetworkMode: as.NetworkMode, Runtime: model.RuntimeType(as.Runtime),
			AgentDir: as.AgentDir, NotesDir: as.NotesDir,
		}
		created, err := s.Agents.Create(ctx, a, "config-import")
		if err != nil {
			if isExists(err) {
				if old, oerr := s.Store.GetAgent(ctx, as.Name); oerr == nil {
					agentID[old.Name] = old.ID
				}
				res.Skipped = append(res.Skipped, "agent "+as.Name+" (already exists)")
				continue
			}
			res.Errors = append(res.Errors, fmt.Sprintf("agent %s: %v", as.Name, err))
			continue
		}
		agentID[created.Name] = created.ID
		res.Created = append(res.Created, "agent "+as.Name)
		// custom folder assignments (paths may not exist yet on a fresh
		// host — recorded verbatim, applied at the next agent start).
		if as.AgentDir != "" {
			if _, err := s.Agents.SetAgentDir(ctx, created.Name, as.AgentDir, "config-import"); err != nil {
				_ = s.Store.UpdateAgentDir(ctx, created.ID, as.AgentDir)
			}
		}
		if as.NotesDir != "" {
			if _, err := s.Agents.SetNotesDir(ctx, created.Name, as.NotesDir, "config-import"); err != nil {
				_ = s.Store.UpdateNotesDir(ctx, created.ID, as.NotesDir)
			}
		}
		// Re-bind the exported memory store to the recreated agent; the
		// auto-created store from Create is replaced (it is empty).
		if memID, ok := memByName[as.Name]; ok {
			if cur, err := s.Store.GetMemoryByAgent(ctx, created.ID); err == nil && cur.ID != memID {
				_ = s.Store.SetMemoryOwner(ctx, cur.ID, "")
				_ = s.Store.DeleteMemory(ctx, cur.ID)
			}
			if err := s.Store.SetMemoryOwner(ctx, memID, created.ID); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("bind memory of %s: %v", as.Name, err))
			}
		}
	}

	wsID := map[string]string{}
	for _, ws := range b.Workspaces {
		w, err := s.Workspaces.Register(ctx, ws.Name, ws.HostPath, "config-import")
		if err != nil {
			if isExists(err) {
				if old, oerr := s.Store.GetWorkspace(ctx, ws.Name); oerr == nil {
					wsID[old.Name] = old.ID
				}
				res.Skipped = append(res.Skipped, "workspace "+ws.Name+" (already exists)")
				continue
			}
			res.Errors = append(res.Errors, fmt.Sprintf("workspace %s: %v", ws.Name, err))
			continue
		}
		wsID[w.Name] = w.ID
		res.Created = append(res.Created, "workspace "+ws.Name)
	}

	// Grants: skip equivalents that already exist (idempotent import).
	current, _ := s.Store.ListGrants(ctx, "", "", false)
	for _, gs := range b.Grants {
		dup := false
		for _, g := range current {
			if g.AgentID == agentID[gs.Agent] && g.WorkspaceID == wsID[gs.Workspace] &&
				string(g.Mode) == gs.Mode && g.Active(time.Now()) {
				dup = true
				break
			}
		}
		if dup {
			res.Skipped = append(res.Skipped, fmt.Sprintf("grant %s/%s (already exists)", gs.Workspace, gs.Agent))
			continue
		}
		var ttlDur time.Duration
		if gs.ExpiresAt != "" {
			if exp, err := time.Parse(time.RFC3339, gs.ExpiresAt); err == nil {
				if d := time.Until(exp); d > 0 {
					ttlDur = d
				} else {
					res.Skipped = append(res.Skipped, fmt.Sprintf("grant %s/%s (expired)", gs.Workspace, gs.Agent))
					continue
				}
			}
		}
		if _, err := s.Workspaces.Grant(ctx, gs.Workspace, gs.Agent, model.AccessMode(gs.Mode), gs.Exclusive, ttlDur, "config-import"); err != nil {
			if isExists(err) {
				res.Skipped = append(res.Skipped, fmt.Sprintf("grant %s/%s (already exists)", gs.Workspace, gs.Agent))
				continue
			}
			res.Errors = append(res.Errors, fmt.Sprintf("grant %s/%s: %v", gs.Workspace, gs.Agent, err))
			continue
		}
		res.Created = append(res.Created, fmt.Sprintf("grant %s/%s", gs.Workspace, gs.Agent))
	}

	if b.RAG != nil && len(b.RAG.Collections) > 0 {
		if s.RAG == nil || !s.RAG.Enabled() {
			res.Errors = append(res.Errors, "rag: bundle contains RAG collections but RAG is not enabled/configured on this daemon")
		} else {
			for _, cs := range b.RAG.Collections {
				if _, err := s.RAG.GetCollection(ctx, cs.Name); err == nil {
					res.Skipped = append(res.Skipped, "rag collection "+cs.Name+" (already exists)")
					continue
				}
				if _, err := s.RAG.CreateCollection(ctx, rag.CreateCollectionRequest{
					Name: cs.Name, Description: cs.Description, Backend: cs.Backend,
					EmbeddingModel: cs.EmbeddingModel, ChunkChars: cs.ChunkChars, Overlap: cs.Overlap,
				}, "config-import"); err != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("rag collection %s: %v", cs.Name, err))
					continue
				}
				res.Created = append(res.Created, "rag collection "+cs.Name)
				existingSources := map[string]bool{}
				if srcs, err := s.RAG.ListSources(ctx, cs.Name); err == nil {
					for _, so := range srcs {
						existingSources[so.Name] = true
					}
				}
				for _, ss := range cs.Sources {
					if existingSources[ss.Name] {
						res.Skipped = append(res.Skipped, fmt.Sprintf("rag source %s/%s (already exists)", cs.Name, ss.Name))
						continue
					}
					enabled := ss.Enabled
					if _, err := s.RAG.AddSource(ctx, cs.Name, rag.AddSourceRequest{
						Name: ss.Name, Path: ss.Path, Scope: ss.Scope, Include: ss.Include,
						Exclude: ss.Exclude, Trust: ss.Trust, Tags: ss.Tags, Enabled: &enabled,
					}, "config-import"); err != nil {
						res.Errors = append(res.Errors, fmt.Sprintf("rag source %s/%s: %v", cs.Name, ss.Name, err))
						continue
					}
					res.Created = append(res.Created, fmt.Sprintf("rag source %s/%s", cs.Name, ss.Name))
				}
				existingGrants, _ := s.RAG.ListGrants(ctx, cs.Name)
				for _, gg := range cs.Grants {
					subject := ""
					if gg.Workspace != "" {
						subject = "workspace:" + gg.Workspace
					} else if gg.Agent != "" {
						id, ok := agentID[gg.Agent]
						if !ok {
							res.Errors = append(res.Errors, fmt.Sprintf("rag grant %s: unknown agent %q", cs.Name, gg.Agent))
							continue
						}
						subject = id
					}
					if subject == "" {
						res.Errors = append(res.Errors, fmt.Sprintf("rag grant %s: missing agent/workspace", cs.Name))
						continue
					}
					dup := false
					for _, eg := range existingGrants {
						if eg.RevokedAt == nil && eg.AgentID == subject && eg.Permission == gg.Permission {
							dup = true
							break
						}
					}
					if dup {
						res.Skipped = append(res.Skipped, fmt.Sprintf("rag grant %s/%s (already exists)", cs.Name, subject))
						continue
					}
					req := rag.AddGrantRequest{Permission: gg.Permission}
					if gg.Workspace != "" {
						req.Workspace = gg.Workspace
					} else {
						req.AgentID = subject
					}
					if _, err := s.RAG.AddGrant(ctx, cs.Name, req, "config-import"); err != nil {
						res.Errors = append(res.Errors, fmt.Sprintf("rag grant %s/%s: %v", cs.Name, subject, err))
						continue
					}
					res.Created = append(res.Created, fmt.Sprintf("rag grant %s/%s", cs.Name, subject))
					existingGrants = append(existingGrants, &model.RAGGrant{CollectionID: "", AgentID: subject, Permission: gg.Permission})
				}
			}
		}
	}
	return res, nil
}

// isExists reports whether err is a uniqueness conflict (entity already
// exists on the target deployment).
func isExists(err error) bool {
	return errors.Is(err, persistence.ErrConflict)
}
