package meetcache

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"last_orders/internal/lastorders/basestore"
	"last_orders/internal/lastorders/components/sse"

	_ "modernc.org/sqlite"
)

type deletionTestSource struct {
	calls atomic.Int32
}

func (source *deletionTestSource) Watch(ctx context.Context, _ string) (Stream, error) {
	if source.calls.Add(1) == 1 {
		return deletionTestStream{}, nil
	}
	return &presentMeetTestStream{ctx: ctx}, nil
}

type deletionTestStream struct{}

func (deletionTestStream) Next() (Document, error) {
	return Document{ID: "meet-1", Exists: false}, nil
}

func (deletionTestStream) Stop() {}

type presentMeetTestStream struct {
	ctx  context.Context
	sent bool
}

func (stream *presentMeetTestStream) Next() (Document, error) {
	if !stream.sent {
		stream.sent = true
		return Document{
			ID:     "meet-1",
			Exists: true,
			Data: map[string]any{
				"groupId":  "group-1",
				"date":     "2026-12-02",
				"selected": "venue-1",
				"pubs":     map[string]any{"venue-1": true, "venue-2": true},
			},
		}, nil
	}
	<-stream.ctx.Done()
	return Document{}, stream.ctx.Err()
}

func (*presentMeetTestStream) Stop() {}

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
	service, err := NewServiceWithHubs(store, &deletionTestSource{}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now, nil, nil, chatHub)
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

	snapshot, err := service.Get(ctx, "meet-1")
	if err != nil {
		t.Fatalf("Get() after confirmed absence: %v", err)
	}
	if snapshot.Projection.ID != "meet-1" || snapshot.Projection.GroupID != "group-1" || snapshot.Projection.Date != "2026-12-02" {
		t.Fatalf("Meet projection=%+v, want the current Meet representation", snapshot.Projection)
	}
	if !snapshot.Projection.VotingComplete || snapshot.Projection.SelectedVenueID != "venue-1" {
		t.Fatalf("Meet voting projection=%+v, want selected Venue venue-1", snapshot.Projection)
	}
	if len(snapshot.Projection.CandidateVenueIDs) != 2 || snapshot.Projection.CandidateVenueIDs[0] != "venue-1" || snapshot.Projection.CandidateVenueIDs[1] != "venue-2" {
		t.Fatalf("candidate Venue IDs=%v, want [venue-1 venue-2]", snapshot.Projection.CandidateVenueIDs)
	}
}
