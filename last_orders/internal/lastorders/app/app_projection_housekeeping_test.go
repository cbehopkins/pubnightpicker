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
	"last_orders/internal/lastorders/components/meetcache"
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
