package cellar

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestCalendarTimerRebindAfterTimezoneEditUsesNewTimezone(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	utc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatalf("load UTC location: %v", err)
	}

	clock := &fixedTimerTestClock{now: time.Date(2026, time.July, 4, 17, 0, 0, 0, london)}
	store := NewMemoryStore(nil)
	runtime := New(store, Config{Clock: clock})
	var callbackTimezone string
	timer, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
		Mode:     TimerCalendar,
		Calendar: &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: london.String()},
	}, func(_ context.Context, occurrence time.Time) error {
		callbackTimezone = "Europe/London"
		return nil
	})
	if err != nil {
		t.Fatalf("NewCalendarTimer() error = %v", err)
	}
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if _, err := timer.Schedule(runtime); err != nil {
		t.Fatalf("Schedule() error = %v", err)
	}

	if _, err := timer.Reschedule(runtime, &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: utc.String()}); err != nil {
		t.Fatalf("Reschedule() timezone edit error = %v", err)
	}
	if err := timer.RebindCalendarCallback(runtime, func(_ context.Context, occurrence time.Time) error {
		callbackTimezone = occurrence.Location().String()
		return nil
	}); err != nil {
		t.Fatalf("RebindCalendarCallback() timezone edit error = %v", err)
	}

	registration, ok := runtime.registry.Lookup("autocomplete.group.alpha")
	if !ok {
		t.Fatal("timer registration not found")
	}
	config := timer.config
	raw, err := marshalJSON(timerPayload(config))
	if err != nil {
		t.Fatalf("marshal timer payload: %v", err)
	}
	result := registration.Execute(context.Background(), Cell{
		ID:        timerCellID("autocomplete.group.alpha"),
		Steps:     []CellStep{{HandlerName: "autocomplete.group.alpha", Payload: raw}},
		State:     CellStateClaimed,
		NotBefore: timePointer(time.Date(2026, time.July, 4, 16, 0, 0, 0, utc)),
	})
	if callbackTimezone == "" {
		if errorResult, ok := result.(ErrorResult); ok {
			t.Fatalf("callback was not invoked: %s: %v", errorResult.Message, errorResult.Err)
		}
		t.Fatalf("callback was not invoked; result = %T", result)
	}
	if callbackTimezone != "UTC" {
		t.Fatalf("callback timezone evidence = %q, want UTC", callbackTimezone)
	}
}

func TestCalendarTimerReloadPreservesPersistedAnchor(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	anchor := time.Date(2026, time.January, 5, 10, 0, 0, 0, location)
	monthDay := 15
	store := NewMemoryStore(nil)
	clock := &fixedTimerTestClock{now: time.Date(2026, time.July, 4, 10, 0, 0, 0, location)}
	firstRuntime := New(store, Config{Clock: clock})
	first, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
		Mode:     TimerCalendar,
		Calendar: &CalendarSchedule{Frequency: "monthly", Interval: 1, MonthDay: &monthDay, Time: "16:00", Timezone: location.String(), Anchor: &anchor},
	}, func(context.Context, time.Time) error { return nil })
	if err != nil {
		t.Fatalf("NewCalendarTimer() first process: %v", err)
	}
	if err := first.Register(firstRuntime); err != nil {
		t.Fatalf("Register() first process: %v", err)
	}
	if _, err := first.Schedule(firstRuntime); err != nil {
		t.Fatalf("Schedule() first process: %v", err)
	}

	reloadedRuntime := New(store, Config{Clock: clock})
	reloaded, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
		Mode:     TimerCalendar,
		Calendar: &CalendarSchedule{Frequency: "monthly", Interval: 1, MonthDay: &monthDay, Time: "16:00", Timezone: location.String()},
	}, func(context.Context, time.Time) error { return nil })
	if err != nil {
		t.Fatalf("NewCalendarTimer() reloaded process: %v", err)
	}
	if err := reloaded.RegisterRuntime(reloadedRuntime); err != nil {
		t.Fatalf("RegisterRuntime() reloaded process: %v", err)
	}
	if _, err := reloaded.Schedule(reloadedRuntime); err != nil && !errors.Is(err, ErrTimerAlreadyExists) {
		t.Fatalf("Schedule() reloaded process: %v", err)
	}

	persisted, err := reloadedRuntime.LoadTimerState("autocomplete.group.alpha")
	if err != nil {
		t.Fatalf("LoadTimerState() after reload: %v", err)
	}
	if persisted.Config.Calendar == nil || persisted.Config.Calendar.Anchor == nil {
		t.Fatal("persisted timer state lost recurrence anchor")
	}
	if got := persisted.Config.Calendar.Anchor.Format(time.RFC3339); got != anchor.Format(time.RFC3339) {
		t.Fatalf("persisted reloaded anchor = %s, want %s", got, anchor.Format(time.RFC3339))
	}

	if _, err := reloaded.Reschedule(reloadedRuntime, &CalendarSchedule{Frequency: "monthly", Interval: 1, MonthDay: &monthDay, Time: "17:30", Timezone: location.String()}); err != nil {
		t.Fatalf("Reschedule() after reload: %v", err)
	}
	if reloaded.config.Calendar == nil || reloaded.config.Calendar.Anchor == nil {
		t.Fatal("reload lost persisted recurrence anchor")
	}
	if got := reloaded.config.Calendar.Anchor.Format(time.RFC3339); got != anchor.Format(time.RFC3339) {
		t.Fatalf("reloaded anchor = %s, want %s", got, anchor.Format(time.RFC3339))
	}
}

