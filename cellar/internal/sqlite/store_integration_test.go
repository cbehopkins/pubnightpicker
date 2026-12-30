package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cellar/pkg/cellar"
	moderncsqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestStoreAddPreservesID(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()
	request := cellar.CellRequest{
		ID:    "background-worker",
		Steps: []cellar.CellStep{{HandlerName: "worker", Payload: []byte("payload")}},
	}

	if _, err := store.Add([]cellar.CellRequest{request}); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	got, err := store.Get(request.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.ID != request.ID {
		t.Fatalf("Get().ID = %q, want %q", got.ID, request.ID)
	}
	if got.Steps[0].HandlerName != request.Steps[0].HandlerName {
		t.Fatalf("Get().Steps[0].HandlerName = %q, want %q", got.Steps[0].HandlerName, request.Steps[0].HandlerName)
	}
}

func TestStoreAddRejectsExistingID(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()
	request := cellar.CellRequest{ID: "background-worker", Steps: []cellar.CellStep{{HandlerName: "worker"}}}

	if _, err := store.Add([]cellar.CellRequest{request}); err != nil {
		t.Fatalf("first Add() error = %v", err)
	}
	if _, err := store.Add([]cellar.CellRequest{request}); !errors.Is(err, cellar.ErrCellAlreadyExists) {
		t.Fatalf("second Add() error = %v, want ErrCellAlreadyExists", err)
	}
}

func TestStoreAddPropagatesUnrelatedUniqueConstraint(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()
	if _, err := store.DB().Exec(`CREATE UNIQUE INDEX cells_steps_unique ON cells(steps)`); err != nil {
		t.Fatalf("Store.DB().Exec(CREATE UNIQUE INDEX cells_steps_unique) error = %v, want nil", err)
	}

	request := cellar.CellRequest{Steps: []cellar.CellStep{{HandlerName: "worker"}}}
	if _, err := store.Add([]cellar.CellRequest{{ID: "first", Steps: request.Steps}}); err != nil {
		t.Fatalf("Store.Add(request ID=%q) error = %v, want nil", "first", err)
	}
	_, err := store.Add([]cellar.CellRequest{{ID: "second", Steps: request.Steps}})
	if err == nil {
		t.Fatalf("Store.Add(request ID=%q) error = nil, want unrelated UNIQUE constraint error", "second")
	}
	if errors.Is(err, cellar.ErrCellAlreadyExists) {
		t.Fatalf("Store.Add(request ID=%q) error = %v, want unrelated UNIQUE constraint error", "second", err)
	}
	var sqliteErr *moderncsqlite.Error
	if !errors.As(err, &sqliteErr) {
		t.Fatalf("Store.Add(request ID=%q) error type = %T, want *sqlite.Error", "second", err)
	}
	if sqliteErr.Code() != sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		t.Fatalf("Store.Add(request ID=%q) SQLite code = %d, want %d", "second", sqliteErr.Code(), sqlite3.SQLITE_CONSTRAINT_UNIQUE)
	}
}

func TestIsCellIDPrimaryKeyViolationRecognizesWrappedSQLiteError(t *testing.T) {
	store := mustOpenStore(t, filepath.Join(t.TempDir(), "cells.db"))
	defer func() { _ = store.Close() }()
	if _, err := store.Add([]cellar.CellRequest{{ID: "existing", Steps: []cellar.CellStep{{HandlerName: "worker"}}}}); err != nil {
		t.Fatalf("Store.Add(request ID=%q) error = %v, want nil", "existing", err)
	}

	_, err := store.DB().Exec(
		`INSERT INTO cells (id, steps, current_step, state) VALUES (?, ?, ?, ?)`,
		"existing", []byte(`[]`), 0, string(cellar.CellStateReady),
	)
	if err == nil {
		t.Fatalf("Store.DB().Exec(INSERT cell ID=%q) error = nil, want primary-key constraint error", "existing")
	}
	var sqliteErr *moderncsqlite.Error
	if !errors.As(err, &sqliteErr) {
		t.Fatalf("Store.DB().Exec(INSERT cell ID=%q) error type = %T, want *sqlite.Error", "existing", err)
	}
	if sqliteErr.Code() != sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		t.Fatalf("Store.DB().Exec(INSERT cell ID=%q) SQLite code = %d, want %d", "existing", sqliteErr.Code(), sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY)
	}
	wrappedErr := fmt.Errorf("insert cell: %w", err)
	if !isCellIDPrimaryKeyViolation(wrappedErr) {
		t.Fatalf("isCellIDPrimaryKeyViolation(wrapped duplicate INSERT error %v) = false, want true", wrappedErr)
	}
}

