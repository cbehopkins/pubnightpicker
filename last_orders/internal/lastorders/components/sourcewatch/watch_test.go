package sourcewatch

import (
	"context"
	"sync/atomic"
	"testing"
)

type testStream struct {
	stops atomic.Int32
}

func (stream *testStream) Stop() {
	stream.stops.Add(1)
}

func TestWatchStopCancelsAndStopsStreamOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stream := &testStream{}
	watch := New(cancel, stream)
	watch.Stop()
	watch.Stop()

	if ctx.Err() != context.Canceled {
		t.Fatalf("watch context error=%v, want canceled", ctx.Err())
	}
	if got := stream.stops.Load(); got != 1 {
		t.Fatalf("stream Stop calls=%d, want 1", got)
	}
}

func TestLifecycleRetirementStopsAndRejectsReplacementWatches(t *testing.T) {
	lifecycle := NewLifecycle()
	stream := &testStream{}
	ctx, cancel := context.WithCancel(context.Background())
	watch := New(cancel, stream)

	if !lifecycle.AttachWatch(watch) {
		t.Fatal("active lifecycle rejected watch")
	}
	retiredWatch := lifecycle.Retire()
	if retiredWatch == nil {
		t.Fatal("retirement did not return the attached watch")
	}
	retiredWatch.Stop()
	if ctx.Err() != context.Canceled {
		t.Fatalf("retired lifecycle context error=%v, want canceled", ctx.Err())
	}
	if got := stream.stops.Load(); got != 1 {
		t.Fatalf("stream Stop calls=%d, want 1", got)
	}

	replacementStream := &testStream{}
	replacementCtx, replacementCancel := context.WithCancel(context.Background())
	replacement := New(replacementCancel, replacementStream)
	if lifecycle.AttachWatch(replacement) {
		t.Fatal("retired lifecycle accepted a replacement watch")
	}
	replacement.Stop()
	if replacementCtx.Err() != context.Canceled {
		t.Fatalf("rejected replacement context error=%v, want canceled", replacementCtx.Err())
	}
}
