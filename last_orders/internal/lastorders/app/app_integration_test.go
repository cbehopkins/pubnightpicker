package app_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cellar/pkg/cellar"
	"last_orders/internal/lastorders/app"
	"last_orders/internal/lastorders/basestore"
	"last_orders/internal/lastorders/components/completionactions/completionactionstest"
	"last_orders/internal/lastorders/components/firebaseidempotency"
	"last_orders/internal/lastorders/components/firebaseidempotency/firebaseidempotencytest"
	"last_orders/internal/lastorders/components/groupcache"
	"last_orders/internal/lastorders/components/groupcache/groupcachetest"
	"last_orders/internal/lastorders/components/notificationprofile/notificationprofiletest"
	"last_orders/internal/lastorders/components/pushsources/pushsourcestest"
	"last_orders/internal/lastorders/components/recurrence/recurrencetest"
	"last_orders/internal/lastorders/components/venuecache/venuecachetest"
	"last_orders/internal/lastorders/database/listeners/chatmessages/chatmessagestest"
	"last_orders/internal/lastorders/database/listeners/completedpolls/completedpollstest"
	"last_orders/internal/lastorders/database/listeners/eventvenues/eventvenuestest"
	"last_orders/internal/lastorders/database/listeners/newpolls/newpollstest"
	"last_orders/internal/lastorders/database/listeners/notificationmirror/notificationmirrortest"
	"last_orders/internal/lastorders/database/listeners/pushtest/pushtesttest"
	"last_orders/internal/lastorders/database/listeners/testemail/testemailtest"
	emailplugin "last_orders/internal/lastorders/plugins/email"
	pushplugin "last_orders/internal/lastorders/plugins/push"
	"last_orders/internal/lastorders/services/autocomplete"
	"last_orders/internal/lastorders/services/autocomplete/autocompletetest"
	"last_orders/internal/lastorders/truths"

	_ "modernc.org/sqlite"
)

