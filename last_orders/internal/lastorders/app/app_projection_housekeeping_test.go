package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"cellar/pkg/cellar"
	publicsqlite "cellar/pkg/sqlite"
	"last_orders/internal/lastorders/basestore"
	"last_orders/internal/lastorders/components/attendancecache"
	"last_orders/internal/lastorders/components/chatcache"
	"last_orders/internal/lastorders/components/currentmeetcache"
	"last_orders/internal/lastorders/components/meetcache"
	"last_orders/internal/lastorders/components/votecache"
)

type projectionHousekeepingTestClock struct {
	instant time.Time
}

func (clock projectionHousekeepingTestClock) Now() time.Time {
	return clock.instant
}

type blockingProjectionWatchSource struct {
	stream      *blockingProjectionWatchStream
	watchOpened chan struct{}
}

func (source *blockingProjectionWatchSource) Watch(ctx context.Context, _ string) (meetcache.Stream, error) {
	close(source.watchOpened)
	source.stream.ctx = ctx
	return source.stream, nil
}

type blockingProjectionWatchStream struct {
	ctx         context.Context
	nextStarted chan struct{}
	stopped     chan struct{}
	exited      chan struct{}
	stopOnce    sync.Once
}

func (stream *blockingProjectionWatchStream) Next() (meetcache.Document, error) {
	close(stream.nextStarted)
	<-stream.ctx.Done()
	close(stream.exited)
	return meetcache.Document{}, stream.ctx.Err()
}

func (stream *blockingProjectionWatchStream) Stop() {
	stream.stopOnce.Do(func() { close(stream.stopped) })
}

func TestRegisterOnDemandProjectionHousekeepingUsesOneMinuteTimer(t *testing.T) {
	instant := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	baseStore, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = baseStore.Close() })
	cellarStore, err := publicsqlite.NewStore(baseStore.DB(), nil)
	if err != nil {
		t.Fatal(err)
	}
	clock := projectionHousekeepingTestClock{instant: instant}
	runtime := cellar.New(cellarStore, cellar.Config{Clock: clock})

	_, err = registerOnDemandProjectionHousekeeping(runtime, clock, slog.New(slog.NewTextHandler(&strings.Builder{}, nil)), []projectionExpirySweep{{
		name:  "voting",
		sweep: func(context.Context, time.Time) error { return nil },
	}})
	if err != nil {
		t.Fatal(err)
	}

	active, err := cellarStore.ListActive()
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 {
		t.Fatalf("active timer cells = %d, want one", len(active))
	}
	if len(active[0].Steps) != 1 || active[0].Steps[0].HandlerName != "on-demand-projection.housekeeping" {
		t.Fatalf("scheduled timer step = %+v, want the shared housekeeping timer", active[0].Steps)
	}
	var timerConfig cellar.TimerConfig
	if err := json.Unmarshal(active[0].Steps[0].Payload, &timerConfig); err != nil {
		t.Fatal(err)
	}
	if timerConfig.Interval != time.Minute || timerConfig.Mode != cellar.TimerFixedRate {
		t.Fatalf("timer config = %+v, want fixed-rate one minute", timerConfig)
	}
	if active[0].NotBefore == nil || !active[0].NotBefore.Equal(instant.Add(time.Minute)) {
		t.Fatalf("first occurrence = %v, want %v", active[0].NotBefore, instant.Add(time.Minute))
	}
}

