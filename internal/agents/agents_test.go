package agents

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ananta888/dockweave/internal/dockerclient"
	"github.com/ananta888/dockweave/internal/localruntime"
	"github.com/ananta888/dockweave/internal/memory"
	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/persistence"
	"github.com/ananta888/dockweave/internal/workspaces"
)

// fakeMounts implements MountOps with error injection for prune tests.
type fakeMounts struct {
	root           string
	list           []model.MountState
	graceful       map[string]error
	forcedErr      error
	teardownErr    error
	teardownDetach string
	chown          [][2]int
	calls          []string
	added          []string
	addErr         error
	roots          []string
}

func (f *fakeMounts) PrepareAgentTree(id string) error {
	for _, d := range []string{f.AgentDir(id), f.MemoryDir(id), f.WorkspaceTree(id)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}
func (f *fakeMounts) AgentDir(id string) string { return filepath.Join(f.root, "agents", id, "agent") }
func (f *fakeMounts) MemoryDir(id string) string {
	return filepath.Join(f.root, "agents", id, "memory")
}
func (f *fakeMounts) WorkspaceTree(id string) string {
	return filepath.Join(f.root, "agents", id, "workspace")
}
func (f *fakeMounts) MembersRoot(id string) string {
	return filepath.Join(f.root, "agents", id, "members")
}
func (f *fakeMounts) List(string) ([]model.MountState, error) { return f.list, nil }

// Add and AddAllowedRoot complete the workspaces.MountExecutor contract.
func (f *fakeMounts) Add(agentID, source, targetName string, mode model.AccessMode) (string, error) {
	if f.addErr != nil {
		return "", f.addErr
	}
	f.added = append(f.added, agentID+":"+targetName+":"+string(mode))
	return filepath.Join(f.WorkspaceTree(agentID), targetName), nil
}

func (f *fakeMounts) AddAllowedRoot(path string) {
	f.roots = append(f.roots, path)
}

func (f *fakeMounts) TeardownAgentTree(_ string, force bool) ([]string, error) {
	if f.teardownErr != nil {
		return nil, f.teardownErr
	}
	if force && f.teardownDetach != "" {
		return []string{f.teardownDetach}, nil
	}
	return nil, nil
}

func (f *fakeMounts) NotesDir(id string) string {
	return filepath.Join(f.root, "agents", id, "notes")
}

func (f *fakeMounts) ValidateSource(path string) (string, error) {
	if strings.Contains(path, "forbidden") {
		return "", errors.New("path not allowed")
	}
	return path, nil
}

func (f *fakeMounts) ChownAgentTree(_ string, uid, gid int) error {
	f.chown = append(f.chown, [2]int{uid, gid})
	return nil
}

func (f *fakeMounts) ChownMembers(_ string, uid, gid int) error {
	f.chown = append(f.chown, [2]int{uid, gid})
	return nil
}

func (f *fakeMounts) Remove(_ string, targetName string, force bool) error {
	tag := "graceful"
	if force {
		tag = "force"
	}
	f.calls = append(f.calls, targetName+":"+tag)
	if force {
		return f.forcedErr
	}
	return f.graceful[targetName]
}

// fakeDocker implements DockerOps with minimal bookkeeping.
type fakeDocker struct {
	removed []string
	rmErr   error
}

func (f *fakeDocker) EnsureImage(context.Context, string, io.Writer) error { return nil }
func (f *fakeDocker) EnsureNetwork(context.Context, string, bool) (string, error) {
	return "172.31.250.1", nil
}
func (f *fakeDocker) NetworkGateway(context.Context, string) (string, error) {
	return "172.31.250.1", nil
}
func (f *fakeDocker) NetworkInterface(context.Context, string) (string, error) {
	return "br-dockweave", nil
}
func (f *fakeDocker) Create(context.Context, dockerclient.ContainerSpec) (string, error) {
	return "cid", nil
}
func (f *fakeDocker) Start(context.Context, string) error     { return nil }
func (f *fakeDocker) Stop(context.Context, string, int) error { return nil }
func (f *fakeDocker) Remove(_ context.Context, id string, _ bool) error {
	if f.rmErr != nil {
		return f.rmErr
	}
	f.removed = append(f.removed, id)
	return nil
}
func (f *fakeDocker) FindByAgent(context.Context, string) (string, error) { return "cid", nil }
func (f *fakeDocker) State(context.Context, string) (string, error)       { return "exited", nil }
func (f *fakeDocker) ExecOutput(context.Context, string, []string) (string, error) {
	return "", nil
}

func setup(t *testing.T) (*Service, *fakeMounts, *fakeDocker, *persistence.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := persistence.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fm := &fakeMounts{root: dir, graceful: map[string]error{}}
	fd := &fakeDocker{}
	svc := &Service{Store: st, Mounts: fm, Docker: fd}
	return svc, fm, fd, st
}

func mkAgent(t *testing.T, svc *Service, name string) *model.Agent {
	t.Helper()
	a := &model.Agent{
		ID: model.NewID("ag"), Name: name, Type: "custom", Image: "img",
		AgentRO: true, NetworkMode: "bridge", State: model.AgentCreated,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := svc.Store.CreateAgent(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	return a
}

func hasEvent(t *testing.T, st *persistence.Store, typ model.EventType) bool {
	t.Helper()
	evs, err := st.ListEvents(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if e.Type == typ {
			return true
		}
	}
	return false
}

func TestRemovePruneAggregatesErrorsAndKeepsRecord(t *testing.T) {
	svc, fm, _, st := setup(t)
	ctx := context.Background()
	a := mkAgent(t, svc, "a1")
	fm.list = []model.MountState{
		{TargetPath: fm.WorkspaceTree(a.ID) + "/proj-a"},
		{TargetPath: fm.WorkspaceTree(a.ID) + "/proj-b"},
	}
	fm.graceful["proj-a"] = errors.New("busy")
	fm.graceful["proj-b"] = errors.New("busy")

	err := svc.Remove(ctx, a.ID, "test", true, false)
	if err == nil {
		t.Fatal("prune with failing unmounts must return an aggregated error")
	}
	for _, name := range []string{"proj-a", "proj-b"} {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("error must mention %q, got: %v", name, err)
		}
	}
	// No silent MNT_DETACH without force.
	for _, c := range fm.calls {
		if strings.HasSuffix(c, ":force") {
			t.Fatalf("no forced detach allowed without force flag: %v", fm.calls)
		}
	}
	if hasEvent(t, st, model.EventUnmountForced) {
		t.Fatal("no forced-unmount audit event expected")
	}
	// The agent record must still exist: the prune stays retryable.
	if _, err := st.GetAgent(ctx, a.ID); err != nil {
		t.Fatalf("agent record must be kept on failed prune: %v", err)
	}
}

func TestRemovePruneForceDetachesAndAudits(t *testing.T) {
	svc, fm, _, st := setup(t)
	ctx := context.Background()
	a := mkAgent(t, svc, "a1")
	fm.list = []model.MountState{{TargetPath: fm.WorkspaceTree(a.ID) + "/proj"}}
	fm.graceful["proj"] = errors.New("busy")

	if err := svc.Remove(ctx, a.ID, "test", true, true); err != nil {
		t.Fatalf("force prune: %v", err)
	}
	// Graceful first, then exactly one audited force detach.
	if len(fm.calls) != 2 || fm.calls[0] != "proj:graceful" || fm.calls[1] != "proj:force" {
		t.Fatalf("want graceful-then-force, got %v", fm.calls)
	}
	if !hasEvent(t, st, model.EventUnmountForced) {
		t.Fatal("forced detach must be audited")
	}
	if _, err := st.GetAgent(ctx, a.ID); !errors.Is(err, persistence.ErrNotFound) {
		t.Fatalf("agent must be deleted after clean force prune, got %v", err)
	}
}

func TestRemovePruneSuccessDeletesRecord(t *testing.T) {
	svc, fm, fd, st := setup(t)
	ctx := context.Background()
	a := mkAgent(t, svc, "a1")
	fm.list = []model.MountState{{TargetPath: fm.WorkspaceTree(a.ID) + "/proj"}}

	if err := svc.Remove(ctx, a.ID, "test", true, false); err != nil {
		t.Fatalf("clean prune: %v", err)
	}
	if !hasEvent(t, st, model.EventAgentRemoved) {
		t.Fatal("removal must be audited")
	}
	if _, err := st.GetAgent(ctx, a.ID); !errors.Is(err, persistence.ErrNotFound) {
		t.Fatalf("agent must be gone, got %v", err)
	}
	if len(fd.removed) != 1 {
		t.Fatalf("container must be removed, got %v", fd.removed)
	}
}

func TestRemoveWithoutPruneKeepsHostData(t *testing.T) {
	svc, fm, _, st := setup(t)
	ctx := context.Background()
	a := mkAgent(t, svc, "a1")
	fm.list = []model.MountState{{TargetPath: fm.WorkspaceTree(a.ID) + "/proj"}}

	if err := svc.Remove(ctx, a.ID, "test", false, false); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if len(fm.calls) != 0 {
		t.Fatalf("mounts must be untouched without prune, got %v", fm.calls)
	}
	if _, err := st.GetAgent(ctx, a.ID); !errors.Is(err, persistence.ErrNotFound) {
		t.Fatalf("agent must be gone, got %v", err)
	}
}

func TestRemoveAbortsWithoutPruneWhenContainerRemoveFails(t *testing.T) {
	svc, _, fd, st := setup(t)
	ctx := context.Background()
	a := mkAgent(t, svc, "a1")
	fd.rmErr = errors.New("docker down")

	if err := svc.Remove(ctx, a.ID, "test", false, false); err == nil {
		t.Fatal("container removal failure must fail the remove")
	}
	// Record kept: no dangling container without a record.
	if _, err := st.GetAgent(ctx, a.ID); err != nil {
		t.Fatalf("agent record must be kept: %v", err)
	}
}

func TestCreateDefaultsToNonRootIdentity(t *testing.T) {
	svc, fm, _, st := setup(t)
	svc.DefaultUID, svc.DefaultGID = 1000, 1000
	ctx := context.Background()

	a := &model.Agent{Name: "n1", Type: "custom", Image: "img"}
	got, err := svc.Create(ctx, a, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.UID != 1000 || got.GID != 1000 {
		t.Fatalf("identity = %d:%d, want 1000:1000 (non-root default)", got.UID, got.GID)
	}
	if !hasEvent(t, st, model.EventAgentIdentity) {
		t.Fatal("identity defaulting must be audited")
	}
	if len(fm.chown) != 1 || fm.chown[0] != [2]int{1000, 1000} {
		t.Fatalf("host tree must be handed to the container identity, got %v", fm.chown)
	}
}

func TestCreateHonorsExplicitNonRootUID(t *testing.T) {
	svc, _, _, st := setup(t)
	ctx := context.Background()

	a := &model.Agent{Name: "n2", Type: "custom", Image: "img", UID: 42, GID: 42}
	got, err := svc.Create(ctx, a, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.UID != 42 || got.GID != 42 {
		t.Fatalf("identity = %d:%d, want 42:42", got.UID, got.GID)
	}
	if hasEvent(t, st, model.EventAgentIdentity) {
		t.Fatal("explicit non-root identity must not be overridden (no identity event)")
	}
}

func TestCreateRootOnlyWhenAllowedAndAudited(t *testing.T) {
	svc, _, _, st := setup(t)
	ctx := context.Background()

	// Root refused (default): identity is defaulted.
	a := &model.Agent{Name: "n3", Type: "custom", Image: "img"}
	got, err := svc.Create(ctx, a, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.UID == 0 {
		t.Fatal("root container must not be created without AllowRootContainer")
	}

	// Root allowed explicitly: honored and audited.
	svc.AllowRootContainer = true
	b := &model.Agent{Name: "n4", Type: "custom", Image: "img"}
	got, err = svc.Create(ctx, b, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.UID != 0 || got.GID != 0 {
		t.Fatalf("explicit root must be honored when allowed, got %d:%d", got.UID, got.GID)
	}
	evs, err := st.ListEvents(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	var rootAudit bool
	for _, e := range evs {
		if e.Type == model.EventAgentIdentity && strings.Contains(e.Message, "root") {
			rootAudit = true
		}
	}
	if !rootAudit {
		t.Fatal("root container must be audited")
	}
}

// ---- memory identity lifecycle (review-009) ----

func setupWithMemory(t *testing.T) (*Service, *fakeMounts, *fakeDocker, *persistence.Store, *memory.Manager) {
	t.Helper()
	svc, fm, fd, st := setup(t)
	mm, err := memory.New(fm.root, func(memID string) string {
		return filepath.Join(fm.root, "memories", memID)
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.Memory = mm
	// Use the effective identity so chown-to-self works unprivileged
	// (CI runners do not run as uid 1000).
	svc.DefaultUID, svc.DefaultGID = os.Getuid(), os.Getgid()
	return svc, fm, fd, st, mm
}

func TestCreateBindsDedicatedMemory(t *testing.T) {
	svc, _, _, st, mm := setupWithMemory(t)
	ctx := context.Background()
	a := &model.Agent{Name: "m1", Type: "custom", Image: "img"}
	if _, err := svc.Create(ctx, a, "test"); err != nil {
		t.Fatal(err)
	}
	mem, err := st.GetMemoryByAgent(ctx, a.ID)
	if err != nil {
		t.Fatalf("agent must own a memory identity: %v", err)
	}
	if _, err := os.Stat(mm.Path(mem.ID)); err != nil {
		t.Fatalf("memory store dir missing: %v", err)
	}
}

func TestMemoryAttachDetachAndSingleWriter(t *testing.T) {
	svc, _, _, st, mm := setupWithMemory(t)
	ctx := context.Background()

	a := &model.Agent{Name: "ma", Type: "custom", Image: "img"}
	b := &model.Agent{Name: "mb", Type: "custom", Image: "img"}
	for _, x := range []*model.Agent{a, b} {
		if _, err := svc.Create(ctx, x, "test"); err != nil {
			t.Fatal(err)
		}
	}
	memA, err := st.GetMemoryByAgent(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	memB, err := st.GetMemoryByAgent(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Second writer on memA must be rejected while a owns it.
	if _, err := svc.AttachMemory(ctx, b.Name, memA.ID, "test"); !errors.Is(err, ErrMemoryInUse) {
		t.Fatalf("second writer must be rejected, got %v", err)
	}
	// An agent cannot hold two memories at once.
	if _, err := svc.AttachMemory(ctx, a.Name, memB.ID, "test"); !errors.Is(err, ErrMemoryInUse) {
		t.Fatalf("second memory per agent must be rejected, got %v", err)
	}
	// Running agent: attach/detach refused (fake: not running -> ok below).
	// Detach keeps the data on disk.
	if err := os.WriteFile(filepath.Join(mm.Path(memA.ID), "notes.md"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	det, err := svc.DetachMemory(ctx, a.Name, "test")
	if err != nil {
		t.Fatal(err)
	}
	if det.ID != memA.ID || det.OwnerAgentID != "" {
		t.Fatalf("detach result wrong: %+v", det)
	}
	if b, _ := os.ReadFile(filepath.Join(mm.Path(memA.ID), "notes.md")); string(b) != "keep me" {
		t.Fatal("detach must not touch the data")
	}

	// Replacement agent: free b's default memory, then attach memA.
	if _, err := svc.DetachMemory(ctx, b.Name, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.AttachMemory(ctx, b.Name, memA.ID, "test")
	if err != nil {
		t.Fatalf("attach to replacement agent: %v", err)
	}
	if got.OwnerAgentID != b.ID {
		t.Fatalf("owner after attach: %+v", got)
	}
	// Data survived the migration.
	if bb, _ := os.ReadFile(filepath.Join(mm.Path(memA.ID), "notes.md")); string(bb) != "keep me" {
		t.Fatal("migration must not lose data")
	}
	// Audit trail covers attach and detach.
	if !hasEvent(t, st, model.EventMemoryAttached) || !hasEvent(t, st, model.EventMemoryDetached) {
		t.Fatal("attach/detach must be audited")
	}
	// The detached memB is free for reuse.
	if _, err := svc.AttachMemory(ctx, a.Name, memB.ID, "test"); err != nil {
		t.Fatalf("rebind freed memory: %v", err)
	}
}

func TestEnsureMemoryIdentitiesMigratesLegacyDirs(t *testing.T) {
	svc, fm, _, st, mm := setupWithMemory(t)
	ctx := context.Background()
	a := &model.Agent{ID: model.NewID("ag"), Name: "legacy", Type: "custom", Image: "img"}
	if err := st.CreateAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	// Legacy layout: agents/<id>/memory with data, no memory record.
	legacy := fm.MemoryDir(a.ID)
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "db.sqlite"), []byte("legacy data"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := svc.EnsureMemoryIdentities(ctx); err != nil {
		t.Fatal(err)
	}
	mem, err := st.GetMemoryByAgent(ctx, a.ID)
	if err != nil {
		t.Fatalf("identity not created: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(mm.Path(mem.ID), "db.sqlite"))
	if err != nil || string(got) != "legacy data" {
		t.Fatalf("legacy data not migrated: %q %v", got, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("legacy dir should have been moved away")
	}
	// Idempotent: second run changes nothing.
	if err := svc.EnsureMemoryIdentities(ctx); err != nil {
		t.Fatal(err)
	}
	list, _ := st.ListMemories(ctx)
	if len(list) != 1 {
		t.Fatalf("expected exactly one memory identity, got %d", len(list))
	}
}

func TestRemoveRevokesGrantsAndDetachesMemory(t *testing.T) {
	svc, fm, _, st, mm := setupWithMemory(t)
	ctx := context.Background()
	// The real workspace service revokes grants during removal.
	ws := &workspaces.Service{Store: st, Mounts: fm}
	svc.Grants = ws

	dir := t.TempDir()
	w, err := ws.Register(ctx, "proj", dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	a := &model.Agent{Name: "rm1", Type: "custom", Image: "img"}
	if _, err := svc.Create(ctx, a, "test"); err != nil {
		t.Fatal(err)
	}
	g, err := ws.Grant(ctx, w.Name, a.ID, model.ModeRW, false, 0, "test")
	if err != nil {
		t.Fatal(err)
	}
	mem, err := st.GetMemoryByAgent(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mm.Path(mem.ID), "keep.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Without the fix this failed with a FOREIGN KEY constraint error.
	if err := svc.Remove(ctx, a.ID, "test", false, false); err != nil {
		t.Fatalf("remove agent with active grant: %v", err)
	}

	if _, err := st.GetAgent(ctx, a.ID); !errors.Is(err, persistence.ErrNotFound) {
		t.Fatalf("agent record must be gone, got %v", err)
	}
	gs, err := st.ListGrants(ctx, w.ID, "", true)
	if err != nil || len(gs) != 0 {
		t.Fatalf("grant rows must be purged, got %v (%v)", gs, err)
	}
	got, err := st.GetMemory(ctx, mem.ID)
	if err != nil {
		t.Fatalf("memory identity must survive (no prune): %v", err)
	}
	if got.OwnerAgentID != "" {
		t.Fatalf("memory must be detached, owner=%q", got.OwnerAgentID)
	}
	if b, _ := os.ReadFile(filepath.Join(mm.Path(mem.ID), "keep.txt")); string(b) != "data" {
		t.Fatal("memory data must survive without prune")
	}
	// The unmount happened through the revoker.
	if len(fm.calls) == 0 {
		t.Fatal("grant revocation must unmount")
	}
	_ = g
}

func TestRemovePruneDeletesMemoryStore(t *testing.T) {
	svc, fm, _, st, mm := setupWithMemory(t)
	ctx := context.Background()
	ws := &workspaces.Service{Store: st, Mounts: fm}
	svc.Grants = ws

	a := &model.Agent{Name: "rm2", Type: "custom", Image: "img"}
	if _, err := svc.Create(ctx, a, "test"); err != nil {
		t.Fatal(err)
	}
	mem, err := st.GetMemoryByAgent(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}

	if err := svc.Remove(ctx, a.ID, "test", true, false); err != nil {
		t.Fatalf("prune remove: %v", err)
	}
	if _, err := st.GetMemory(ctx, mem.ID); !errors.Is(err, persistence.ErrNotFound) {
		t.Fatalf("prune must delete the memory identity, got %v", err)
	}
	if _, err := os.Stat(mm.Path(mem.ID)); !os.IsNotExist(err) {
		t.Fatal("prune must delete the memory store directory")
	}
}

func TestAgentPathsFolderAssignments(t *testing.T) {
	svc, fm, _, st, mm := setupWithMemory(t)
	ctx := context.Background()
	a := &model.Agent{Name: "paths1", Type: "custom", Image: "img"}
	if _, err := svc.Create(ctx, a, "test"); err != nil {
		t.Fatal(err)
	}
	svc.KnowledgeDir = "/var/lib/dockweave/knowledge"
	p, err := svc.AgentPaths(ctx, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if p.AgentDir != fm.AgentDir(a.ID) || p.WorkspaceDir != fm.WorkspaceTree(a.ID) {
		t.Fatalf("agent/workspace dirs wrong: %+v", p)
	}
	if p.KnowledgeDir != "/var/lib/dockweave/knowledge" {
		t.Fatalf("knowledge dir wrong: %+v", p)
	}
	if p.NotesDir != fm.NotesDir(a.ID) || p.NotesDirCustom {
		t.Fatalf("notes dir wrong: %+v", p)
	}
	mem, err := st.GetMemoryByAgent(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.MemoryID != mem.ID || p.MemoryDir != mm.Path(mem.ID) {
		t.Fatalf("memory assignment wrong: %+v (want %s at %s)", p, mem.ID, mm.Path(mem.ID))
	}
}

func TestSetNotesDir(t *testing.T) {
	svc, fm, _, _, _ := setupWithMemory(t)
	ctx := context.Background()
	a := &model.Agent{Name: "notes1", Type: "custom", Image: "img"}
	if _, err := svc.Create(ctx, a, "test"); err != nil {
		t.Fatal(err)
	}
	// Custom folder wins over the default tree directory.
	if _, err := svc.SetNotesDir(ctx, a.Name, "/home/krusty/meine-notizen", "test"); err != nil {
		t.Fatal(err)
	}
	p, err := svc.AgentPaths(ctx, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if p.NotesDir != "/home/krusty/meine-notizen" || !p.NotesDirCustom {
		t.Fatalf("custom notes dir not applied: %+v", p)
	}
	// Empty path restores the default.
	if _, err := svc.SetNotesDir(ctx, a.Name, "", "test"); err != nil {
		t.Fatal(err)
	}
	p, _ = svc.AgentPaths(ctx, a.Name)
	if p.NotesDir != fm.NotesDir(a.ID) || p.NotesDirCustom {
		t.Fatalf("default notes dir not restored: %+v", p)
	}
	// The path is validated like every registered folder.
	if _, err := svc.SetNotesDir(ctx, a.Name, "/home/krusty/forbidden", "test"); err == nil {
		t.Fatal("invalid notes path must be rejected")
	}
}

func TestApplyNetworkProfile(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		profile  model.NetworkProfile
		wantMode string
		wantEnv  bool
		wantErr  bool
	}{
		{model.NetProfileOffline, "none", false, false},
		{model.NetProfileBrokerOnly, dockerclient.NetworkBrokerOnly, true, false},
		{model.NetProfileRestricted, "", false, true},
		{"", "bridge", false, false},
		{model.NetProfileLegacy, "bridge", false, false},
	}
	for _, tc := range cases {
		svc, _, _, _ := setup(t)
		a := &model.Agent{NetworkMode: "bridge", NetworkProfile: tc.profile}
		err := svc.applyNetworkProfile(ctx, a)
		if tc.wantErr {
			if err == nil {
				t.Errorf("profile %q: expected error", tc.profile)
			}
			continue
		}
		if err != nil {
			t.Errorf("profile %q: %v", tc.profile, err)
			continue
		}
		if a.NetworkMode != tc.wantMode {
			t.Errorf("profile %q: mode = %q, want %q", tc.profile, a.NetworkMode, tc.wantMode)
		}
		found := false
		for _, e := range a.Env {
			if strings.HasPrefix(e, "DOCKWEAVE_BROKER_BASE_URL=") {
				found = true
			}
		}
		if found != tc.wantEnv {
			t.Errorf("profile %q: broker env = %v, want %v", tc.profile, found, tc.wantEnv)
		}
	}
}

func TestSetNetworkProfileRejectsUnknown(t *testing.T) {
	svc, _, _, _ := setup(t)
	a := mkAgent(t, svc, "netprofile")
	if _, err := svc.SetNetworkProfile(context.Background(), a.ID, "internet-everywhere", "test"); err == nil {
		t.Fatal("unknown profile accepted")
	}
	got, err := svc.SetNetworkProfile(context.Background(), a.ID, "offline", "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.NetworkProfile != model.NetProfileOffline {
		t.Fatalf("profile = %q", got.NetworkProfile)
	}
	st, err := svc.EgressStatus(context.Background(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Enforced || st.Network != "none" {
		t.Fatalf("egress status = %+v", st)
	}
}

func TestRuntimeCommand(t *testing.T) {
	base := func(rt model.RuntimeType, cmd []string) *model.Agent {
		return &model.Agent{Type: "codex", Runtime: rt, Command: cmd}
	}
	// docker: command unchanged
	if got := runtimeCommand(base(model.RuntimeDocker, []string{"codex", "run"})); len(got) != 2 || got[0] != "codex" {
		t.Fatalf("docker runtime must keep the command verbatim, got %v", got)
	}
	// empty runtime = docker = unchanged
	if got := runtimeCommand(base("", []string{"codex"})); len(got) != 1 || got[0] != "codex" {
		t.Fatalf("empty runtime must keep the command verbatim, got %v", got)
	}
	// herdr: entrypoint script owns the terminal, harness travels via env
	got := runtimeCommand(base(model.RuntimeHerdr, []string{"codex", "run"}))
	if len(got) != 1 || got[0] != "/usr/local/bin/dockweave-herdr" {
		t.Fatalf("herdr runtime = %v, want the herdr entrypoint", got)
	}
	// paperclip: command unchanged (heartbeat mode), marked via applyRuntime
	if got := runtimeCommand(base(model.RuntimePaperclip, []string{"codex", "run"})); len(got) != 2 || got[0] != "codex" {
		t.Fatalf("paperclip runtime must keep the command verbatim, got %v", got)
	}
}

func TestApplyRuntime(t *testing.T) {
	// herdr: entrypoint command + harness kind/name/args as env
	a := &model.Agent{Name: "demo", Type: "codex", Runtime: model.RuntimeHerdr, Command: []string{"codex", "run"}}
	(&Service{}).applyRuntime(a)
	if len(a.Command) != 1 || a.Command[0] != "/usr/local/bin/dockweave-herdr" {
		t.Fatalf("herdr command = %v", a.Command)
	}
	if !envHas(a.Env, "DOCKWEAVE_HARNESS_KIND=codex") || !envHas(a.Env, "DOCKWEAVE_HARNESS_NAME=demo") ||
		!envHas(a.Env, "DOCKWEAVE_HARNESS_ARGS=codex run") {
		t.Fatalf("herdr env missing harness markers: %v", a.Env)
	}

	// paperclip: command unchanged + runtime marker
	b := &model.Agent{Type: "codex", Runtime: model.RuntimePaperclip, Command: []string{"codex", "run"}}
	(&Service{}).applyRuntime(b)
	if len(b.Command) != 2 || b.Command[0] != "codex" {
		t.Fatalf("paperclip command = %v", b.Command)
	}
	if !envHas(b.Env, "DOCKWEAVE_RUNTIME=paperclip") {
		t.Fatalf("paperclip env missing marker: %v", b.Env)
	}
}

func envHas(env []string, want string) bool {
	for _, e := range env {
		if e == want {
			return true
		}
	}
	return false
}

func TestRuntimeRoundTrip(t *testing.T) {
	_, _, _, st := setup(t)
	ctx := context.Background()
	a := &model.Agent{
		ID: model.NewID("ag"), Name: "rt", Type: "codex", Image: "img",
		AgentRO: true, NetworkMode: "bridge", State: model.AgentCreated,
		Runtime: model.RuntimeHerdr, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := st.CreateAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetAgent(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Runtime != model.RuntimeHerdr {
		t.Fatalf("runtime = %q, want herdr", got.Runtime)
	}
	got.Runtime = model.RuntimePaperclip
	if err := st.UpdateAgentConfig(ctx, got); err != nil {
		t.Fatal(err)
	}
	got2, err := st.GetAgent(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Runtime != model.RuntimePaperclip {
		t.Fatalf("runtime = %q, want paperclip", got2.Runtime)
	}
}

func TestAppendDefaultEnv(t *testing.T) {
	env := appendDefaultEnv(nil, "TERM", "xterm-256color")
	if len(env) != 1 || env[0] != "TERM=xterm-256color" {
		t.Fatalf("env = %v", env)
	}
	env = appendDefaultEnv([]string{"TERM=screen-256color"}, "TERM", "xterm-256color")
	if len(env) != 1 || env[0] != "TERM=screen-256color" {
		t.Fatalf("override not preserved: %v", env)
	}
}

func TestPrepareMembersCreatesDirsAndLauncher(t *testing.T) {
	svc, fm, _, _ := setup(t)
	a := &model.Agent{
		ID: model.NewID("ag"), Name: "pod", Image: "img", UID: 1000, GID: 1000,
		Members: []model.AgentMember{
			{Name: "claude", Type: "claude", Command: []string{"claude", "--flag"}},
			{Name: "codex", Type: "codex", Command: []string{"sh", "-c", "echo 'hi'"}, Env: []string{"FOO=bar"}},
		},
	}
	mounts, script, err := svc.prepareMembers(a, "/workspace")
	if err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 2 || mounts[0].Name != "claude" || mounts[1].Name != "codex" {
		t.Fatalf("mounts = %+v", mounts)
	}
	for _, d := range []string{
		filepath.Join(fm.MembersRoot(a.ID), "claude", "agent"),
		filepath.Join(fm.MembersRoot(a.ID), "claude", "memory"),
		filepath.Join(fm.MembersRoot(a.ID), "codex", "memory"),
	} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("member dir %s missing: %v", d, err)
		}
	}
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	body := string(b)
	for _, want := range []string{
		"export HOME='/members/claude/memory'",
		"export HOME='/members/codex/memory'",
		"export FOO='bar'",
		"exec 'claude' '--flag'",
		"exec 'sh' '-c' 'echo '\\''hi'\\'''",
		"wait",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("launcher missing %q:\n%s", want, body)
		}
	}
}

func TestCreateLocalAgentAllocatesIdentityAndLayout(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("local layout chowns to the reserved uid; requires root")
	}
	svc, fm, _, _ := setup(t)
	ids, err := localruntime.OpenIDAllocator(filepath.Join(fm.root, "ids.json"), 200000, 200010)
	if err != nil {
		t.Fatal(err)
	}
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalIDs = ids

	a := &model.Agent{Name: "loc", Type: "custom", Image: "img", Backend: model.BackendLocal}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if created.UID < 200000 || created.UID > 200010 {
		t.Fatalf("uid = %d, outside reserved range", created.UID)
	}
	alloc, ok := ids.Lookup(created.ID)
	if !ok || alloc.UID != created.UID {
		t.Fatalf("allocator lookup = %+v, %v", alloc, ok)
	}
	layout := localruntime.NewLayout(svc.LocalRoot, created.ID)
	if _, err := os.Stat(layout.Memory); err != nil {
		t.Fatalf("local layout missing: %v", err)
	}
}

func TestCreateLocalAgentFailsClosedWhenDisabled(t *testing.T) {
	svc, _, _, _ := setup(t)
	a := &model.Agent{Name: "loc2", Type: "custom", Image: "img", Backend: model.BackendLocal}
	if _, err := svc.Create(context.Background(), a, "tester"); err == nil {
		t.Fatal("local agent created with backend disabled")
	}
}

func TestLocalAgentRootlessStartStop(t *testing.T) {
	if !localruntime.Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "dockweave-local-init")
	build := exec.Command(goBin, "build", "-o", bin, "github.com/ananta888/dockweave/cmd/dockweave-local-init")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build local-init: %v\n%s", err, out)
	}

	svc, fm, _, _ := setup(t)
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalHelperPath = bin
	svc.LocalRequireCgroup = false
	svc.LocalCgroupRoot = ""

	a := &model.Agent{
		Name: "loc-rootless", Type: "custom", Image: "img",
		Backend: model.BackendLocal,
		Local:   model.LocalSpec{Isolation: "rootless"},
		Command: []string{"sh", "-c", "echo local-started; sleep 5"},
	}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	started, err := svc.Start(context.Background(), created.ID, "tester")
	if err != nil {
		t.Fatalf("start local agent: %v", err)
	}
	if started.State != model.AgentRunning || localPID(started.ContainerID) <= 0 {
		t.Fatalf("unexpected local state: %+v", started)
	}
	logPath := localruntime.NewLayout(svc.LocalRoot, created.ID).LogPath()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(logPath); err == nil && strings.Contains(string(b), "local-started") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if b, err := os.ReadFile(logPath); err != nil || !strings.Contains(string(b), "local-started") {
		t.Fatalf("local log missing output: %v %q", err, b)
	}
	if err := svc.Stop(context.Background(), created.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AgentStopped {
		t.Fatalf("state after stop = %s", got.State)
	}
	evs, err := svc.Store.ListEvents(context.Background(), 200)
	if err != nil {
		t.Fatal(err)
	}
	var startedEvent, stoppedEvent bool
	for _, e := range evs {
		if e.AgentID != created.ID {
			continue
		}
		if e.Type == model.EventAgentStarted {
			startedEvent = true
			if e.Backend != "local" || e.Isolation != "rootless" {
				t.Fatalf("audit metadata = backend %q isolation %q", e.Backend, e.Isolation)
			}
		}
		if e.Type == model.EventAgentStopped {
			stoppedEvent = true
		}
	}
	if !startedEvent || !stoppedEvent {
		t.Fatalf("local audit events missing (started=%v stopped=%v)", startedEvent, stoppedEvent)
	}
}

func TestLocalAgentMembersRootless(t *testing.T) {
	if !localruntime.Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "dockweave-local-init")
	if out, err := exec.Command(goBin, "build", "-o", bin, "github.com/ananta888/dockweave/cmd/dockweave-local-init").CombinedOutput(); err != nil {
		t.Fatalf("build local-init: %v\n%s", err, out)
	}
	svc, fm, _, _ := setup(t)
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalHelperPath = bin
	svc.LocalRequireCgroup = false

	a := &model.Agent{
		Name: "loc-members", Type: "custom", Image: "img",
		Backend: model.BackendLocal,
		Local:   model.LocalSpec{Isolation: "rootless"},
		Command: []string{"sh", "-c", `echo primary > "$HOME/who"; echo primary >> shared.txt`},
		Members: []model.AgentMember{
			{Name: "alpha", Command: []string{"sh", "-c", `echo alpha > "$HOME/who"; echo alpha >> shared.txt`}},
			{Name: "beta", Command: []string{"sh", "-c", `echo beta > "$HOME/who"; echo beta >> shared.txt`}},
		},
	}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(context.Background(), created.ID, "tester"); err != nil {
		t.Fatalf("start: %v", err)
	}
	ws := svc.Mounts.WorkspaceTree(created.ID)
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(ws, "shared.txt")); err == nil && strings.Contains(string(b), "beta") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	b, err := os.ReadFile(filepath.Join(ws, "shared.txt"))
	if err != nil || !strings.Contains(string(b), "primary") || !strings.Contains(string(b), "alpha") || !strings.Contains(string(b), "beta") {
		t.Fatalf("member output = %q, %v", b, err)
	}
	layout := localruntime.NewLayout(svc.LocalRoot, created.ID)
	for _, home := range []string{layout.Memory, filepath.Join(layout.Memory, "members", "alpha"), filepath.Join(layout.Memory, "members", "beta")} {
		if _, err := os.Stat(filepath.Join(home, "who")); err != nil {
			t.Fatalf("home %s missing who: %v", home, err)
		}
	}
	if err := svc.Stop(context.Background(), created.ID, "tester"); err != nil {
		t.Fatal(err)
	}
}

func TestLocalAgentOfflineNetwork(t *testing.T) {
	if !localruntime.Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "dockweave-local-init")
	if out, err := exec.Command(goBin, "build", "-o", bin, "github.com/ananta888/dockweave/cmd/dockweave-local-init").CombinedOutput(); err != nil {
		t.Fatalf("build local-init: %v\n%s", err, out)
	}
	svc, fm, _, _ := setup(t)
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalHelperPath = bin
	svc.LocalRequireCgroup = false

	a := &model.Agent{
		Name: "loc-offline", Type: "custom", Image: "img",
		Backend:        model.BackendLocal,
		Local:          model.LocalSpec{Isolation: "rootless"},
		NetworkProfile: model.NetProfileOffline,
		Command:        []string{"sh", "-c", `cat /proc/net/dev; echo ROUTES; cat /proc/net/route; python3 -c 'import socket; s=socket.socket(); s.settimeout(2); r=s.connect_ex(("1.1.1.1",443)); print("connected" if r==0 else "blocked")' || true; python3 -c 'import socket; s=socket.socket(); s.settimeout(2); print("imds", s.connect_ex(("169.254.169.254",80)))' || true; python3 -c 'import socket; s=socket.socket(socket.AF_INET6); s.settimeout(2); print("v6", s.connect_ex(("2606:4700:4700::1111",443,0,0)))' || true; python3 -c 'import socket; socket.getaddrinfo("example.com",443); print("dns-ok")' || true; sleep 3`},
	}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(context.Background(), created.ID, "tester"); err != nil {
		t.Fatalf("start: %v", err)
	}
	logPath := localruntime.NewLayout(svc.LocalRoot, created.ID).LogPath()
	deadline := time.Now().Add(5 * time.Second)
	var out string
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(logPath); err == nil && strings.Contains(string(b), "blocked") {
			out = string(b)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if out == "" {
		if b, err := os.ReadFile(logPath); err == nil {
			out = string(b)
		}
	}
	if !strings.Contains(out, "lo:") {
		t.Fatalf("loopback missing in netns: %q", out)
	}
	if strings.Contains(out, "eth0") {
		t.Fatalf("host interface leaked into netns: %q", out)
	}
	if strings.Contains(out, "00000000") {
		t.Fatalf("default route leaked into netns: %q", out)
	}
	if !strings.Contains(out, "blocked") || strings.Contains(out, "connected") {
		t.Fatalf("external egress not blocked: %q", out)
	}
	for _, leak := range []string{"imds 0", "v6 0", "dns-ok"} {
		if strings.Contains(out, leak) {
			t.Fatalf("egress leak %q: %s", leak, out)
		}
	}
	if err := svc.Stop(context.Background(), created.ID, "tester"); err != nil {
		t.Fatal(err)
	}
}

func TestLocalMetricsReadsCgroupFiles(t *testing.T) {
	svc, fm, _, _ := setup(t)
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalRequireCgroup = false
	a := &model.Agent{Name: "loc-metrics", Type: "custom", Image: "img", Backend: model.BackendLocal, Local: model.LocalSpec{Isolation: "rootless"}}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	cgRoot := filepath.Join(fm.root, "cgroups")
	dir := filepath.Join(cgRoot, created.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "cpu.stat"), []byte("usage_usec 99\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "memory.current"), []byte("1234\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "pids.current"), []byte("2\n"), 0o644)
	svc.LocalCgroupRoot = cgRoot
	m, err := svc.LocalMetrics(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.CPUUsageUsec != 99 || m.MemoryBytes != 1234 || m.PIDs != 2 {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestStartLocalPTY(t *testing.T) {
	if !localruntime.Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "dockweave-local-init")
	if out, err := exec.Command(goBin, "build", "-o", bin, "github.com/ananta888/dockweave/cmd/dockweave-local-init").CombinedOutput(); err != nil {
		t.Fatalf("build local-init: %v\n%s", err, out)
	}
	svc, fm, _, _ := setup(t)
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalHelperPath = bin
	svc.LocalRequireCgroup = false
	a := &model.Agent{Name: "loc-pty", Type: "custom", Image: "img", Backend: model.BackendLocal, Local: model.LocalSpec{Isolation: "rootless"}}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	stream, _, err := svc.StartLocalPTY(context.Background(), created.ID, []string{"sh", "-c", "echo pty-agent"}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	out := make(chan string, 1)
	go func() {
		buf := make([]byte, 1024)
		var sb strings.Builder
		for {
			n, err := stream.Read(buf)
			if n > 0 {
				sb.Write(buf[:n])
				if strings.Contains(sb.String(), "pty-agent") {
					out <- sb.String()
					return
				}
			}
			if err != nil {
				out <- sb.String()
				return
			}
		}
	}()
	select {
	case s := <-out:
		if !strings.Contains(s, "pty-agent") {
			t.Fatalf("pty output = %q", s)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("pty timeout")
	}
}

func TestPromptLocalClaudeTranscript(t *testing.T) {
	if !localruntime.Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "dockweave-local-init")
	if out, err := exec.Command(goBin, "build", "-o", bin, "github.com/ananta888/dockweave/cmd/dockweave-local-init").CombinedOutput(); err != nil {
		t.Fatalf("build local-init: %v\n%s", err, out)
	}
	svc, fm, _, _ := setup(t)
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalHelperPath = bin
	svc.LocalRequireCgroup = false
	script := `echo start; mkdir -p "$HOME/.claude/projects/p" && echo mkdir-ok; read x; echo prompt-got; printf '%s\n' '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"local-answer"}]}}' > "$HOME/.claude/projects/p/s.jsonl" && echo wrote; sleep 3`
	a := &model.Agent{
		Name: "loc-native", Type: "claude", Image: "img",
		Backend: model.BackendLocal, Local: model.LocalSpec{Isolation: "rootless"},
		Command: []string{"sh", "-c", script},
	}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(context.Background(), created.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	defer svc.Stop(context.Background(), created.ID, "tester")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := svc.PromptLocal(ctx, created.ID, "hello")
	if err != nil {
		layout := localruntime.NewLayout(svc.LocalRoot, created.ID)
		logPath := layout.LogPath()
		b, _ := os.ReadFile(logPath)
		tp, _ := newestFileLines(filepath.Join(layout.Memory, ".claude", "projects"), ".jsonl")
		tb, _ := os.ReadFile(tp)
		t.Fatalf("PromptLocal: %v\nlog:\n%s\ntranscript=%s text=%q", err, b, tp, claudeText(string(tb)))
	}
	if out != "local-answer" {
		t.Fatalf("answer = %q", out)
	}
}

func TestPromptLocalCodexRollout(t *testing.T) {
	if !localruntime.Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain unavailable")
	}
	bin := filepath.Join(t.TempDir(), "dockweave-local-init")
	if out, err := exec.Command(goBin, "build", "-o", bin, "github.com/ananta888/dockweave/cmd/dockweave-local-init").CombinedOutput(); err != nil {
		t.Fatalf("build local-init: %v\n%s", err, out)
	}
	svc, fm, _, _ := setup(t)
	svc.LocalEnabled = true
	svc.LocalRoot = filepath.Join(fm.root, "local")
	svc.LocalHelperPath = bin
	svc.LocalRequireCgroup = false
	script := `mkdir -p "$HOME/.codex/sessions/a/b/c"; read x; printf '%s\n' '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"codex-answer"}}' > "$HOME/.codex/sessions/a/b/c/rollout.jsonl"; sleep 3`
	a := &model.Agent{Name: "loc-codex", Type: "codex", Image: "img", Backend: model.BackendLocal, Local: model.LocalSpec{Isolation: "rootless"}, Command: []string{"sh", "-c", script}}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(context.Background(), created.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	defer svc.Stop(context.Background(), created.ID, "tester")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := svc.PromptLocal(ctx, created.ID, "hello")
	if err != nil {
		t.Fatalf("PromptLocal: %v", err)
	}
	if out != "codex-answer" {
		t.Fatalf("answer = %q", out)
	}
}

func TestPromptLocalOpenCodeAPI(t *testing.T) {
	svc, _, _, _ := setup(t)
	shortRoot, err := os.MkdirTemp("", "dwoc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortRoot) })
	svc.LocalEnabled = true
	svc.LocalRoot = shortRoot
	a := &model.Agent{Name: "loc-opencode", Type: "opencode", Image: "img", Backend: model.BackendLocal, Local: model.LocalSpec{Isolation: "rootless"}}
	created, err := svc.Create(context.Background(), a, "tester")
	if err != nil {
		t.Fatal(err)
	}
	layout := localruntime.NewLayout(svc.LocalRoot, created.ID)
	if err := os.MkdirAll(filepath.Join(layout.Memory, ".local", "state", "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(layout.Memory, ".dockweave"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(layout.Memory, ".local", "state", "opencode", "service.json"),
		[]byte(`{"url":"http://127.0.0.1:4096","password":"pw"}`), 0o644)
	_ = os.WriteFile(filepath.Join(layout.Memory, ".dockweave", "opencode-session"), []byte("s1"), 0o644)
	sock := filepath.Join(layout.Memory, ".dockweave", "opencode.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/session/s1/prompt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"time":{"created":100}}}`))
	})
	mux.HandleFunc("/api/session/s1", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"time":{"idle":200}}}`))
	})
	mux.HandleFunc("/api/session/s1/message", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"type":"assistant","time":{"created":150},"content":[{"type":"text","text":"opencode-answer"}]}]}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := svc.PromptLocal(ctx, created.ID, "hello")
	if err != nil {
		t.Fatalf("PromptLocal: %v", err)
	}
	if out != "opencode-answer" {
		t.Fatalf("answer = %q", out)
	}
}
