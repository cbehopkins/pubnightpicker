package cellar

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// TimerMode controls how a timer calculates its next deadline.
type TimerMode string

const (
	// TimerFixedDelay schedules the next run relative to callback completion.
	TimerFixedDelay TimerMode = "fixed-delay"
	// TimerFixedRate schedules against the previous deadline and coalesces missed ticks.
	TimerFixedRate TimerMode = "fixed-rate"
	// TimerDailyCalendar schedules once per local calendar day at DailyAt in Location.
	TimerDailyCalendar TimerMode = "daily-calendar"
	// TimerCalendar schedules a typed daily, weekly, monthly or yearly wall-clock recurrence.
	TimerCalendar TimerMode = "calendar"
)

// TimerConfig defines a durable timer's recurrence behaviour.
type TimerConfig struct {
	Interval time.Duration
	Mode     TimerMode
	DailyAt  string
	Location string
	Calendar *CalendarSchedule
}

// CalendarSchedule defines a typed local wall-clock recurrence.
type CalendarSchedule struct {
	Frequency string     `json:"frequency"`
	Interval  int        `json:"interval,omitempty"`
	Weekdays  []int      `json:"weekdays,omitempty"`
	MonthDay  *int       `json:"month_day,omitempty"`
	Weekday   *int       `json:"weekday,omitempty"`
	Nth       *int       `json:"nth,omitempty"`
	Month     *int       `json:"month,omitempty"`
	Time      string     `json:"time"`
	Timezone  string     `json:"timezone"`
	Anchor    *time.Time `json:"anchor,omitempty"`
	Revision  *time.Time `json:"revision,omitempty"`
}

// TimerCallback is application work invoked when a durable timer fires.
// Returning an error cancels and deletes the timer.
type TimerCallback func(context.Context) error

// CalendarTimerCallback receives the latest due scheduled calendar occurrence.
type CalendarTimerCallback func(context.Context, time.Time) error

// Timer defines one uniquely named durable recurring timer.
type Timer struct {
	name             HandlerName
	config           TimerConfig
	callback         TimerCallback
	calendarCallback CalendarTimerCallback
	producer         *timerProducer
}

// NewTimer constructs a durable timer definition.
func NewTimer(name HandlerName, config TimerConfig, callback TimerCallback) (*Timer, error) {
	return newTimer(name, config, callback, nil)
}

// NewCalendarTimer constructs a daily calendar timer whose callback receives the latest due occurrence.
func NewCalendarTimer(name HandlerName, config TimerConfig, callback CalendarTimerCallback) (*Timer, error) {
	if config.Mode != TimerDailyCalendar && config.Mode != TimerCalendar {
		return nil, ErrTimerNotCalendar
	}
	return newTimer(name, config, nil, callback)
}

func newTimer(name HandlerName, config TimerConfig, callback TimerCallback, calendarCallback CalendarTimerCallback) (*Timer, error) {
	if name == "" {
		return nil, ErrHandlerNameRequired
	}
	if config.Mode != TimerFixedDelay && config.Mode != TimerFixedRate && config.Mode != TimerDailyCalendar && config.Mode != TimerCalendar {
		return nil, ErrTimerModeInvalid
	}
	if config.Mode == TimerDailyCalendar {
		if _, _, err := parseDailyAt(config.DailyAt); err != nil {
			return nil, ErrTimerDailyAtInvalid
		}
		if _, err := time.LoadLocation(config.Location); err != nil {
			return nil, ErrTimerLocationInvalid
		}
	} else if config.Mode == TimerCalendar {
		if _, err := validateCalendarSchedule(config.Calendar); err != nil {
			return nil, err
		}
	} else if config.Interval <= 0 {
		return nil, ErrTimerIntervalInvalid
	}
	if callback == nil && calendarCallback == nil {
		return nil, ErrTimerCallbackNil
	}
	return &Timer{name: name, config: config, callback: callback, calendarCallback: calendarCallback, producer: &timerProducer{}}, nil
}

