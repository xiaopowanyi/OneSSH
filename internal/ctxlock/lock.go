// Package ctxlock provides a small context-aware mutex for operations that may
// wait behind network work.
package ctxlock

import "context"

// Mutex serializes access while allowing queued callers to stop waiting when
// their context is canceled. Construct it with New; its zero value is invalid.
type Mutex struct {
	token chan struct{}
}

func New() *Mutex {
	return &Mutex{token: make(chan struct{}, 1)}
}

func (m *Mutex) Lock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case m.token <- struct{}{}:
		// If cancellation and acquisition were ready together, prefer returning
		// the context error and leave the lock available to another caller.
		if err := ctx.Err(); err != nil {
			<-m.token
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Mutex) Unlock() {
	<-m.token
}