func TestDatabaseOwnershipSingleSQLiteForAppAndCellar(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "backend.db")
	a := mustNewApp(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil)
	defer a.Close()

	if err := enqueueNewPoll(t, a, "poll-1"); err != nil {
		t.Fatalf("enqueue new poll: %v", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	mustTable(t, db, "cells")
	mustTable(t, db, "firebase_idempotency_records")

	var cells int
	if err := db.QueryRow(`SELECT COUNT(*) FROM cells WHERE id NOT LIKE 'timer:%'`).Scan(&cells); err != nil {
		t.Fatalf("count cells: %v", err)
	}
	if cells != 1 {
		t.Fatalf("expected one cellar row in shared db, got %d", cells)
	}
}

type recordingAutocompleteSource struct {
	*autocompletetest.Source
	observed chan string
}

func (source *recordingAutocompleteSource) ListOpenPollsThrough(ctx context.Context, groupID, observedOn string) ([]autocomplete.Document, error) {
	source.observed <- observedOn
	return source.Source.ListOpenPollsThrough(ctx, groupID, observedOn)
}

func TestAutocompleteStartupAndDeadlineDiscoveryUseLatestDueLondonOccurrence(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	today := "2026-07-04"
	clock := &applicationTestClock{now: time.Date(2026, time.July, 4, 15, 59, 0, 0, location)}
	source := &recordingAutocompleteSource{
		Source:   autocompletetest.New(),
		observed: make(chan string, 4),
	}
	cfg := testConfig(t, filepath.Join(t.TempDir(), "autocomplete-deadline.db"), firebaseidempotencytest.NewInMemoryRemoteStandIn(true))
	cfg.Clock = clock
	cfg.AutocompleteSource = source
	cfg.GroupSource = autocompleteScheduleGroupSource()
	application := newApp(t, cfg)
	defer application.Close()

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- application.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("run app: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("app did not stop after cancellation")
		}
	}()

	select {
	case observedOn := <-source.observed:
		if observedOn != "2026-07-03" {
			t.Fatalf("startup discovery date = %q, want 2026-07-03 before today's 16:00 deadline", observedOn)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("startup discovery did not run")
	}

	source.SeedPoll("after-startup", map[string]any{
		"groupId":   "test-default-group",
		"date":      today,
		"completed": false,
		"pubs":      map[string]any{"venue-1": map[string]any{}},
	})
	poll, err := source.GetPoll(context.Background(), "after-startup")
	if err != nil {
		t.Fatal(err)
	}
	if selected, _ := poll.Data["selected"].(string); selected != "" {
		t.Fatal("poll created after startup completed before today's deadline")
	}
	clock.Set(time.Date(2026, time.July, 4, 16, 0, 0, 0, location))
	application.NotifyScheduling()

	select {
	case observedOn := <-source.observed:
		if observedOn != today {
			t.Fatalf("scheduled discovery date = %q, want %s", observedOn, today)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scheduled discovery did not run after today's deadline")
	}

	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		poll, err := source.GetPoll(ctx, "after-startup")
		if err != nil {
			t.Fatal(err)
		}
		if selected, _ := poll.Data["selected"].(string); selected != "" {
			break
		}
		select {
		case <-deadline:
			t.Fatal("poll created after startup was not completed after today's deadline")
		case <-ticker.C:
		}
	}
}

func TestAutocompleteStartupRecoversAfterDeadlineWithRetainedDatabase(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "autocomplete-restart.db")
	clock := &applicationTestClock{now: time.Date(2026, time.July, 4, 15, 59, 0, 0, location)}
	source := &recordingAutocompleteSource{Source: autocompletetest.New(), observed: make(chan string, 4)}
	cfg := testConfig(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true))
	cfg.Clock = clock
	cfg.AutocompleteSource = source
	cfg.GroupSource = autocompleteScheduleGroupSource()
	first := newApp(t, cfg)
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	firstDone := make(chan error, 1)
	go func() { firstDone <- first.Run(firstCtx) }()
	select {
	case observedOn := <-source.observed:
		if observedOn != "2026-07-03" {
			cancelFirst()
			_ = first.Close()
			t.Fatalf("pre-deadline startup date = %q, want 2026-07-03", observedOn)
		}
	case <-time.After(5 * time.Second):
		cancelFirst()
		_ = first.Close()
		t.Fatal("pre-deadline startup discovery did not run")
	}
	cancelFirst()
	if err := <-firstDone; err != nil {
		t.Fatalf("first app run: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	source.SeedPoll("created-during-downtime", map[string]any{
		"groupId":   "test-default-group",
		"date":      "2026-07-04",
		"completed": false,
		"pubs":      map[string]any{"venue-1": map[string]any{}},
	})
	clock.Set(time.Date(2026, time.July, 4, 16, 1, 0, 0, location))
	second := newApp(t, cfg)
	secondCtx, cancelSecond := context.WithCancel(context.Background())
	secondDone := make(chan error, 1)
	go func() { secondDone <- second.Run(secondCtx) }()
	defer func() {
		cancelSecond()
		select {
		case err := <-secondDone:
			if err != nil {
				t.Errorf("second app run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("second app did not stop after cancellation")
		}
		if err := second.Close(); err != nil {
			t.Errorf("close second app: %v", err)
		}
	}()
	select {
	case observedOn := <-source.observed:
		if observedOn != "2026-07-04" {
			t.Fatalf("post-deadline startup date = %q, want 2026-07-04", observedOn)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("post-deadline startup discovery did not run")
	}

	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		poll, err := source.GetPoll(secondCtx, "created-during-downtime")
		if err != nil {
			t.Fatal(err)
		}
		if selected, _ := poll.Data["selected"].(string); selected != "" {
			break
		}
		select {
		case <-deadline:
			t.Fatal("retained-database restart did not discover voting created during downtime")
		case <-ticker.C:
		}
	}

	nextOccurrence := time.Date(2026, time.July, 5, 16, 0, 0, 0, location)
	deadline = time.After(5 * time.Second)
	for {
		active, err := second.CellarStore().ListActive()
		if err != nil {
			t.Fatal(err)
		}
		for _, cell := range active {
			if cell.ID == cellar.CellID("timer:autocomplete.group.test-default-group") && cell.NotBefore != nil && cell.NotBefore.Equal(nextOccurrence) {
				select {
				case observedOn := <-source.observed:
					t.Fatalf("startup and timer duplicated discovery for %s", observedOn)
				default:
					return
				}
			}
		}
		select {
		case <-deadline:
			t.Fatal("overdue calendar timer did not reschedule after recovery")
		case <-ticker.C:
		}
	}
}

func TestAutocompleteCatchupUsesMondayOccurrenceUntilTuesdayDeadline(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	clock := &applicationTestClock{now: time.Date(2026, time.July, 6, 15, 59, 0, 0, location)}
	source := &recordingAutocompleteSource{Source: autocompletetest.New(), observed: make(chan string, 4)}
	cfg := testConfig(t, filepath.Join(t.TempDir(), "autocomplete-catchup.db"), firebaseidempotencytest.NewInMemoryRemoteStandIn(true))
	cfg.Clock = clock
	cfg.AutocompleteSource = source
	cfg.GroupSource = autocompleteScheduleGroupSource()
	application := newApp(t, cfg)
	defer application.Close()
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- application.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("run app: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("app did not stop after cancellation")
		}
	}()

	expectObserved := func(want string) {
		t.Helper()
		select {
		case observedOn := <-source.observed:
			if observedOn != want {
				t.Fatalf("discovery date = %q, want %s", observedOn, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("discovery for %s did not run", want)
		}
	}
	expectObserved("2026-07-05")
	source.SeedPoll("tuesday-voting", map[string]any{
		"groupId":   "test-default-group",
		"date":      "2026-07-07",
		"completed": false,
		"pubs":      map[string]any{"venue-1": map[string]any{}},
	})

	clock.Set(time.Date(2026, time.July, 7, 15, 59, 0, 0, location))
	application.NotifyScheduling()
	expectObserved("2026-07-06")
	poll, err := source.GetPoll(ctx, "tuesday-voting")
	if err != nil {
		t.Fatal(err)
	}
	if selected, _ := poll.Data["selected"].(string); selected != "" {
		t.Fatal("Tuesday voting completed from Monday's coalesced occurrence")
	}

	clock.Set(time.Date(2026, time.July, 7, 16, 0, 0, 0, location))
	application.NotifyScheduling()
	expectObserved("2026-07-07")
	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		poll, err := source.GetPoll(ctx, "tuesday-voting")
		if err != nil {
			t.Fatal(err)
		}
		if selected, _ := poll.Data["selected"].(string); selected != "" {
			return
		}
		select {
		case <-deadline:
			t.Fatal("Tuesday voting was not discovered at Tuesday's deadline")
		case <-ticker.C:
		}
	}
}

func TestApplicationWorkAtomicWithCellCompletionRollbackOnFailure(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "atomic.db")
	a := mustNewApp(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil)
	defer a.Close()

	if err := enqueueNewPoll(t, a, "poll-atomic"); err != nil {
		t.Fatalf("enqueue new poll: %v", err)
	}

	store := a.CellarStore()
	claimed, ok, err := store.ClaimNext(time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("claim next failed: ok=%v err=%v", ok, err)
	}

	err = store.Complete(claimed.ID, []cellar.CellRequest{{}}, func(tx cellar.ApplicationTx) error {
		return tx.Exec(`INSERT INTO firebase_idempotency_records(listener, event_key) VALUES(?, ?)`, "rollback-listener", "rollback-key")
	})
	if err == nil {
		t.Fatal("expected complete to fail")
	}

	exists, err := a.IdempotencyClaimed(context.Background(), "rollback-listener", "rollback-key")
	if err != nil {
		t.Fatalf("idempotency state: %v", err)
	}
	if exists {
		t.Fatal("application work must roll back with failed completion")
	}

	active := activeWorkCells(t, store)
	if len(active) != 1 || active[0].ID != claimed.ID || active[0].State != cellar.CellStateClaimed {
		t.Fatalf("expected claimed parent cell to remain after rollback, got %+v", active)
	}
}

