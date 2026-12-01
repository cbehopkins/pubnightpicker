package chatcache

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"last_orders/internal/lastorders/basestore"
)

type lifecycleEmptySource struct{}

func (lifecycleEmptySource) Watch(ctx context.Context, _, _ string) (Stream, error) {
	return &lifecycleEmptyStream{ctx: ctx}, nil
}

type lifecycleEmptyStream struct{ ctx context.Context }

func (s *lifecycleEmptyStream) Next() ([]Document, error) {
	select {
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case <-time.After(time.Millisecond):
		return []Document{}, nil
	}
}

func (*lifecycleEmptyStream) Stop() {}

func TestNewestReturnsEmptyBaseline(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(store, lifecycleEmptySource{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	messages, _, _, err := service.Newest(ctx, "global", "main")
	if err != nil {
		t.Fatalf("Newest returned error: %v", err)
	}
	if len(messages) != 0 {
		t.Fatalf("Newest messages=%+v, want empty", messages)
	}
}
