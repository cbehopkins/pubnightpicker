package autocomplete

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"cellar/pkg/cellar"
	"last_orders/internal/lastorders/components/groupcache"
)

type TimerHandle interface {
	Reschedule(context.Context, *cellar.CalendarSchedule) error
	Disable(context.Context, time.Time) error
}

type ScheduledTimerCallback func(context.Context, string, time.Time, string) error

type TimerRuntime interface {
	ReconcileTimer(context.Context, cellar.HandlerName, *cellar.CalendarSchedule, time.Time) (TimerHandle, error)
	DisableTimer(cellar.HandlerName, time.Time) error
}

type ScheduleReconciler struct {
	runtime   TimerRuntime
	mu        sync.Mutex
	revisions map[string]time.Time
	schedules map[string]*cellar.CalendarSchedule
	handles   map[string]TimerHandle
	startMu   sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	closed    bool
}

func NewScheduleReconciler(runtime TimerRuntime) (*ScheduleReconciler, error) {
	if runtime == nil {
		return nil, fmt.Errorf("schedule timer runtime is required")
	}
	return &ScheduleReconciler{
		runtime:   runtime,
		revisions: make(map[string]time.Time),
		schedules: make(map[string]*cellar.CalendarSchedule),
		handles:   make(map[string]TimerHandle),
	}, nil
}

func (r *ScheduleReconciler) Schedules() map[string]*cellar.CalendarSchedule {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make(map[string]*cellar.CalendarSchedule, len(r.schedules))
	for groupID, schedule := range r.schedules {
		result[groupID] = cloneCalendarSchedule(schedule)
	}
	return result
}

func (r *ScheduleReconciler) AdvanceTimer(ctx context.Context, groupID string, schedule *cellar.CalendarSchedule) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	handle, ok := r.handles[groupID]
	if !ok {
		return nil
	}
	return handle.Reschedule(ctx, schedule)
}

