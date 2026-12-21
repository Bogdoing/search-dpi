package engine

import (
	"context"
	"errors"
	"sync"
)

// ErrGroupClosed — попытка запустить движок в уже закрытой группе.
var ErrGroupClosed = errors.New("engine: группа движков закрыта")

// Group учитывает запущенные движки, чтобы при отмене или панике завершить
// все сразу (defer group.CloseAll()).
type Group struct {
	mu      sync.Mutex
	closed  bool
	engines []*Engine
}

// Start запускает движок и добавляет его в группу. Если группа уже закрыта,
// запущенный движок сразу останавливается.
func (g *Group) Start(ctx context.Context, e *Engine) error {
	if err := e.Start(ctx); err != nil {
		return err
	}
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		_ = e.Close()
		return ErrGroupClosed
	}
	g.engines = append(g.engines, e)
	g.mu.Unlock()
	return nil
}

// CloseAll завершает все движки группы (параллельно, чтобы ожидание Kill не
// суммировалось) и запрещает новые запуски. Повторный вызов безопасен.
func (g *Group) CloseAll() {
	g.mu.Lock()
	g.closed = true
	engines := g.engines
	g.engines = nil
	g.mu.Unlock()
	var wg sync.WaitGroup
	for _, e := range engines {
		wg.Add(1)
		go func(e *Engine) {
			defer wg.Done()
			_ = e.Close()
		}(e)
	}
	wg.Wait()
}
