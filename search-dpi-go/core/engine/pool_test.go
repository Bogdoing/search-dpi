package engine

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestNewPortPoolValidation(t *testing.T) {
	for _, opts := range []PoolOptions{
		{Count: 0, Base: 21080},
		{Count: -1, Base: 21080},
		{Count: 1, Base: 0},
		{Count: 2, Base: 65535},
	} {
		if _, err := NewPortPool(opts); err == nil {
			t.Fatalf("NewPortPool(%+v): ожидалась ошибка", opts)
		}
	}
	p, err := NewPortPool(PoolOptions{Count: 1, Dynamic: true})
	if err != nil {
		t.Fatalf("динамический пул: %v", err)
	}
	p.Close()
}

func TestPortPoolFixedFIFO(t *testing.T) {
	ctx := context.Background()
	p, err := NewPortPool(PoolOptions{Base: 21080, Count: 2})
	if err != nil {
		t.Fatalf("NewPortPool: %v", err)
	}
	p1, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	p2, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	if p1 != 21080 || p2 != 21081 {
		t.Fatalf("порядок портов: %d, %d", p1, p2)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := p.Acquire(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire при исчерпании: %v", err)
	}
	p.Release(p1)
	p3, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire после Release: %v", err)
	}
	if p3 != 21080 {
		t.Fatalf("ожидался освобождённый порт 21080, получен %d", p3)
	}
	p.Release(p2)
	p.Release(p3)
	p.Close()
	if _, err := p.Acquire(ctx); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("Acquire после Close: %v", err)
	}
}

func TestPortPoolDynamic(t *testing.T) {
	ctx := context.Background()
	p, err := NewPortPool(PoolOptions{Count: 2, Dynamic: true})
	if err != nil {
		t.Fatalf("NewPortPool: %v", err)
	}
	p1, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	p2, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	if p1 <= 0 || p1 > 65535 || p2 <= 0 || p2 > 65535 {
		t.Fatalf("недопустимые порты: %d, %d", p1, p2)
	}
	if p1 == p2 {
		t.Fatalf("пул выдал одинаковый порт %d", p1)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := p.Acquire(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire сверх Count: %v", err)
	}
	p.Release(p1)
	p3, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire после Release: %v", err)
	}
	if p3 == p2 {
		t.Fatalf("повторно выдан занятый порт %d", p2)
	}
	p.Release(p2)
	p.Release(p3)
	p.Close()
	if _, err := p.Acquire(ctx); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("Acquire после Close: %v", err)
	}
}

func TestPortPoolCloseUnblocksAcquire(t *testing.T) {
	p, err := NewPortPool(PoolOptions{Base: 21080, Count: 1})
	if err != nil {
		t.Fatalf("NewPortPool: %v", err)
	}
	port, err := p.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := p.Acquire(context.Background())
		result <- err
	}()
	time.Sleep(30 * time.Millisecond)
	p.Close()
	select {
	case err := <-result:
		if !errors.Is(err, ErrPoolClosed) {
			t.Fatalf("ожидалась ErrPoolClosed, получено %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Acquire не проснулся после Close")
	}
	// Порт можно вернуть и после Close.
	p.Release(port)
}
