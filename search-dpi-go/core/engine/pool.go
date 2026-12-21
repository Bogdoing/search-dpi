package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
)

// ErrPoolClosed возвращается Acquire после Close пула.
var ErrPoolClosed = errors.New("engine: пул портов закрыт")

// PoolOptions задаёт режим пула портов.
type PoolOptions struct {
	// Count — число одновременно выдаваемых портов (обычно workers).
	Count int
	// Base — первый порт фиксированного диапазона Base..Base+Count-1.
	// Используется на ПК для совместимости с port_base из Config.
	Base int
	// Dynamic включает выбор свободных портов через net.Listen("127.0.0.1:0")
	// и закрытие слушателя перед выдачей (для Android, чтобы не конфликтовать
	// с другими приложениями и самим ByeByeDPI).
	Dynamic bool
}

// PortPool раздаёт порты воркерам. Фиксированный режим повторяет
// queue.Queue из Python (FIFO), динамический — берёт свободный эфемерный порт
// на каждый Acquire. Одновременно выдаётся не больше Count портов.
type PortPool struct {
	dynamic bool
	free    chan int
	tokens  chan struct{}
	closed  chan struct{}

	closeOnce sync.Once
	mu        sync.Mutex
	reserved  []int
}

// NewPortPool создаёт пул портов.
func NewPortPool(opts PoolOptions) (*PortPool, error) {
	if opts.Count <= 0 {
		return nil, fmt.Errorf("engine: число портов пула должно быть > 0, получено %d", opts.Count)
	}
	if !opts.Dynamic {
		if opts.Base <= 0 || opts.Count > 65536-opts.Base {
			return nil, fmt.Errorf("engine: недопустимый диапазон портов: %d..%d", opts.Base, opts.Base+opts.Count-1)
		}
	}
	p := &PortPool{
		dynamic: opts.Dynamic,
		tokens:  make(chan struct{}, opts.Count),
		closed:  make(chan struct{}),
	}
	for i := 0; i < opts.Count; i++ {
		p.tokens <- struct{}{}
	}
	if !opts.Dynamic {
		p.free = make(chan int, opts.Count)
		for i := 0; i < opts.Count; i++ {
			p.free <- opts.Base + i
		}
	}
	return p, nil
}

// Acquire берёт порт из пула; ждёт освобождения или отмены ctx.
func (p *PortPool) Acquire(ctx context.Context) (int, error) {
	select {
	case <-p.closed:
		return 0, ErrPoolClosed
	default:
	}
	select {
	case <-p.closed:
		return 0, ErrPoolClosed
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-p.tokens:
	}
	select {
	case <-p.closed:
		p.tokens <- struct{}{}
		return 0, ErrPoolClosed
	default:
	}
	if p.dynamic {
		port, err := p.allocDynamic()
		if err != nil {
			p.tokens <- struct{}{}
			return 0, err
		}
		return port, nil
	}
	return <-p.free, nil
}

// Release возвращает порт в пул.
func (p *PortPool) Release(port int) {
	if p.dynamic {
		p.mu.Lock()
		for i, v := range p.reserved {
			if v == port {
				p.reserved = append(p.reserved[:i], p.reserved[i+1:]...)
				break
			}
		}
		p.mu.Unlock()
		p.tokens <- struct{}{}
		return
	}
	p.free <- port
	p.tokens <- struct{}{}
}

// Close запрещает новые Acquire. Уже выданные порты можно вернуть через Release.
func (p *PortPool) Close() {
	p.closeOnce.Do(func() { close(p.closed) })
}

func (p *PortPool) allocDynamic() (int, error) {
	for {
		port, err := FreePort()
		if err != nil {
			return 0, err
		}
		p.mu.Lock()
		seen := false
		for _, v := range p.reserved {
			if v == port {
				seen = true
				break
			}
		}
		if !seen {
			p.reserved = append(p.reserved, port)
		}
		p.mu.Unlock()
		if !seen {
			return port, nil
		}
	}
}

// FreePort находит свободный локальный TCP-порт и сразу освобождает его.
func FreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return 0, fmt.Errorf("engine: неожиданный адрес слушателя %v", ln.Addr())
	}
	port := addr.Port
	if err := ln.Close(); err != nil {
		return 0, err
	}
	return port, nil
}
