package stream

import "sync"

// AckTracker tracks which chunk_seqs have been durably acknowledged by the server.
// It is safe for concurrent use.
type AckTracker struct {
	mu        sync.Mutex
	watermark uint64   // highest contiguous acked seq
	pending   []uint64 // seqs above watermark (sorted on advance)
	callbacks []func(seq uint64)
}

// NewAckTracker creates a tracker starting from the given watermark.
// All seqs <= watermark are considered already acked.
func NewAckTracker(watermark uint64) *AckTracker {
	return &AckTracker{watermark: watermark}
}

// OnDurableAck registers a callback fired for each newly acked seq.
// Callbacks fire under the lock — keep them fast and non-blocking.
func (t *AckTracker) OnDurableAck(fn func(seq uint64)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.callbacks = append(t.callbacks, fn)
}

// Ack marks a set of chunk_seqs as durably acked.
// Fires callbacks for each newly acked seq.
func (t *AckTracker) Ack(seqs []uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()

	for _, seq := range seqs {
		if seq <= t.watermark {
			continue
		}
		t.pending = append(t.pending, seq)
	}

	// Advance watermark through contiguous acked range
	changed := true
	for changed {
		changed = false
		for i := 0; i < len(t.pending); i++ {
			if t.pending[i] == t.watermark+1 {
				t.watermark++
				for _, cb := range t.callbacks {
					cb(t.pending[i])
				}
				t.pending[i] = t.pending[len(t.pending)-1]
				t.pending = t.pending[:len(t.pending)-1]
				changed = true
				break
			}
		}
	}

	// Fire callbacks for non-contiguous acks too
	for _, seq := range seqs {
		if seq > t.watermark {
			for _, cb := range t.callbacks {
				cb(seq)
			}
		}
	}
}

// Watermark returns the highest contiguous acked seq.
func (t *AckTracker) Watermark() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.watermark
}

// IsPending returns true if seq has been sent but not yet acked.
func (t *AckTracker) IsPending(seq uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if seq <= t.watermark {
		return false
	}
	for _, p := range t.pending {
		if p == seq {
			return true
		}
	}
	return false
}