func TestCalendarTimerTimezoneOnlyReschedulePreservesLocalAnchorAcrossDSTAndYearBoundary(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}

	tests := []struct {
		name     string
		anchor   time.Time
		timezone string
	}{
		{name: "DST", anchor: time.Date(2026, time.July, 31, 23, 30, 0, 0, london), timezone: "UTC"},
		{name: "year boundary", anchor: time.Date(2027, time.January, 1, 0, 30, 0, 0, london), timezone: "America/New_York"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := NewMemoryStore(nil)
			clock := &fixedTimerTestClock{now: test.anchor.Add(time.Hour)}
			runtime := New(store, Config{Clock: clock})
			timer, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
				Mode:     TimerCalendar,
				Calendar: &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: london.String(), Anchor: &test.anchor},
			}, func(context.Context, time.Time) error { return nil })
			if err != nil {
				t.Fatalf("NewCalendarTimer() error: %v", err)
			}
			if err := timer.Register(runtime); err != nil {
				t.Fatalf("Register() error: %v", err)
			}
			if _, err := timer.Schedule(runtime); err != nil {
				t.Fatalf("Schedule() error: %v", err)
			}

			if _, err := timer.Reschedule(runtime, &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: test.timezone}); err != nil {
				t.Fatalf("timezone-only Reschedule() error: %v", err)
			}
			location, err := time.LoadLocation(test.timezone)
			if err != nil {
				t.Fatalf("load timezone: %v", err)
			}
			want := time.Date(test.anchor.Year(), test.anchor.Month(), test.anchor.Day(), test.anchor.Hour(), test.anchor.Minute(), test.anchor.Second(), test.anchor.Nanosecond(), location)
			got := timer.config.Calendar.Anchor
			if got == nil || !got.Equal(want) {
				t.Fatalf("timezone-only reschedule anchor = %v, want local wall anchor %v", got, want)
			}
		})
	}
}

func TestCalendarTimerStaleRevisionCannotOverwriteNewerTimer(t *testing.T) {
	utc := time.UTC
	store := NewMemoryStore(nil)
	clock := &fixedTimerTestClock{now: time.Date(2026, time.July, 4, 10, 0, 0, 0, utc)}
	runtime := New(store, Config{Clock: clock})
	newRevision := time.Unix(20, 0)
	oldRevision := time.Unix(10, 0)
	timer, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
		Mode:     TimerCalendar,
		Calendar: &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "16:00", Timezone: "UTC", Revision: &newRevision},
	}, func(context.Context, time.Time) error { return nil })
	if err != nil {
		t.Fatalf("NewCalendarTimer() error: %v", err)
	}
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if _, err := timer.Schedule(runtime); err != nil {
		t.Fatalf("Schedule() error: %v", err)
	}

	stale := &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "15:00", Timezone: "UTC", Revision: &oldRevision}
	if _, err := timer.Reschedule(runtime, stale); err != nil {
		t.Fatalf("stale Reschedule() error: %v", err)
	}
	persisted, err := runtime.LoadTimerState("autocomplete.group.alpha")
	if err != nil {
		t.Fatalf("LoadTimerState() error: %v", err)
	}
	if persisted.Config.Calendar == nil || persisted.Config.Calendar.Time != "16:00" {
		t.Fatalf("stale reschedule changed persisted timer: %+v", persisted.Config.Calendar)
	}
	if persisted.Config.Calendar.Revision == nil || !persisted.Config.Calendar.Revision.Equal(newRevision) {
		t.Fatalf("stale reschedule changed persisted revision: %+v", persisted.Config.Calendar.Revision)
	}
}