func TestTruthFanoutDeliversToRegisteredPollHandler(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	dbPath := filepath.Join(t.TempDir(), "fanout.db")
	a := mustNewAppWithLogger(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil, &output)
	defer a.Close()

	if err := enqueueNewPoll(t, a, "poll-fanout"); err != nil {
		t.Fatalf("enqueue new poll: %v", err)
	}

	runUntil(t, a, func() bool { return len(activeWorkCells(t, a.CellarStore())) == 0 })

	logged := output.String()
	if !strings.Contains(logged, "poll opened processed") || !strings.Contains(logged, "poll-fanout") {
		t.Fatalf("expected truth to be delivered to the registered poll handler, got log: %s", logged)
	}

	active := activeWorkCells(t, a.CellarStore())
	if len(active) != 0 {
		t.Fatalf("expected no active cells after truth delivery, got %d", len(active))
	}
}

func TestIdempotencyDuplicateObservationSuppressed(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	dbPath := filepath.Join(t.TempDir(), "idem-duplicate.db")
	a := mustNewAppWithLogger(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil, &output)
	defer a.Close()

	if err := enqueueNewPoll(t, a, "poll-dup"); err != nil {
		t.Fatalf("enqueue new poll (1st): %v", err)
	}
	if err := enqueueNewPoll(t, a, "poll-dup"); err != nil {
		t.Fatalf("enqueue new poll (2nd): %v", err)
	}

	runUntil(t, a, func() bool { return len(activeWorkCells(t, a.CellarStore())) == 0 })

	logged := output.String()
	if count := strings.Count(logged, "poll opened processed"); count != 1 {
		t.Fatalf("expected the duplicate observation to be suppressed, got %d deliveries: %s", count, logged)
	}
}

