package eval

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/engine"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// Checker — функция проверки одной цели. Options уже заполнены адресом
// SOCKS-прокси, таймаутом и лимитом тела; тесты могут подменить проверку,
// сохранив продакшн-поведение через DefaultChecker.
type Checker func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult

// DefaultChecker проверяет сайт через настоящий пакет check.
func DefaultChecker(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
	return check.Check(ctx, host, port, opts)
}

const engineRetryDelay = 300 * time.Millisecond

// RealOption настраивает RealEvaluator.
type RealOption func(*realOptions)

type realOptions struct {
	jsonlPath string
	sink      ProgressSink
	checker   Checker
	launcher  engine.ProcessLauncher
}

// WithJSONL задаёт путь журнала results.jsonl (пусто — не писать).
func WithJSONL(path string) RealOption {
	return func(o *realOptions) { o.jsonlPath = path }
}

// WithProgressSink задаёт приёмник событий прогресса.
func WithProgressSink(sink ProgressSink) RealOption {
	return func(o *realOptions) { o.sink = sink }
}

// WithChecker подменяет сетевую проверку (для тестов).
func WithChecker(checker Checker) RealOption {
	return func(o *realOptions) {
		if checker != nil {
			o.checker = checker
		}
	}
}

// WithLauncher подменяет запуск процесса ciadpi (для тестов и Android).
func WithLauncher(launcher engine.ProcessLauncher) RealOption {
	return func(o *realOptions) { o.launcher = launcher }
}

// RealEvaluator оценивает стратегии на настоящих экземплярах ciadpi.
// Результаты пачки возвращаются в порядке входных стратегий независимо от
// порядка завершения горутин; агрегация внутри стратегии тоже сохраняет
// порядок целей и повторов.
type RealEvaluator struct {
	cfg           Config
	targets       []Target
	screenTargets []Target
	jsonlPath     string
	sink          ProgressSink
	checker       Checker
	launcher      engine.ProcessLauncher
	ports         *engine.PortPool

	mu       sync.Mutex
	done     int
	total    int
	writeErr error
}

// NewRealEvaluator создаёт evaluator и пул портов. cfg нормализуется
// значениями по умолчанию; порты по умолчанию фиксированные
// PortBase..PortBase+Workers-1 (DynamicPorts для Android).
func NewRealEvaluator(cfg Config, targets []Target, opts ...RealOption) (*RealEvaluator, error) {
	cfg = cfg.Normalized()
	ro := realOptions{checker: DefaultChecker}
	for _, opt := range opts {
		if opt != nil {
			opt(&ro)
		}
	}
	normTargets := make([]Target, len(targets))
	for i, t := range targets {
		normTargets[i] = normalizeTarget(t)
	}
	ports, err := engine.NewPortPool(engine.PoolOptions{
		Count:   cfg.Workers,
		Base:    cfg.PortBase,
		Dynamic: cfg.DynamicPorts,
	})
	if err != nil {
		return nil, err
	}
	return &RealEvaluator{
		cfg:           cfg,
		targets:       normTargets,
		screenTargets: pickScreen(normTargets, cfg.ScreenN),
		jsonlPath:     ro.jsonlPath,
		sink:          ro.sink,
		checker:       ro.checker,
		launcher:      ro.launcher,
		ports:         ports,
	}, nil
}

// Config возвращает нормализованную конфигурацию.
func (e *RealEvaluator) Config() Config { return e.cfg }

// Err возвращает первую ошибку записи results.jsonl, если она была.
func (e *RealEvaluator) Err() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.writeErr
}

// Close закрывает пул портов; уже выданные порты освобождаются вызывающими.
func (e *RealEvaluator) Close() {
	if e.ports != nil {
		e.ports.Close()
	}
}

