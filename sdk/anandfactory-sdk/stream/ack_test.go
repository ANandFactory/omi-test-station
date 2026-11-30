package stream

import (
	"sync"
	"testing"
)

func TestAckTrackerContiguous(t *testing.T) {
	t.Parallel()

	tracker := NewAckTracker(0)
	tracker.Ack([]uint64{1, 2, 3})

	if w := tracker.Watermark(); w != 3 {
		t.Errorf("watermark: got %d, want 3", w)
	}
}

func TestAckTrackerOutOfOrder(t *testing.T) {
	t.Parallel()

	tracker := NewAckTracker(0)
	tracker.Ack([]uint64{3, 1, 2})

	if w := tracker.Watermark(); w != 3 {
		t.Errorf("watermark: got %d, want 3", w)
	}
}

func TestAckTrackerGap(t *testing.T) {
	t.Parallel()

	tracker := NewAckTracker(0)
	tracker.Ack([]uint64{1, 3, 5}) // gap at 2 and 4

	if w := tracker.Watermark(); w != 1 {
		t.Errorf("watermark: got %d, want 1 (gap at 2)", w)
	}

	tracker.Ack([]uint64{2}) // fill gap
	if w := tracker.Watermark(); w != 3 {
		t.Errorf("watermark: got %d, want 3", w)
	}

	tracker.Ack([]uint64{4}) // fill gap
	if w := tracker.Watermark(); w != 5 {
		t.Errorf("watermark: got %d, want 5", w)
	}
}

func TestAckTrackerStartFromWatermark(t *testing.T) {
	t.Parallel()

	tracker := NewAckTracker(100)
	if w := tracker.Watermark(); w != 100 {
		t.Errorf("initial watermark: got %d, want 100", w)
	}

	tracker.Ack([]uint64{101, 102})
	if w := tracker.Watermark(); w != 102 {
		t.Errorf("watermark: got %d, want 102", w)
	}

	// Acking below watermark is a no-op
	tracker.Ack([]uint64{50, 99})
	if w := tracker.Watermark(); w != 102 {
		t.Errorf("watermark after below-watermark ack: got %d, want 102", w)
	}
}

func TestAckTrackerCallback(t *testing.T) {
	t.Parallel()

	tracker := NewAckTracker(0)
	var acked []uint64
	tracker.OnDurableAck(func(seq uint64) {
		acked = append(acked, seq)
	})

	tracker.Ack([]uint64{1, 2, 3})
	if len(acked) < 3 {
		t.Fatalf("expected at least 3 callbacks, got %d", len(acked))
	}
}

func TestAckTrackerIsPending(t *testing.T) {
	t.Parallel()

	tracker := NewAckTracker(0)
	tracker.Ack([]uint64{1, 3}) // 2 is gap, 3 is pending above watermark

	if tracker.IsPending(1) {
		t.Error("1 should not be pending (below watermark)")
	}
	if !tracker.IsPending(3) {
		t.Error("3 should be pending (above watermark, in pending list)")
	}
	if tracker.IsPending(5) {
		t.Error("5 should not be pending (never seen)")
	}
}

func TestAckTrackerConcurrent(t *testing.T) {
	t.Parallel()

	tracker := NewAckTracker(0)
	var wg sync.WaitGroup

	for i := uint64(1); i <= 100; i++ {
		wg.Add(1)
		go func(seq uint64) {
			defer wg.Done()
			tracker.Ack([]uint64{seq})
		}(i)
	}

	wg.Wait()
	if w := tracker.Watermark(); w != 100 {
		t.Errorf("watermark after concurrent acks: got %d, want 100", w)
	}
}