func TestIdempotencyObservedRemoteDoesNotEmitTruth(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	remote := firebaseidempotencytest.NewInMemoryRemoteStandIn(true)
	remote.SeedExisting("PollOpened", "poll-observed", true)
	dbPath := filepath.Join(t.TempDir(), "idem-observed.db")
	a := mustNewAppWithLogger(t, dbPath, remote, nil, &output)
	defer a.Close()

	if err := enqueueNewPoll(t, a, "poll-observed"); err != nil {
		t.Fatalf("enqueue new poll: %v", err)
	}

	runUntil(t, a, func() bool { return len(activeWorkCells(t, a.CellarStore())) == 0 })

	if strings.Contains(output.String(), "poll opened processed") {
		t.Fatal("a Truth already established remotely must not be re-emitted")
	}

	exists, err := a.IdempotencyClaimed(context.Background(), "PollOpened", "poll-observed")
	if err != nil {
		t.Fatalf("idempotency state: %v", err)
	}
	if !exists {
		t.Fatalf("expected identity cached after observing remote establishment, got exists=%v", exists)
	}

	active := activeWorkCells(t, a.CellarStore())
	if len(active) != 0 {
		t.Fatalf("expected the sequence to terminate immediately at Step 1, got %d active cells", len(active))
	}
}

func TestNewRequiresIdempotencyRemoteWhenFirestoreDisabled(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "no-remote.db")
	_, err := app.New(app.Config{
		DBPath:      dbPath,
		PollDelay:   5 * time.Millisecond,
		Logger:      testLogger(),
		GroupSource: groupcachetest.New(),
		EmailClient: emailplugin.ClientDummy,
	})
	if err == nil {
		t.Fatal("expected app.New to fail fast without a durable idempotency remote")
	}
}

func TestStartupFailureBlocksListeners(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "startup-fail.db")
	_, err := app.New(app.Config{
		DBPath:            dbPath,
		PollDelay:         5 * time.Millisecond,
		Logger:            testLogger(),
		IdempotencyRemote: firebaseidempotencytest.NewInMemoryRemoteStandIn(true),
		GroupSource:       groupcachetest.New(),
		CompletionActions: completionactionstest.New(),
		EmailClient:       emailplugin.ClientDummy,
		Push:              pushplugin.Options{Client: pushplugin.ClientDummy},
		StartupComponentChecks: []func(*basestore.Store) error{
			func(*basestore.Store) error { return errors.New("synthetic startup failure") },
		},
	})
	if err == nil {
		t.Fatal("expected startup failure")
	}

	db, openErr := sql.Open("sqlite", dbPath)
	if openErr != nil {
		t.Fatalf("open db: %v", openErr)
	}
	defer db.Close()

	mustTable(t, db, "cells")
	var cells int
	if err := db.QueryRow(`SELECT COUNT(*) FROM cells`).Scan(&cells); err != nil {
		t.Fatalf("count cells: %v", err)
	}
	if cells != 0 {
		t.Fatalf("expected no listener-created cells after startup failure, got %d", cells)
	}
}