func TestIsCellIDPrimaryKeyViolationIgnoresMisleadingUniqueText(t *testing.T) {
	err := errors.New("application rejected value: unique name required")
	if isCellIDPrimaryKeyViolation(err) {
		t.Fatalf("isCellIDPrimaryKeyViolation(%v) = true, want false", err)
	}
}

func TestStoreAddDuplicateIDsIsAtomic(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()
	requests := []cellar.CellRequest{
		{ID: "worker", Steps: []cellar.CellStep{{HandlerName: "first"}}},
		{ID: "worker", Steps: []cellar.CellStep{{HandlerName: "second"}}},
	}

	if _, err := store.Add(requests); !errors.Is(err, cellar.ErrCellAlreadyExists) {
		t.Fatalf("Add() error = %v, want ErrCellAlreadyExists", err)
	}
	if _, err := store.Get("worker"); !errors.Is(err, cellar.ErrCellNotFound) {
		t.Fatalf("Get() error = %v, want ErrCellNotFound", err)
	}
}

func TestStoreDBAccessorReturnsUnderlyingConnection(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	if store.DB() == nil {
		t.Fatal("Store.DB() = nil, want underlying database connection")
	}
}

func TestStorePersistsAcrossReopen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")

	store := mustOpenStore(t, dbPath)
	ids, err := store.Add([]cellar.CellRequest{{
		Steps: []cellar.CellStep{{HandlerName: "send-email", Payload: []byte("hello")}},
	}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened := mustOpenStore(t, dbPath)
	defer func() { _ = reopened.Close() }()

	got, err := reopened.Get(ids[0])
	if err != nil {
		t.Fatalf("Get() after reopen error = %v", err)
	}
	if got.ID != ids[0] {
		t.Fatalf("Get().ID = %q, want %q", got.ID, ids[0])
	}
	if got.State != cellar.CellStateReady {
		t.Fatalf("Get().State = %q, want %q", got.State, cellar.CellStateReady)
	}
}

func TestStoreResultApplierUsesInjectedClockForSequenceRetry(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()
	initial := time.Date(2026, time.January, 2, 12, 0, 0, 0, time.UTC)
	clock := &cellarClock{now: initial}
	ids, err := store.Add([]cellar.CellRequest{{
		Steps: []cellar.CellStep{
			{HandlerName: "example.first", Payload: []byte(`{}`)},
			{HandlerName: "example.second", Payload: []byte(`{}`)},
		},
	}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	claimed, ok, err := store.ClaimNext(initial)
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%t, %v), want a claimed sequence", ok, err)
	}

	const delay = 5 * time.Minute
	applier := cellar.NewStoreResultApplierWithClock(store, clock)
	if err := applier.ApplyResult(context.Background(), claimed, cellar.RetrySequence{Delay: delay}); err != nil {
		t.Fatalf("ApplyResult() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	store = mustOpenStore(t, dbPath)
	cell, err := store.Get(ids[0])
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	wantDue := initial.Add(delay)
	if cell.NotBefore == nil || !cell.NotBefore.Equal(wantDue) {
		t.Fatalf("sequence retry deadline = %v, want %s", cell.NotBefore, wantDue)
	}
	if cell.CurrentStep != 0 {
		t.Fatalf("sequence current step = %d, want 0", cell.CurrentStep)
	}
	clock.Set(initial.Add(delay - time.Second))
	if _, ok, err := store.ClaimNext(clock.Now()); err != nil || ok {
		t.Fatalf("ClaimNext() before retry deadline = (%t, %v), want no claim", ok, err)
	}
	clock.Set(wantDue)
	if _, ok, err := store.ClaimNext(clock.Now()); err != nil || !ok {
		t.Fatalf("ClaimNext() at retry deadline = (%t, %v), want a claim", ok, err)
	}
}

type cellarClock struct {
	now time.Time
}

func (c *cellarClock) Now() time.Time {
	return c.now
}

func (c *cellarClock) Set(now time.Time) {
	c.now = now
}

func TestStoreCompleteWithChildrenIsAtomic(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	_, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "parent"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed cell", parent, ok, err)
	}

	err = store.Complete(parent.ID, []cellar.CellRequest{
		{Steps: []cellar.CellStep{{HandlerName: "child-a", Payload: []byte("a")}}},
		{Steps: []cellar.CellStep{{HandlerName: "child-b", Payload: []byte("b")}}},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}

	if _, err := store.Get(parent.ID); err != cellar.ErrCellNotFound {
		t.Fatalf("Get(parent) err = %v, want ErrCellNotFound", err)
	}

	active, err := store.ListActive()
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if len(active) != 2 {
		t.Fatalf("len(ListActive()) = %d, want 2", len(active))
	}
	for _, cell := range active {
		if cell.State != cellar.CellStateReady {
			t.Fatalf("child state = %q, want %q", cell.State, cellar.CellStateReady)
		}
	}
}

func TestStoreCompleteIdentifiedChildCollisionLeavesStateUnchanged(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	_, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "parent"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if _, err := store.Add([]cellar.CellRequest{{ID: "stable-child", Steps: []cellar.CellStep{{HandlerName: "existing"}}}}); err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed parent", parent, ok, err)
	}

	err = store.Complete(parent.ID, []cellar.CellRequest{{ID: "stable-child", Steps: []cellar.CellStep{{HandlerName: "replacement"}}}})
	if !errors.Is(err, cellar.ErrCellAlreadyExists) {
		t.Fatalf("Complete() error = %v, want ErrCellAlreadyExists", err)
	}

	persisted, err := store.Get(parent.ID)
	if err != nil {
		t.Fatalf("Get(parent) error = %v", err)
	}
	if persisted.State != cellar.CellStateClaimed {
		t.Fatalf("parent state = %q, want %q", persisted.State, cellar.CellStateClaimed)
	}
}

func TestStoreApplyResultDuplicateChildIDLeavesStateUnchanged(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	if _, err := store.Add([]cellar.CellRequest{{ID: "a-parent", Steps: []cellar.CellStep{{HandlerName: "parent"}}}}); err != nil {
		t.Fatalf("Store.Add(parent ID=%q) error = %v, want nil", "a-parent", err)
	}
	if _, err := store.Add([]cellar.CellRequest{{ID: "z-child", Steps: []cellar.CellStep{{HandlerName: "existing"}}}}); err != nil {
		t.Fatalf("Store.Add(child ID=%q) error = %v, want nil", "z-child", err)
	}
	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("Store.ClaimNext(now) = (%v, %t, %v), want claimed parent ID=%q", parent, ok, err, "a-parent")
	}

	err = store.ApplyResultAt(parent, cellar.Complete{NewCells: []cellar.CellRequest{{
		ID: "z-child", Steps: []cellar.CellStep{{HandlerName: "replacement"}},
	}}}, time.Now())
	if !errors.Is(err, cellar.ErrCellAlreadyExists) {
		t.Fatalf("Store.ApplyResultAt(parent ID=%q, child ID=%q) error = %v, want ErrCellAlreadyExists", parent.ID, "z-child", err)
	}

	persistedParent, err := store.Get(parent.ID)
	if err != nil {
		t.Fatalf("Store.Get(parent ID=%q) error = %v, want nil", parent.ID, err)
	}
	if persistedParent.State != cellar.CellStateClaimed {
		t.Fatalf("Store.Get(parent ID=%q).State = %q, want %q", parent.ID, persistedParent.State, cellar.CellStateClaimed)
	}
	persistedChild, err := store.Get("z-child")
	if err != nil {
		t.Fatalf("Store.Get(child ID=%q) error = %v, want nil", "z-child", err)
	}
	if persistedChild.Steps[0].HandlerName != "existing" {
		t.Fatalf("Store.Get(child ID=%q).Steps[0].HandlerName = %q, want %q", "z-child", persistedChild.Steps[0].HandlerName, "existing")
	}
}

func TestStoreConcurrentClaimNextNoDoubleClaim(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()
	otherStore := mustOpenStore(t, dbPath)
	defer func() { _ = otherStore.Close() }()

	_, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "one"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	const workers = 32
	results := make(chan cellar.CellID, workers)
	start := make(chan struct{})

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		claimStore := store
		if i%2 != 0 {
			claimStore = otherStore
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			cell, ok, claimErr := claimStore.ClaimNext(time.Now())
			if claimErr != nil {
				t.Errorf("ClaimNext() error = %v", claimErr)
				return
			}
			if ok {
				results <- cell.ID
			}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	count := 0
	for range results {
		count++
	}
	if count != 1 {
		t.Fatalf("claimed count = %d, want 1", count)
	}
}

func TestStoreCompleteAppliesApplicationWorkAtomically(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	_, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "parent"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed cell", parent, ok, err)
	}

	_, err = store.db.Exec(`CREATE TABLE app_state (id TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	if err != nil {
		t.Fatalf("CREATE TABLE app_state error = %v", err)
	}

	err = store.Complete(
		parent.ID,
		[]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "child"}}}},
		cellar.ApplicationWork(func(tx cellar.ApplicationTx) error {
			return tx.Exec(`INSERT INTO app_state (id, value) VALUES (?, ?)`, "one", "ok")
		}),
		cellar.ApplicationWork(func(tx cellar.ApplicationTx) error {
			return tx.Exec(`INSERT INTO app_state (id, value) VALUES (?, ?)`, "two", "ok")
		}),
	)
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}

	if _, err := store.Get(parent.ID); err != cellar.ErrCellNotFound {
		t.Fatalf("Get(parent) err = %v, want ErrCellNotFound", err)
	}

	var count int
	err = store.db.QueryRow(`SELECT COUNT(*) FROM app_state`).Scan(&count)
	if err != nil {
		t.Fatalf("Query app_state count error = %v", err)
	}
	if count != 2 {
		t.Fatalf("app_state rows = %d, want 2", count)
	}
}

func TestStoreRetireReadyCellAppliesWorkAtomically(t *testing.T) {
	store := mustOpenStore(t, filepath.Join(t.TempDir(), "cells.db"))
	defer func() { _ = store.Close() }()
	ids, err := store.Add([]cellar.CellRequest{
		{ID: "retire", Steps: []cellar.CellStep{{HandlerName: "retire"}}},
		{ID: "rollback", Steps: []cellar.CellStep{{HandlerName: "rollback"}}},
		{ID: "claimed", Steps: []cellar.CellStep{{HandlerName: "claimed"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TABLE app_state (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if err := store.RetireReadyCell(ids[0], func(tx cellar.ApplicationTx) error {
		return tx.Exec(`INSERT INTO app_state(id) VALUES (?)`, "retired")
	}); err != nil {
		t.Fatalf("RetireReadyCell() error = %v", err)
	}
	if _, err := store.Get(ids[0]); !errors.Is(err, cellar.ErrCellNotFound) {
		t.Fatalf("Get(retired) error = %v, want ErrCellNotFound", err)
	}

	workErr := errors.New("cache row did not match")
	if err := store.RetireReadyCell(ids[1], func(tx cellar.ApplicationTx) error {
		if err := tx.Exec(`INSERT INTO app_state(id) VALUES (?)`, "rolled-back"); err != nil {
			return err
		}
		return workErr
	}); !errors.Is(err, workErr) {
		t.Fatalf("RetireReadyCell() error = %v, want %v", err, workErr)
	}
	if got, err := store.Get(ids[1]); err != nil || got.State != cellar.CellStateReady {
		t.Fatalf("Get(rollback) = (%+v, %v), want READY cell", got, err)
	}
	var rows int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM app_state`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("app_state rows = %d, want only the committed retirement", rows)
	}

	claimed, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok || claimed.ID != ids[2] {
		t.Fatalf("ClaimNext() = (%+v, %t, %v), want claimed cell %q", claimed, ok, err, ids[2])
	}
	if err := store.RetireReadyCell(ids[2], nil); !errors.Is(err, cellar.ErrCellNotReady) {
		t.Fatalf("RetireReadyCell(claimed) error = %v, want ErrCellNotReady", err)
	}
	if err := store.RetireReadyCell("missing", nil); !errors.Is(err, cellar.ErrCellNotFound) {
		t.Fatalf("RetireReadyCell(missing) error = %v, want ErrCellNotFound", err)
	}
}

func TestStoreRecoverMovesClaimedCellsToReady(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	ids, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "ready"}}}, {Steps: []cellar.CellStep{{HandlerName: "claimed"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	claimed, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed cell", claimed, ok, err)
	}
	if claimed.ID != ids[0] {
		t.Fatalf("ClaimNext().ID = %q, want %q", claimed.ID, ids[0])
	}

	if err := store.Recover(); err != nil {
		t.Fatalf("Recover() error = %v", err)
	}

	active, err := store.ListActive()
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if len(active) != 2 {
		t.Fatalf("len(ListActive()) = %d, want 2", len(active))
	}
	for _, cell := range active {
		if cell.State != cellar.CellStateReady {
			t.Fatalf("state after Recover() = %q, want %q", cell.State, cellar.CellStateReady)
		}
	}
}

func TestStoreCompleteSupportsContextAwareApplicationWork(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	_, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "parent"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed cell", parent, ok, err)
	}

	_, err = store.db.Exec(`CREATE TABLE app_state (id TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	if err != nil {
		t.Fatalf("CREATE TABLE app_state error = %v", err)
	}

	err = store.Complete(
		parent.ID,
		[]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "child"}}}},
		cellar.ApplicationWork(func(tx cellar.ApplicationTx) error {
			return tx.ExecContext(context.Background(), `INSERT INTO app_state (id, value) VALUES (?, ?)`, "one", "ok")
		}),
	)
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}

	var count int
	err = store.db.QueryRow(`SELECT COUNT(*) FROM app_state`).Scan(&count)
	if err != nil {
		t.Fatalf("Query app_state count error = %v", err)
	}
	if count != 1 {
		t.Fatalf("app_state rows = %d, want 1", count)
	}
}

func TestStoreCompleteRollsBackOnApplicationWorkError(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	_, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "parent"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed cell", parent, ok, err)
	}

	_, err = store.db.Exec(`CREATE TABLE app_state (id TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	if err != nil {
		t.Fatalf("CREATE TABLE app_state error = %v", err)
	}

	err = store.Complete(parent.ID, nil, cellar.ApplicationWork(func(tx cellar.ApplicationTx) error {
		execErr := tx.Exec(`INSERT INTO app_state (id, value) VALUES (?, ?)`, "one", "ok")
		if execErr != nil {
			return execErr
		}
		return errors.New("boom")
	}))
	if err == nil {
		t.Fatal("Complete() error = nil, want application work failure")
	}

	got, err := store.Get(parent.ID)
	if err != nil {
		t.Fatalf("Get(parent) error = %v", err)
	}
	if got.State != cellar.CellStateClaimed {
		t.Fatalf("Get(parent).State = %q, want %q", got.State, cellar.CellStateClaimed)
	}

	var count int
	err = store.db.QueryRow(`SELECT COUNT(*) FROM app_state`).Scan(&count)
	if err != nil {
		t.Fatalf("Query app_state count error = %v", err)
	}
	if count != 0 {
		t.Fatalf("app_state rows = %d, want 0", count)
	}
}

func TestStoreKillAppliesChildrenAndApplicationWorkAtomically(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	ids, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "parent"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed cell", parent, ok, err)
	}
	if _, err := store.db.Exec(`CREATE TABLE app_state (id TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatalf("CREATE TABLE app_state error = %v", err)
	}

	err = store.ApplyResult(parent, cellar.Kill{
		NewCells: []cellar.CellRequest{{ID: "cleanup", Steps: []cellar.CellStep{{HandlerName: "cleanup"}}}},
		ApplicationWork: []cellar.ApplicationWork{func(tx cellar.ApplicationTx) error {
			return tx.Exec(`INSERT INTO app_state (id, value) VALUES (?, ?)`, "killed", "yes")
		}},
	})
	if err != nil {
		t.Fatalf("ApplyResult() error = %v", err)
	}
	if _, err := store.Get(ids[0]); !errors.Is(err, cellar.ErrCellNotFound) {
		t.Fatalf("Get(parent) error = %v, want ErrCellNotFound", err)
	}
	if _, err := store.Get("cleanup"); err != nil {
		t.Fatalf("Get(child) error = %v", err)
	}
	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM app_state`).Scan(&count); err != nil {
		t.Fatalf("query app_state error = %v", err)
	}
	if count != 1 {
		t.Fatalf("app_state rows = %d, want 1", count)
	}
}

func TestStoreRetryAppliesChildrenBeforeRequeue(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	_, err := store.Add([]cellar.CellRequest{{Steps: []cellar.CellStep{{HandlerName: "parent"}}}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	parent, ok, err := store.ClaimNext(time.Now())
	if err != nil || !ok {
		t.Fatalf("ClaimNext() = (%v, %v, %v), want claimed cell", parent, ok, err)
	}

	err = store.ApplyResult(parent, cellar.Retry{
		NewCells: []cellar.CellRequest{{ID: "audit", Steps: []cellar.CellStep{{HandlerName: "audit"}}}},
	})
	if err != nil {
		t.Fatalf("ApplyResult() error = %v", err)
	}
	persisted, err := store.Get(parent.ID)
	if err != nil {
		t.Fatalf("Get(parent) error = %v", err)
	}
	if persisted.State != cellar.CellStateReady {
		t.Fatalf("parent state = %q, want %q", persisted.State, cellar.CellStateReady)
	}
	if _, err := store.Get("audit"); err != nil {
		t.Fatalf("Get(child) error = %v", err)
	}
}

func TestInspectorIntegrationWithSQLiteStore(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cells.db")
	store := mustOpenStore(t, dbPath)
	defer func() { _ = store.Close() }()

	payload, err := json.Marshal(map[string]any{"user": "alice", "attempt": float64(1)})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	_, err = store.Add([]cellar.CellRequest{{
		Steps: []cellar.CellStep{{HandlerName: "send-email", Payload: payload}},
	}})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}

	inspector := cellar.NewCellInspector()
	inspector.RegisterDecoder("send-email", cellar.JSONAnyDecoder())

	inspections, err := inspector.InspectAll(store)
	if err != nil {
		t.Fatalf("InspectAll() error = %v", err)
	}
	if len(inspections) != 1 {
		t.Fatalf("len(InspectAll()) = %d, want 1", len(inspections))
	}
	if inspections[0].DecodeError != nil {
		t.Fatalf("DecodeError = %v, want nil", inspections[0].DecodeError)
	}
	if inspections[0].PayloadFormat != "json" {
		t.Fatalf("PayloadFormat = %q, want json", inspections[0].PayloadFormat)
	}
}

func mustOpenStore(t *testing.T, dbPath string) *Store {
	t.Helper()

	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout("+defaultBusyTimeout+")&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}

	store, err := NewStore(db, cellar.NewSequentialAllocator("test-", 1))
	if err != nil {
		_ = db.Close()
		t.Fatalf("NewStore() error = %v", err)
	}
	return store
}
