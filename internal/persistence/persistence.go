// Package persistence implements the SQLite-backed registry of DockWeave.
// It is the only package that talks to the database. All mutating access
// is serialized through a single *sql.DB guarded by an explicit write mutex
// because SQLite allows exactly one writer at a time.
package persistence

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/ananta888/dockweave/internal/model"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned on uniqueness violations (duplicate names, double grants).
var ErrConflict = errors.New("conflict")

const schemaVersion = 32

var migrations = []string{
	`CREATE TABLE IF NOT EXISTS agents (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		type TEXT NOT NULL,
		image TEXT NOT NULL,
		command TEXT NOT NULL DEFAULT '[]',
		env TEXT NOT NULL DEFAULT '[]',
		env_file TEXT NOT NULL DEFAULT '',
		agent_ro INTEGER NOT NULL DEFAULT 1,
		uid INTEGER NOT NULL DEFAULT 0,
		gid INTEGER NOT NULL DEFAULT 0,
		cpu_limit REAL NOT NULL DEFAULT 0,
		memory_mb INTEGER NOT NULL DEFAULT 0,
		network_mode TEXT NOT NULL DEFAULT 'bridge',
		state TEXT NOT NULL DEFAULT 'created',
		container_id TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS workspaces (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		host_path TEXT NOT NULL UNIQUE,
		created_at TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS grants (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id),
		agent_id TEXT NOT NULL REFERENCES agents(id),
		mode TEXT NOT NULL,
		exclusive INTEGER NOT NULL DEFAULT 0,
		expires_at TEXT,
		created_at TEXT NOT NULL,
		created_by TEXT NOT NULL DEFAULT '',
		revoked_at TEXT
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_grants_active
		ON grants(workspace_id, agent_id) WHERE revoked_at IS NULL;
	CREATE TABLE IF NOT EXISTS mounts (
		id TEXT PRIMARY KEY,
		agent_id TEXT NOT NULL,
		grant_id TEXT NOT NULL DEFAULT '',
		host_path TEXT NOT NULL,
		target_path TEXT NOT NULL,
		mode TEXT NOT NULL,
		status TEXT NOT NULL,
		last_error TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL,
		UNIQUE(agent_id, target_path)
	);
	CREATE TABLE IF NOT EXISTS events (
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		id TEXT NOT NULL,
		type TEXT NOT NULL,
		actor TEXT NOT NULL DEFAULT '',
		agent_id TEXT NOT NULL DEFAULT '',
		workspace_id TEXT NOT NULL DEFAULT '',
		message TEXT NOT NULL DEFAULT '',
		ts TEXT NOT NULL,
		prev_hash TEXT NOT NULL DEFAULT '',
		hash TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
	// 2: grant lifecycle status (review-002). Failed creations must not block
	// retries: the uniqueness claim covers only non-terminal, non-failed states.
	`ALTER TABLE grants ADD COLUMN status TEXT NOT NULL DEFAULT 'active';
	UPDATE grants SET status='revoked' WHERE revoked_at IS NOT NULL;
	DROP INDEX IF EXISTS idx_grants_active;
	CREATE UNIQUE INDEX IF NOT EXISTS idx_grants_active
		ON grants(workspace_id, agent_id)
		WHERE revoked_at IS NULL AND status IN ('mounting','active','revoking','unmount_failed');`,
	// 3: memory identities decoupled from agents (review-009). Exactly one
	// write owner per memory; unbound memories have a NULL owner.
	`CREATE TABLE IF NOT EXISTS memories (
		id TEXT PRIMARY KEY,
		owner_agent_id TEXT UNIQUE,
		created_at TEXT NOT NULL,
		attached_at TEXT
	);`,
	// 4: custom folder assignments (review follow-up): /agent and /memory
	// may point at user-registered host directories; empty = default layout.
	`ALTER TABLE agents ADD COLUMN agent_dir TEXT NOT NULL DEFAULT '';
	ALTER TABLE memories ADD COLUMN path TEXT NOT NULL DEFAULT '';`,
	// 5: per-agent knowledge folder (/notes) with an optional custom path.
	`ALTER TABLE agents ADD COLUMN notes_dir TEXT NOT NULL DEFAULT '';`,
	// 6: enforced egress profile (empty = legacy bridge behaviour).
	`ALTER TABLE agents ADD COLUMN network_profile TEXT NOT NULL DEFAULT '';`,
	// 7: optional organization metadata for the web graph.
	`ALTER TABLE agents ADD COLUMN display_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE agents ADD COLUMN org_unit TEXT NOT NULL DEFAULT '';
	ALTER TABLE agents ADD COLUMN role TEXT NOT NULL DEFAULT '';`,
	// 8: per-agent MCP servers and skills (web graph + agent config materialization).
	`CREATE TABLE IF NOT EXISTS agent_mcp (
		id TEXT PRIMARY KEY,
		agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		transport TEXT NOT NULL,
		command TEXT NOT NULL DEFAULT '',
		args TEXT NOT NULL DEFAULT '[]',
		url TEXT NOT NULL DEFAULT '',
		env_keys TEXT NOT NULL DEFAULT '[]',
		contract TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE(agent_id, name)
	);
	CREATE INDEX IF NOT EXISTS idx_agent_mcp_agent ON agent_mcp(agent_id);
	CREATE TABLE IF NOT EXISTS agent_skills (
		id TEXT PRIMARY KEY,
		agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		source_path TEXT NOT NULL DEFAULT '',
		config TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE(agent_id, name)
	);
	CREATE INDEX IF NOT EXISTS idx_agent_skills_agent ON agent_skills(agent_id);`,
	// 9: per-agent-type defaults for MCP servers and skills.
	`CREATE TABLE IF NOT EXISTS agent_type_mcp (
		id TEXT PRIMARY KEY,
		agent_type TEXT NOT NULL,
		name TEXT NOT NULL,
		transport TEXT NOT NULL,
		command TEXT NOT NULL DEFAULT '',
		args TEXT NOT NULL DEFAULT '[]',
		url TEXT NOT NULL DEFAULT '',
		env_keys TEXT NOT NULL DEFAULT '[]',
		contract TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE(agent_type, name)
	);
	CREATE INDEX IF NOT EXISTS idx_agent_type_mcp_type ON agent_type_mcp(agent_type);
	CREATE TABLE IF NOT EXISTS agent_type_skills (
		id TEXT PRIMARY KEY,
		agent_type TEXT NOT NULL,
		name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		source_path TEXT NOT NULL DEFAULT '',
		config TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE(agent_type, name)
	);
	CREATE INDEX IF NOT EXISTS idx_agent_type_skills_type ON agent_type_skills(agent_type);`,
	// 10: per-agent 2D figure (built-in role id or custom SVG).
	`ALTER TABLE agents ADD COLUMN avatar TEXT NOT NULL DEFAULT '';
	ALTER TABLE agents ADD COLUMN avatar_svg TEXT NOT NULL DEFAULT '';`,
	// 11: in-container runtime adapter (docker|herdr|paperclip); empty = docker.
	`ALTER TABLE agents ADD COLUMN runtime TEXT NOT NULL DEFAULT '';`,
	// 12: server-side 2D graph / gate contracts (previously browser localStorage).
	`CREATE TABLE IF NOT EXISTS graph_documents (
		id TEXT PRIMARY KEY,
		body TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);`,
	// 13: productivity layer (objectives, daily tasks, focus, events, evidence).
	`CREATE TABLE IF NOT EXISTS objectives (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		parent_id TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'active',
		period_start TEXT NOT NULL DEFAULT '',
		period_end TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_objectives_parent ON objectives(parent_id);
	CREATE TABLE IF NOT EXISTS tasks (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		notes TEXT NOT NULL DEFAULT '',
		objective_ids TEXT NOT NULL DEFAULT '[]',
		assignee_kind TEXT NOT NULL DEFAULT 'human',
		agent_id TEXT NOT NULL DEFAULT '',
		workspace_id TEXT NOT NULL DEFAULT '',
		day TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'todo',
		priority INTEGER NOT NULL DEFAULT 0,
		risk TEXT NOT NULL DEFAULT '',
		effort_minutes INTEGER NOT NULL DEFAULT 0,
		order_index INTEGER NOT NULL DEFAULT 0,
		blocked_by TEXT NOT NULL DEFAULT '[]',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		completed_at TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_tasks_day ON tasks(day, order_index);
	CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
	CREATE TABLE IF NOT EXISTS focus_sessions (
		id TEXT PRIMARY KEY,
		task_id TEXT NOT NULL,
		human_id TEXT NOT NULL,
		status TEXT NOT NULL,
		started_at TEXT NOT NULL,
		ended_at TEXT,
		paused_seconds INTEGER NOT NULL DEFAULT 0,
		notes TEXT NOT NULL DEFAULT ''
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_focus_one_active
		ON focus_sessions(human_id) WHERE status IN ('active','paused');
	CREATE TABLE IF NOT EXISTS work_events (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		task_id TEXT NOT NULL DEFAULT '',
		objective_ids TEXT NOT NULL DEFAULT '[]',
		agent_id TEXT NOT NULL DEFAULT '',
		human_id TEXT NOT NULL DEFAULT '',
		started_at TEXT NOT NULL,
		ended_at TEXT,
		duration_seconds INTEGER NOT NULL DEFAULT 0,
		source TEXT NOT NULL DEFAULT '',
		meta TEXT NOT NULL DEFAULT '{}',
		idempotency_key TEXT UNIQUE,
		created_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_work_events_task ON work_events(task_id, started_at);
	CREATE TABLE IF NOT EXISTS evidence (
		id TEXT PRIMARY KEY,
		task_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'unknown',
		ref TEXT NOT NULL DEFAULT '',
		verified INTEGER NOT NULL DEFAULT 0,
		payload TEXT NOT NULL DEFAULT '{}',
		idempotency_key TEXT UNIQUE,
		created_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_evidence_task ON evidence(task_id);
	CREATE TABLE IF NOT EXISTS input_budgets (
		id TEXT PRIMARY KEY,
		scope TEXT NOT NULL,
		scope_id TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		period TEXT NOT NULL,
		target REAL NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE(scope, scope_id, kind, period)
	);
	CREATE TABLE IF NOT EXISTS reviews (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		period_start TEXT NOT NULL,
		period_end TEXT NOT NULL,
		body TEXT NOT NULL DEFAULT '{}',
		created_at TEXT NOT NULL
	);`,
	// 14: retry counters and versioned objective revisions.
	`ALTER TABLE tasks ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE IF NOT EXISTS objective_revisions (
		id TEXT PRIMARY KEY,
		objective_id TEXT NOT NULL,
		revision INTEGER NOT NULL,
		body TEXT NOT NULL,
		created_at TEXT NOT NULL,
		UNIQUE(objective_id, revision)
	);
	CREATE INDEX IF NOT EXISTS idx_objective_revisions ON objective_revisions(objective_id, revision);`,
	// 15: sandboxed gate runs and DockWeave-side human approvals.
	`CREATE TABLE IF NOT EXISTS gate_runs (
		id TEXT PRIMARY KEY,
		workspace TEXT NOT NULL,
		image TEXT NOT NULL DEFAULT '',
		image_digest TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		gates INTEGER NOT NULL DEFAULT 0,
		passed INTEGER NOT NULL DEFAULT 0,
		duration_ms INTEGER NOT NULL DEFAULT 0,
		gates_hash TEXT NOT NULL DEFAULT '',
		tamper INTEGER NOT NULL DEFAULT 0,
		actor TEXT NOT NULL DEFAULT '',
		detail TEXT NOT NULL DEFAULT '{}',
		started_at TEXT NOT NULL,
		finished_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_gate_runs_workspace ON gate_runs(workspace, started_at);
	CREATE TABLE IF NOT EXISTS gate_approvals (
		issue_id TEXT PRIMARY KEY,
		actor TEXT NOT NULL,
		role TEXT NOT NULL,
		note TEXT NOT NULL DEFAULT '',
		approved_at TEXT NOT NULL
	);`,
	// 16: link a gate run to the Paperclip issue that triggered it.
	`ALTER TABLE gate_runs ADD COLUMN issue_id TEXT NOT NULL DEFAULT '';
	CREATE INDEX IF NOT EXISTS idx_gate_runs_issue ON gate_runs(issue_id);`,
	// 17: pipeline freshness: workspace fingerprint, upstream agent and the
	// phases of a gate run. Older runs have no fingerprint and therefore
	// never count as fresh for the pipeline admission.
	`ALTER TABLE gate_runs ADD COLUMN workspace_fingerprint TEXT NOT NULL DEFAULT '';
	ALTER TABLE gate_runs ADD COLUMN upstream_agent_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE gate_runs ADD COLUMN phases TEXT NOT NULL DEFAULT '';`,
	// 18: gate -> agent pipeline edges (ADR 0002) and audited overrides.
	`CREATE TABLE IF NOT EXISTS pipeline_edges (
		id TEXT PRIMARY KEY,
		gate_id TEXT NOT NULL,
		upstream_agent_id TEXT NOT NULL DEFAULT '',
		downstream_agent_id TEXT NOT NULL,
		workspace TEXT NOT NULL,
		on_true TEXT NOT NULL DEFAULT 'allow',
		on_false TEXT NOT NULL DEFAULT 'deny',
		reason_true TEXT NOT NULL DEFAULT '',
		reason_false TEXT NOT NULL DEFAULT '',
		max_age_sec INTEGER NOT NULL DEFAULT 0,
		source_revision INTEGER NOT NULL,
		updated_at TEXT NOT NULL,
		UNIQUE(gate_id, downstream_agent_id, workspace)
	);
	CREATE INDEX IF NOT EXISTS idx_pipeline_edges_downstream ON pipeline_edges(downstream_agent_id);
	CREATE TABLE IF NOT EXISTS pipeline_overrides (
		id TEXT PRIMARY KEY,
		agent_id TEXT NOT NULL,
		gate_id TEXT NOT NULL,
		reason TEXT NOT NULL,
		actor TEXT NOT NULL,
		single_use INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL,
		expires_at TEXT NOT NULL,
		used_at TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_pipeline_overrides_agent ON pipeline_overrides(agent_id, gate_id);`,
	// 19: fixed-width UTC timestamps and indexed per-gate relevance. Legacy
	// timestamps were written by ts(), always in UTC with optional fractions.
	`UPDATE gate_runs SET
	 started_at=substr(started_at,1,19)||'.'||substr(CASE WHEN substr(started_at,20,1)='.' THEN substr(started_at,21,length(started_at)-21) ELSE '' END||'000000000',1,9)||'Z',
	 finished_at=substr(finished_at,1,19)||'.'||substr(CASE WHEN substr(finished_at,20,1)='.' THEN substr(finished_at,21,length(finished_at)-21) ELSE '' END||'000000000',1,9)||'Z';
	CREATE TABLE gate_run_relevance (
	 run_id TEXT NOT NULL REFERENCES gate_runs(id) ON DELETE CASCADE,
	 workspace TEXT NOT NULL,
	 gate_id TEXT NOT NULL,
	 started_at TEXT NOT NULL,
	 PRIMARY KEY(run_id,gate_id)
	);
	INSERT OR IGNORE INTO gate_run_relevance
	 SELECT r.id,r.workspace,json_extract(j.value,'$.id'),r.started_at
	 FROM gate_runs r, json_each(r.detail,'$.results') j
	 WHERE json_extract(j.value,'$.id') IS NOT NULL;
	INSERT OR IGNORE INTO gate_run_relevance
	 SELECT id,workspace,'',started_at FROM gate_runs
	 WHERE tamper=1 OR phases='' OR finished_at='0001-01-01T00:00:00.000000000Z'
	 OR (status IN ('failed','error') AND coalesce(json_array_length(detail,'$.results'),0)=0);
	CREATE INDEX idx_gate_relevance_latest ON gate_run_relevance(workspace,gate_id,started_at DESC,run_id DESC);
	CREATE INDEX idx_gate_runs_chronological ON gate_runs(started_at DESC,id DESC);`,
	// 20: a failed/errored run in which no single gate failed (workspace-wide
	// policy failure) is relevant to every gate (model.GateRun.RelevantToAllGates).
	`INSERT OR IGNORE INTO gate_run_relevance
	 SELECT r.id,r.workspace,'',r.started_at FROM gate_runs r
	 WHERE r.status IN ('failed','error') AND NOT EXISTS (
	  SELECT 1 FROM json_each(r.detail,'$.results') j
	  WHERE json_extract(j.value,'$.status') IN ('failed','error'));`,
	// 21: native ticketing (ADR 0003): tasks become tickets with parent,
	// human assignee, author, optimistic version, exclusive checkout and a
	// human-friendly sequence (DW-<n>); append-only comment threads.
	`ALTER TABLE tasks ADD COLUMN parent_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN assignee_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN assignee_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN created_by TEXT NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE tasks ADD COLUMN checked_out_by TEXT NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN checked_out_at TEXT;
	ALTER TABLE tasks ADD COLUMN ticket_seq INTEGER;
	UPDATE tasks SET ticket_seq = rowid;
	CREATE UNIQUE INDEX idx_tasks_ticket_seq ON tasks(ticket_seq);
	CREATE INDEX idx_tasks_parent ON tasks(parent_id);
	CREATE INDEX idx_tasks_inbox ON tasks(assignee_kind, agent_id, status, checked_out_by);
	CREATE TABLE ticket_comments (
		id TEXT PRIMARY KEY,
		task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		author_kind TEXT NOT NULL,
		author_id TEXT NOT NULL DEFAULT '',
		author_name TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL,
		origin TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	);
	CREATE INDEX idx_ticket_comments_task ON ticket_comments(task_id, created_at, id);`,
	// 22: dispatcher idempotency markers (ADR 0003 D-4); replaces the
	// wrapper's state files. status: pending | done | retry.
	`CREATE TABLE dispatch_actions (
		key TEXT PRIMARY KEY,
		status TEXT NOT NULL,
		since TEXT NOT NULL,
		result TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL
	);`,
	// 23: live sync links between primary and mirror tickets (ADR 0003
	// D-8). base is the last synced canonical state (field-level merge).
	`CREATE TABLE ticket_links (
		primary_ref TEXT PRIMARY KEY,
		mirror_ref TEXT NOT NULL UNIQUE,
		base TEXT NOT NULL DEFAULT '{}',
		synced_at TEXT NOT NULL
	);`,
	// 24: humans seen through the web gateway (assignable in tickets; ADR
	// 0003 D-6). Only id (iss|sub), display handle and groups.
	`CREATE TABLE humans (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		groups TEXT NOT NULL DEFAULT '[]',
		last_seen TEXT NOT NULL
	);`,
	// 25: pinned baseline of protected files per workspace. It lives in the
	// daemon, not in the (agent-writable) workspace, so an agent cannot edit
	// the tests and the reference together.
	`CREATE TABLE IF NOT EXISTS gate_baselines (
		workspace TEXT PRIMARY KEY,
		hashes TEXT NOT NULL,
		actor TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	);`,
	// 26: how an approval was given (human, agent, paperclip).
	`ALTER TABLE gate_approvals ADD COLUMN via TEXT NOT NULL DEFAULT 'human';`,
	// 27: per-agent chat continuity mode (daemon|harness|named|passthrough).
	`ALTER TABLE agents ADD COLUMN continuity TEXT NOT NULL DEFAULT '';`,
	// 28: rolling chat context for the daemon continuity mode, keyed by agent
	// and conversation key.
	`CREATE TABLE IF NOT EXISTS chat_conversations (
		agent_id TEXT NOT NULL,
		key TEXT NOT NULL,
		turns TEXT NOT NULL DEFAULT '[]',
		updated_at TEXT NOT NULL,
		PRIMARY KEY(agent_id, key)
	);`,
	// 29: additional harness members that share an agent container.
	`CREATE TABLE IF NOT EXISTS agent_members (
		agent_id TEXT NOT NULL,
		name TEXT NOT NULL,
		position INTEGER NOT NULL,
		spec TEXT NOT NULL,
		PRIMARY KEY(agent_id, name)
	);`,
	// 30: execution backend (docker|local) and local backend spec (JSON).
	// A separate table keeps the migration idempotent for older-schema tests.
	`CREATE TABLE IF NOT EXISTS agent_backend (
		agent_id TEXT PRIMARY KEY,
		backend TEXT NOT NULL DEFAULT 'docker',
		local_spec TEXT NOT NULL DEFAULT '{}'
	);`,
	// 31: structured audit metadata per event (backend/isolation/detail).
	`CREATE TABLE IF NOT EXISTS event_data (
		event_id TEXT PRIMARY KEY,
		backend TEXT NOT NULL DEFAULT '',
		isolation TEXT NOT NULL DEFAULT '',
		detail TEXT NOT NULL DEFAULT '{}'
	);`,
	// 32: RAG metadata schema (the RAG service keeps its own rag.db; these
	// tables keep registry-level collection/source/ACL data versioned and
	// available for export/backup compatibility).
	`CREATE TABLE IF NOT EXISTS rag_collections (
		id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, description TEXT NOT NULL DEFAULT '',
		backend TEXT NOT NULL DEFAULT 'embedded', embedding_model TEXT NOT NULL DEFAULT '',
		embedding_dim INTEGER NOT NULL DEFAULT 0, chunk_chars INTEGER NOT NULL DEFAULT 1200,
		overlap INTEGER NOT NULL DEFAULT 200, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS rag_sources (
		id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, name TEXT NOT NULL,
		path TEXT NOT NULL, include_glob TEXT NOT NULL DEFAULT '',
		exclude_glob TEXT NOT NULL DEFAULT '', trust TEXT NOT NULL DEFAULT 'untrusted',
		enabled INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		UNIQUE(collection_id, name)
	);
	CREATE TABLE IF NOT EXISTS rag_grants (
		id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, agent_id TEXT NOT NULL,
		permission TEXT NOT NULL, created_by TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL, revoked_at TEXT NOT NULL DEFAULT '',
		UNIQUE(collection_id, agent_id, permission)
	);
	CREATE INDEX IF NOT EXISTS idx_rag_grants_collection ON rag_grants(collection_id);`,
}

// Store is the DockWeave registry.
type Store struct {
	db   *sql.DB
	path string
}

// Path returns the filesystem path of the database file.
func (s *Store) Path() string { return s.path }

// Open opens (and if needed creates/migrates) the registry at path.
func Open(path string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(on)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // single writer semantics, simplifies reasoning
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	row := s.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`)
	var vs string
	if err := row.Scan(&vs); err == nil {
		fmt.Sscanf(vs, "%d", &v)
	}
	if v >= schemaVersion {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("migrate begin: %w", err)
	}
	for i := v; i < schemaVersion; i++ {
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta(key,value) VALUES('schema_version',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fmt.Sprintf("%d", schemaVersion)); err != nil {
		tx.Rollback()
		return fmt.Errorf("set schema version: %w", err)
	}
	return tx.Commit()
}

const tsLayout = time.RFC3339Nano

func ts(t time.Time) string { return t.UTC().Format(tsLayout) }

func parseTS(s string) (time.Time, error) {
	return time.Parse(tsLayout, s)
}

func isUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	// modernc.org/sqlite reports SQLITE_CONSTRAINT_UNIQUE (2067) in the message.
	return strings.Contains(msg, "constraint failed") || strings.Contains(msg, "UNIQUE constraint")
}

// ---- Agents ----

// CreateAgent inserts a new agent identity.
func (s *Store) CreateAgent(ctx context.Context, a *model.Agent) error {
	cmd, _ := json.Marshal(a.Command)
	env, _ := json.Marshal(a.Env)
	_, err := s.db.ExecContext(ctx, `INSERT INTO agents
		(id,name,display_name,org_unit,role,avatar,avatar_svg,type,image,command,env,env_file,agent_ro,uid,gid,cpu_limit,memory_mb,network_mode,network_profile,runtime,continuity,state,container_id,agent_dir,notes_dir,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Name, a.DisplayName, a.OrgUnit, a.Role, a.Avatar, a.AvatarSVG, a.Type, a.Image, string(cmd), string(env), a.EnvFile, a.AgentRO,
		a.UID, a.GID, a.CPULimit, a.MemoryMB, a.NetworkMode, string(a.NetworkProfile), string(a.Runtime), string(a.Continuity), string(a.State), a.ContainerID,
		a.AgentDir, a.NotesDir, ts(a.CreatedAt), ts(a.UpdatedAt))
	if err == nil {
		err = s.replaceMembers(ctx, a.ID, a.Members)
	}
	if err == nil {
		err = s.replaceBackend(ctx, a.ID, a.Backend, a.Local)
	}
	if isUniqueErr(err) {
		return fmt.Errorf("%w: agent name %q", ErrConflict, a.Name)
	}
	if err != nil {
		return fmt.Errorf("insert agent: %w", err)
	}
	return nil
}

// GetAgent fetches an agent by ID or name (name lookup if no ID match).
func (s *Store) GetAgent(ctx context.Context, idOrName string) (*model.Agent, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,name,display_name,org_unit,role,avatar,avatar_svg,type,image,command,env,env_file,agent_ro,uid,gid,
		cpu_limit,memory_mb,network_mode,network_profile,runtime,continuity,state,container_id,agent_dir,notes_dir,created_at,updated_at
		FROM agents WHERE id=? OR name=?`, idOrName, idOrName)
	a, err := scanAgent(row)
	if err != nil {
		return nil, err
	}
	if err := s.loadMembers(ctx, a); err != nil {
		return nil, err
	}
	if err := s.loadBackend(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

type scanner interface{ Scan(dest ...any) error }

func scanAgent(row scanner) (*model.Agent, error) {
	var a model.Agent
	var cmd, env, ca, ua, state, profile, runtime, continuity string
	var ro bool
	if err := row.Scan(&a.ID, &a.Name, &a.DisplayName, &a.OrgUnit, &a.Role, &a.Avatar, &a.AvatarSVG, &a.Type, &a.Image, &cmd, &env, &a.EnvFile, &ro,
		&a.UID, &a.GID, &a.CPULimit, &a.MemoryMB, &a.NetworkMode, &profile, &runtime, &continuity, &state, &a.ContainerID, &a.AgentDir, &a.NotesDir, &ca, &ua); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("scan agent: %w", err)
	}
	a.AgentRO = ro
	a.State = model.AgentState(state)
	a.NetworkProfile = model.NetworkProfile(profile)
	a.Runtime = model.RuntimeType(runtime)
	a.Continuity = model.Continuity(continuity)
	json.Unmarshal([]byte(cmd), &a.Command)
	json.Unmarshal([]byte(env), &a.Env)
	a.CreatedAt, _ = parseTS(ca)
	a.UpdatedAt, _ = parseTS(ua)
	return &a, nil
}

// replaceMembers rewrites an agent's additional harness members.
func (s *Store) replaceMembers(ctx context.Context, agentID string, members []model.AgentMember) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_members WHERE agent_id=?`, agentID); err != nil {
		return fmt.Errorf("clear agent members: %w", err)
	}
	for i, m := range members {
		spec, err := json.Marshal(m)
		if err != nil {
			return fmt.Errorf("marshal member %q: %w", m.Name, err)
		}
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO agent_members(agent_id,name,position,spec) VALUES(?,?,?,?)`,
			agentID, m.Name, i, string(spec)); err != nil {
			return fmt.Errorf("insert member %q: %w", m.Name, err)
		}
	}
	return nil
}

func (s *Store) loadMembers(ctx context.Context, a *model.Agent) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT spec FROM agent_members WHERE agent_id=? ORDER BY position`, a.ID)
	if err != nil {
		return fmt.Errorf("list agent members: %w", err)
	}
	defer rows.Close()
	a.Members = nil
	for rows.Next() {
		var spec string
		if err := rows.Scan(&spec); err != nil {
			return fmt.Errorf("scan agent member: %w", err)
		}
		var m model.AgentMember
		if err := json.Unmarshal([]byte(spec), &m); err != nil {
			return fmt.Errorf("parse agent member: %w", err)
		}
		a.Members = append(a.Members, m)
	}
	return rows.Err()
}

func (s *Store) replaceBackend(ctx context.Context, agentID string, backend model.BackendType, local model.LocalSpec) error {
	if backend == "" {
		backend = model.BackendDocker
	}
	spec, err := json.Marshal(local)
	if err != nil {
		return fmt.Errorf("marshal local spec: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO agent_backend(agent_id,backend,local_spec) VALUES(?,?,?)
		 ON CONFLICT(agent_id) DO UPDATE SET backend=excluded.backend, local_spec=excluded.local_spec`,
		agentID, string(backend), string(spec))
	if err != nil {
		return fmt.Errorf("store agent backend: %w", err)
	}
	return nil
}

func (s *Store) loadBackend(ctx context.Context, a *model.Agent) error {
	var backend, local string
	err := s.db.QueryRowContext(ctx,
		`SELECT backend, local_spec FROM agent_backend WHERE agent_id=?`, a.ID).Scan(&backend, &local)
	if errors.Is(err, sql.ErrNoRows) {
		a.Backend = model.BackendDocker
		return nil
	}
	if err != nil {
		return fmt.Errorf("load agent backend: %w", err)
	}
	if backend == "" {
		backend = string(model.BackendDocker)
	}
	a.Backend = model.BackendType(backend)
	return json.Unmarshal([]byte(local), &a.Local)
}

// UpdateAgentConfig updates the mutable agent configuration (type, image,
// command, uid/gid, runtime). Applied to the container at the next start.
func (s *Store) UpdateAgentConfig(ctx context.Context, a *model.Agent) error {
	cmd, _ := json.Marshal(a.Command)
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET type=?, image=?, command=?, uid=?, gid=?, runtime=?, updated_at=? WHERE id=?`,
		string(a.Type), a.Image, string(cmd), a.UID, a.GID, string(a.Runtime), ts(time.Now()), a.ID)
	if err != nil {
		return fmt.Errorf("update agent config: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := s.replaceMembers(ctx, a.ID, a.Members); err != nil {
		return err
	}
	return s.replaceBackend(ctx, a.ID, a.Backend, a.Local)
}

// UpdateAgentDir sets (or with an empty dir clears) the custom /agent
// source directory of an agent.
func (s *Store) UpdateAgentDir(ctx context.Context, id, dir string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET agent_dir=?, updated_at=? WHERE id=?`,
		dir, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update agent dir: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateNotesDir sets (or with an empty dir clears) the custom /notes
// source directory of an agent (per-agent knowledge folder).
func (s *Store) UpdateNotesDir(ctx context.Context, id, dir string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET notes_dir=?, updated_at=? WHERE id=?`,
		dir, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update notes dir: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAgentEnvFile sets (or with an empty path clears) the env file used
// for secret injection at start. Clearing is required by the credential
// migration flow once secrets live in the vault.
func (s *Store) UpdateAgentEnvFile(ctx context.Context, id, envFile string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET env_file=?, updated_at=? WHERE id=?`,
		envFile, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update agent env file: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAgentOrganization sets optional organization metadata (display name,
// unit, role). It does not touch container behavior.
func (s *Store) UpdateAgentOrganization(ctx context.Context, id, displayName, unit, role string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET display_name=?, org_unit=?, role=?, updated_at=? WHERE id=?`,
		displayName, unit, role, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update agent organization: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAgentAvatar sets the 2D figure (built-in role id or custom SVG).
func (s *Store) UpdateAgentAvatar(ctx context.Context, id, avatar, svg string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET avatar=?, avatar_svg=?, updated_at=? WHERE id=?`,
		avatar, svg, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update agent avatar: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAgentNetworkProfile sets the enforced egress profile.
func (s *Store) UpdateAgentNetworkProfile(ctx context.Context, id, profile string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET network_profile=?, updated_at=? WHERE id=?`,
		profile, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update agent network profile: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAgentContinuity sets the chat continuity mode (empty = daemon default).
func (s *Store) UpdateAgentContinuity(ctx context.Context, id, continuity string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET continuity=?, updated_at=? WHERE id=?`,
		continuity, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update agent continuity: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListAgents returns all agents ordered by name.
func (s *Store) ListAgents(ctx context.Context) ([]*model.Agent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,display_name,org_unit,role,avatar,avatar_svg,type,image,command,env,env_file,agent_ro,uid,gid,
		cpu_limit,memory_mb,network_mode,network_profile,runtime,continuity,state,container_id,agent_dir,notes_dir,created_at,updated_at FROM agents ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	var out []*model.Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	// Close before the per-agent member queries: the store uses a single
	// connection, so a nested query must not run while rows are open.
	rows.Close()
	for _, a := range out {
		if err := s.loadMembers(ctx, a); err != nil {
			return nil, err
		}
		if err := s.loadBackend(ctx, a); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UpdateAgentState persists state/container changes of an agent.
func (s *Store) UpdateAgentState(ctx context.Context, id string, state model.AgentState, containerID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET state=?, container_id=?, updated_at=? WHERE id=?`,
		string(state), containerID, ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("update agent state: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAgent removes the agent identity row.
func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_members WHERE agent_id=?`, id); err != nil {
		return fmt.Errorf("delete agent members: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_backend WHERE agent_id=?`, id); err != nil {
		return fmt.Errorf("delete agent backend: %w", err)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("delete agent: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Workspaces ----

// CreateWorkspace registers a workspace.
func (s *Store) CreateWorkspace(ctx context.Context, w *model.Workspace) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO workspaces(id,name,host_path,created_at) VALUES(?,?,?,?)`,
		w.ID, w.Name, w.HostPath, ts(w.CreatedAt))
	if isUniqueErr(err) {
		return fmt.Errorf("%w: workspace name or path", ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("insert workspace: %w", err)
	}
	return nil
}

// GetWorkspace fetches a workspace by ID or name.
func (s *Store) GetWorkspace(ctx context.Context, idOrName string) (*model.Workspace, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,name,host_path,created_at FROM workspaces WHERE id=? OR name=?`, idOrName, idOrName)
	return scanWorkspace(row)
}

func scanWorkspace(row scanner) (*model.Workspace, error) {
	var w model.Workspace
	var ca string
	if err := row.Scan(&w.ID, &w.Name, &w.HostPath, &ca); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("scan workspace: %w", err)
	}
	w.CreatedAt, _ = parseTS(ca)
	return &w, nil
}

// ListWorkspaces returns all workspaces.
func (s *Store) ListWorkspaces(ctx context.Context) ([]*model.Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,host_path,created_at FROM workspaces ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	var out []*model.Workspace
	for rows.Next() {
		w, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// DeleteWorkspace removes a workspace row.
func (s *Store) DeleteWorkspace(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM workspaces WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("delete workspace: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Grants ----

// CreateGrant inserts a grant. The partial unique index prevents duplicate
// pending grants for the same (workspace, agent) pair.
func (s *Store) CreateGrant(ctx context.Context, g *model.Grant) error {
	var exp *string
	if g.ExpiresAt != nil {
		e := ts(*g.ExpiresAt)
		exp = &e
	}
	status := g.Status
	if status == "" {
		status = model.GrantActive
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO grants(id,workspace_id,agent_id,mode,exclusive,status,expires_at,created_at,created_by)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		g.ID, g.WorkspaceID, g.AgentID, string(g.Mode), g.Exclusive, string(status), exp, ts(g.CreatedAt), g.CreatedBy)
	if isUniqueErr(err) {
		return fmt.Errorf("%w: pending grant for workspace/agent pair exists", ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("insert grant: %w", err)
	}
	return nil
}

const grantCols = `id,workspace_id,agent_id,mode,exclusive,status,expires_at,created_at,created_by,revoked_at`

func scanGrant(row scanner) (*model.Grant, error) {
	var g model.Grant
	var exp, rev, ca, status sql.NullString
	var excl bool
	var mode string
	if err := row.Scan(&g.ID, &g.WorkspaceID, &g.AgentID, &mode, &excl, &status, &exp, &ca, &g.CreatedBy, &rev); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("scan grant: %w", err)
	}
	g.Mode = model.AccessMode(mode)
	g.Exclusive = excl
	g.Status = model.GrantStatus(status.String)
	if g.Status == "" {
		g.Status = model.GrantActive
	}
	g.CreatedAt, _ = parseTS(ca.String)
	if exp.Valid {
		if t, err := parseTS(exp.String); err == nil {
			g.ExpiresAt = &t
		}
	}
	if rev.Valid {
		if t, err := parseTS(rev.String); err == nil {
			g.RevokedAt = &t
		}
	}
	return &g, nil
}

// GetGrant fetches a grant by ID.
func (s *Store) GetGrant(ctx context.Context, id string) (*model.Grant, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+grantCols+` FROM grants WHERE id=?`, id)
	return scanGrant(row)
}

// ListGrants returns grants, optionally filtered by workspace or agent.
func (s *Store) ListGrants(ctx context.Context, workspaceID, agentID string, includeRevoked bool) ([]*model.Grant, error) {
	q := `SELECT ` + grantCols + ` FROM grants WHERE 1=1`
	var args []any
	if workspaceID != "" {
		q += ` AND workspace_id=?`
		args = append(args, workspaceID)
	}
	if agentID != "" {
		q += ` AND agent_id=?`
		args = append(args, agentID)
	}
	if !includeRevoked {
		q += ` AND revoked_at IS NULL`
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list grants: %w", err)
	}
	defer rows.Close()
	var out []*model.Grant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// UpdateGrantStatus transitions a grant to a new lifecycle status.
func (s *Store) UpdateGrantStatus(ctx context.Context, id string, status model.GrantStatus) error {
	res, err := s.db.ExecContext(ctx, `UPDATE grants SET status=? WHERE id=?`, string(status), id)
	if err != nil {
		return fmt.Errorf("update grant status: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FailMountingGrants marks all grants stuck in 'mounting' for a
// (workspace, agent) pair as 'mount_failed' so a retry is not blocked by the
// uniqueness index. Used before creating a new grant and by recovery.
func (s *Store) FailMountingGrants(ctx context.Context, workspaceID, agentID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE grants SET status='mount_failed' WHERE workspace_id=? AND agent_id=? AND status='mounting'`,
		workspaceID, agentID)
	if err != nil {
		return fmt.Errorf("fail mounting grants: %w", err)
	}
	return nil
}

// RevokeGrant marks a grant revoked.
func (s *Store) RevokeGrant(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE grants SET revoked_at=?, status='revoked' WHERE id=? AND revoked_at IS NULL`,
		ts(time.Now()), id)
	if err != nil {
		return fmt.Errorf("revoke grant: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PurgeGrants deletes all grant rows (including revoked) for a workspace.
func (s *Store) PurgeGrants(ctx context.Context, workspaceID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM grants WHERE workspace_id=?`, workspaceID)
	if err != nil {
		return fmt.Errorf("purge grants: %w", err)
	}
	return nil
}

// PurgeGrantsByAgent deletes all grant rows (including historical) of an
// agent. Called during agent removal after revoking — the FK on
// grants.agent_id would otherwise block the delete.
func (s *Store) PurgeGrantsByAgent(ctx context.Context, agentID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM grants WHERE agent_id=?`, agentID)
	if err != nil {
		return fmt.Errorf("purge grants by agent: %w", err)
	}
	return nil
}

// ---- Memories (decoupled identity, single write owner) ----

// CreateMemory inserts a memory identity. ownerAgentID may be empty
// (unbound).
func (s *Store) CreateMemory(ctx context.Context, m *model.Memory) error {
	var owner, attached *string
	if m.OwnerAgentID != "" {
		owner = &m.OwnerAgentID
	}
	if m.AttachedAt != nil {
		a := ts(*m.AttachedAt)
		attached = &a
	}
	var path string
	if m.Path != "" {
		path = m.Path
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO memories(id,owner_agent_id,path,created_at,attached_at) VALUES(?,?,?,?,?)`,
		m.ID, owner, path, ts(m.CreatedAt), attached)
	if isUniqueErr(err) {
		return fmt.Errorf("%w: agent already owns a memory", ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("insert memory: %w", err)
	}
	return nil
}

func scanMemory(row scanner) (*model.Memory, error) {
	var m model.Memory
	var owner, ca, aa, path sql.NullString
	if err := row.Scan(&m.ID, &owner, &path, &ca, &aa); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("scan memory: %w", err)
	}
	m.OwnerAgentID = owner.String
	m.Path = path.String
	m.CreatedAt, _ = parseTS(ca.String)
	if aa.Valid {
		if t, err := parseTS(aa.String); err == nil {
			m.AttachedAt = &t
		}
	}
	return &m, nil
}

const memoryCols = `id,owner_agent_id,path,created_at,attached_at`

// GetMemory fetches a memory identity by ID.
func (s *Store) GetMemory(ctx context.Context, id string) (*model.Memory, error) {
	return scanMemory(s.db.QueryRowContext(ctx, `SELECT `+memoryCols+` FROM memories WHERE id=?`, id))
}

// GetMemoryByAgent returns the memory currently owned by an agent.
func (s *Store) GetMemoryByAgent(ctx context.Context, agentID string) (*model.Memory, error) {
	return scanMemory(s.db.QueryRowContext(ctx, `SELECT `+memoryCols+` FROM memories WHERE owner_agent_id=?`, agentID))
}

// ListMemories returns all memory identities.
func (s *Store) ListMemories(ctx context.Context) ([]*model.Memory, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+memoryCols+` FROM memories ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("list memories: %w", err)
	}
	defer rows.Close()
	var out []*model.Memory
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetMemoryOwner binds a memory to an agent (or unbinds when agentID is
// empty). The single-writer rule is enforced in both directions: a memory
// cannot be taken from another owner (no steal) and an agent cannot own a
// second memory (UNIQUE owner_agent_id). Violations surface as ErrConflict.
func (s *Store) SetMemoryOwner(ctx context.Context, id, agentID string) error {
	now := ts(time.Now())
	var res sql.Result
	var err error
	if agentID == "" {
		res, err = s.db.ExecContext(ctx,
			`UPDATE memories SET owner_agent_id=NULL, attached_at=NULL WHERE id=?`, id)
	} else {
		// Bind only when unbound or already bound to the same agent: taking
		// over a memory owned by a different agent is rejected.
		res, err = s.db.ExecContext(ctx,
			`UPDATE memories SET owner_agent_id=?, attached_at=? WHERE id=? AND (owner_agent_id IS NULL OR owner_agent_id=?)`,
			agentID, now, id, agentID)
	}
	if isUniqueErr(err) {
		return fmt.Errorf("%w: memory already has a writer or agent already owns a memory", ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("set memory owner: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Distinguish "no such memory" from "already owned by someone else".
		var exists string
		if err := s.db.QueryRowContext(ctx, `SELECT id FROM memories WHERE id=?`, id).Scan(&exists); err != nil {
			return ErrNotFound
		}
		return fmt.Errorf("%w: memory %s is owned by another agent", ErrConflict, id)
	}
	return nil
}

// DeleteMemory removes a memory identity (its store directory is handled
// by the caller).
func (s *Store) DeleteMemory(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM memories WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("delete memory: %w", err)
	}
	return nil
}

// ---- Mounts ----

// UpsertMount inserts or updates the desired/observed state of a mount.
func (s *Store) UpsertMount(ctx context.Context, m *model.MountState) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO mounts(id,agent_id,grant_id,host_path,target_path,mode,status,last_error,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(agent_id,target_path) DO UPDATE SET
		grant_id=excluded.grant_id, host_path=excluded.host_path, mode=excluded.mode,
		status=excluded.status, last_error=excluded.last_error, updated_at=excluded.updated_at`,
		m.ID, m.AgentID, m.GrantID, m.HostPath, m.TargetPath, string(m.Mode), string(m.Status), m.LastError, ts(m.UpdatedAt))
	if err != nil {
		return fmt.Errorf("upsert mount: %w", err)
	}
	return nil
}

// ListMounts returns mount states; agentID empty = all.
func (s *Store) ListMounts(ctx context.Context, agentID string) ([]*model.MountState, error) {
	q := `SELECT id,agent_id,grant_id,host_path,target_path,mode,status,last_error,updated_at FROM mounts`
	var args []any
	if agentID != "" {
		q += ` WHERE agent_id=?`
		args = append(args, agentID)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list mounts: %w", err)
	}
	defer rows.Close()
	var out []*model.MountState
	for rows.Next() {
		var m model.MountState
		var ua, mode, status string
		if err := rows.Scan(&m.ID, &m.AgentID, &m.GrantID, &m.HostPath, &m.TargetPath, &mode, &status, &m.LastError, &ua); err != nil {
			return nil, fmt.Errorf("scan mount: %w", err)
		}
		m.Mode = model.AccessMode(mode)
		m.Status = model.MountStatus(status)
		m.UpdatedAt, _ = parseTS(ua)
		out = append(out, &m)
	}
	return out, rows.Err()
}

// DeleteMount removes a mount state row.
func (s *Store) DeleteMount(ctx context.Context, agentID, targetPath string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mounts WHERE agent_id=? AND target_path=?`, agentID, targetPath)
	if err != nil {
		return fmt.Errorf("delete mount: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Events (audit hash chain) ----

// AppendEvent appends an event to the audit log with hash chaining.
func (s *Store) AppendEvent(ctx context.Context, e *model.Event) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("audit begin: %w", err)
	}
	defer tx.Rollback()
	if err := appendEventTx(ctx, tx, e); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("audit commit: %w", err)
	}
	return nil
}

func appendEventTx(ctx context.Context, tx *sql.Tx, e *model.Event) error {
	var prev string
	err := tx.QueryRowContext(ctx, `SELECT hash FROM events ORDER BY seq DESC LIMIT 1`).Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read audit head: %w", err)
	}
	e.PrevHash = prev
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%s|%s", e.ID, e.Type, e.Actor, e.AgentID, e.WorkspaceID, e.Message, ts(e.Timestamp), prev)
	e.Hash = hex.EncodeToString(h.Sum(nil))
	_, err = tx.ExecContext(ctx, `INSERT INTO events(id,type,actor,agent_id,workspace_id,message,ts,prev_hash,hash)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		e.ID, string(e.Type), e.Actor, e.AgentID, e.WorkspaceID, e.Message, ts(e.Timestamp), e.PrevHash, e.Hash)
	if err != nil {
		return fmt.Errorf("append event: %w", err)
	}
	if e.Backend != "" || e.Isolation != "" || len(e.Detail) > 0 {
		detail, _ := json.Marshal(e.Detail)
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO event_data(event_id,backend,isolation,detail)
			VALUES(?,?,?,?)`, e.ID, e.Backend, e.Isolation, string(detail)); err != nil {
			return fmt.Errorf("append event data: %w", err)
		}
	}
	return nil
}

// ListEvents returns the newest events (limit 0 = 200 default).
func (s *Store) ListEvents(ctx context.Context, limit int) ([]*model.Event, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,type,actor,agent_id,workspace_id,message,ts,prev_hash,hash
		FROM events ORDER BY seq DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	var out []*model.Event
	for rows.Next() {
		var e model.Event
		var typ, tss string
		if err := rows.Scan(&e.ID, &typ, &e.Actor, &e.AgentID, &e.WorkspaceID, &e.Message, &tss, &e.PrevHash, &e.Hash); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan event: %w", err)
		}
		e.Type = model.EventType(typ)
		e.Timestamp, _ = parseTS(tss)
		out = append(out, &e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	// Single connection: load metadata after the event rows are closed.
	for _, e := range out {
		var backend, isolation, detail string
		err := s.db.QueryRowContext(ctx, `SELECT backend,isolation,detail FROM event_data WHERE event_id=?`, e.ID).
			Scan(&backend, &isolation, &detail)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load event data: %w", err)
		}
		e.Backend, e.Isolation = backend, isolation
		_ = json.Unmarshal([]byte(detail), &e.Detail)
	}
	return out, nil
}

// VerifyEventChain recomputes the hash chain; returns the first broken seq or 0.
func (s *Store) VerifyEventChain(ctx context.Context) (int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq,id,type,actor,agent_id,workspace_id,message,ts,prev_hash,hash FROM events ORDER BY seq`)
	if err != nil {
		return 0, fmt.Errorf("verify events: %w", err)
	}
	defer rows.Close()
	prev := ""
	for rows.Next() {
		var seq int64
		var e model.Event
		var typ, tss string
		if err := rows.Scan(&seq, &e.ID, &typ, &e.Actor, &e.AgentID, &e.WorkspaceID, &e.Message, &tss, &e.PrevHash, &e.Hash); err != nil {
			return 0, fmt.Errorf("scan event: %w", err)
		}
		h := sha256.New()
		fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%s|%s", e.ID, typ, e.Actor, e.AgentID, e.WorkspaceID, e.Message, tss, prev)
		want := hex.EncodeToString(h.Sum(nil))
		if e.PrevHash != prev || e.Hash != want {
			return seq, nil
		}
		prev = e.Hash
	}
	return 0, rows.Err()
}

// ---- Agent MCP servers ----

// CreateAgentMCP inserts an MCP server configuration for an agent.
func (s *Store) CreateAgentMCP(ctx context.Context, m *model.AgentMCP) error {
	args, _ := json.Marshal(m.Args)
	env, _ := json.Marshal(m.EnvKeys)
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_mcp
		(id,agent_id,name,transport,command,args,url,env_keys,contract,enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.AgentID, m.Name, string(m.Transport), m.Command, string(args), m.URL, string(env),
		m.Contract, m.Enabled, ts(m.CreatedAt), ts(m.UpdatedAt))
	if isUniqueErr(err) {
		return fmt.Errorf("%w: MCP server name %q", ErrConflict, m.Name)
	}
	if err != nil {
		return fmt.Errorf("insert agent MCP: %w", err)
	}
	return nil
}

// ListAgentMCP lists MCP servers for an agent ordered by name.
func (s *Store) ListAgentMCP(ctx context.Context, agentID string) ([]*model.AgentMCP, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,agent_id,name,transport,command,args,url,env_keys,contract,enabled,created_at,updated_at
		FROM agent_mcp WHERE agent_id=? ORDER BY name`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list agent MCP: %w", err)
	}
	defer rows.Close()
	var out []*model.AgentMCP
	for rows.Next() {
		m := &model.AgentMCP{}
		var args, env, ca, ua, tr string
		var enabled int
		if err := rows.Scan(&m.ID, &m.AgentID, &m.Name, &tr, &m.Command, &args, &m.URL, &env,
			&m.Contract, &enabled, &ca, &ua); err != nil {
			return nil, fmt.Errorf("scan agent MCP: %w", err)
		}
		m.Transport = model.MCPTransport(tr)
		m.Enabled = enabled != 0
		_ = json.Unmarshal([]byte(args), &m.Args)
		_ = json.Unmarshal([]byte(env), &m.EnvKeys)
		m.CreatedAt, _ = parseTS(ca)
		m.UpdatedAt, _ = parseTS(ua)
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpdateAgentMCP replaces the mutable fields of an MCP configuration.
func (s *Store) UpdateAgentMCP(ctx context.Context, m *model.AgentMCP) error {
	args, _ := json.Marshal(m.Args)
	env, _ := json.Marshal(m.EnvKeys)
	res, err := s.db.ExecContext(ctx, `UPDATE agent_mcp SET name=?,transport=?,command=?,args=?,url=?,env_keys=?,contract=?,enabled=?,updated_at=?
		WHERE id=? AND agent_id=?`,
		m.Name, string(m.Transport), m.Command, string(args), m.URL, string(env), m.Contract, m.Enabled, ts(m.UpdatedAt), m.ID, m.AgentID)
	if isUniqueErr(err) {
		return fmt.Errorf("%w: MCP server name %q", ErrConflict, m.Name)
	}
	if err != nil {
		return fmt.Errorf("update agent MCP: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAgentMCP removes an MCP configuration by id or name.
func (s *Store) DeleteAgentMCP(ctx context.Context, agentID, idOrName string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_mcp WHERE agent_id=? AND (id=? OR name=?)`, agentID, idOrName, idOrName)
	if err != nil {
		return fmt.Errorf("delete agent MCP: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Agent skills ----

// CreateAgentSkill inserts a skill entry for an agent.
func (s *Store) CreateAgentSkill(ctx context.Context, sk *model.AgentSkill) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_skills
		(id,agent_id,name,description,source_path,config,enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		sk.ID, sk.AgentID, sk.Name, sk.Description, sk.SourcePath, sk.Config, sk.Enabled, ts(sk.CreatedAt), ts(sk.UpdatedAt))
	if isUniqueErr(err) {
		return fmt.Errorf("%w: skill name %q", ErrConflict, sk.Name)
	}
	if err != nil {
		return fmt.Errorf("insert agent skill: %w", err)
	}
	return nil
}

// ListAgentSkills lists skills for an agent ordered by name.
func (s *Store) ListAgentSkills(ctx context.Context, agentID string) ([]*model.AgentSkill, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,agent_id,name,description,source_path,config,enabled,created_at,updated_at
		FROM agent_skills WHERE agent_id=? ORDER BY name`, agentID)
	if err != nil {
		return nil, fmt.Errorf("list agent skills: %w", err)
	}
	defer rows.Close()
	var out []*model.AgentSkill
	for rows.Next() {
		sk := &model.AgentSkill{}
		var enabled int
		var ca, ua string
		if err := rows.Scan(&sk.ID, &sk.AgentID, &sk.Name, &sk.Description, &sk.SourcePath, &sk.Config, &enabled, &ca, &ua); err != nil {
			return nil, fmt.Errorf("scan agent skill: %w", err)
		}
		sk.Enabled = enabled != 0
		sk.CreatedAt, _ = parseTS(ca)
		sk.UpdatedAt, _ = parseTS(ua)
		out = append(out, sk)
	}
	return out, rows.Err()
}

// UpdateAgentSkill replaces the mutable fields of a skill.
func (s *Store) UpdateAgentSkill(ctx context.Context, sk *model.AgentSkill) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agent_skills SET name=?,description=?,source_path=?,config=?,enabled=?,updated_at=?
		WHERE id=? AND agent_id=?`,
		sk.Name, sk.Description, sk.SourcePath, sk.Config, sk.Enabled, ts(sk.UpdatedAt), sk.ID, sk.AgentID)
	if isUniqueErr(err) {
		return fmt.Errorf("%w: skill name %q", ErrConflict, sk.Name)
	}
	if err != nil {
		return fmt.Errorf("update agent skill: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAgentSkill removes a skill by id or name.
func (s *Store) DeleteAgentSkill(ctx context.Context, agentID, idOrName string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_skills WHERE agent_id=? AND (id=? OR name=?)`, agentID, idOrName, idOrName)
	if err != nil {
		return fmt.Errorf("delete agent skill: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Agent-type MCP defaults ----

func (s *Store) CreateAgentTypeMCP(ctx context.Context, m *model.AgentTypeMCP) error {
	args, _ := json.Marshal(m.Args)
	env, _ := json.Marshal(m.EnvKeys)
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_type_mcp
		(id,agent_type,name,transport,command,args,url,env_keys,contract,enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.AgentType, m.Name, string(m.Transport), m.Command, string(args), m.URL, string(env),
		m.Contract, m.Enabled, ts(m.CreatedAt), ts(m.UpdatedAt))
	if isUniqueErr(err) {
		return fmt.Errorf("%w: type MCP name %q", ErrConflict, m.Name)
	}
	if err != nil {
		return fmt.Errorf("insert type MCP: %w", err)
	}
	return nil
}

func (s *Store) ListAgentTypeMCP(ctx context.Context, agentType string) ([]*model.AgentTypeMCP, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,agent_type,name,transport,command,args,url,env_keys,contract,enabled,created_at,updated_at
		FROM agent_type_mcp WHERE agent_type=? ORDER BY name`, agentType)
	if err != nil {
		return nil, fmt.Errorf("list type MCP: %w", err)
	}
	defer rows.Close()
	var out []*model.AgentTypeMCP
	for rows.Next() {
		m := &model.AgentTypeMCP{}
		var args, env, ca, ua, tr string
		var enabled int
		if err := rows.Scan(&m.ID, &m.AgentType, &m.Name, &tr, &m.Command, &args, &m.URL, &env,
			&m.Contract, &enabled, &ca, &ua); err != nil {
			return nil, fmt.Errorf("scan type MCP: %w", err)
		}
		m.Transport = model.MCPTransport(tr)
		m.Enabled = enabled != 0
		_ = json.Unmarshal([]byte(args), &m.Args)
		_ = json.Unmarshal([]byte(env), &m.EnvKeys)
		m.CreatedAt, _ = parseTS(ca)
		m.UpdatedAt, _ = parseTS(ua)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAgentTypeMCP(ctx context.Context, m *model.AgentTypeMCP) error {
	args, _ := json.Marshal(m.Args)
	env, _ := json.Marshal(m.EnvKeys)
	res, err := s.db.ExecContext(ctx, `UPDATE agent_type_mcp SET name=?,transport=?,command=?,args=?,url=?,env_keys=?,contract=?,enabled=?,updated_at=?
		WHERE id=? AND agent_type=?`,
		m.Name, string(m.Transport), m.Command, string(args), m.URL, string(env), m.Contract, m.Enabled, ts(m.UpdatedAt), m.ID, m.AgentType)
	if isUniqueErr(err) {
		return fmt.Errorf("%w: type MCP name %q", ErrConflict, m.Name)
	}
	if err != nil {
		return fmt.Errorf("update type MCP: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAgentTypeMCP(ctx context.Context, agentType, idOrName string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_type_mcp WHERE agent_type=? AND (id=? OR name=?)`, agentType, idOrName, idOrName)
	if err != nil {
		return fmt.Errorf("delete type MCP: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Agent-type skill defaults ----

func (s *Store) CreateAgentTypeSkill(ctx context.Context, sk *model.AgentTypeSkill) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_type_skills
		(id,agent_type,name,description,source_path,config,enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		sk.ID, sk.AgentType, sk.Name, sk.Description, sk.SourcePath, sk.Config, sk.Enabled, ts(sk.CreatedAt), ts(sk.UpdatedAt))
	if isUniqueErr(err) {
		return fmt.Errorf("%w: type skill name %q", ErrConflict, sk.Name)
	}
	if err != nil {
		return fmt.Errorf("insert type skill: %w", err)
	}
	return nil
}

func (s *Store) ListAgentTypeSkills(ctx context.Context, agentType string) ([]*model.AgentTypeSkill, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,agent_type,name,description,source_path,config,enabled,created_at,updated_at
		FROM agent_type_skills WHERE agent_type=? ORDER BY name`, agentType)
	if err != nil {
		return nil, fmt.Errorf("list type skills: %w", err)
	}
	defer rows.Close()
	var out []*model.AgentTypeSkill
	for rows.Next() {
		sk := &model.AgentTypeSkill{}
		var enabled int
		var ca, ua string
		if err := rows.Scan(&sk.ID, &sk.AgentType, &sk.Name, &sk.Description, &sk.SourcePath, &sk.Config, &enabled, &ca, &ua); err != nil {
			return nil, fmt.Errorf("scan type skill: %w", err)
		}
		sk.Enabled = enabled != 0
		sk.CreatedAt, _ = parseTS(ca)
		sk.UpdatedAt, _ = parseTS(ua)
		out = append(out, sk)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAgentTypeSkill(ctx context.Context, sk *model.AgentTypeSkill) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agent_type_skills SET name=?,description=?,source_path=?,config=?,enabled=?,updated_at=?
		WHERE id=? AND agent_type=?`,
		sk.Name, sk.Description, sk.SourcePath, sk.Config, sk.Enabled, ts(sk.UpdatedAt), sk.ID, sk.AgentType)
	if isUniqueErr(err) {
		return fmt.Errorf("%w: type skill name %q", ErrConflict, sk.Name)
	}
	if err != nil {
		return fmt.Errorf("update type skill: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAgentTypeSkill(ctx context.Context, agentType, idOrName string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_type_skills WHERE agent_type=? AND (id=? OR name=?)`, agentType, idOrName, idOrName)
	if err != nil {
		return fmt.Errorf("delete type skill: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GraphDocument returns the stored 2D graph document or an empty body.
func (s *Store) GraphDocument(ctx context.Context, id string) (string, error) {
	var body string
	err := s.db.QueryRowContext(ctx,
		`SELECT body FROM graph_documents WHERE id = ?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read graph document: %w", err)
	}
	return body, nil
}

// SaveGraphDocument stores the 2D graph document.
func (s *Store) SaveGraphDocument(ctx context.Context, id, body string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO graph_documents (id, body, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at`,
		id, body, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("save graph document: %w", err)
	}
	return nil
}