func TestRestartRecoversClaimedCells(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "restart.db")
	a1 := mustNewApp(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil)

	if err := enqueueNewPoll(t, a1, "poll-restart"); err != nil {
		t.Fatalf("enqueue new poll: %v", err)
	}

	claimed, ok, err := a1.CellarStore().ClaimNext(time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("claim cell before crash simulation: ok=%v err=%v", ok, err)
	}
	if claimed.State != cellar.CellStateClaimed {
		t.Fatalf("expected claimed state, got %s", claimed.State)
	}
	if err := a1.Close(); err != nil {
		t.Fatalf("close first app: %v", err)
	}

	a2 := mustNewApp(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil)
	defer a2.Close()

	runUntil(t, a2, func() bool { return len(activeWorkCells(t, a2.CellarStore())) == 0 })

	active := activeWorkCells(t, a2.CellarStore())
	if len(active) != 0 {
		t.Fatalf("expected recovered claimed cell to be fully processed, got %d active cells", len(active))
	}
}

func TestCloseStopsSchedulerBeforeClosingSQLite(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "shutdown.db")
	a := mustNewApp(t, dbPath, firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil)

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- a.Run(runCtx)
	}()

	time.Sleep(60 * time.Millisecond)
	if err := a.Close(); err != nil {
		t.Fatalf("close app: %v", err)
	}
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return after close")
	}
}

