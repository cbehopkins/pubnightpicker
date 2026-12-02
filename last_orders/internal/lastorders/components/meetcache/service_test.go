package meetcache

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"testing"
	"time"

	"last_orders/internal/lastorders/basestore"
	"last_orders/internal/lastorders/components/sse"

	_ "modernc.org/sqlite"
)

type deletionTestSource struct{}

func (deletionTestSource) Watch(context.Context, string) (Stream, error) {
	return deletionTestStream{}, nil
}

type deletionTestStream struct{}

func (deletionTestStream) Next() (Document, error) {
	return Document{ID: "meet-1", Exists: false}, nil
}

func (deletionTestStream) Stop() {}

func TestDeletedMeetRetiresProjectionAndResetsMeetChat(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	base, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(base)
	if err != nil {
		t.Fatal(err)
	}
	chatHub := sse.NewHub()
	service, err := NewServiceWithHubs(store, deletionTestSource{}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now, nil, nil, chatHub)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)

	chatSubscription := chatHub.Register("chat:meet:meet-1", "chat:meet:meet-1", "")
	defer chatSubscription.Unregister()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := service.Get(ctx, "meet-1"); err != ErrNotFound {
		t.Fatalf("Get() error=%v, want ErrNotFound", err)
	}

	select {
	case <-chatSubscription.Invalidated():
	case <-ctx.Done():
		t.Fatal("Meet deletion did not reset the Meet chat stream")
	}
}
