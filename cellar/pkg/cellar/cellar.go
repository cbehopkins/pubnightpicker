package cellar

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Config controls Cellar's execution runtime.
type Config struct {
	PollDelay time.Duration
	Workers   int
	// Clock overrides the system-time default for application scheduling.
	Clock Clock
}

// Cellar owns handler registration and the complete cell execution runtime.
type Cellar struct {
	mu        sync.Mutex
	store     Store
	clock     Clock
	registry  *MemoryRegistry
	scheduler *Scheduler
	cancel    context.CancelFunc
	done      chan struct{}
	ready     chan struct{}
	started   bool
	runErr    error
}

// New creates a Cellar runtime backed by store.
func New(store Store, config Config) *Cellar {
	clock := clockOrSystem(config.Clock)
	registry := NewMemoryRegistry()
	worker := NewWorker(registry, newStoreResultApplier(store, clock, config.Clock != nil))
	scheduler := NewSchedulerWithClock(store, workerDispatcher{worker: worker}, config.Workers, config.PollDelay, clock)
	return &Cellar{
		store:     store,
		clock:     clock,
		registry:  registry,
		scheduler: scheduler,
		ready:     make(chan struct{}),
	}
}

// Ready closes after startup succeeds and the runtime can begin draining.
// If startup fails, Start returns an error and Ready remains open.
func (c *Cellar) Ready() <-chan struct{} {
	return c.ready
}

// NotifyScheduling asks the running scheduler to recheck work eligibility.
func (c *Cellar) NotifyScheduling() {
	c.scheduler.notifyScheduling()
}

// Register binds a typed handler to a stable handler name using JSON payloads.
func (c *Cellar) Register[T any](name HandlerName, handler Handler[T]) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.started {
		return ErrCellarStarted
	}
	if handler == nil {
		return ErrHandlerNil
	}
	return c.registry.Register(name, typedJSONRegistration[T]{handler: handler})
}

// DisableTimer removes a durable timer cell by its stable timer name.
func (c *Cellar) DisableTimer(name HandlerName) error {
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
	err := mutating.ForceDelete(timerCellID(name))
	if errors.Is(err, ErrCellNotFound) {
		return nil
	}
	return err
}

// Add JSON-encodes payload and persists a one-step Cell for the named handler.
func (c *Cellar) Add[T any](name HandlerName, payload T) (CellID, error) {
	if c.store == nil {
		return "", ErrStoreNil
	}
	definition, err := NewCellDefinition(name, payload)
	if err != nil {
		return "", err
	}
	return c.AddCell(definition)
}

// Step describes one typed handler invocation in a sequence.
// Payload may have a different Go type for each step.
type Step struct {
	HandlerName HandlerName
	Payload     any
}

// AddSequence JSON-encodes and persists an ordered sequence of steps.
// Steps execute strictly in order and retain the same CellID throughout.
// Complete advances to the next step, Retry repeats the current step, and
// RetrySequence starts again at the first step after its delay.
func (c *Cellar) AddSequence(steps ...Step) (CellID, error) {
	if c.store == nil {
		return "", ErrStoreNil
	}
	sequence, err := NewSequence(steps...)
	if err != nil {
		return "", err
	}
	return c.AddCell(sequence)
}

// AddCell persists a CellDefinition, making the resulting Cell eligible to run.
func (c *Cellar) AddCell(definition CellDefinition) (CellID, error) {
	if c.store == nil {
		return "", ErrStoreNil
	}
	if definition == nil {
		return "", ErrCellNil
	}
	request, err := definition.CellRequest()
	if err != nil {
		return "", err
	}

	ids, err := c.store.Add([]CellRequest{request})
	if err != nil {
		return "", err
	}
	if len(ids) != 1 {
		return "", fmt.Errorf("store returned %d cell IDs, want 1", len(ids))
	}
	return ids[0], nil
}