// pickScreen повторяет RealEvaluator._pick_screen: round-robin по группам в
// порядке первого появления, не больше n целей.
func pickScreen(targets []Target, n int) []Target {
	if n <= 0 || len(targets) == 0 {
		return []Target{}
	}
	type groupTargets struct {
		group string
		items []Target
	}
	groups := []groupTargets{}
	index := map[string]int{}
	for _, t := range targets {
		i, ok := index[t.Group]
		if !ok {
			i = len(groups)
			index[t.Group] = i
			groups = append(groups, groupTargets{group: t.Group})
		}
		groups[i].items = append(groups[i].items, t)
	}
	out := make([]Target, 0, n)
	for i := 0; ; i++ {
		added := false
		for _, g := range groups {
			if i < len(g.items) && len(out) < n {
				out = append(out, g.items[i])
				added = true
			}
		}
		if !added || len(out) >= n {
			return out
		}
	}
}

func launchArgs(strat strategy.Strategy) []string {
	if len(strat.Raw) > 0 {
		return append([]string(nil), strat.Raw...)
	}
	return strat.Flatten()
}

// EvaluateBatch оценивает пачку стратегий: скрининг на screenTargets (1
// повтор), при screen_min успехах — полная проверка всех целей repeats раз.
// Результаты возвращаются в порядке strategies; отменённые до старта
// кандидаты отсутствуют в ответе (как None из _eval_one).
func (e *RealEvaluator) EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []Score {
	if len(strategies) == 0 {
		return []Score{}
	}
	e.mu.Lock()
	e.total += len(strategies)
	e.mu.Unlock()

	results := make([]*Score, len(strategies))
	idxCh := make(chan int)
	var wg sync.WaitGroup
	var group engine.Group
	workers := e.cfg.Workers
	if workers > len(strategies) {
		workers = len(strategies)
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range idxCh {
				if ctx.Err() != nil {
					continue
				}
				sc, ok := e.evalOne(ctx, &group, strategies[idx])
				if ok {
					cp := sc
					results[idx] = &cp
				}
			}
		}()
	}
	for i := range strategies {
		idxCh <- i
	}
	close(idxCh)
	wg.Wait()
	group.CloseAll()

	out := make([]Score, 0, len(strategies))
	for _, sc := range results {
		if sc != nil {
			out = append(out, *sc)
		}
	}
	return out
}

func (e *RealEvaluator) evalOne(ctx context.Context, group *engine.Group, strat strategy.Strategy) (Score, bool) {
	if ctx.Err() != nil {
		return Score{}, false
	}
	port, err := e.ports.Acquire(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.setWriteErr(err)
		}
		return Score{}, false
	}
	defer e.ports.Release(port)

	var sc Score
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return Score{}, false
		}
		sc, err = e.runAttempt(ctx, group, strat, port)
		if err == nil {
			e.record(sc)
			return sc, true
		}
		if ctx.Err() != nil {
			return Score{}, false
		}
		var ee *engine.EngineError
		if !errors.As(err, &ee) {
			e.setWriteErr(err)
			sc = Score{Strategy: strat, Stage: "invalid", Error: err.Error()}
		} else {
			sc = Score{Strategy: strat, Stage: "invalid", Error: ee.Error()}
		}
		if werr := sleepContext(ctx, engineRetryDelay); werr != nil {
			return Score{}, false
		}
	}
	e.record(sc)
	return sc, true
}

