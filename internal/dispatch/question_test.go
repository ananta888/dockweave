package dispatch

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/ananta888/dockweave/internal/ticketing"
)

// fakeQDriver implements Driver + QuestionDriver + Answerer, popping queued
// results so a test can script a question -> answer sequence.
type fakeQDriver struct {
	mu       sync.Mutex
	prompts  []string
	results  []*Result // PromptResult pops from the front
	answers  []*Result // Answer pops from the front
	answered []string
}

func (f *fakeQDriver) Prompt(ctx context.Context, _, _, p string) (string, error) {
	r, err := f.PromptResult(ctx, "", "", p)
	if err != nil {
		return "", err
	}
	return r.Text, nil
}

func (f *fakeQDriver) PromptResult(_ context.Context, _, _, p string) (*Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, p)
	if len(f.results) == 0 {
		return &Result{Text: "STATUS: DONE"}, nil
	}
	r := f.results[0]
	f.results = f.results[1:]
	return r, nil
}

func (f *fakeQDriver) Answer(_ context.Context, _, _, answer string) (*Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answered = append(f.answered, answer)
	if len(f.answers) == 0 {
		return &Result{Text: "STATUS: DONE"}, nil
	}
	r := f.answers[0]
	f.answers = f.answers[1:]
	return r, nil
}

func TestQuestionSurfacedThenAnswerResumes(t *testing.T) {
	r := newRig(t)
	drv := &fakeQDriver{
		results: []*Result{{Question: &Question{Text: "brauche Entscheidung", Options: []string{"a", "b"}, Resume: "tok"}}},
		answers: []*Result{{Text: "erledigt\nSTATUS: DONE"}},
	}
	r.d.Driver = drv
	tk := r.ticket(t, agentTicket("Fix", "beta"))

	out := r.run(t, "beta")
	if out.Kind != OutcomeQuestion {
		t.Fatalf("first run = %+v, want OutcomeQuestion", out)
	}
	if cs := r.comments(t, tk.Ref.ID); len(cs) != 1 || !strings.Contains(cs[0], "brauche Entscheidung") || !strings.Contains(cs[0], answerPrefix) {
		t.Fatalf("question comment = %q", cs)
	}
	pq, err := r.d.loadPendingQuestion(context.Background(), IssueKey(tk.Ref))
	if err != nil || pq == nil || pq.Resume != "tok" {
		t.Fatalf("pending question = %+v, err = %v", pq, err)
	}
	if got := r.get(t, tk.Ref.ID); got.Status != ticketing.StatusInProgress || got.CheckedOutBy != "beta" {
		t.Fatalf("after question, ticket = %+v", got)
	}

	// No answer yet: the ticket is picked up again but no turn runs.
	if out := r.run(t, "beta"); out.Kind != OutcomeQuestion {
		t.Fatalf("second run = %+v, want OutcomeQuestion", out)
	}
	if len(drv.prompts) != 1 {
		t.Fatalf("agent re-driven while unanswered: %d prompts", len(drv.prompts))
	}

	// A human answers; the next heartbeat resumes the turn.
	if _, err := r.p.Threads().AddComment(context.Background(), tk.Ref.ID, "ANTWORT: mach so", human); err != nil {
		t.Fatal(err)
	}
	out = r.run(t, "beta")
	if out.Kind != OutcomeRan || out.Status != ticketing.StatusDone {
		t.Fatalf("answer run = %+v, want ran/done", out)
	}
	if len(drv.answered) != 1 || drv.answered[0] != "mach so" {
		t.Fatalf("recorded answers = %v", drv.answered)
	}
	if pq, _ := r.d.loadPendingQuestion(context.Background(), IssueKey(tk.Ref)); pq != nil {
		t.Fatalf("pending question not cleared after answer: %+v", pq)
	}
}

func TestAnswerLeadsToAnotherQuestion(t *testing.T) {
	r := newRig(t)
	drv := &fakeQDriver{
		results: []*Result{{Question: &Question{Text: "q1", Resume: "tok1"}}},
		answers: []*Result{{Question: &Question{Text: "q2", Resume: "tok2"}}},
	}
	r.d.Driver = drv
	tk := r.ticket(t, agentTicket("Fix", "beta"))
	if out := r.run(t, "beta"); out.Kind != OutcomeQuestion {
		t.Fatalf("first run = %+v", out)
	}
	if _, err := r.p.Threads().AddComment(context.Background(), tk.Ref.ID, "ANTWORT: a1", human); err != nil {
		t.Fatal(err)
	}
	// The answer led to a second question, which is surfaced and re-queued.
	if out := r.run(t, "beta"); out.Kind != OutcomeQuestion {
		t.Fatalf("resume run = %+v, want OutcomeQuestion", out)
	}
	pq, err := r.d.loadPendingQuestion(context.Background(), IssueKey(tk.Ref))
	if err != nil || pq == nil || pq.Resume != "tok2" || pq.Text != "q2" {
		t.Fatalf("second question = %+v, err = %v", pq, err)
	}
}

func TestAnswerCommentIgnoredBeforeQuestion(t *testing.T) {
	r := newRig(t)
	drv := &fakeQDriver{results: []*Result{{Question: &Question{Text: "q", Resume: "tok"}}}}
	r.d.Driver = drv
	tk := r.ticket(t, agentTicket("Fix", "beta"))
	// An unrelated earlier answer must not resume the question.
	if _, err := r.p.Threads().AddComment(context.Background(), tk.Ref.ID, "ANTWORT: too early", human); err != nil {
		t.Fatal(err)
	}
	if out := r.run(t, "beta"); out.Kind != OutcomeQuestion {
		t.Fatalf("run = %+v", out)
	}
	// A later heartbeat sees the early answer comment before the question
	// comment, so it must still wait (no resume, no extra prompt).
	if out := r.run(t, "beta"); out.Kind != OutcomeQuestion {
		t.Fatalf("second run = %+v, want OutcomeQuestion", out)
	}
	pq, _ := r.d.loadPendingQuestion(context.Background(), IssueKey(tk.Ref))
	if pq == nil {
		t.Fatal("pending question lost")
	}
	if len(drv.answered) != 0 {
		t.Fatalf("unexpected answer: %v", drv.answered)
	}
}
