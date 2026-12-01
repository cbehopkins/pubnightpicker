package chatcache

import (
	"context"
	"errors"
	"time"
)

const (
	NewestLimit = 50
	ScopeLimit  = 20
	StreamLimit = 100
)

var (
	ErrUnavailable = errors.New("chat projection unavailable")
	ErrCapacity    = errors.New("chat capacity limit reached")
	ErrRetired     = errors.New("chat projection entry retired")
)

type Message struct {
	ID           string    `json:"id"`
	AuthorUserID string    `json:"author_user_id"`
	Text         string    `json:"text"`
	DisplayName  string    `json:"display_name"`
	CreatedAt    time.Time `json:"created_at"`
}

type Snapshot struct {
	Messages   []Message
	Generation string
	Sequence   int64
}

type Document struct {
	ID      string
	Exists  bool
	Data    map[string]any
	Version time.Time
}

type Stream interface {
	Next() ([]Document, error)
	Stop()
}

type Source interface {
	Watch(context.Context, string, string) (Stream, error)
}
