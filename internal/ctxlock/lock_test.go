package ctxlock

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLockWaitCanBeCancelled(t *testing.T) {
	lock := New()
	if err := lock.Lock(context.Background()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := lock.Lock(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待锁时的错误 = %v，期望 DeadlineExceeded", err)
	}

	lock.Unlock()
	if err := lock.Lock(context.Background()); err != nil {
		t.Fatalf("取消的等待者影响了后续加锁: %v", err)
	}
	lock.Unlock()
}
