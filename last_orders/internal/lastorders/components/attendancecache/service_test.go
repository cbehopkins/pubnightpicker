package attendancecache

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"last_orders/internal/lastorders/basestore"

	_ "modernc.org/sqlite"
)

type nilStreamSource struct{}

func (nilStreamSource) Watch(context.Context, string) (Stream, error) {
	return nil, nil
}

type attendanceTestSource struct {
	document Document
}

func (source attendanceTestSource) Watch(ctx context.Context, _ string) (Stream, error) {
	return &attendanceTestStream{ctx: ctx, document: source.document}, nil
}

type attendanceTestStream struct {
	ctx      context.Context
	document Document
	sent     bool
}

func (stream *attendanceTestStream) Next() (Document, error) {
	if !stream.sent {
		stream.sent = true
		return stream.document, nil
	}
	<-stream.ctx.Done()
	return Document{}, stream.ctx.Err()
}

func (*attendanceTestStream) Stop() {}

func newAttendanceTestService(t *testing.T, source Source) (*Service, *Store) {
	t.Helper()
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
	service, err := NewService(store, source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	return service, store
}

func TestServiceTreatsNilWatchStreamAsUnavailable(t *testing.T) {
	service, _ := newAttendanceTestService(t, nilStreamSource{})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := service.Get(ctx, "meet-a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("read without a watch stream error=%v, want request deadline", err)
	}
}

func TestServicePersistsAttendanceProjectionMapping(t *testing.T) {
	service, _ := newAttendanceTestService(t, attendanceTestSource{document: Document{
		ID: "meet-a", Exists: true, Data: map[string]any{
			"venue-a": map[string]any{
				"canCome":    []any{"user-b", "user-a", "user-b"},
				"cannotCome": []string{"user-c"},
				"eta":        map[string]any{"user-a": "18:45"},
			},
		},
	}})
	snapshot, err := service.Get(t.Context(), "meet-a")
	if err != nil {
		t.Fatalf("read attendance snapshot: %v", err)
	}
	entry := snapshot.Entries["venue-a"]
	if len(snapshot.Entries) != 1 || len(entry.CanCome) != 2 || entry.CanCome[0] != "user-a" || entry.CanCome[1] != "user-b" {
		t.Fatalf("attendance entries=%+v, want sorted distinct attendees", snapshot.Entries)
	}
	if len(entry.CannotCome) != 1 || entry.CannotCome[0] != "user-c" || entry.ETA["user-a"] != "18:45" {
		t.Fatalf("attendance entry=%+v, want cannot-come and ETA mapping", entry)
	}
	if snapshot.Sequence == 0 {
		t.Fatal("persisted attendance projection has no change sequence")
	}
}