func (r *ScheduleReconciler) Reconcile(ctx context.Context, groupID string, schedule *cellar.CalendarSchedule, revision time.Time) error {
	if groupID == "" {
		return fmt.Errorf("Group ID is required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if previous, ok := r.revisions[groupID]; ok && !revision.IsZero() && revision.Before(previous) {
		return nil
	}

	if schedule == nil {
		if previous, ok := r.revisions[groupID]; ok && !revision.IsZero() && revision.Equal(previous) {
			if r.schedules[groupID] == nil {
				return nil
			}
		} else if r.schedules[groupID] == nil {
			r.revisions[groupID] = revision
			return nil
		}
		if handle, ok := r.handles[groupID]; ok {
			if err := handle.Disable(ctx, revision); err != nil {
				return err
			}
			delete(r.handles, groupID)
		} else if err := r.runtime.DisableTimer(TimerNameForGroup(groupID), revision); err != nil {
			return err
		}
		r.schedules[groupID] = nil
		r.revisions[groupID] = revision
		return nil
	}

	if previous, ok := r.revisions[groupID]; ok && !revision.IsZero() && revision.Equal(previous) {
		if equalCalendarSchedule(r.schedules[groupID], schedule) {
			return nil
		}
	}
	if equalCalendarSchedule(r.schedules[groupID], schedule) {
		previousRevision, hasPrevious := r.revisions[groupID]
		if !revision.IsZero() && (!hasPrevious || revision.After(previousRevision)) {
			copySchedule := cloneCalendarSchedule(schedule)
			copySchedule.Revision = &revision
			if handle, ok := r.handles[groupID]; ok {
				if err := handle.Reschedule(ctx, copySchedule); err != nil {
					return err
				}
			} else {
				handle, err := r.runtime.ReconcileTimer(ctx, TimerNameForGroup(groupID), copySchedule, revision)
				if err != nil {
					return err
				}
				r.handles[groupID] = handle
			}
			r.schedules[groupID] = copySchedule
			r.revisions[groupID] = revision
		} else if !revision.IsZero() {
			r.revisions[groupID] = revision
		}
		return nil
	}

	copySchedule := cloneCalendarSchedule(schedule)
	if !revision.IsZero() {
		copySchedule.Revision = &revision
	}
	schedule = copySchedule

	handle, ok := r.handles[groupID]
	if !ok {
		var err error
		handle, err = r.runtime.ReconcileTimer(ctx, TimerNameForGroup(groupID), schedule, revision)
		if err != nil {
			return err
		}
		r.handles[groupID] = handle
	} else {
		if err := handle.Reschedule(ctx, schedule); err != nil {
			return err
		}
	}

	r.schedules[groupID] = copySchedule
	r.revisions[groupID] = revision
	return nil
}

func TimerNameForGroup(groupID string) cellar.HandlerName {
	return cellar.HandlerName("autocomplete.group." + groupID)
}

func GroupIDFromTimerName(name cellar.HandlerName) string {
	const prefix = "autocomplete.group."
	return strings.TrimPrefix(string(name), prefix)
}

func cloneCalendarSchedule(schedule *cellar.CalendarSchedule) *cellar.CalendarSchedule {
	if schedule == nil {
		return nil
	}
	copySchedule := *schedule
	copySchedule.Weekdays = append([]int(nil), schedule.Weekdays...)
	if schedule.Anchor != nil {
		anchor := *schedule.Anchor
		copySchedule.Anchor = &anchor
	}
	if schedule.Revision != nil {
		revision := *schedule.Revision
		copySchedule.Revision = &revision
	}
	copySchedule.MonthDay = cloneInt(schedule.MonthDay)
	copySchedule.Weekday = cloneInt(schedule.Weekday)
	copySchedule.Nth = cloneInt(schedule.Nth)
	copySchedule.Month = cloneInt(schedule.Month)
	return &copySchedule
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func equalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

type CellarTimerHandle struct {
	runtime  *cellar.Cellar
	timer    *cellar.Timer
	callback ScheduledTimerCallback
	groupID  string
}

func (h *CellarTimerHandle) Reschedule(ctx context.Context, schedule *cellar.CalendarSchedule) error {
	_, err := h.timer.Reschedule(h.runtime, schedule)
	if err != nil {
		return err
	}
	return h.timer.RebindCalendarCallback(h.runtime, func(ctx context.Context, occurrence time.Time) error {
		return h.callback(ctx, h.groupID, occurrence, schedule.Timezone)
	})
}

func (h *CellarTimerHandle) Disable(ctx context.Context, revision time.Time) error {
	return h.timer.DisableRevision(h.runtime, revision)
}

type CellarTimerRuntime struct {
	runtime  *cellar.Cellar
	callback ScheduledTimerCallback
}

func NewCellarTimerRuntime(runtime *cellar.Cellar, callback ScheduledTimerCallback) (*CellarTimerRuntime, error) {
	if runtime == nil {
		return nil, fmt.Errorf("Cellar runtime is required")
	}
	if callback == nil {
		return nil, fmt.Errorf("schedule callback is required")
	}
	return &CellarTimerRuntime{runtime: runtime, callback: callback}, nil
}

func (r *CellarTimerRuntime) ReconcileTimer(ctx context.Context, name cellar.HandlerName, schedule *cellar.CalendarSchedule, revision time.Time) (TimerHandle, error) {
	groupID := GroupIDFromTimerName(name)
	current := cloneCalendarSchedule(schedule)
	if !revision.IsZero() {
		current.Revision = &revision
	}
	persisted, stateErr := r.runtime.LoadTimerState(name)
	if stateErr == nil && persisted.Config.Calendar != nil {
		if calendarScheduleShapeEqual(persisted.Config.Calendar, current) {
			if persisted.Config.Calendar.Anchor != nil {
				anchor := *persisted.Config.Calendar.Anchor
				current.Anchor = &anchor
			}
		} else {
			current.Anchor = nil
		}
	}
	callback := func(ctx context.Context, occurrence time.Time) error {
		return r.callback(ctx, groupID, occurrence, current.Timezone)
	}
	timer, err := cellar.NewCalendarTimer(name, cellar.TimerConfig{
		Mode:     TimerCalendarMode,
		Calendar: current,
	}, callback)
	if err != nil {
		return nil, err
	}
	if err := timer.RegisterRuntime(r.runtime); err != nil && !errors.Is(err, cellar.ErrTimerAlreadyExists) {
		return nil, err
	}
	if stateErr == nil && persisted.Config.Calendar != nil && !calendarScheduleConfigurationEqual(persisted.Config.Calendar, current) {
		if _, err := timer.Reschedule(r.runtime, current); err != nil {
			return nil, err
		}
		if err := timer.RebindCalendarCallback(r.runtime, callback); err != nil {
			return nil, err
		}
	} else if _, err := timer.Schedule(r.runtime); err != nil && !errors.Is(err, cellar.ErrTimerAlreadyExists) {
		return nil, err
	}
	return &CellarTimerHandle{runtime: r.runtime, timer: timer, callback: r.callback, groupID: groupID}, nil
}

func calendarScheduleConfigurationEqual(left, right *cellar.CalendarSchedule) bool {
	if left == nil || right == nil {
		return left == right
	}
	if left.Frequency != right.Frequency || left.Interval != right.Interval || left.Time != right.Time || left.Timezone != right.Timezone {
		return false
	}
	if len(left.Weekdays) != len(right.Weekdays) {
		return false
	}
	for index := range left.Weekdays {
		if left.Weekdays[index] != right.Weekdays[index] {
			return false
		}
	}
	if !equalIntPointers(left.MonthDay, right.MonthDay) || !equalIntPointers(left.Weekday, right.Weekday) || !equalIntPointers(left.Nth, right.Nth) || !equalIntPointers(left.Month, right.Month) {
		return false
	}
	if left.Revision == nil || right.Revision == nil {
		return left.Revision == right.Revision
	}
	return left.Revision.Equal(*right.Revision)
}

func calendarScheduleShapeEqual(left, right *cellar.CalendarSchedule) bool {
	if left == nil || right == nil {
		return left == right
	}
	if left.Frequency != right.Frequency || left.Interval != right.Interval {
		return false
	}
	if len(left.Weekdays) != len(right.Weekdays) {
		return false
	}
	for index := range left.Weekdays {
		if left.Weekdays[index] != right.Weekdays[index] {
			return false
		}
	}
	return equalIntPointers(left.MonthDay, right.MonthDay) && equalIntPointers(left.Weekday, right.Weekday) && equalIntPointers(left.Nth, right.Nth) && equalIntPointers(left.Month, right.Month)
}

func equalIntPointers(left, right *int) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func (r *CellarTimerRuntime) DisableTimer(name cellar.HandlerName, revision time.Time) error {
	persisted, err := r.runtime.LoadTimerState(name)
	if err == nil && persisted.Config.Calendar != nil && persisted.Config.Calendar.Revision != nil && !revision.IsZero() && persisted.Config.Calendar.Revision.After(revision) {
		return nil
	}
	return r.runtime.DisableTimer(name)
}

const TimerCalendarMode = cellar.TimerCalendar

func (r *ScheduleReconciler) ReconcileDocument(ctx context.Context, groupID string, data map[string]any, revision time.Time) error {
	value, exists := data["automatic_meet_completion_schedule"]
	if !exists || value == nil {
		return r.Reconcile(ctx, groupID, nil, revision)
	}
	scheduleData, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("Group %q has invalid automatic Meet completion schedule", groupID)
	}
	schedule, err := calendarScheduleFromData(scheduleData)
	if err != nil {
		return fmt.Errorf("Group %q has invalid automatic Meet completion schedule: %w", groupID, err)
	}
	return r.Reconcile(ctx, groupID, schedule, revision)
}

func calendarScheduleFromData(data map[string]any) (*cellar.CalendarSchedule, error) {
	allowed := map[string]bool{
		"frequency": true, "interval": true, "weekdays": true, "month_day": true,
		"weekday": true, "nth": true, "month": true, "time": true, "timezone": true,
	}
	for field := range data {
		if !allowed[field] {
			return nil, fmt.Errorf("unknown field %q", field)
		}
	}

	frequency, ok := data["frequency"].(string)
	if !ok {
		return nil, fmt.Errorf("frequency is required")
	}
	interval, err := optionalInt(data, "interval", 1)
	if err != nil {
		return nil, err
	}
	if interval < 1 {
		return nil, fmt.Errorf("interval must be at least 1")
	}
	timeValue, ok := data["time"].(string)
	if !ok {
		return nil, fmt.Errorf("time is required")
	}
	if _, err := time.Parse("15:04", timeValue); err != nil {
		return nil, fmt.Errorf("time must use HH:MM")
	}
	timezone, ok := data["timezone"].(string)
	if !ok || timezone == "" {
		return nil, fmt.Errorf("timezone is required")
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return nil, fmt.Errorf("timezone is invalid")
	}

	schedule := &cellar.CalendarSchedule{Frequency: frequency, Interval: interval, Time: timeValue, Timezone: timezone}
	if weekdaysValue, exists := data["weekdays"]; exists {
		switch values := weekdaysValue.(type) {
		case []int:
			if len(values) == 0 {
				return nil, fmt.Errorf("weekdays must contain at least one weekday")
			}
			for _, weekday := range values {
				if weekday < 0 || weekday > 6 {
					return nil, fmt.Errorf("weekday must be from 0 to 6")
				}
				schedule.Weekdays = append(schedule.Weekdays, weekday)
			}
		case []any:
			if len(values) == 0 {
				return nil, fmt.Errorf("weekdays must contain at least one weekday")
			}
			for _, value := range values {
				integer, ok := value.(int64)
				if !ok {
					integerValue, ok := value.(int)
					if !ok {
						return nil, fmt.Errorf("weekdays must be an integer array")
					}
					integer = int64(integerValue)
				}
				weekday := int(integer)
				if weekday < 0 || weekday > 6 {
					return nil, fmt.Errorf("weekday must be from 0 to 6")
				}
				schedule.Weekdays = append(schedule.Weekdays, weekday)
			}
		default:
			return nil, fmt.Errorf("weekdays must be an integer array")
		}
	}
	if value, exists := data["month_day"]; exists {
		integer, err := requiredInt(value)
		if err != nil {
			return nil, fmt.Errorf("month_day must be an integer")
		}
		if integer < 1 || integer > 31 {
			return nil, fmt.Errorf("month_day must be from 1 to 31")
		}
		schedule.MonthDay = integerPointer(integer)
	}
	if value, exists := data["weekday"]; exists {
		integer, err := requiredInt(value)
		if err != nil {
			return nil, fmt.Errorf("weekday must be an integer")
		}
		if integer < 0 || integer > 6 {
			return nil, fmt.Errorf("weekday must be from 0 to 6")
		}
		schedule.Weekday = integerPointer(integer)
	}
	if value, exists := data["nth"]; exists {
		integer, err := requiredInt(value)
		if err != nil {
			return nil, fmt.Errorf("nth must be an integer")
		}
		if integer != -1 && (integer < 1 || integer > 5) {
			return nil, fmt.Errorf("nth must be from 1 to 5 or -1")
		}
		schedule.Nth = integerPointer(integer)
	}
	if value, exists := data["month"]; exists {
		integer, err := requiredInt(value)
		if err != nil {
			return nil, fmt.Errorf("month must be an integer")
		}
		if integer < 1 || integer > 12 {
			return nil, fmt.Errorf("month must be from 1 to 12")
		}
		schedule.Month = integerPointer(integer)
	}

	if err := validatePersistedScheduleShape(schedule); err != nil {
		return nil, err
	}
	return schedule, nil
}

func optionalInt(data map[string]any, field string, defaultValue int) (int, error) {
	value, exists := data[field]
	if !exists {
		return defaultValue, nil
	}
	integer, err := requiredInt(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", field)
	}
	return integer, nil
}

func requiredInt(value any) (int, error) {
	switch typed := value.(type) {
	case int:
		return typed, nil
	case int64:
		return int(typed), nil
	default:
		return 0, fmt.Errorf("not an integer")
	}
}

func integerPointer(value int) *int {
	return &value
}

func validatePersistedScheduleShape(schedule *cellar.CalendarSchedule) error {
	monthDay := schedule.MonthDay != nil
	weekday := schedule.Weekday != nil
	nth := schedule.Nth != nil
	switch schedule.Frequency {
	case "daily":
		if len(schedule.Weekdays) != 0 || monthDay || weekday || nth || schedule.Month != nil {
			return fmt.Errorf("daily schedule must not contain recurrence fields")
		}
	case "weekly":
		if len(schedule.Weekdays) == 0 {
			return fmt.Errorf("weekly schedule requires weekdays")
		}
		if monthDay || weekday || nth || schedule.Month != nil {
			return fmt.Errorf("weekly schedule must not contain month fields")
		}
	case "monthly":
		if monthDay == weekday {
			return fmt.Errorf("monthly schedule requires month_day or weekday and nth")
		}
		if weekday != nth {
			return fmt.Errorf("monthly schedule requires weekday and nth together")
		}
		if len(schedule.Weekdays) != 0 || schedule.Month != nil {
			return fmt.Errorf("monthly schedule must not contain weekdays or month")
		}
	case "yearly":
		if schedule.Month == nil {
			return fmt.Errorf("yearly schedule requires month")
		}
		if monthDay == weekday {
			return fmt.Errorf("yearly schedule requires month_day or weekday and nth")
		}
		if weekday != nth {
			return fmt.Errorf("yearly schedule requires weekday and nth together")
		}
		if len(schedule.Weekdays) != 0 {
			return fmt.Errorf("yearly schedule must not contain weekdays")
		}
	default:
		return fmt.Errorf("unsupported frequency %q", schedule.Frequency)
	}
	return nil
}

func (r *ScheduleReconciler) Start(parent context.Context, source groupcache.Source) error {
	if source == nil {
		return fmt.Errorf("Group schedule source is required")
	}
	r.startMu.Lock()
	defer r.startMu.Unlock()
	if r.closed {
		return fmt.Errorf("schedule reconciler is closed")
	}
	if r.done != nil {
		return fmt.Errorf("schedule reconciler is already started")
	}
	ctx, cancel := context.WithCancel(parent)
	r.cancel = cancel
	r.done = make(chan struct{})
	done := r.done
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			stream, err := source.Watch(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(5 * time.Second)
				continue
			}
			for ctx.Err() == nil {
				changes, err := stream.Next()
				if err != nil {
					break
				}
				for _, change := range changes {
					if change.Kind == groupcache.ChangeRemoved {
						if err := r.Reconcile(ctx, change.Doc.ID, nil, change.Doc.UpdateTime); err != nil {
							cancel()
							return
						}
						continue
					}
					if err := r.ReconcileDocument(ctx, change.Doc.ID, change.Doc.Data, change.Doc.UpdateTime); err != nil {
						cancel()
						return
					}
				}
			}
			stream.Stop()
			if ctx.Err() == nil {
				time.Sleep(5 * time.Second)
			}
		}
	}()
	return nil
}

func (r *ScheduleReconciler) Close() error {
	r.startMu.Lock()
	if r.closed {
		done := r.done
		r.startMu.Unlock()
		if done != nil {
			<-done
		}
		return nil
	}
	r.closed = true
	cancel := r.cancel
	done := r.done
	r.startMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	return nil
}

func equalCalendarSchedule(left, right *cellar.CalendarSchedule) bool {
	if left == nil || right == nil {
		return left == right
	}
	if left.Frequency != right.Frequency || left.Interval != right.Interval || left.Time != right.Time || left.Timezone != right.Timezone {
		return false
	}
	if len(left.Weekdays) != len(right.Weekdays) {
		return false
	}
	for index := range left.Weekdays {
		if left.Weekdays[index] != right.Weekdays[index] {
			return false
		}
	}
	return equalInt(left.MonthDay, right.MonthDay) && equalInt(left.Weekday, right.Weekday) && equalInt(left.Nth, right.Nth) && equalInt(left.Month, right.Month)
}