func TestCalendarTimerTimeOnlyReschedulePreservesAnchor(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}

	anchor := time.Date(2026, time.January, 5, 10, 0, 0, 0, location)
	store := NewMemoryStore(nil)
	runtime := New(store, Config{Clock: &fixedTimerTestClock{now: time.Date(2026, time.January, 20, 10, 0, 0, 0, location)}})
	timer, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
		Mode:     TimerCalendar,
		Calendar: &CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "16:00", Timezone: location.String(), Anchor: &anchor},
	}, func(context.Context, time.Time) error { return nil })
	if err != nil {
		t.Fatalf("NewCalendarTimer() error = %v", err)
	}
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if _, err := timer.Schedule(runtime); err != nil {
		t.Fatalf("Schedule() error = %v", err)
	}

	if _, err := timer.Reschedule(runtime, &CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "17:30", Timezone: location.String()}); err != nil {
		t.Fatalf("time-only Reschedule() error = %v", err)
	}
	if timer.config.Calendar == nil || timer.config.Calendar.Anchor == nil {
		t.Fatal("time-only reschedule lost recurrence anchor")
	}
	if got := timer.config.Calendar.Anchor.Format(time.RFC3339); got != anchor.Format(time.RFC3339) {
		t.Fatalf("time-only reschedule anchor = %s, want %s", got, anchor.Format(time.RFC3339))
	}
}

func TestCalendarTimerTimezoneOnlyReschedulePreservesAnchor(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	utc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatalf("load UTC location: %v", err)
	}

	anchor := time.Date(2026, time.January, 5, 10, 0, 0, 0, london)
	store := NewMemoryStore(nil)
	runtime := New(store, Config{Clock: &fixedTimerTestClock{now: time.Date(2026, time.January, 20, 10, 0, 0, 0, london)}})
	timer, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
		Mode:     TimerCalendar,
		Calendar: &CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "16:00", Timezone: london.String(), Anchor: &anchor},
	}, func(context.Context, time.Time) error { return nil })
	if err != nil {
		t.Fatalf("NewCalendarTimer() error = %v", err)
	}
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if _, err := timer.Schedule(runtime); err != nil {
		t.Fatalf("Schedule() error: %v", err)
	}

	if _, err := timer.Reschedule(runtime, &CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "16:00", Timezone: utc.String()}); err != nil {
		t.Fatalf("timezone-only Reschedule() error: %v", err)
	}
	if timer.config.Calendar == nil || timer.config.Calendar.Anchor == nil {
		t.Fatal("timezone-only reschedule lost recurrence anchor")
	}
	if got := timer.config.Calendar.Anchor.Format(time.RFC3339); got != anchor.Format(time.RFC3339) {
		t.Fatalf("timezone-only reschedule anchor = %s, want %s", got, anchor.Format(time.RFC3339))
	}
}

func TestCalendarTimerWeeklyRescheduleAndDisable(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}

	store := NewMemoryStore(nil)
	runtime := New(store, Config{Clock: &fixedTimerTestClock{now: time.Date(2026, time.January, 5, 10, 0, 0, 0, location)}})
	timer, err := NewCalendarTimer("autocomplete.group.alpha", TimerConfig{
		Mode:     TimerCalendar,
		Location: location.String(),
		Calendar: &CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "16:00", Timezone: location.String()},
	}, func(context.Context, time.Time) error { return nil })
	if err != nil {
		t.Fatalf("NewCalendarTimer() error = %v", err)
	}
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	id, err := timer.Schedule(runtime)
	if err != nil {
		t.Fatalf("Schedule() error = %v", err)
	}

	got, err := NextCalendarDeadline(runtime.clock.Now(), timer.config)
	if err != nil {
		t.Fatalf("NextCalendarDeadline() error = %v", err)
	}
	want := time.Date(2026, time.January, 7, 16, 0, 0, 0, location)
	if !got.Equal(want) {
		t.Fatalf("NextCalendarDeadline() = %s, want %s", got, want)
	}

	changed, err := timer.Reschedule(runtime, &CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{4}, Time: "12:30", Timezone: location.String()})
	if err != nil {
		t.Fatalf("Reschedule() error = %v", err)
	}
	if changed != id {
		t.Fatalf("Reschedule() ID = %q, want %q", changed, id)
	}
	cell, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get() rescheduled timer error = %v", err)
	}
	wantDeadline := time.Date(2026, time.January, 9, 12, 30, 0, 0, location)
	if cell.NotBefore == nil || !cell.NotBefore.Equal(wantDeadline) {
		t.Fatalf("rescheduled deadline = %v, want %s", cell.NotBefore, wantDeadline)
	}

	if err := timer.Disable(runtime); err != nil {
		t.Fatalf("Disable() error = %v", err)
	}
	active, err := store.ListActive()
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("active timer occurrences after Disable() = %d, want 0", len(active))
	}
}

