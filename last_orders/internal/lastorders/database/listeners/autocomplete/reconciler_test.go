package autocomplete

import (
	"context"
	"testing"
	"time"

	"cellar/pkg/cellar"
)

func intPointer(value int) *int {
	return &value
}

type fakeTimerHandle struct {
	schedules []*cellar.CalendarSchedule
	disabled  int
}

func (h *fakeTimerHandle) Reschedule(_ context.Context, schedule *cellar.CalendarSchedule) error {
	copySchedule := *schedule
	h.schedules = append(h.schedules, &copySchedule)
	return nil
}

func (h *fakeTimerHandle) Disable(_ context.Context, _ time.Time) error {
	h.disabled++
	return nil
}

type fakeTimerRuntime struct {
	timers map[string]*fakeTimerHandle
}

func (r *fakeTimerRuntime) ReconcileTimer(_ context.Context, name cellar.HandlerName, schedule *cellar.CalendarSchedule, _ time.Time) (TimerHandle, error) {
	handle := r.timers[string(name)]
	if handle == nil {
		handle = &fakeTimerHandle{}
		r.timers[string(name)] = handle
	}
	if len(handle.schedules) == 0 {
		handle.schedules = append(handle.schedules, schedule)
	} else {
		if err := handle.Reschedule(context.Background(), schedule); err != nil {
			return nil, err
		}
	}
	return handle, nil
}

func (r *fakeTimerRuntime) DisableTimer(name cellar.HandlerName, revision time.Time) error {
	handle := r.timers[string(name)]
	if handle != nil {
		return handle.Disable(context.Background(), revision)
	}
	return nil
}

func TestScheduleReconcilerRejectsUnknownAndInvalidPersistedScheduleFields(t *testing.T) {
	runtime := &fakeTimerRuntime{timers: make(map[string]*fakeTimerHandle)}
	reconciler, err := NewScheduleReconciler(runtime)
	if err != nil {
		t.Fatalf("NewScheduleReconciler() error = %v", err)
	}

	for name, data := range map[string]map[string]any{
		"unknown field": {
			"frequency": "daily", "time": "16:00", "timezone": "Europe/London", "unexpected": true,
		},
		"invalid combination": {
			"frequency": "weekly", "time": "16:00", "timezone": "Europe/London",
		},
		"invalid interval": {
			"frequency": "daily", "interval": int64(0), "time": "16:00", "timezone": "Europe/London",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := reconciler.ReconcileDocument(context.Background(), "group-a", map[string]any{
				"automatic_meet_completion_schedule": data,
			}, time.Unix(10, 0))
			if err == nil {
				t.Fatal("ReconcileDocument() error = nil, want invalid schedule error")
			}
			if len(runtime.timers) != 0 {
				t.Fatal("invalid schedule created a timer")
			}
		})
	}
}