// Start freezes registration and executes cells until ctx is cancelled or Stop is called.
func (c *Cellar) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return ErrCellarStarted
	}
	if c.store == nil {
		c.mu.Unlock()
		return ErrStoreNil
	}
	if err := c.validateHandlers(); err != nil {
		c.mu.Unlock()
		return err
	}
	if err := c.store.Recover(); err != nil {
		c.mu.Unlock()
		return fmt.Errorf("recover store: %w", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	c.registry.Freeze()
	c.started = true
	c.cancel = cancel
	c.done = make(chan struct{})
	c.runErr = nil
	done := c.done
	close(c.ready)
	c.mu.Unlock()

	err := c.scheduler.Run(runCtx)
	c.mu.Lock()
	c.runErr = err
	c.mu.Unlock()
	close(done)
	return err
}

// BeginDrain switches scheduling to drain mode. All runnable Cells remain eligible.
func (c *Cellar) BeginDrain() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.started {
		return ErrCellarNotStarted
	}
	return c.scheduler.BeginDrain()
}

// WaitForDrain permits quiescence and waits for eligible work to finish. If ctx
// expires, execution is cancelled and all workers are joined before returning.
func (c *Cellar) WaitForDrain(ctx context.Context) error {
	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
		return ErrCellarNotStarted
	}
	done := c.done
	cancel := c.cancel
	c.mu.Unlock()

	c.scheduler.AllowDrainCompletion()
	select {
	case <-done:
		c.mu.Lock()
		err := c.runErr
		c.mu.Unlock()
		return err
	case <-ctx.Done():
		cancel()
		<-done
		c.mu.Lock()
		err := c.runErr
		c.mu.Unlock()
		if err != nil {
			return err
		}
		return ctx.Err()
	}
}

func (c *Cellar) validateHandlers() error {
	cells, err := c.store.ListActive()
	if err != nil {
		return fmt.Errorf("list active cells: %w", err)
	}
	for _, cell := range cells {
		for _, step := range cell.Steps {
			if registration, ok := c.registry.Lookup(step.HandlerName); !ok || registration == nil {
				return fmt.Errorf("%w: %s", ErrHandlerNotRegistered, step.HandlerName)
			}
		}
	}
	return nil
}

// Stop requests shutdown and waits for a running Cellar runtime to stop.
func (c *Cellar) Stop() error {
	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
		return nil
	}
	cancel := c.cancel
	done := c.done
	c.mu.Unlock()

	cancel()
	<-done
	return nil
}

type workerDispatcher struct {
	worker *Worker
}

func (d workerDispatcher) Dispatch(ctx context.Context, cell Cell) error {
	result := d.worker.Run(ctx, cell)
	if result, ok := result.(ErrorResult); ok {
		if result.Err != nil {
			return fmt.Errorf("%s: %w", result.Message, result.Err)
		}
		return errors.New(result.Message)
	}
	return nil
}

var (
	ErrCellarStarted        = errors.New("cellar has started")
	ErrCellarNotStarted     = errors.New("cellar has not started")
	ErrStoreNil             = errors.New("store is nil")
	ErrHandlerNotRegistered = errors.New("handler not registered")
	// ErrClockedResultStoreRequired means a supplied application clock cannot be preserved by this store.
	ErrClockedResultStoreRequired = errors.New("clock-aware result store is required for application-time sequence retries")
)

type typedJSONRegistration[T any] struct {
	handler Handler[T]
}

func (r typedJSONRegistration[T]) Execute(ctx context.Context, cell Cell) Result {
	var payload T
	if err := unmarshalJSON(currentStepPayload(cell), &payload); err != nil {
		return ErrorResult{Message: "decode handler payload", Err: err}
	}
	return r.handler.Handle(ctx, payload)
}

func (r typedJSONRegistration[T]) Inspect(cell Cell) Inspection {
	var payload T
	err := unmarshalJSON(currentStepPayload(cell), &payload)
	return Inspection{
		Cell:          cloneCell(cell),
		Payload:       payload,
		PayloadFormat: "json",
		DecodeError:   err,
	}
}

var ErrHandlerNil = errors.New("handler is nil")

func currentStepPayload(cell Cell) []byte {
	if len(cell.Steps) > 0 && cell.CurrentStep >= 0 && cell.CurrentStep < len(cell.Steps) {
		return cell.Steps[cell.CurrentStep].Payload
	}
	return nil
}