func TestDailyCalendarDeadlineAndLatestOccurrenceWorkedExample(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	now := time.Date(2026, time.July, 3, 10, 0, 0, 0, location)
	schedule := &CalendarSchedule{
		Frequency: "daily",
		Interval:  1,
		Time:      "16:00",
		Timezone:  location.String(),
	}
	config := TimerConfig{Mode: TimerCalendar, Calendar: schedule}

	next, err := NextCalendarDeadline(now, config)
	if err != nil {
		t.Fatalf("NextCalendarDeadline() error = %v", err)
	}
	wantNext := time.Date(2026, time.July, 3, 16, 0, 0, 0, location)
	if !next.Equal(wantNext) {
		t.Fatalf("NextCalendarDeadline() = %s, want %s", next, wantNext)
	}

	latest, err := LatestCalendarOccurrence(now, config)
	if err != nil {
		t.Fatalf("LatestCalendarOccurrence() error = %v", err)
	}
	wantLatest := time.Date(2026, time.July, 2, 16, 0, 0, 0, location)
	if !latest.Equal(wantLatest) {
		t.Fatalf("LatestCalendarOccurrence() = %s, want %s", latest, wantLatest)
	}
}

func TestNextCalendarDeadlineSupportedShapes(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	intPtr := func(value int) *int { return &value }
	tests := []struct {
		name     string
		now      time.Time
		schedule *CalendarSchedule
		want     time.Time
	}{
		{
			name:     "monthly fixed date skips February",
			now:      time.Date(2026, time.January, 31, 17, 0, 0, 0, location),
			schedule: &CalendarSchedule{Frequency: "monthly", Interval: 1, MonthDay: intPtr(31), Time: "16:00", Timezone: location.String()},
			want:     time.Date(2026, time.March, 31, 16, 0, 0, 0, location),
		},
		{
			name:     "monthly final Wednesday",
			now:      time.Date(2026, time.March, 1, 0, 0, 0, 0, location),
			schedule: &CalendarSchedule{Frequency: "monthly", Interval: 1, Weekday: intPtr(2), Nth: intPtr(-1), Time: "16:00", Timezone: location.String()},
			want:     time.Date(2026, time.March, 25, 16, 0, 0, 0, location),
		},
		{
			name:     "yearly February 29 skips non leap year",
			now:      time.Date(2026, time.January, 1, 0, 0, 0, 0, location),
			schedule: &CalendarSchedule{Frequency: "yearly", Interval: 1, Month: intPtr(2), MonthDay: intPtr(29), Time: "16:00", Timezone: location.String()},
			want:     time.Date(2028, time.February, 29, 16, 0, 0, 0, location),
		},
		{
			name:     "yearly final Monday interval two",
			now:      time.Date(2026, time.January, 1, 0, 0, 0, 0, location),
			schedule: &CalendarSchedule{Frequency: "yearly", Interval: 2, Month: intPtr(12), Weekday: intPtr(0), Nth: intPtr(-1), Time: "16:00", Timezone: location.String()},
			want:     time.Date(2026, time.December, 28, 16, 0, 0, 0, location),
		},
		{
			name:     "monthly interval two",
			now:      time.Date(2026, time.January, 1, 0, 0, 0, 0, location),
			schedule: &CalendarSchedule{Frequency: "monthly", Interval: 2, MonthDay: intPtr(15), Time: "16:00", Timezone: location.String(), Anchor: timePointer(time.Date(2026, time.January, 1, 0, 0, 0, 0, location))},
			want:     time.Date(2026, time.January, 15, 16, 0, 0, 0, location),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := NextCalendarDeadline(test.now, TimerConfig{Mode: TimerCalendar, Calendar: test.schedule})
			if err != nil {
				t.Fatalf("NextCalendarDeadline() error = %v", err)
			}
			if !got.Equal(test.want) {
				t.Fatalf("NextCalendarDeadline() = %s, want %s", got, test.want)
			}
		})
	}
}