// StopProduction closes callback admission and prevents subsequent occurrences
// from being scheduled. An admitted callback may finish, but its retry is
// committed only if it wins the producer lock before this method closes it.
func (t *Timer) StopProduction() {
	if t == nil || t.producer == nil {
		return
	}
	t.producer.mu.Lock()
	t.producer.stopped = true
	t.producer.mu.Unlock()
}

// Register binds the timer's durable name to its process-local callback.
// Applications must register the same name on every startup before Cellar starts.
func (t *Timer) Register(c *Cellar) error {
	if c == nil {
		return ErrCellarNil
	}
	if t == nil {
		return ErrTimerNil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started {
		return ErrCellarStarted
	}
	return t.registerWith(c.registry, c.clock)
}

// RegisterRuntime binds a dynamically reconciled timer without freezing the
// normal startup registration contract.
func (t *Timer) RegisterRuntime(c *Cellar) error {
	if c == nil {
		return ErrCellarNil
	}
	if t == nil {
		return ErrTimerNil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	return t.registerRuntimeWith(c.registry, c.clock)
}

// RebindCalendarCallback replaces the process-local callback for this timer.
// The durable cell and producer remain unchanged, so admitted callbacks may finish.
func (t *Timer) RebindCalendarCallback(c *Cellar, callback CalendarTimerCallback) error {
	if c == nil {
		return ErrCellarNil
	}
	if t == nil {
		return ErrTimerNil
	}
	if callback == nil {
		return ErrTimerCallbackNil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registry.RebindRuntime(t.name, timerRegistration{
		calendarCallback: callback,
		producer:         t.producer,
		clock:            c.clock,
	})
}

func (t *Timer) registerWith(registry *MemoryRegistry, clock Clock) error {
	err := registry.Register(t.name, timerRegistration{
		callback:         t.callback,
		calendarCallback: t.calendarCallback,
		producer:         t.producer,
		clock:            clock,
	})
	if errors.Is(err, ErrHandlerAlreadyRegistered) {
		return fmt.Errorf("%w: %s", ErrTimerAlreadyExists, t.name)
	}
	return err
}

func (t *Timer) registerRuntimeWith(registry *MemoryRegistry, clock Clock) error {
	err := registry.RegisterRuntime(t.name, timerRegistration{
		callback:         t.callback,
		calendarCallback: t.calendarCallback,
		producer:         t.producer,
		clock:            clock,
	})
	if errors.Is(err, ErrHandlerAlreadyRegistered) {
		return fmt.Errorf("%w: %s", ErrTimerAlreadyExists, t.name)
	}
	return err
}

// Schedule creates the timer's first durable occurrence.
// Scheduling an active timer with the same name returns ErrTimerAlreadyExists.
func (t *Timer) Schedule(c *Cellar) (CellID, error) {
	if c == nil {
		return "", ErrCellarNil
	}
	if t == nil {
		return "", ErrTimerNil
	}
	if c.store == nil {
		return "", ErrStoreNil
	}
	t.producer.mu.Lock()
	defer t.producer.mu.Unlock()
	if t.producer.stopped {
		return "", ErrTimerProductionStopped
	}

	id := timerCellID(t.name)
	now := c.clock.Now()
	due := now.Add(t.config.Interval)
	config := t.config
	var err error
	if config.Mode == TimerDailyCalendar || config.Mode == TimerCalendar {
		if config.Mode == TimerCalendar && config.Calendar != nil {
			calendar := *config.Calendar
			if calendar.Interval == 0 {
				calendar.Interval = 1
			}
			location, err := time.LoadLocation(calendar.Timezone)
			if err != nil {
				return "", ErrTimerLocationInvalid
			}
			if calendar.Anchor == nil {
				anchor := now.In(location)
				calendar.Anchor = &anchor
			}
			config.Calendar = &calendar
			t.config = config
		}
		due, err = NextCalendarDeadline(now, config)
		if err != nil {
			return "", fmt.Errorf("calculate calendar timer deadline: %w", err)
		}
	}
	payload, err := marshalJSON(timerPayload(config))
	if err != nil {
		return "", fmt.Errorf("encode timer payload: %w", err)
	}
	_, err = c.store.Add([]CellRequest{{
		ID:        id,
		Steps:     []CellStep{{HandlerName: t.name, Payload: payload}},
		NotBefore: &due,
	}})
	if errors.Is(err, ErrCellAlreadyExists) {
		return "", fmt.Errorf("%w: %s", ErrTimerAlreadyExists, t.name)
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

// Reschedule atomically replaces this timer's future deadline and payload.
func (t *Timer) Reschedule(c *Cellar, schedule *CalendarSchedule) (CellID, error) {
	if c == nil {
		return "", ErrCellarNil
	}
	if t == nil {
		return "", ErrTimerNil
	}
	if c.store == nil {
		return "", ErrStoreNil
	}
	if _, err := validateCalendarSchedule(schedule); err != nil {
		return "", err
	}

	calendar := *schedule
	if calendar.Interval == 0 {
		calendar.Interval = 1
	}

	t.producer.mu.Lock()
	t.producer.generation++
	t.producer.mu.Unlock()

	id := timerCellID(t.name)
	mutating, ok := c.store.(timerMutatingStore)
	if !ok {
		return "", ErrTimerStoreUnsupported
	}
	cell, err := mutating.Get(id)
	if errors.Is(err, ErrCellNotFound) {
		return t.Schedule(c)
	}
	if err != nil {
		return "", err
	}
	var existing timerPayload
	if len(cell.Steps) > 0 {
		_ = unmarshalJSON(cell.Steps[0].Payload, &existing)
	}
	if existing.Calendar != nil && existing.Calendar.Revision != nil && calendar.Revision != nil && existing.Calendar.Revision.After(*calendar.Revision) {
		return id, nil
	}
	if existing.Calendar != nil && calendarRecurrenceShapeEqual(existing.Calendar, &calendar) && existing.Calendar.Anchor != nil {
		preserved := preserveLocalCalendarAnchor(*existing.Calendar.Anchor, scheduleLocation(TimerConfig{Mode: TimerCalendar, Calendar: &calendar}).inLocation)
		calendar.Anchor = &preserved
	} else {
		anchor := c.clock.Now().In(scheduleLocation(TimerConfig{Mode: TimerCalendar, Calendar: &calendar}).inLocation)
		calendar.Anchor = &anchor
	}
	config := TimerConfig{Mode: TimerCalendar, Calendar: &calendar}
	t.config = config
	due, err := NextCalendarDeadline(c.clock.Now(), config)
	if err != nil {
		return "", fmt.Errorf("calculate calendar timer deadline: %w", err)
	}
	payload, err := marshalJSON(timerPayload(config))
	if err != nil {
		return "", fmt.Errorf("encode timer payload: %w", err)
	}
	cell.State = CellStateReady
	cell.NotBefore = &due
	if len(cell.Steps) == 0 {
		return "", ErrTimerCellInvalid
	}
	cell.Steps[0].Payload = payload
	if err := mutating.ForceUpdate(cell); err != nil {
		return "", err
	}
	return id, nil
}

// Disable stops callback admission and removes this timer's durable occurrence.
// PersistedTimerState is the durable timer payload and next deadline after reload.
type PersistedTimerState struct {
	Config    TimerConfig
	NotBefore *time.Time
}

// LoadTimerState reads the durable timer state for one stable timer name.
func (c *Cellar) LoadTimerState(name HandlerName) (PersistedTimerState, error) {
	if c == nil {
		return PersistedTimerState{}, ErrCellarNil
	}
	if c.store == nil {
		return PersistedTimerState{}, ErrStoreNil
	}
	store, ok := c.store.(timerMutatingStore)
	if !ok {
		return PersistedTimerState{}, ErrTimerStoreUnsupported
	}
	cell, err := store.Get(timerCellID(name))
	if err != nil {
		return PersistedTimerState{}, err
	}
	var payload timerPayload
	if err := unmarshalJSON(currentStepPayload(cell), &payload); err != nil {
		return PersistedTimerState{}, err
	}
	config := TimerConfig(payload)
	return PersistedTimerState{Config: config, NotBefore: cloneTime(cell.NotBefore)}, nil
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func preserveLocalCalendarAnchor(anchor time.Time, location *time.Location) time.Time {
	local := anchor
	return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), location)
}

func (t *Timer) DisableRevision(c *Cellar, revision time.Time) error {
	if c == nil {
		return ErrCellarNil
	}
	if c.store == nil {
		return ErrStoreNil
	}
	mutating, ok := c.store.(timerMutatingStore)
	if !ok {
		return ErrTimerStoreUnsupported
	}
	id := timerCellID(t.name)
	cell, err := mutating.Get(id)
	if errors.Is(err, ErrCellNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var payload timerPayload
	if len(cell.Steps) > 0 {
		if err := unmarshalJSON(cell.Steps[0].Payload, &payload); err == nil && payload.Calendar != nil && payload.Calendar.Revision != nil && !revision.IsZero() && payload.Calendar.Revision.After(revision) {
			return nil
		}
	}
	return t.Disable(c)
}

func (t *Timer) Disable(c *Cellar) error {
	if c == nil {
		return ErrCellarNil
	}
	if t == nil {
		return ErrTimerNil
	}
	if c.store == nil {
		return ErrStoreNil
	}
	if t.producer != nil {
		t.producer.mu.Lock()
		t.producer.stopped = true
		t.producer.generation++
		t.producer.mu.Unlock()
	}
	mutating, ok := c.store.(timerMutatingStore)
	if !ok {
		return ErrTimerStoreUnsupported
	}
	err := mutating.ForceDelete(timerCellID(t.name))
	if errors.Is(err, ErrCellNotFound) {
		return nil
	}
	return err
}

type timerMutatingStore interface {
	Get(CellID) (Cell, error)
	ForceUpdate(Cell) error
	ForceDelete(CellID) error
}

type timerScheduleLocation struct {
	inLocation *time.Location
}

func scheduleLocation(config TimerConfig) timerScheduleLocation {
	if config.Mode == TimerCalendar && config.Calendar != nil && config.Calendar.Timezone != "" {
		location, err := time.LoadLocation(config.Calendar.Timezone)
		if err == nil {
			return timerScheduleLocation{inLocation: location}
		}
	}
	location, err := time.LoadLocation(config.Location)
	if err == nil {
		return timerScheduleLocation{inLocation: location}
	}
	return timerScheduleLocation{inLocation: time.UTC}
}

type timerPayload TimerConfig

type timerRegistration struct {
	callback         TimerCallback
	calendarCallback CalendarTimerCallback
	producer         *timerProducer
	clock            Clock
}

func (r timerRegistration) Execute(ctx context.Context, cell Cell) Result {
	var payload timerPayload
	if err := unmarshalJSON(currentStepPayload(cell), &payload); err != nil {
		return ErrorResult{Message: "decode timer payload", Err: err}
	}
	if r.callback == nil && r.calendarCallback == nil {
		return ErrorResult{Message: "execute timer callback", Err: ErrTimerCallbackNil}
	}
	clock := clockOrSystem(r.clock)
	now := clock.Now()
	occurrence := time.Time{}
	if cell.NotBefore != nil {
		occurrence = *cell.NotBefore
	}
	if payload.Mode == TimerDailyCalendar || payload.Mode == TimerCalendar {
		var err error
		occurrence, err = LatestCalendarOccurrence(now, TimerConfig(payload))
		if err != nil {
			return ErrorResult{Message: "calculate calendar timer occurrence", Err: err}
		}
	}
	lease, admitted := r.producer.admit()
	if !admitted {
		return Complete{}
	}
	var callbackErr error
	if r.calendarCallback != nil {
		callbackErr = r.calendarCallback(ctx, occurrence)
	} else {
		callbackErr = r.callback(ctx)
	}
	if callbackErr != nil {
		if payload.Mode == TimerDailyCalendar || payload.Mode == TimerCalendar {
			now = clock.Now()
			next, err := NextCalendarDeadline(now, TimerConfig(payload))
			if err != nil {
				return ErrorResult{Message: "calculate calendar timer deadline after callback failure", Err: err}
			}
			return Retry{NotBefore: &next, timerLease: lease}
		}
		return Complete{}
	}

	now = clock.Now()
	next := now.Add(payload.Interval)
	if payload.Mode == TimerDailyCalendar || payload.Mode == TimerCalendar {
		calendarNext, err := NextCalendarDeadline(now, TimerConfig(payload))
		if err != nil {
			return ErrorResult{Message: "calculate calendar timer deadline", Err: err}
		}
		next = calendarNext
	} else if payload.Mode == TimerFixedRate && cell.NotBefore != nil {
		next = nextFixedRateDeadline(*cell.NotBefore, now, payload.Interval)
	}
	return Retry{NotBefore: &next, timerLease: lease}
}

type timerProducer struct {
	mu         sync.Mutex
	stopped    bool
	generation uint64
}

type timerLease struct {
	producer   *timerProducer
	generation uint64
}

func (p *timerProducer) admit() (*timerLease, bool) {
	if p == nil {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return nil, false
	}
	lease := &timerLease{producer: p, generation: p.generation}
	return lease, true
}

func (l *timerLease) applyRetry(applier *StoreResultApplier, ctx context.Context, cell Cell, retry Retry) error {
	p := l.producer
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped || p.generation != l.generation {
		return applier.applyResult(ctx, cell, Complete{})
	}
	retry.timerLease = nil
	return applier.applyResult(ctx, cell, retry)
}

func (r timerRegistration) Inspect(cell Cell) Inspection {
	var payload timerPayload
	err := unmarshalJSON(currentStepPayload(cell), &payload)
	return Inspection{
		Cell:          cloneCell(cell),
		Payload:       TimerConfig(payload),
		PayloadFormat: "json",
		DecodeError:   err,
	}
}

func nextFixedRateDeadline(previous, now time.Time, interval time.Duration) time.Time {
	next := previous.Add(interval)
	if next.After(now) {
		return next
	}
	missed := now.Sub(previous)/interval + 1
	return previous.Add(missed * interval)
}

func nextCalendarDeadline(now time.Time, config TimerConfig) (time.Time, error) {
	return NextCalendarDeadline(now, config)
}

// NextCalendarDeadline returns the next matching deadline strictly after now.
func NextCalendarDeadline(now time.Time, config TimerConfig) (time.Time, error) {
	if config.Mode == TimerDailyCalendar {
		hour, minute, err := parseDailyAt(config.DailyAt)
		if err != nil {
			return time.Time{}, err
		}
		location, err := time.LoadLocation(config.Location)
		if err != nil {
			return time.Time{}, err
		}
		localNow := now.In(location)
		deadline := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), hour, minute, 0, 0, location)
		if !deadline.After(localNow) {
			deadline = time.Date(localNow.Year(), localNow.Month(), localNow.Day()+1, hour, minute, 0, 0, location)
		}
		return deadline, nil
	}
	if config.Mode != TimerCalendar {
		return time.Time{}, ErrTimerModeInvalid
	}
	if _, err := validateCalendarSchedule(config.Calendar); err != nil {
		return time.Time{}, err
	}

	schedule := *config.Calendar
	if schedule.Interval == 0 {
		schedule.Interval = 1
	}
	location, err := time.LoadLocation(schedule.Timezone)
	if err != nil {
		return time.Time{}, ErrTimerLocationInvalid
	}
	localNow := now.In(location)
	anchor := localNow
	if schedule.Anchor != nil {
		anchor = schedule.Anchor.In(location)
	}
	switch schedule.Frequency {
	case "daily":
		for offset := 0; offset < 3660; offset++ {
			candidateDay := time.Date(anchor.Year(), anchor.Month(), anchor.Day()+offset, 0, 0, 0, 0, location)
			candidate := time.Date(candidateDay.Year(), candidateDay.Month(), candidateDay.Day(), parsedHour(schedule.Time), parsedMinute(schedule.Time), 0, 0, location)
			if candidate.After(localNow) && calendarIntervalMatches(schedule, anchor, candidate) {
				return candidate, nil
			}
		}
	case "weekly":
		for offset := 0; offset < 3700; offset++ {
			candidateDay := time.Date(localNow.Year(), localNow.Month(), localNow.Day()+offset, 0, 0, 0, 0, location)
			candidate := time.Date(candidateDay.Year(), candidateDay.Month(), candidateDay.Day(), parsedHour(schedule.Time), parsedMinute(schedule.Time), 0, 0, location)
			if candidate.After(localNow) && calendarIntervalMatches(schedule, anchor, candidate) {
				return candidate, nil
			}
		}
	case "monthly":
		monthStart := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, location)
		for offset := 0; offset < 1200; offset++ {
			candidateMonth := monthStart.AddDate(0, offset, 0)
			months := (candidateMonth.Year()-anchor.Year())*12 + int(candidateMonth.Month()-anchor.Month())
			if months%schedule.Interval != 0 {
				continue
			}
			candidate, ok := calendarOccurrenceInMonth(schedule, candidateMonth, parsedHour(schedule.Time), parsedMinute(schedule.Time), location)
			if ok && candidate.After(localNow) {
				return candidate, nil
			}
		}
	case "yearly":
		for offset := 0; offset < 1000; offset++ {
			candidateMonth := time.Date(anchor.Year()+offset, time.Month(*schedule.Month), 1, 0, 0, 0, 0, location)
			if (candidateMonth.Year()-anchor.Year())%schedule.Interval != 0 {
				continue
			}
			candidate, ok := calendarOccurrenceInMonth(schedule, candidateMonth, parsedHour(schedule.Time), parsedMinute(schedule.Time), location)
			if ok && candidate.After(localNow) {
				return candidate, nil
			}
		}
	}
	return time.Time{}, ErrTimerCalendarNoOccurrence
}

// LatestCalendarOccurrence returns the latest calendar occurrence at or before now.
func LatestCalendarOccurrence(now time.Time, config TimerConfig) (time.Time, error) {
	if config.Mode == TimerDailyCalendar {
		if _, _, err := parseDailyAt(config.DailyAt); err != nil {
			return time.Time{}, err
		}
		location, err := time.LoadLocation(config.Location)
		if err != nil {
			return time.Time{}, err
		}
		localNow := now.In(location)
		hour, minute, _ := parseDailyAt(config.DailyAt)
		occurrence := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), hour, minute, 0, 0, location)
		if occurrence.After(localNow) {
			occurrence = time.Date(localNow.Year(), localNow.Month(), localNow.Day()-1, hour, minute, 0, 0, location)
		}
		return occurrence, nil
	}
	if config.Mode != TimerCalendar {
		return time.Time{}, ErrTimerModeInvalid
	}
	if _, err := validateCalendarSchedule(config.Calendar); err != nil {
		return time.Time{}, err
	}
	schedule := *config.Calendar
	if schedule.Interval == 0 {
		schedule.Interval = 1
	}
	location, err := time.LoadLocation(schedule.Timezone)
	if err != nil {
		return time.Time{}, ErrTimerLocationInvalid
	}
	localNow := now.In(location)
	anchor := localNow
	if schedule.Anchor != nil {
		anchor = schedule.Anchor.In(location)
	}
	hour, minute := parsedTime(schedule.Time)
	for offset := 0; offset < 3660; offset++ {
		candidateDay := time.Date(localNow.Year(), localNow.Month(), localNow.Day()-offset, 0, 0, 0, 0, location)
		if schedule.Frequency == "weekly" {
			candidate := time.Date(candidateDay.Year(), candidateDay.Month(), candidateDay.Day(), hour, minute, 0, 0, location)
			if !candidate.After(localNow) && calendarIntervalMatches(schedule, anchor, candidate) {
				return candidate, nil
			}
			continue
		}
		if schedule.Frequency == "daily" {
			candidate := time.Date(candidateDay.Year(), candidateDay.Month(), candidateDay.Day(), hour, minute, 0, 0, location)
			if !candidate.After(localNow) && calendarIntervalMatches(schedule, anchor, candidate) {
				return candidate, nil
			}
			continue
		}
		if schedule.Frequency == "monthly" || schedule.Frequency == "yearly" {
			monthCandidate, ok := calendarOccurrenceInMonth(schedule, time.Date(candidateDay.Year(), candidateDay.Month(), 1, 0, 0, 0, 0, location), hour, minute, location)
			if ok && !monthCandidate.After(localNow) && calendarIntervalMatches(schedule, anchor, monthCandidate) {
				return monthCandidate, nil
			}
		}
	}
	return time.Time{}, ErrTimerCalendarNoOccurrence
}

