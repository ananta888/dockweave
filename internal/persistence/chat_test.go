package persistence

import (
	"context"
	"testing"
)

func TestChatHistoryRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	if got, err := s.ChatHistory(ctx, "ag_1", "k"); err != nil || got != nil {
		t.Fatalf("empty history = %v, %v", got, err)
	}

	if err := s.AppendChatTurn(ctx, "ag_1", "k", ChatTurn{Role: "user", Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendChatTurn(ctx, "ag_1", "k", ChatTurn{Role: "assistant", Content: "hello"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.ChatHistory(ctx, "ag_1", "k")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Content != "hi" || got[1].Role != "assistant" {
		t.Fatalf("history = %+v", got)
	}

	// A different key stays isolated.
	if other, err := s.ChatHistory(ctx, "ag_1", "other"); err != nil || other != nil {
		t.Fatalf("other key = %v, %v", other, err)
	}
}

func TestChatHistoryTrim(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	for i := 0; i < maxChatTurns+5; i++ {
		if err := s.AppendChatTurn(ctx, "ag_1", "k", ChatTurn{Role: "user", Content: string(rune('a' + i))}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ChatHistory(ctx, "ag_1", "k")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != maxChatTurns {
		t.Fatalf("history length = %d, want %d", len(got), maxChatTurns)
	}
	if got[0].Content != string(rune('a'+5)) {
		t.Fatalf("trimmed from the wrong end: first = %q", got[0].Content)
	}
}