func TestScheduleReconcilerAdvancesRevisionForUnchangedSchedule(t *testing.T) {
	runtime := &fakeTimerRuntime{timers: make(map[string]*fakeTimerHandle)}
	reconciler, err := NewScheduleReconciler(runtime)
	if err != nil {
		t.Fatalf("NewScheduleReconciler() error = %v", err)
	}

	daily := &cellar.CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: "Europe/London"}
	if err := reconciler.Reconcile(context.Background(), "group-a", daily, time.Unix(10, 0)); err != nil {
		t.Fatalf("add schedule: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", cloneCalendarSchedule(daily), time.Unix(20, 0)); err != nil {
		t.Fatalf("repeat schedule at newer revision: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", nil, time.Unix(15, 0)); err != nil {
		t.Fatalf("stale removal: %v", err)
	}

	handle := runtime.timers["autocomplete.group.group-a"]
	if handle == nil {
		t.Fatal("group timer was not created")
	}
	if handle.disabled != 0 {
		t.Fatalf("stale removal disabled timer %d times, want 0", handle.disabled)
	}
}

func TestScheduleReconcilerOutOfOrderEditAndRemovalCannotOverwriteNewerState(t *testing.T) {
	runtime := &fakeTimerRuntime{timers: make(map[string]*fakeTimerHandle)}
	reconciler, err := NewScheduleReconciler(runtime)
	if err != nil {
		t.Fatalf("NewScheduleReconciler() error = %v", err)
	}

	daily := &cellar.CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: "Europe/London"}
	weekly := &cellar.CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "12:30", Timezone: "Europe/London"}
	if err := reconciler.Reconcile(context.Background(), "group-a", weekly, time.Unix(20, 0)); err != nil {
		t.Fatalf("newer edit: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", nil, time.Unix(15, 0)); err != nil {
		t.Fatalf("stale removal: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", daily, time.Unix(10, 0)); err != nil {
		t.Fatalf("stale edit: %v", err)
	}

	handle := runtime.timers["autocomplete.group.group-a"]
	if handle == nil {
		t.Fatal("group timer was not created")
	}
	if handle.disabled != 0 {
		t.Fatalf("stale operations disabled timer %d times, want 0", handle.disabled)
	}
	if len(handle.schedules) != 1 || handle.schedules[0].Frequency != "weekly" {
		t.Fatalf("timer schedule = %+v, want newer weekly edit only", handle.schedules)
	}

	if err := reconciler.Reconcile(context.Background(), "group-a", nil, time.Unix(30, 0)); err != nil {
		t.Fatalf("newer removal: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", daily, time.Unix(25, 0)); err != nil {
		t.Fatalf("stale edit after removal: %v", err)
	}
	if handle.disabled != 1 {
		t.Fatalf("newer removal disable count = %d, want 1", handle.disabled)
	}
	if len(handle.schedules) != 1 {
		t.Fatalf("stale edit recreated timer schedule operations, got %d", len(handle.schedules))
	}
}

func TestScheduleReconcilerAddEditAndRemoveDoNotPerformImmediateDiscovery(t *testing.T) {
	runtime := &fakeTimerRuntime{timers: make(map[string]*fakeTimerHandle)}
	reconciler, err := NewScheduleReconciler(runtime)
	if err != nil {
		t.Fatalf("NewScheduleReconciler() error = %v", err)
	}

	daily := &cellar.CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: "Europe/London"}
	weekly := &cellar.CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "16:30", Timezone: "Europe/London"}
	if err := reconciler.Reconcile(context.Background(), "group-a", daily, time.Unix(10, 0)); err != nil {
		t.Fatalf("add schedule: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", weekly, time.Unix(20, 0)); err != nil {
		t.Fatalf("edit schedule: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", nil, time.Unix(30, 0)); err != nil {
		t.Fatalf("remove schedule: %v", err)
	}

	handle := runtime.timers["autocomplete.group.group-a"]
	if handle == nil {
		t.Fatal("group timer was not reconciled")
	}
	if len(handle.schedules) != 2 {
		t.Fatalf("timer schedule operations = %d, want one add and one edit, without discovery", len(handle.schedules))
	}
	if handle.disabled != 1 {
		t.Fatalf("timer disable count = %d, want 1", handle.disabled)
	}
}

func TestScheduleReconcilerAddEditRemoveAndStaleUpdate(t *testing.T) {
	runtime := &fakeTimerRuntime{timers: make(map[string]*fakeTimerHandle)}
	reconciler, err := NewScheduleReconciler(runtime)
	if err != nil {
		t.Fatalf("NewScheduleReconciler() error = %v", err)
	}

	daily := &cellar.CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: "Europe/London"}
	if err := reconciler.Reconcile(context.Background(), "group-a", daily, time.Unix(10, 0)); err != nil {
		t.Fatalf("add schedule: %v", err)
	}
	weekly := &cellar.CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "12:30", Timezone: "Europe/London"}
	if err := reconciler.Reconcile(context.Background(), "group-a", weekly, time.Unix(20, 0)); err != nil {
		t.Fatalf("edit schedule: %v", err)
	}
	if err := reconciler.Reconcile(context.Background(), "group-a", daily, time.Unix(15, 0)); err != nil {
		t.Fatalf("stale schedule: %v", err)
	}

	handle := runtime.timers["autocomplete.group.group-a"]
	if handle == nil {
		t.Fatal("group timer was not created")
	}
	if len(handle.schedules) != 2 {
		t.Fatalf("schedule reconciliations = %d, want 2", len(handle.schedules))
	}

	if err := reconciler.Reconcile(context.Background(), "group-a", nil, time.Unix(30, 0)); err != nil {
		t.Fatalf("remove schedule: %v", err)
	}
	if handle.disabled != 1 {
		t.Fatalf("timer disable count = %d, want 1", handle.disabled)
	}
}