func validateCalendarSchedule(schedule *CalendarSchedule) (bool, error) {
	if schedule == nil {
		return false, ErrTimerCalendarInvalid
	}
	if schedule.Interval < 0 {
		return false, ErrTimerIntervalInvalid
	}
	interval := schedule.Interval
	if interval == 0 {
		interval = 1
	}
	if interval < 1 {
		return false, ErrTimerIntervalInvalid
	}
	hour, minute, err := parseDailyAt(schedule.Time)
	if err != nil || hour < 0 || minute < 0 {
		return false, ErrTimerDailyAtInvalid
	}
	if _, err := time.LoadLocation(schedule.Timezone); err != nil {
		return false, ErrTimerLocationInvalid
	}

	switch schedule.Frequency {
	case "daily":
		return true, nil
	case "weekly":
		if len(schedule.Weekdays) == 0 {
			return false, ErrTimerCalendarInvalid
		}
		for _, weekday := range schedule.Weekdays {
			if weekday < 0 || weekday > 6 {
				return false, ErrTimerCalendarInvalid
			}
		}
		return true, nil
	case "monthly":
		if schedule.MonthDay != nil {
			if *schedule.MonthDay < 1 || *schedule.MonthDay > 31 || schedule.Weekday != nil || schedule.Nth != nil {
				return false, ErrTimerCalendarInvalid
			}
			return true, nil
		}
		if schedule.Weekday == nil || schedule.Nth == nil {
			return false, ErrTimerCalendarInvalid
		}
		if *schedule.Weekday < 0 || *schedule.Weekday > 6 || (*schedule.Nth != -1 && (*schedule.Nth < 1 || *schedule.Nth > 5)) {
			return false, ErrTimerCalendarInvalid
		}
		return true, nil
	case "yearly":
		if schedule.Month == nil || *schedule.Month < 1 || *schedule.Month > 12 {
			return false, ErrTimerCalendarInvalid
		}
		if schedule.MonthDay != nil {
			if *schedule.MonthDay < 1 || *schedule.MonthDay > 31 || schedule.Weekday != nil || schedule.Nth != nil {
				return false, ErrTimerCalendarInvalid
			}
			return true, nil
		}
		if schedule.Weekday == nil || schedule.Nth == nil {
			return false, ErrTimerCalendarInvalid
		}
		if *schedule.Weekday < 0 || *schedule.Weekday > 6 || (*schedule.Nth != -1 && (*schedule.Nth < 1 || *schedule.Nth > 5)) {
			return false, ErrTimerCalendarInvalid
		}
		return true, nil
	default:
		return false, ErrTimerCalendarInvalid
	}
}

