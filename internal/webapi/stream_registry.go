package webapi

import (
	"context"
	"sync"
)

// HTTP 停机会等待 SSE 自行结束，也不会接管已升级的 WebSocket。两者都需要主动取消。
type streamRegistry struct {
	mu           sync.Mutex
	active       map[uint64]context.CancelFunc
	nextID       uint64
	shuttingDown bool
	changed      chan struct{}
}

func (r *streamRegistry) register(cancel context.CancelFunc) (uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.shuttingDown {
		return 0, false
	}
	if r.active == nil {
		r.active = make(map[uint64]context.CancelFunc)
	}
	if r.changed == nil {
		r.changed = make(chan struct{})
	}
	r.nextID++
	r.active[r.nextID] = cancel
	return r.nextID, true
}

func (r *streamRegistry) remove(id uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.active[id]; !ok {
		return
	}
	delete(r.active, id)
	close(r.changed)
	r.changed = make(chan struct{})
}

// ShutdownStreams 停止接收新连接，取消并等待终端和活动事件流退出。
func (a *API) ShutdownStreams(ctx context.Context) error {
	r := &a.streams
	r.mu.Lock()
	r.shuttingDown = true
	if r.changed == nil {
		r.changed = make(chan struct{})
	}
	cancels := make([]context.CancelFunc, 0, len(r.active))
	for _, cancel := range r.active {
		cancels = append(cancels, cancel)
	}
	r.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	for {
		r.mu.Lock()
		if len(r.active) == 0 {
			r.mu.Unlock()
			return nil
		}
		changed := r.changed
		r.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
