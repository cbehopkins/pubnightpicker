package sourcewatch

import (
	"context"
	"sync"
)

type Stream interface {
	Stop()
}

type Watch struct {
	stream Stream
	cancel context.CancelFunc
	once   sync.Once
}

type Lifecycle struct {
	mu      sync.Mutex
	watch   *Watch
	retired bool
}

func NewLifecycle() *Lifecycle {
	return &Lifecycle{}
}

func (lifecycle *Lifecycle) AttachWatch(watch *Watch) bool {
	lifecycle.mu.Lock()
	if lifecycle.retired {
		lifecycle.mu.Unlock()
		watch.Stop()
		return false
	}
	lifecycle.watch = watch
	lifecycle.mu.Unlock()
	return true
}

func (lifecycle *Lifecycle) ClearWatch(watch *Watch) {
	lifecycle.mu.Lock()
	if lifecycle.watch == watch {
		lifecycle.watch = nil
	}
	lifecycle.mu.Unlock()
}

func (lifecycle *Lifecycle) Retire() *Watch {
	lifecycle.mu.Lock()
	lifecycle.retired = true
	watch := lifecycle.watch
	lifecycle.watch = nil
	lifecycle.mu.Unlock()
	return watch
}

func (lifecycle *Lifecycle) Retired() bool {
	lifecycle.mu.Lock()
	retired := lifecycle.retired
	lifecycle.mu.Unlock()
	return retired
}

func New(cancel context.CancelFunc, stream Stream) *Watch {
	return &Watch{cancel: cancel, stream: stream}
}

func (watch *Watch) Stop() {
	if watch == nil {
		return
	}
	watch.once.Do(func() {
		watch.cancel()
		watch.stream.Stop()
	})
}