func TestRegisterOrphanPushEndpointHousekeepingUsesWeeklyTimer(t *testing.T) {
	instant := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	baseStore, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = baseStore.Close() })
	cellarStore, err := publicsqlite.NewStore(baseStore.DB(), nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := cellar.New(cellarStore, cellar.Config{Clock: projectionHousekeepingTestClock{instant: instant}})
	logger := slog.New(slog.NewTextHandler(&strings.Builder{}, nil))

	timer, err := registerOrphanPushEndpointHousekeeping(runtime, logger, func(context.Context) (int, error) {
		return 0, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if timer == nil {
		t.Fatal("weekly orphan endpoint timer is nil")
	}
	active, err := cellarStore.ListActive()
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || len(active[0].Steps) != 1 || active[0].Steps[0].HandlerName != "push-endpoint.orphan-housekeeping" {
		t.Fatalf("scheduled timer cells=%+v", active)
	}
	var timerConfig cellar.TimerConfig
	if err := json.Unmarshal(active[0].Steps[0].Payload, &timerConfig); err != nil {
		t.Fatal(err)
	}
	if timerConfig.Interval != 7*24*time.Hour || timerConfig.Mode != cellar.TimerFixedRate {
		t.Fatalf("timer config=%+v, want weekly fixed-rate timer", timerConfig)
	}
	wantFirstRun := instant.Add(7 * 24 * time.Hour)
	if active[0].NotBefore == nil || !active[0].NotBefore.Equal(wantFirstRun) {
		t.Fatalf("first occurrence=%v, want %v", active[0].NotBefore, wantFirstRun)
	}
}

func TestSweepOnDemandProjectionsContinuesAfterProjectionFailure(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	instant := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	var swept []string

	sweepOnDemandProjections(context.Background(), instant, logger, []projectionExpirySweep{
		{name: "voting", sweep: func(context.Context, time.Time) error {
			swept = append(swept, "voting")
			return errors.New("store unavailable")
		}},
		{name: "attendance", sweep: func(context.Context, time.Time) error {
			swept = append(swept, "attendance")
			return nil
		}},
		{name: "chat", sweep: func(context.Context, time.Time) error {
			swept = append(swept, "chat")
			return nil
		}},
	})

	if got := strings.Join(swept, ","); got != "voting,attendance,chat" {
		t.Fatalf("sweep order = %q, want voting,attendance,chat", got)
	}
	if !strings.Contains(logs.String(), "projection=voting") || !strings.Contains(logs.String(), "store unavailable") {
		t.Fatalf("failure log = %q, want projection identity and error", logs.String())
	}
}

func TestAppCloseStopsAndJoinsOnDemandProjectionWatch(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	baseStore, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	meetStore, err := meetcache.NewStore(baseStore)
	if err != nil {
		_ = baseStore.Close()
		t.Fatal(err)
	}
	stream := &blockingProjectionWatchStream{
		nextStarted: make(chan struct{}),
		stopped:     make(chan struct{}),
		exited:      make(chan struct{}),
	}
	source := &blockingProjectionWatchSource{stream: stream, watchOpened: make(chan struct{})}
	service, err := meetcache.NewService(meetStore, source, slog.Default(), time.Now)
	if err != nil {
		_ = baseStore.Close()
		t.Fatal(err)
	}
	application := &App{baseStore: baseStore, meetCacheService: service, component: "handpump"}
	t.Cleanup(func() { _ = application.Close() })

	requestDone := make(chan error, 1)
	go func() {
		_, err := service.Get(context.Background(), "shutdown-meet")
		requestDone <- err
	}()
	select {
	case <-source.watchOpened:
	case <-time.After(2 * time.Second):
		t.Fatal("projection watch did not open")
	}
	select {
	case <-stream.nextStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("projection observer did not start reading")
	}

	if err := application.Close(); err != nil {
		t.Fatal(err)
	}
	for name, signal := range map[string]<-chan struct{}{
		"watch stop":    stream.stopped,
		"observer exit": stream.exited,
	} {
		select {
		case <-signal:
		case <-time.After(2 * time.Second):
			t.Fatalf("shutdown did not complete %s", name)
		}
	}
	select {
	case err := <-requestDone:
		if err == nil {
			t.Fatal("projection request succeeded after lifecycle shutdown")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("projection request remained blocked after shutdown")
	}
}

func TestOnDemandProjectionStoreStartupDiscardsOnlyOwnedAdmissionRows(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	baseStore, err := basestore.New(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = baseStore.Close() })

	chatStore, err := chatcache.NewStore(baseStore)
	if err != nil {
		t.Fatal(err)
	}
	meetStore, err := meetcache.NewStore(baseStore)
	if err != nil {
		t.Fatal(err)
	}
	votingStore, err := votecache.NewStore(baseStore)
	if err != nil {
		t.Fatal(err)
	}
	attendanceStore, err := attendancecache.NewStore(baseStore)
	if err != nil {
		t.Fatal(err)
	}
	currentMeetStore, err := currentmeetcache.NewStore(baseStore)
	if err != nil {
		t.Fatal(err)
	}

	validUntil := time.Now().Add(time.Hour)
	for name, err := range map[string]error{
		"chat":         chatStore.Admit(ctx, "meet", "meet-1", "chat-owner", validUntil),
		"Meet":         meetStore.Admit(ctx, "meet-1", "meet-owner", validUntil),
		"voting":       votingStore.Admit(ctx, "meet-1", "voting-owner", validUntil),
		"attendance":   attendanceStore.Admit(ctx, "meet-1", "attendance-owner", validUntil),
		"current Meet": currentMeetStore.Admit(ctx, currentmeetcache.CurrentView, "group-1", "2026-12-02", "current-owner", validUntil),
		"open Meet":    currentMeetStore.Admit(ctx, currentmeetcache.OpenView, "group-2", "", "open-owner", validUntil),
	} {
		if err != nil {
			t.Fatalf("admit %s projection: %v", name, err)
		}
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE durable_work_sentinel (id INTEGER PRIMARY KEY, payload TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO durable_work_sentinel(id, payload) VALUES(1, 'keep')`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := baseStore.NextSequence(ctx, tx); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	readSyncState := func() basestore.SyncState {
		t.Helper()
		var state basestore.SyncState
		if err := db.QueryRowContext(ctx, `SELECT generation, sequence FROM projection_sync_state WHERE singleton = 1`).Scan(&state.Generation, &state.Sequence); err != nil {
			t.Fatal(err)
		}
		return state
	}
	syncStateBefore := readSyncState()

	if _, err := chatcache.NewStore(baseStore); err != nil {
		t.Fatal(err)
	}
	if _, err := meetcache.NewStore(baseStore); err != nil {
		t.Fatal(err)
	}
	if _, err := votecache.NewStore(baseStore); err != nil {
		t.Fatal(err)
	}
	if _, err := attendancecache.NewStore(baseStore); err != nil {
		t.Fatal(err)
	}
	if _, err := currentmeetcache.NewStore(baseStore); err != nil {
		t.Fatal(err)
	}

	expiredAt := time.Now().Add(2 * time.Hour)
	if entries, err := chatStore.Expired(ctx, expiredAt); err != nil || len(entries) != 0 {
		t.Fatalf("chat admissions after restart: entries=%v, err=%v", entries, err)
	}
	if entries, err := meetStore.Expired(ctx, expiredAt); err != nil || len(entries) != 0 {
		t.Fatalf("Meet admissions after restart: entries=%v, err=%v", entries, err)
	}
	if entries, err := votingStore.Expired(ctx, expiredAt); err != nil || len(entries) != 0 {
		t.Fatalf("voting admissions after restart: entries=%v, err=%v", entries, err)
	}
	if entries, err := attendanceStore.Expired(ctx, expiredAt); err != nil || len(entries) != 0 {
		t.Fatalf("attendance admissions after restart: entries=%v, err=%v", entries, err)
	}
	if entries, err := currentMeetStore.Expired(ctx, expiredAt); err != nil || len(entries) != 0 {
		t.Fatalf("current/open Meet admissions after restart: entries=%v, err=%v", entries, err)
	}
	if syncStateAfter := readSyncState(); syncStateAfter != syncStateBefore {
		t.Fatalf("sync state after restart=%+v, want preserved state %+v", syncStateAfter, syncStateBefore)
	}
	var durableWorkPayload string
	if err := db.QueryRowContext(ctx, `SELECT payload FROM durable_work_sentinel WHERE id = 1`).Scan(&durableWorkPayload); err != nil {
		t.Fatalf("read unrelated durable work: %v", err)
	}
	if durableWorkPayload != "keep" {
		t.Fatalf("unrelated durable work payload=%q, want keep", durableWorkPayload)
	}
}