func (e *RealEvaluator) runAttempt(ctx context.Context, group *engine.Group, strat strategy.Strategy, port int) (Score, error) {
	eng := &engine.Engine{
		Launcher: e.launcher,
		Binary:   e.cfg.Ciadpi,
		Port:     port,
		Args:     launchArgs(strat),
	}
	if err := group.Start(ctx, eng); err != nil {
		_ = eng.Close()
		return Score{}, err
	}
	defer func() { _ = eng.Close() }()
	sc := e.runChecks(ctx, strat, port, e.screenTargets, 1, "screen")
	if sc.OK >= e.cfg.ScreenMin {
		sc = e.runChecks(ctx, strat, port, e.targets, e.cfg.Repeats, "full")
	}
	return sc, nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// EvaluateFull полностью проверяет одну стратегию на всех целях без
// скрининга (сверка регрессий). stage по умолчанию "verify"; поиск передаёт
// "full". При EngineError возвращает invalid без повторов (как Python).
func (e *RealEvaluator) EvaluateFull(ctx context.Context, strat strategy.Strategy, stage string) Score {
	if stage == "" {
		stage = "verify"
	}
	e.mu.Lock()
	e.total++
	e.mu.Unlock()

	var sc Score
	port, err := e.ports.Acquire(ctx)
	if err != nil {
		sc = Score{Strategy: strat, Stage: "invalid", Error: err.Error()}
		e.record(sc)
		return sc
	}
	defer e.ports.Release(port)

	var group engine.Group
	eng := &engine.Engine{
		Launcher: e.launcher,
		Binary:   e.cfg.Ciadpi,
		Port:     port,
		Args:     launchArgs(strat),
	}
	if err := group.Start(ctx, eng); err != nil {
		_ = eng.Close()
		sc = Score{Strategy: strat, Stage: "invalid", Error: err.Error()}
	} else {
		sc = e.runChecks(ctx, strat, port, e.targets, e.cfg.Repeats, stage)
		_ = eng.Close()
	}
	group.CloseAll()
	e.record(sc)
	return sc
}

// runChecks повторяет RealEvaluator._run: jobs = targets × repeats в порядке
// цель-внешняя/повтор-внутренний; проверки идут в пуле site_concurrency, но
// результаты раскладываются по индексам, поэтому агрегация детерминирована.
func (e *RealEvaluator) runChecks(ctx context.Context, strat strategy.Strategy, port int, targets []Target, repeats int, stage string) Score {
	jobs := make([]Target, 0, len(targets)*repeats)
	for _, t := range targets {
		for r := 0; r < repeats; r++ {
			jobs = append(jobs, t)
		}
	}
	if len(jobs) == 0 {
		return Aggregate(strat, stage, nil)
	}
	results := make([]check.CheckResult, len(jobs))
	idxCh := make(chan int)
	workers := e.cfg.SiteConcurrency
	if workers > len(jobs) {
		workers = len(jobs)
	}
	opts := check.Options{
		Proxy:     localAddr(port),
		Timeout:   timeoutDuration(e.cfg.Timeout),
		BodyLimit: e.cfg.BodyLimit,
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range idxCh {
				t := jobs[idx]
				if ctx.Err() != nil {
					results[idx] = check.CheckResult{
						OK:     false,
						Reason: check.ReasonAborted,
						Stage:  check.StageConnect,
					}
					continue
				}
				results[idx] = e.checker(ctx, t.Host, t.Port, opts)
			}
		}()
	}
	for i := range jobs {
		idxCh <- i
	}
	close(idxCh)
	wg.Wait()

	rows := make([]Result, len(jobs))
	for i, t := range jobs {
		rows[i] = Result{Target: t, Check: results[i]}
	}
	return Aggregate(strat, stage, rows)
}

// record пишет строку прогресса в sink и JSONL под мьютексом. Формат строки
// совпадает с RealEvaluator._record Python: [done/total] note<28 ...
func (e *RealEvaluator) record(sc Score) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.done++
	var note string
	switch sc.Stage {
	case "invalid":
		note = "invalid: " + sc.Error
	case "screen":
		note = "отсев"
	default:
		med := "-"
		if sc.MedianMs != nil {
			med = fmt.Sprintf("%.0fms", *sc.MedianMs)
		}
		note = fmt.Sprintf("%d/%d (%.0f%%) %s", sc.OK, sc.Total, sc.Coverage()*100, med)
	}
	line := fmt.Sprintf("[%d/%d] %-28s %s", e.done, e.total, note, strategy.Fmt(sc.Strategy))
	scCopy := sc
	emit(e.sink, ProgressEvent{
		Kind:   EventProgress,
		Stage:  sc.Stage,
		Done:   e.done,
		Total:  e.total,
		Note:   note,
		Line:   line,
		Score:  &scCopy,
		Result: sc.Strategy,
	})
	if e.jsonlPath != "" {
		if err := appendScoreJSONL(e.jsonlPath, sc); err != nil {
			if e.writeErr == nil {
				e.writeErr = err
			}
		}
	}
}

func (e *RealEvaluator) setWriteErr(err error) {
	if err == nil {
		return
	}
	e.mu.Lock()
	if e.writeErr == nil {
		e.writeErr = err
	}
	e.mu.Unlock()
}