func TestCalendarDSTAndLatestOccurrence(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	anchor := time.Date(2026, time.March, 1, 0, 0, 0, 0, location)
	nonexistent := &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "01:30", Timezone: location.String(), Anchor: &anchor}
	got, err := NextCalendarDeadline(time.Date(2026, time.March, 29, 1, 0, 0, 0, location), TimerConfig{Mode: TimerCalendar, Calendar: nonexistent})
	if err != nil {
		t.Fatalf("spring-forward NextCalendarDeadline() error = %v", err)
	}
	want := time.Date(2026, time.March, 29, 2, 30, 0, 0, location)
	if !got.Equal(want) {
		t.Fatalf("spring-forward NextCalendarDeadline() = %s, want Go/IANA result %s", got, want)
	}

	ambiguousAnchor := time.Date(2026, time.October, 1, 0, 0, 0, 0, location)
	ambiguous := &CalendarSchedule{Frequency: "daily", Interval: 1, Time: "01:30", Timezone: location.String(), Anchor: &ambiguousAnchor}
	latest, err := LatestCalendarOccurrence(time.Date(2026, time.October, 25, 2, 0, 0, 0, location), TimerConfig{Mode: TimerCalendar, Calendar: ambiguous})
	if err != nil {
		t.Fatalf("fall-back LatestCalendarOccurrence() error = %v", err)
	}
	wantLatest := time.Date(2026, time.October, 25, 1, 30, 0, 0, location)
	if !latest.Equal(wantLatest) {
		t.Fatalf("fall-back LatestCalendarOccurrence() = %s, want earlier occurrence %s", latest, wantLatest)
	}
}

func timePointer(value time.Time) *time.Time {
	return &value
}

func TestCalendarTimerCallbackFailureSchedulesNextNormalOccurrence(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	anchor := time.Date(2026, time.January, 5, 10, 0, 0, 0, location)
	calendar := &CalendarSchedule{Frequency: "weekly", Interval: 1, Weekdays: []int{2}, Time: "16:00", Timezone: location.String(), Anchor: &anchor}
	timer, err := NewCalendarTimer("timer.test", TimerConfig{Mode: TimerCalendar, Calendar: calendar}, func(context.Context, time.Time) error {
		return errors.New("discovery failed")
	})
	if err != nil {
		t.Fatalf("NewCalendarTimer() error = %v", err)
	}
	runtime := New(NewMemoryStore(nil), Config{Clock: &fixedTimerTestClock{now: time.Date(2026, time.January, 7, 16, 0, 0, 0, location)}})
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	registration, ok := runtime.registry.Lookup("timer.test")
	if !ok {
		t.Fatal("timer registration not found")
	}
	raw, err := marshalJSON(timerPayload(timer.config))
	if err != nil {
		t.Fatalf("marshalJSON() error = %v", err)
	}
	due := time.Date(2026, time.January, 7, 16, 0, 0, 0, location)
	result := registration.Execute(context.Background(), Cell{
		ID:        "timer:timer.test",
		Steps:     []CellStep{{HandlerName: "timer.test", Payload: raw}},
		State:     CellStateClaimed,
		NotBefore: &due,
	})
	retry, ok := result.(Retry)
	if !ok {
		t.Fatalf("calendar callback failure result = %T, want Retry", result)
	}
	want := time.Date(2026, time.January, 14, 16, 0, 0, 0, location)
	if retry.NotBefore == nil || !retry.NotBefore.Equal(want) {
		t.Fatalf("next calendar deadline after callback failure = %v, want %s", retry.NotBefore, want)
	}
}

type fixedTimerTestClock struct {
	now time.Time
}

func (c *fixedTimerTestClock) Now() time.Time {
	return c.now
}

func (c *fixedTimerTestClock) Notify() {}

func TestTimerSchedulePersistsOneNamedTimer(t *testing.T) {
	store := NewMemoryStore(nil)
	runtime := New(store, Config{})
	timer, err := NewTimer("reports.refresh", TimerConfig{
		Interval: 5 * time.Minute,
		Mode:     TimerFixedDelay,
	}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatalf("NewTimer() error = %v", err)
	}
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	beforeSchedule := time.Now()
	firstID, err := timer.Schedule(runtime)
	if err != nil {
		t.Fatalf("first Schedule() error = %v", err)
	}
	afterSchedule := time.Now()
	secondID, err := timer.Schedule(runtime)
	if !errors.Is(err, ErrTimerAlreadyExists) {
		t.Fatalf("second Schedule() error = %v, want ErrTimerAlreadyExists", err)
	}
	if secondID != "" {
		t.Fatalf("second Schedule() ID = %q, want empty", secondID)
	}

	cells, err := store.ListActive()
	if err != nil {
		t.Fatalf("ListActive() error = %v", err)
	}
	if len(cells) != 1 {
		t.Fatalf("active cells = %d, want 1", len(cells))
	}
	if cells[0].ID != firstID {
		t.Fatalf("persisted timer ID = %q, want %q", cells[0].ID, firstID)
	}
	if cells[0].Steps[0].HandlerName != "reports.refresh" {
		t.Fatalf("persisted handler name = %q, want reports.refresh", cells[0].Steps[0].HandlerName)
	}
	wantEarliest := beforeSchedule.Add(5 * time.Minute)
	wantLatest := afterSchedule.Add(5 * time.Minute)
	if cells[0].NotBefore == nil || cells[0].NotBefore.Before(wantEarliest) || cells[0].NotBefore.After(wantLatest) {
		t.Fatalf("persisted not-before = %v, want system time plus five minutes", cells[0].NotBefore)
	}
}