func TestCloseCancelsInFlightSchedulerWork(t *testing.T) {
	t.Parallel()

	remote := &blockingHasKeyRemote{
		delegate: firebaseidempotencytest.NewInMemoryRemoteStandIn(true),
		started:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	a := mustNewApp(t, filepath.Join(t.TempDir(), "shutdown-in-flight.db"), remote, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = a.Close()
	})
	if err := enqueueNewPoll(t, a, "shutdown-in-flight"); err != nil {
		t.Fatalf("enqueue new poll: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()

	select {
	case <-remote.started:
	case <-time.After(5 * time.Second):
		t.Fatal("idempotency check did not start")
	}
	if err := a.Close(); err != nil {
		t.Fatalf("close app: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("run returned error after close: %v", err)
	}
}

func TestSchedulerCancellationErrorWithoutShutdownIsReported(t *testing.T) {
	t.Parallel()

	remote := &ambiguousClaimRemote{
		createStarted: make(chan struct{}),
		releaseCreate: make(chan struct{}),
		lookupCalled:  make(chan struct{}),
		createErr:     context.Canceled,
	}
	close(remote.releaseCreate)
	a := mustNewApp(t, filepath.Join(t.TempDir(), "scheduler-error.db"), remote, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = a.Close()
	})
	if err := enqueueNewPoll(t, a, "scheduler-error"); err != nil {
		t.Fatalf("enqueue new poll: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run error = %v, want context canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not report scheduler error")
	}
}

func mustNewApp(
	t *testing.T,
	dbPath string,
	remote firebaseidempotency.Remote,
	startupChecks []func(*basestore.Store) error,
) *app.App {
	t.Helper()
	return mustNewAppWithLogger(t, dbPath, remote, startupChecks, nil)
}

// testConfig supplies every external collaborator as a stand-in, so the app wires up
// without Firestore. Durable Timers are always scheduled, so assertions about
// application work must use activeWorkCells.
func autocompleteScheduleGroupSource() *groupcachetest.Source {
	return groupcachetest.NewWithDocuments(groupcache.Document{
		ID: "test-default-group",
		Data: map[string]any{
			"name":       "ampubnight",
			"visibility": "public",
			"automatic_meet_completion_schedule": map[string]any{
				"frequency": "daily",
				"interval":  int64(1),
				"time":      "16:00",
				"timezone":  "Europe/London",
			},
		},
	})
}

func testConfig(t *testing.T, dbPath string, remote firebaseidempotency.Remote) app.Config {
	t.Helper()

	recurrenceService, err := recurrencetest.New(time.Now())
	if err != nil {
		t.Fatalf("new recurrence stand-in: %v", err)
	}

	return app.Config{
		DBPath:                    dbPath,
		AuthVerifier:              testAuthVerifier{},
		CursorSigningKey:          []byte("test-only-cursor-signing-key-32-bytes"),
		PollDelay:                 5 * time.Millisecond,
		IdempotencyRemote:         remote,
		RecurrenceService:         recurrenceService,
		VenueSource:               venuecachetest.New(),
		GroupSource:               groupcachetest.New(),
		NotificationProfileSource: notificationprofiletest.New(),
		EventVenueSource:          eventvenuestest.New(),
		NewPollSource:             newpollstest.New(),
		CompletedPollSource:       completedpollstest.New(),
		AutocompleteSource:        autocompletetest.New(),
		PushSources:               pushsourcestest.New(),
		ChatMessageSource:         chatmessagestest.New(),
		PushTestSource:            pushtesttest.New(),
		NotificationMirrorSource:  notificationmirrortest.New(),
		TestEmailSource:           testemailtest.New(),
		CompletionActions:         completionactionstest.New(),
		EmailClient:               emailplugin.ClientDummy,
		Push:                      pushplugin.Options{Client: pushplugin.ClientDummy},
	}
}

// activeWorkCells lists application work, excluding durable timer records and
// daily auto-completion discovery emitted at startup or by the scheduled timer.
func activeWorkCells(t *testing.T, store cellar.Store) []cellar.Cell {
	t.Helper()
	active, err := store.ListActive()
	if err != nil {
		t.Fatalf("list active: %v", err)
	}
	work := make([]cellar.Cell, 0, len(active))
	for _, cell := range active {
		if strings.HasPrefix(string(cell.ID), "timer:") {
			continue
		}
		dailyAutoCompletion := false
		for _, step := range cell.Steps {
			if step.HandlerName == autocomplete.HandlerDiscovery || step.HandlerName == truths.DailyPollAutoCompleteDueFanout || bytes.Contains(step.Payload, []byte(truths.DailyPollAutoCompleteDueFanout)) {
				dailyAutoCompletion = true
				break
			}
		}
		if dailyAutoCompletion {
			continue
		}
		work = append(work, cell)
	}
	return work
}

func TestActiveWorkCellsExcludesDailyAutoCompletionDiscovery(t *testing.T) {
	application := mustNewApp(t, filepath.Join(t.TempDir(), "active-work.db"), firebaseidempotencytest.NewInMemoryRemoteStandIn(true), nil)
	defer application.Close()

	definition, err := cellar.NewCellDefinition(autocomplete.HandlerDiscovery, truths.DailyPollAutoCompleteDue{ObservedOn: "2026-11-13"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := definition.CellRequest()
	if err != nil {
		t.Fatal(err)
	}
	if err := application.AddCell(request); err != nil {
		t.Fatal(err)
	}
	if work := activeWorkCells(t, application.CellarStore()); len(work) != 0 {
		t.Fatalf("daily auto-completion discovery counted as application work: %v", work)
	}

	if err := enqueueNewPoll(t, application, "poll-1"); err != nil {
		t.Fatal(err)
	}
	work := activeWorkCells(t, application.CellarStore())
	if len(work) != 1 || work[0].Steps[0].HandlerName == autocomplete.HandlerDiscovery {
		t.Fatalf("expected only poll application work: %v", work)
	}
}

func mustNewAppWithLogger(
	t *testing.T,
	dbPath string,
	remote firebaseidempotency.Remote,
	startupChecks []func(*basestore.Store) error,
	logOutput io.Writer,
) *app.App {
	t.Helper()

	logger := testLogger()
	if logOutput != nil {
		logger = slog.New(slog.NewJSONHandler(logOutput, nil))
	}

	cfg := testConfig(t, dbPath, remote)
	cfg.Logger = logger
	cfg.StartupComponentChecks = startupChecks

	a, err := app.New(cfg)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	return a
}

func runUntil(t *testing.T, application *app.App, ready func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan struct{})
	var runErr error
	go func() {
		runErr = application.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
			if runErr != nil {
				t.Errorf("run app: %v", runErr)
			}
		case <-time.After(5 * time.Second):
			t.Error("app did not stop after cancellation")
		}
	}()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-done:
			t.Fatalf("app stopped before the expected state: %v", runErr)
		case <-ctx.Done():
			t.Fatal("timed out waiting for the expected app state")
		case <-ticker.C:
		}
	}
}

func enqueueNewPoll(t *testing.T, application *app.App, pollID string) error {
	t.Helper()
	envelope, err := truths.NewEnvelope(truths.PollOpenedFanout, truths.PollObservedPayload{PollID: pollID})
	if err != nil {
		return err
	}
	request, err := firebaseidempotency.NewCellRequest("PollOpened", pollID, envelope)
	if err != nil {
		return err
	}
	return application.AddCell(request)
}

func mustTable(t *testing.T, db *sql.DB, tableName string) {
	t.Helper()
	var name string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, tableName).Scan(&name)
	if err != nil {
		t.Fatalf("expected table %s: %v", tableName, err)
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}