func parsedHour(value string) int {
	hour, _, _ := parseDailyAt(value)
	return hour
}

func parsedMinute(value string) int {
	_, minute, _ := parseDailyAt(value)
	return minute
}

func parsedTime(value string) (int, int) {
	hour, minute, _ := parseDailyAt(value)
	return hour, minute
}

func calendarRecurrenceShapeEqual(left, right *CalendarSchedule) bool {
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
	return intPointersEqual(left.MonthDay, right.MonthDay) && intPointersEqual(left.Weekday, right.Weekday) && intPointersEqual(left.Nth, right.Nth) && intPointersEqual(left.Month, right.Month)
}

func intPointersEqual(left, right *int) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func calendarIntervalMatches(schedule CalendarSchedule, anchor, candidate time.Time) bool {
	interval := schedule.Interval
	if interval == 0 {
		interval = 1
	}
	switch schedule.Frequency {
	case "daily":
		anchorDay := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, time.UTC)
		candidateDay := time.Date(candidate.Year(), candidate.Month(), candidate.Day(), 0, 0, 0, 0, time.UTC)
		days := int(candidateDay.Sub(anchorDay).Hours() / 24)
		if schedule.Anchor != nil && days < 0 {
			return false
		}
		return days%interval == 0
	case "weekly":
		anchorMonday := mondayForCalendar(anchor)
		candidateMonday := mondayForCalendar(candidate)
		weeks := int(candidateMonday.Sub(anchorMonday).Hours() / (24 * 7))
		if (schedule.Anchor != nil && weeks < 0) || weeks%interval != 0 {
			return false
		}
		contractWeekday := int(candidate.Weekday()) - 1
		if contractWeekday < 0 {
			contractWeekday = 6
		}
		for _, weekday := range schedule.Weekdays {
			if weekday == contractWeekday {
				return true
			}
		}
		return false
	case "monthly":
		months := (candidate.Year()-anchor.Year())*12 + int(candidate.Month()-anchor.Month())
		if schedule.Anchor != nil && months < 0 {
			return false
		}
		return months%interval == 0
	case "yearly":
		if schedule.Month == nil || candidate.Month() != time.Month(*schedule.Month) {
			return false
		}
		years := candidate.Year() - anchor.Year()
		if schedule.Anchor != nil && years < 0 {
			return false
		}
		return years%interval == 0
	}
	return false
}