func TestTimerRegisterRejectsDuplicateName(t *testing.T) {
	runtime := New(NewMemoryStore(nil), Config{})
	first, err := NewTimer("reports.refresh", TimerConfig{Interval: time.Minute, Mode: TimerFixedDelay}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatalf("first NewTimer() error = %v", err)
	}
	second, err := NewTimer("reports.refresh", TimerConfig{Interval: time.Hour, Mode: TimerFixedRate}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatalf("second NewTimer() error = %v", err)
	}
	if err := first.Register(runtime); err != nil {
		t.Fatalf("first Register() error = %v", err)
	}
	if err := second.Register(runtime); !errors.Is(err, ErrTimerAlreadyExists) {
		t.Fatalf("second Register() error = %v, want ErrTimerAlreadyExists", err)
	}
}

func TestTimerFixedDelayRunsAgainAfterCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = 5 * time.Second
		registration := newTestTimerRegistration(t, TimerFixedDelay, interval, nil)
		ranAt := time.Now()
		result := registration.Execute(t.Context(), testTimerCell(t, TimerFixedDelay, interval, ranAt))

		retry, ok := result.(Retry)
		if !ok {
			t.Fatalf("result = %T, want Retry", result)
		}
		want := ranAt.Add(interval)
		if retry.NotBefore == nil || !retry.NotBefore.Equal(want) {
			t.Fatalf("next run = %v, want %v", retry.NotBefore, want)
		}
	})
}

func TestTimerFixedRateCoalescesMissedTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = 5 * time.Second
		registration := newTestTimerRegistration(t, TimerFixedRate, interval, nil)
		now := time.Now()
		previousDue := now.Add(-12 * time.Second)
		result := registration.Execute(t.Context(), testTimerCell(t, TimerFixedRate, interval, previousDue))

		retry, ok := result.(Retry)
		if !ok {
			t.Fatalf("result = %T, want Retry", result)
		}
		want := now.Add(3 * time.Second)
		if retry.NotBefore == nil || !retry.NotBefore.Equal(want) {
			t.Fatalf("next run = %v, want %v", retry.NotBefore, want)
		}
	})
}

func TestDailyCalendarTimerPreservesLondonWallClockAcrossDST(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}

	config := TimerConfig{Mode: TimerDailyCalendar, DailyAt: "16:00", Location: location.String()}
	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "before the daily deadline",
			now:  time.Date(2026, time.March, 28, 15, 0, 0, 0, location),
			want: time.Date(2026, time.March, 28, 16, 0, 0, 0, location),
		},
		{
			name: "after the daily deadline across BST start",
			now:  time.Date(2026, time.March, 28, 17, 0, 0, 0, location),
			want: time.Date(2026, time.March, 29, 16, 0, 0, 0, location),
		},
		{
			name: "after the daily deadline across GMT start",
			now:  time.Date(2026, time.October, 24, 17, 0, 0, 0, location),
			want: time.Date(2026, time.October, 25, 16, 0, 0, 0, location),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := nextCalendarDeadline(test.now, config)
			if err != nil {
				t.Fatalf("nextCalendarDeadline() error = %v", err)
			}
			if !got.Equal(test.want) {
				t.Fatalf("nextCalendarDeadline() = %s, want %s", got, test.want)
			}
		})
	}
}

