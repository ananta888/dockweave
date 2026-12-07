package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/ticketing"
)

// errNoThreads is returned when the ticket provider cannot carry a comment
// thread, so a question cannot be surfaced and answered there.
var errNoThreads = errors.New("ticket provider has no comment thread")

// This file implements the provider-neutral agent-question flow: when a
// harness agent asks a question instead of returning a text answer, the
// dispatcher surfaces it as a ticket comment, waits for a human answer
// (a comment starting with the answer prefix), and feeds it back to resume
// the turn. The pending question survives restarts via the action log.

// answerPrefix marks a human answer comment.
const answerPrefix = "ANTWORT:"

// pendingQuestionState is the durable state of an unanswered agent question.
// It is JSON-encoded into the action log (DispatchAction.Result) so a daemon
// restart never loses a question or its resume token.
type pendingQuestionState struct {
	Resume    string   `json:"resume"`
	Text      string   `json:"text"`
	Options   []string `json:"options,omitempty"`
	CommentID string   `json:"comment_id"`
}

func questionKey(ticketKey string) string { return "question|" + ticketKey }

// loadPendingQuestion returns the pending question for a ticket, or nil.
func (d *Dispatcher) loadPendingQuestion(ctx context.Context, ticketKey string) (*pendingQuestionState, error) {
	a, err := d.Log.GetDispatchAction(ctx, questionKey(ticketKey))
	if err != nil || a.Status == "" || a.Result == "" {
		return nil, err
	}
	var pq pendingQuestionState
	if json.Unmarshal([]byte(a.Result), &pq) != nil || pq.Resume == "" {
		return nil, nil
	}
	return &pq, nil
}

func (d *Dispatcher) savePendingQuestion(ctx context.Context, ticketKey string, pq *pendingQuestionState) error {
	b, _ := json.Marshal(pq)
	return d.Log.PutDispatchAction(ctx, model.DispatchAction{
		Key: questionKey(ticketKey), Status: "pending", Since: d.Config.Now(), Result: string(b),
	})
}

func (d *Dispatcher) clearPendingQuestion(ctx context.Context, ticketKey string) error {
	return d.Log.PutDispatchAction(ctx, model.DispatchAction{
		Key: questionKey(ticketKey), Status: "done", Since: d.Config.Now(), Result: "",
	})
}

// addComment writes a comment and returns it (needed to track the question
// comment id for answer detection).
func (d *Dispatcher) addComment(ctx context.Context, id, body string, by ticketing.Actor) (*ticketing.Comment, error) {
	th := d.Tickets.Threads()
	if th == nil {
		return nil, errNoThreads
	}
	return th.AddComment(ctx, id, body, by)
}

// surfaceQuestion comments the question on the ticket and persists it so the
// next heartbeat can detect a human answer. The ticket stays in progress: the
// inbox keeps returning it and the pending-question check runs each heartbeat.
func (d *Dispatcher) surfaceQuestion(ctx context.Context, ref ticketing.Ref, key, agentID string, q *Question) error {
	c, err := d.addComment(ctx, ref.ID, renderQuestion(q), agentActor(agentID))
	if err != nil {
		return err
	}
	return d.savePendingQuestion(ctx, key, &pendingQuestionState{
		Resume: q.Resume, Text: q.Text, Options: q.Options, CommentID: c.ID,
	})
}

// findAnswer returns the first human answer after the question comment, or "".
func (d *Dispatcher) findAnswer(ctx context.Context, ticketID, questionCommentID string) (string, error) {
	th := d.Tickets.Threads()
	if th == nil {
		return "", nil
	}
	comments, err := th.Comments(ctx, ticketID)
	if err != nil {
		return "", err
	}
	after := false
	for _, c := range comments {
		if c.ID == questionCommentID {
			after = true
			continue
		}
		if !after {
			continue
		}
		if c.Author.Kind == ticketing.ActorAgent {
			continue // the agent's own follow-ups never count as an answer
		}
		if body := strings.TrimSpace(c.Body); strings.HasPrefix(strings.ToUpper(body), answerPrefix) {
			return strings.TrimSpace(body[len(answerPrefix):]), nil
		}
	}
	return "", nil
}

func renderQuestion(q *Question) string {
	var b strings.Builder
	b.WriteString("**Frage des Agenten:**\n\n")
	b.WriteString(q.Text)
	if len(q.Options) > 0 {
		b.WriteString("\n\nAntwortoptionen:\n")
		for _, o := range q.Options {
			b.WriteString("- ")
			b.WriteString(o)
			b.WriteString("\n")
		}
	}
	b.WriteString("\nBitte antworte mit einem Kommentar, der mit `")
	b.WriteString(answerPrefix)
	b.WriteString("` beginnt, z. B. `")
	b.WriteString(answerPrefix)
	b.WriteString(" <deine Antwort>`.")
	return b.String()
}

// drive runs one agent turn, resolving a pending question (resume on a human
// answer, else wait) before driving. It returns the turn text, whether it is
// waiting on a human answer (no turn ran), and an error.
func (d *Dispatcher) drive(ctx, pctx context.Context, tk *ticketing.Ticket, ref ticketing.Ref, agentID string, reviewer bool) (string, bool, error) {
	key := IssueKey(ref)

	// 1. A pending question: resume on a human answer, else wait.
	if pq, err := d.loadPendingQuestion(ctx, key); err != nil {
		return "", false, err
	} else if pq != nil {
		ans, err := d.findAnswer(ctx, ref.ID, pq.CommentID)
		if err != nil {
			return "", false, err
		}
		if ans == "" {
			return "", true, nil // still waiting
		}
		if answerer, ok := d.Driver.(Answerer); ok {
			res, err := answerer.Answer(pctx, agentID, pq.Resume, ans)
			if err != nil {
				// The answer could not be delivered (e.g. stale session):
				// drop the question and fall through to a fresh drive.
				_ = d.clearPendingQuestion(ctx, key)
				d.comment(ctx, ref.ID, "Antwort konnte nicht zugestellt werden; der Agent wird erneut gestartet: "+truncate(err.Error(), 300), agentActor(agentID))
			} else if res.Question != nil {
				// The answer led to another question: surface it, keep waiting.
				return "", true, d.surfaceQuestion(ctx, ref, key, agentID, res.Question)
			} else {
				if err := d.clearPendingQuestion(ctx, key); err != nil {
					return "", false, err
				}
				return res.Text, false, nil
			}
		} else if err := d.clearPendingQuestion(ctx, key); err != nil {
			// No answer capability: drop the question and re-drive fresh.
			return "", false, err
		}
	}

	// 2. Drive normally.
	prompt := BuildPrompt(tk, reviewer)
	if qd, ok := d.Driver.(QuestionDriver); ok {
		res, err := qd.PromptResult(pctx, agentID, key, prompt)
		if err != nil {
			return "", false, err
		}
		if res.Question != nil {
			return "", true, d.surfaceQuestion(ctx, ref, key, agentID, res.Question)
		}
		return res.Text, false, nil
	}
	content, err := d.Driver.Prompt(pctx, agentID, key, prompt)
	return content, false, err
}