func mondayForCalendar(value time.Time) time.Time {
	weekday := int(value.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	return time.Date(value.Year(), value.Month(), value.Day()-weekday+1, 0, 0, 0, 0, time.UTC)
}

func calendarOccurrenceInMonth(schedule CalendarSchedule, monthStart time.Time, hour, minute int, location *time.Location) (time.Time, bool) {
	if schedule.MonthDay != nil {
		day := *schedule.MonthDay
		candidate := time.Date(monthStart.Year(), monthStart.Month(), day, hour, minute, 0, 0, location)
		if candidate.Month() != monthStart.Month() {
			return time.Time{}, false
		}
		return candidate, true
	}
	if schedule.Weekday == nil || schedule.Nth == nil {
		return time.Time{}, false
	}
	matches := make([]time.Time, 0, 5)
	for day := 1; day <= 31; day++ {
		candidate := time.Date(monthStart.Year(), monthStart.Month(), day, 0, 0, 0, 0, location)
		if candidate.Month() != monthStart.Month() {
			break
		}
		contractWeekday := int(candidate.Weekday()) - 1
		if contractWeekday < 0 {
			contractWeekday = 6
		}
		if contractWeekday == *schedule.Weekday {
			matches = append(matches, candidate)
		}
	}
	if len(matches) == 0 {
		return time.Time{}, false
	}
	var candidate time.Time
	if *schedule.Nth == -1 {
		candidate = matches[len(matches)-1]
	} else if *schedule.Nth >= 1 && *schedule.Nth <= len(matches) {
		candidate = matches[*schedule.Nth-1]
	} else {
		return time.Time{}, false
	}
	return time.Date(candidate.Year(), candidate.Month(), candidate.Day(), hour, minute, 0, 0, location), true
}

func parseDailyAt(value string) (int, int, error) {
	parsed, err := time.Parse("15:04", value)
	if err != nil {
		return 0, 0, err
	}
	return parsed.Hour(), parsed.Minute(), nil
}

func timerCellID(name HandlerName) CellID {
	return CellID("timer:" + string(name))
}

var (
	ErrCellarNil                 = errors.New("cellar is nil")
	ErrTimerNil                  = errors.New("timer is nil")
	ErrTimerIntervalInvalid      = errors.New("timer interval must be positive")
	ErrTimerModeInvalid          = errors.New("timer mode is invalid")
	ErrTimerDailyAtInvalid       = errors.New("timer daily time must use HH:MM")
	ErrTimerLocationInvalid      = errors.New("timer location is invalid")
	ErrTimerCallbackNil          = errors.New("timer callback is nil")
	ErrTimerNotCalendar          = errors.New("calendar timer requires a calendar mode")
	ErrTimerCalendarInvalid      = errors.New("timer calendar schedule is invalid")
	ErrTimerCalendarNoOccurrence = errors.New("timer calendar schedule has no matching occurrence")
	ErrTimerStoreUnsupported     = errors.New("timer store does not support administrative updates")
	ErrTimerCellInvalid          = errors.New("timer cell has no handler step")
	ErrTimerAlreadyExists        = errors.New("timer already exists")
	ErrTimerProductionStopped    = errors.New("timer production is stopped")
)