func TestLatestCalendarOccurrenceUsesLondonDatesAcrossDeadlinesAndDST(t *testing.T) {
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load London location: %v", err)
	}
	config := TimerConfig{Mode: TimerDailyCalendar, DailyAt: "16:00", Location: location.String()}
	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "winter before deadline",
			now:  time.Date(2026, time.January, 15, 15, 59, 0, 0, location),
			want: time.Date(2026, time.January, 14, 16, 0, 0, 0, location),
		},
		{
			name: "winter at deadline",
			now:  time.Date(2026, time.January, 15, 16, 0, 0, 0, location),
			want: time.Date(2026, time.January, 15, 16, 0, 0, 0, location),
		},
		{
			name: "summer before deadline",
			now:  time.Date(2026, time.July, 15, 15, 59, 0, 0, location),
			want: time.Date(2026, time.July, 14, 16, 0, 0, 0, location),
		},
		{
			name: "summer at deadline",
			now:  time.Date(2026, time.July, 15, 16, 0, 0, 0, location),
			want: time.Date(2026, time.July, 15, 16, 0, 0, 0, location),
		},
		{
			name: "spring DST transition before deadline",
			now:  time.Date(2026, time.March, 29, 15, 59, 0, 0, location),
			want: time.Date(2026, time.March, 28, 16, 0, 0, 0, location),
		},
		{
			name: "spring DST transition at deadline",
			now:  time.Date(2026, time.March, 29, 16, 0, 0, 0, location),
			want: time.Date(2026, time.March, 29, 16, 0, 0, 0, location),
		},
		{
			name: "autumn DST transition before deadline",
			now:  time.Date(2026, time.October, 25, 15, 59, 0, 0, location),
			want: time.Date(2026, time.October, 24, 16, 0, 0, 0, location),
		},
		{
			name: "autumn DST transition at deadline",
			now:  time.Date(2026, time.October, 25, 16, 0, 0, 0, location),
			want: time.Date(2026, time.October, 25, 16, 0, 0, 0, location),
		},
		{
			name: "coalesce missed occurrences to latest due",
			now:  time.Date(2026, time.July, 7, 15, 59, 0, 0, location),
			want: time.Date(2026, time.July, 6, 16, 0, 0, 0, location),
		},
		{
			name: "next occurrence becomes due at deadline",
			now:  time.Date(2026, time.July, 7, 16, 0, 0, 0, location),
			want: time.Date(2026, time.July, 7, 16, 0, 0, 0, location),
		},
		{
			name: "same-day occurrence remains due after deadline",
			now:  time.Date(2026, time.July, 7, 16, 1, 0, 0, location),
			want: time.Date(2026, time.July, 7, 16, 0, 0, 0, location),
		}}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := LatestCalendarOccurrence(test.now, config)
			if err != nil {
				t.Fatalf("LatestCalendarOccurrence() error = %v", err)
			}
			if !got.Equal(test.want) {
				t.Fatalf("LatestCalendarOccurrence() = %s, want %s", got, test.want)
			}
		})
	}
}

func TestTimerCallbackErrorDeletesTimer(t *testing.T) {
	want := errors.New("application handled failure")
	registration := newTestTimerRegistration(t, TimerFixedDelay, time.Minute, want)
	result := registration.Execute(context.Background(), testTimerCell(t, TimerFixedDelay, time.Minute, time.Now()))
	complete, ok := result.(Complete)
	if !ok {
		t.Fatalf("result = %T, want Complete", result)
	}
	if len(complete.NewCells) != 0 {
		t.Fatalf("new cells = %d, want 0", len(complete.NewCells))
	}
}

