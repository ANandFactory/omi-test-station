package anandfactory

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	mrand "math/rand"
	"time"
)

// Task represents a server-side async task. Heavy operations (builds, report
// generation) run as tasks. The server either completes them synchronously
// (200 + result) or returns 202 + task_id when the operation exceeds the
// server-side timeout. The SDK handles both cases transparently via
// doTaskAware.
type Task struct {
	ID         int64           `json:"id"`
	TaskType   string          `json:"task_type"`
	Status     string          `json:"status"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	OrgID      string          `json:"org_id"`
	DeviceID   string          `json:"device_id"`
	InstanceID string          `json:"instance_id"`
	Attempts   int             `json:"attempts"`
	LastError  string          `json:"last_error"`
	CreatedAt  time.Time       `json:"created_at"`
	PickedAt   *time.Time      `json:"picked_at,omitempty"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
}

// TaskError is returned when a task completes with status "failed".
type TaskError struct {
	TaskID  int64
	Message string
}

func (e *TaskError) Error() string {
	return fmt.Sprintf("task %d failed: %s", e.TaskID, e.Message)
}

// PollPolicy configures how the SDK polls for async task completion.
// Uses the same exponential backoff + jitter pattern as RetryPolicy.
type PollPolicy struct {
	InitialDelay time.Duration                                        // first poll delay (default: 500ms)
	MaxDelay     time.Duration                                        // cap on poll interval (default: 10s)
	Multiplier   float64                                              // backoff multiplier (default: 1.5)
	Jitter       bool                                                 // add randomized jitter (default: true)
	MaxWait      time.Duration                                        // total wall-clock timeout (default: 10min)
	OnPoll       func(task *Task, attempt int, elapsed time.Duration) // optional progress callback
}

// DefaultPollPolicy returns a production-ready poll configuration:
// starts at 500ms, ×1.5 with jitter, capped at 10s per poll, 10min total.
func DefaultPollPolicy() *PollPolicy {
	return &PollPolicy{
		InitialDelay: 500 * time.Millisecond,
		MaxDelay:     10 * time.Second,
		Multiplier:   1.5,
		Jitter:       true,
		MaxWait:      10 * time.Minute,
	}
}

// WithPollPolicy configures task poll behavior. Pass nil to restore defaults.
func (c *Client) WithPollPolicy(p *PollPolicy) *Client {
	if p == nil {
		p = DefaultPollPolicy()
	}
	c.pollPolicy = p
	return c
}

func (c *Client) getPollPolicy() *PollPolicy {
	if c.pollPolicy != nil {
		return c.pollPolicy
	}
	return DefaultPollPolicy()
}

func pollBackoff(p *PollPolicy, attempt int) time.Duration {
	delay := float64(p.InitialDelay) * math.Pow(p.Multiplier, float64(attempt))
	if delay > float64(p.MaxDelay) {
		delay = float64(p.MaxDelay)
	}
	if p.Jitter {
		delay = delay * (0.5 + mrand.Float64()*0.5)
	}
	return time.Duration(delay)
}

// GetTask returns a task by ID.
func (c *Client) GetTask(ctx context.Context, id int64) (*Task, error) {
	data, err := c.get(ctx, fmt.Sprintf("/tasks/%d", id))
	if err != nil {
		return nil, err
	}
	return decode[Task](data)
}

// WaitForTask polls a task with exponential backoff until it reaches a
// terminal state, the context is cancelled, or MaxWait is exceeded.
func (c *Client) WaitForTask(ctx context.Context, taskID int64) (*Task, error) {
	p := c.getPollPolicy()
	start := time.Now()

	ctx, cancel := context.WithTimeout(ctx, p.MaxWait)
	defer cancel()

	for attempt := 0; ; attempt++ {
		task, err := c.GetTask(ctx, taskID)
		if err != nil {
			return nil, err
		}
		if p.OnPoll != nil {
			p.OnPoll(task, attempt, time.Since(start))
		}
		switch task.Status {
		case "completed":
			return task, nil
		case "failed":
			return task, &TaskError{TaskID: task.ID, Message: task.LastError}
		}

		delay := pollBackoff(p, attempt)
		select {
		case <-ctx.Done():
			return task, ctx.Err()
		case <-time.After(delay):
		}
	}
}

// asyncResponse is the shape of a 202 Accepted response from the server.
type asyncResponse struct {
	Status  string `json:"status"`
	TaskID  int64  `json:"task_id"`
	PollURL string `json:"poll_url"`
}

// doTaskAware makes a request that may return 200 (sync result) or 202
// (async task). If 202, it auto-polls the task with exponential backoff
// until completion and returns the task's Result field as the response body.
// Callers never see task IDs — the async machinery is invisible.
//
// The poll cycle uses the client's PollPolicy (configurable via
// WithPollPolicy), which shares the same backoff+jitter design as the
// transport's RetryPolicy. HTTP requests during polling go through the
// same connection pool and retry/hook chain as any other SDK call.
func (c *Client) doTaskAware(ctx context.Context, method, path string, body any) ([]byte, error) {
	var data []byte
	var err error

	if body != nil {
		data, err = c.post(ctx, path, body)
	} else {
		data, err = c.do(ctx, method, path, nil, "")
	}
	if err != nil {
		return nil, err
	}

	var ar asyncResponse
	if json.Unmarshal(data, &ar) == nil && ar.Status == "pending" && ar.TaskID > 0 {
		task, err := c.WaitForTask(ctx, ar.TaskID)
		if err != nil {
			return nil, err
		}
		if task.Result != nil {
			return task.Result, nil
		}
		return data, nil
	}

	return data, nil
}
