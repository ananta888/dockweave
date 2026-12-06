package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ChatTurn is one message of a rolling chat context (daemon continuity mode).
type ChatTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// maxChatTurns bounds the rolling context kept per conversation so it cannot
// grow without limit across a long-lived conversation.
const maxChatTurns = 20

// ChatHistory returns the rolling context of a conversation, oldest first.
// A missing conversation yields nil.
func (s *Store) ChatHistory(ctx context.Context, agentID, key string) ([]ChatTurn, error) {
	var raw string
	err := s.db.QueryRowContext(ctx,
		`SELECT turns FROM chat_conversations WHERE agent_id=? AND key=?`, agentID, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read chat history: %w", err)
	}
	var turns []ChatTurn
	if err := json.Unmarshal([]byte(raw), &turns); err != nil {
		return nil, fmt.Errorf("decode chat history: %w", err)
	}
	return turns, nil
}

// AppendChatTurn appends a turn and trims the rolling context to maxChatTurns.
func (s *Store) AppendChatTurn(ctx context.Context, agentID, key string, turn ChatTurn) error {
	turns, err := s.ChatHistory(ctx, agentID, key)
	if err != nil {
		return err
	}
	turns = append(turns, turn)
	if len(turns) > maxChatTurns {
		turns = turns[len(turns)-maxChatTurns:]
	}
	raw, err := json.Marshal(turns)
	if err != nil {
		return fmt.Errorf("encode chat history: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO chat_conversations(agent_id,key,turns,updated_at) VALUES(?,?,?,?)
		 ON CONFLICT(agent_id,key) DO UPDATE SET turns=excluded.turns, updated_at=excluded.updated_at`,
		agentID, key, string(raw), ts(time.Now()))
	if err != nil {
		return fmt.Errorf("append chat turn: %w", err)
	}
	return nil
}