func TestStoppedTimerDoesNotAdmitQueuedOccurrence(t *testing.T) {
	called := false
	timer, err := NewTimer("reports.refresh", TimerConfig{Interval: time.Minute, Mode: TimerFixedDelay}, func(context.Context) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime := New(NewMemoryStore(nil), Config{})
	if err := timer.Register(runtime); err != nil {
		t.Fatal(err)
	}
	timer.StopProduction()
	if _, err := timer.Schedule(runtime); !errors.Is(err, ErrTimerProductionStopped) {
		t.Fatalf("Schedule() after production stopped error = %v, want ErrTimerProductionStopped", err)
	}

	registration, ok := runtime.registry.Lookup("reports.refresh")
	if !ok {
		t.Fatal("timer registration not found")
	}
	result := registration.Execute(context.Background(), testTimerCell(t, TimerFixedDelay, time.Minute, time.Now()))
	if _, ok := result.(Complete); !ok {
		t.Fatalf("result = %T, want Complete", result)
	}
	if called {
		t.Fatal("queued timer callback ran after production stopped")
	}
}

func TestTimerCallbackFinishingDuringStopDoesNotReschedule(t *testing.T) {
	store := NewMemoryStore(nil)
	started := make(chan struct{})
	release := make(chan struct{})
	timer, err := NewTimer("reports.refresh", TimerConfig{Interval: time.Minute, Mode: TimerFixedDelay}, func(context.Context) error {
		close(started)
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime := New(store, Config{PollDelay: time.Millisecond})
	if err := timer.Register(runtime); err != nil {
		t.Fatal(err)
	}
	payload, err := marshalJSON(timerPayload{Interval: time.Minute, Mode: TimerFixedDelay})
	if err != nil {
		t.Fatal(err)
	}
	due := time.Now().Add(-time.Second)
	if _, err := store.Add([]CellRequest{{
		ID:        timerCellID("reports.refresh"),
		Steps:     []CellStep{{HandlerName: "reports.refresh", Payload: payload}},
		NotBefore: &due,
	}}); err != nil {
		t.Fatal(err)
	}

	startDone := make(chan error, 1)
	go func() { startDone <- runtime.Start(context.Background()) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timer callback did not start")
	}
	timer.StopProduction()
	if err := runtime.BeginDrain(); err != nil {
		t.Fatal(err)
	}
	drainDone := make(chan error, 1)
	go func() { drainDone <- runtime.WaitForDrain(context.Background()) }()
	select {
	case err := <-drainDone:
		t.Fatalf("drain completed with callback active: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-drainDone:
		if err != nil {
			t.Fatalf("WaitForDrain() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("drain did not complete after timer callback settled")
	}
	if err := <-startDone; err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	active, err := store.ListActive()
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 0 {
		t.Fatalf("timer occurrence was rescheduled after production stopped: %+v", active)
	}
}

func TestTimerRestartReusesRetainedOccurrenceWithoutDuplication(t *testing.T) {
	store := NewMemoryStore(nil)
	firstRuntime := New(store, Config{})
	firstTimer, err := NewTimer("reports.refresh", TimerConfig{Interval: time.Hour, Mode: TimerFixedDelay}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := firstTimer.Register(firstRuntime); err != nil {
		t.Fatal(err)
	}
	if _, err := firstTimer.Schedule(firstRuntime); err != nil {
		t.Fatal(err)
	}
	firstTimer.StopProduction()

	restartedRuntime := New(store, Config{})
	restartedTimer, err := NewTimer("reports.refresh", TimerConfig{Interval: time.Hour, Mode: TimerFixedDelay}, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := restartedTimer.Register(restartedRuntime); err != nil {
		t.Fatal(err)
	}
	if _, err := restartedTimer.Schedule(restartedRuntime); !errors.Is(err, ErrTimerAlreadyExists) {
		t.Fatalf("Schedule() after retained restart error = %v, want ErrTimerAlreadyExists", err)
	}
	active, err := store.ListActive()
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 {
		t.Fatalf("retained timer occurrences = %d, want 1", len(active))
	}
}

func TestTimerValidatesConfiguration(t *testing.T) {
	tests := []struct {
		name     string
		timer    HandlerName
		config   TimerConfig
		callback TimerCallback
		want     error
	}{
		{name: "name", config: TimerConfig{Interval: time.Second, Mode: TimerFixedDelay}, callback: func(context.Context) error { return nil }, want: ErrHandlerNameRequired},
		{name: "interval", timer: "timer", config: TimerConfig{Mode: TimerFixedDelay}, callback: func(context.Context) error { return nil }, want: ErrTimerIntervalInvalid},
		{name: "mode", timer: "timer", config: TimerConfig{Interval: time.Second, Mode: "unknown"}, callback: func(context.Context) error { return nil }, want: ErrTimerModeInvalid},
		{name: "calendar time", timer: "timer", config: TimerConfig{Mode: TimerDailyCalendar, Location: "Europe/London"}, callback: func(context.Context) error { return nil }, want: ErrTimerDailyAtInvalid},
		{name: "calendar location", timer: "timer", config: TimerConfig{Mode: TimerDailyCalendar, DailyAt: "16:00", Location: "not-a-location"}, callback: func(context.Context) error { return nil }, want: ErrTimerLocationInvalid},
		{name: "callback", timer: "timer", config: TimerConfig{Interval: time.Second, Mode: TimerFixedDelay}, want: ErrTimerCallbackNil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewTimer(test.timer, test.config, test.callback)
			if !errors.Is(err, test.want) {
				t.Fatalf("NewTimer() error = %v, want %v", err, test.want)
			}
		})
	}
}

func newTestTimerRegistration(t *testing.T, mode TimerMode, interval time.Duration, callbackErr error) Registration {
	t.Helper()
	timer, err := NewTimer("timer.test", TimerConfig{Interval: interval, Mode: mode}, func(context.Context) error {
		return callbackErr
	})
	if err != nil {
		t.Fatalf("NewTimer() error = %v", err)
	}
	runtime := New(NewMemoryStore(nil), Config{})
	if err := timer.Register(runtime); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	registration, ok := runtime.registry.Lookup("timer.test")
	if !ok {
		t.Fatal("timer registration not found")
	}
	return registration
}

func testTimerCell(t *testing.T, mode TimerMode, interval time.Duration, due time.Time) Cell {
	t.Helper()
	raw, err := marshalJSON(timerPayload{Interval: interval, Mode: mode})
	if err != nil {
		t.Fatalf("marshalJSON() error = %v", err)
	}
	return Cell{
		ID:        "timer:timer.test",
		Steps:     []CellStep{{HandlerName: "timer.test", Payload: raw}},
		State:     CellStateClaimed,
		NotBefore: &due,
	}
}
