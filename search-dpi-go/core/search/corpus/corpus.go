// Package corpus реализует корпусный поиск стратегий (strategy_lang.corpus_search):
// этапы A–E поверх Searcher.
package corpus

import (
	"context"
	"fmt"
	"math/rand"
	"sort"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/gen"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// SearcherLike — минимальный интерфейс, нужный корпусному поиску. В Python
// corpus_search использует «утиную типизацию» (scores, used, cfg.max_candidates,
// log, ranked(), _eval); в Go те же возможности выражены методами, чтобы
// подменять Searcher заглушкой в тестах.
type SearcherLike interface {
	// MaxCandidates — потолок поиска (cfg.max_candidates в Python).
	MaxCandidates() int
	// Used — сколько кандидатов уже израсходовано.
	Used() int
	// Score возвращает оценку стратегии, если она уже есть.
	Score(strategy.Strategy) (eval.Score, bool)
	// Eval оценивает пачку кандидатов (Searcher.Eval / _eval).
	Eval(ctx context.Context, cands []strategy.Strategy, validate bool) []eval.Score
	// Ranked возвращает полностью прошедшие стратегии с ok > 0, лучшие первыми.
	Ranked() []eval.Score
	// LogLine пишет строку этапа (log в Python).
	LogLine(msg string)
}

// Options — параметры corpus_search. Значения берутся буквально: ноль
// означает ноль (например, PreSimplifyRounds=0 отключает упрощение до
// эволюции). Для умолчаний Python используйте DefaultOptions().
type Options struct {
	Seed              int64
	Budget            int
	Generations       int
	Pop               int
	Children          int
	Patience          int
	SimplifyRounds    int
	PreSimplifyRounds int
	PolishRounds      int
	PolishLimit       int
	Tol               float64
	// Log — приёмник строк этапов; nil означает sr.LogLine (как log = log or sr.log).
	Log func(string)
}

// DefaultOptions возвращает параметры corpus_search по умолчанию из Python.
func DefaultOptions() Options {
	return Options{
		Seed:              0,
		Budget:            300,
		Generations:       10,
		Pop:               6,
		Children:          24,
		Patience:          3,
		SimplifyRounds:    4,
		PreSimplifyRounds: 2,
		PolishRounds:      3,
		PolishLimit:       60,
		Tol:               0.0,
	}
}

func (o Options) logf(sr SearcherLike, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if o.Log != nil {
		o.Log(msg)
		return
	}
	sr.LogLine(msg)
}

func cancelled(ctx context.Context) bool {
	return ctx != nil && ctx.Err() != nil
}

func optsKey(opts []strategy.Option) string {
	return strategy.Strategy{Options: opts}.Key()
}

func isPosOp(name string) bool {
	for _, p := range gen.PosOps {
		if p == name {
			return true
		}
	}
	return false
}

func copyGroup(g strategy.Group) strategy.Group {
	return strategy.Group{
		Trigger: g.Trigger,
		Opts:    append([]strategy.Option(nil), g.Opts...),
	}
}

func groupStrategy(g strategy.Group) strategy.Strategy {
	return strategy.Strategy{Options: append([]strategy.Option(nil), g.Opts...)}
}

// poolGroups повторяет pool_groups: уникальные группы корпуса, а затем
// лучших найденных стратегий, в которых есть позиционный приём.
func poolGroups(sr SearcherLike, corpusStrategies []strategy.Strategy) []strategy.Group {
	out := []strategy.Group{}
	seen := map[string]bool{}
	addFrom := func(s strategy.Strategy) {
		for _, g := range strategy.SplitGroups(s) {
			hasPos := false
			for _, o := range g.Opts {
				if isPosOp(o.Name) {
					hasPos = true
					break
				}
			}
			if !hasPos {
				continue
			}
			key := optsKey(g.Opts)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, copyGroup(g))
		}
	}
	for _, s := range corpusStrategies {
		addFrom(s)
	}
	ranked := sr.Ranked()
	if len(ranked) > 3 {
		ranked = ranked[:3]
	}
	for _, sc := range ranked {
		addFrom(sc.Strategy)
	}
	return out
}

// rankedBricks сортирует группы: сначала рабочие по одиночке (по Score.Key),
// затем нерабочие по частоте в корпусе; при равенстве сохраняет порядок.
func rankedBricks(sr SearcherLike, corpusStrategies []strategy.Strategy, freq map[string]int) []strategy.Group {
	bricks := poolGroups(sr, corpusStrategies)
	type entry struct {
		g     strategy.Group
		class int
		key   eval.Key
		freq  int
	}
	entries := make([]entry, 0, len(bricks))
	for _, g := range bricks {
		e := entry{g: g}
		sc, ok := sr.Score(groupStrategy(g))
		if ok && sc.Stage == "full" && sc.OK > 0 {
			e.class = 0
			e.key = sc.Key()
		} else {
			e.class = 1
			e.freq = freq[optsKey(g.Opts)]
		}
		entries = append(entries, e)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.class != b.class {
			return a.class < b.class
		}
		if a.class == 0 {
			return a.key.Less(b.key)
		}
		return a.freq > b.freq
	})
	out := make([]strategy.Group, len(entries))
	for i, e := range entries {
		out[i] = e.g
	}
	return out
}

// CorpusSearch повторяет strategy_lang.corpus_search: этапы A (корпус целиком
// с вариантами -T 1), B (группы по отдельности), C (лестницы), D0 (упрощение
// лидера), D (эволюция), доводка чисел, E (упрощение двух лучших). Бюджет
// жёсткий: всего оценивается не больше min(MaxCandidates, Used+Budget).
// Отмена ctx проверяется между этапами и итерациями (добавление Go; в Python
// отмены нет).
func CorpusSearch(ctx context.Context, sr SearcherLike, corpusStrategies []strategy.Strategy, opts Options) []eval.Score {
	if ctx == nil {
		ctx = context.Background()
	}
	if cancelled(ctx) {
		return sr.Ranked()
	}
	rng := rand.New(rand.NewSource(opts.Seed))
	vocab := gen.NewVocab(corpusStrategies)
	stopAt := sr.MaxCandidates()
	if limit := sr.Used() + opts.Budget; limit < stopAt {
		stopAt = limit
	}

	ev := func(cands []strategy.Strategy) []eval.Score {
		fresh := make([]strategy.Strategy, 0, len(cands))
		seen := make(map[string]bool, len(cands))
		for _, c := range cands {
			cleaned := strategy.Clean(c)
			if cleaned == nil {
				continue
			}
			if _, exists := sr.Score(*cleaned); exists {
				continue
			}
			key := cleaned.Key()
			if seen[key] {
				continue
			}
			if strategy.WhyInvalid(*cleaned) != "" {
				continue
			}
			seen[key] = true
			fresh = append(fresh, *cleaned)
		}
		remaining := stopAt - sr.Used()
		if remaining < 0 {
			remaining = 0
		}
		if len(fresh) > remaining {
			fresh = fresh[:remaining]
		}
		if len(fresh) == 0 {
			return []eval.Score{}
		}
		return sr.Eval(ctx, fresh, false)
	}

	// A. Корпус целиком. Вариант с -T 1: без него триггер t не срабатывает, а
	// в приложении таймаут обычно задан отдельно.
	full := []strategy.Strategy{}
	for _, s := range corpusStrategies {
		full = append(full, s)
		t := strategy.AddTimeout(s, "1")
		if !t.Equal(s) {
			full = append(full, t)
		}
	}
	opts.logf(sr, "Корпус A: %d готовых стратегий целиком (с вариантами -T 1)", len(full))
	ev(full)
	if cancelled(ctx) {
		return sr.Ranked()
	}

	// B. Кирпичики: каждая группа корпуса (и групп лучших найденных) отдельно.
	freq := map[string]int{}
	for _, s := range corpusStrategies {
		for _, g := range strategy.SplitGroups(s) {
			freq[optsKey(g.Opts)]++
		}
	}

	bricks := poolGroups(sr, corpusStrategies)
	opts.logf(sr, "Корпус B: %d уникальных групп по отдельности", len(bricks))
	brickStrategies := make([]strategy.Strategy, 0, len(bricks))
	for _, g := range bricks {
		brickStrategies = append(brickStrategies, groupStrategy(g))
	}
	ev(brickStrategies)
	if cancelled(ctx) {
		return sr.Ranked()
	}

	// C. Лестницы из лучших кирпичей.
	lad := gen.Ladders(rankedBricks(sr, corpusStrategies, freq), vocab, 24)
	opts.logf(sr, "Корпус C: %d лестниц из лучших групп", len(lad))
	ev(lad)
	if cancelled(ctx) {
		return sr.Ranked()
	}

	// Убираем по одному параметру/группе, пока качество не падает (с допуском tol).
	shrink := func(rank, rounds int) {
		top := sr.Ranked()
		if len(top) <= rank || rounds <= 0 {
			return
		}
		start := top[rank]
		cur := top[rank]
		for r := 0; r < rounds; r++ {
			if cancelled(ctx) {
				return
			}
			cands := gen.SimplifyCandidates(cur.Strategy)
			ev(cands)
			okScores := []eval.Score{}
			for _, c := range cands {
				sc, exists := sr.Score(c)
				if !exists || sc.Stage != "full" {
					continue
				}
				if sc.MajorityServices() < cur.MajorityServices() {
					continue
				}
				if eval.RoundTo(sc.Coverage(), 6) < eval.RoundTo(cur.Coverage()-opts.Tol, 6) {
					continue
				}
				okScores = append(okScores, sc)
			}
			if len(okScores) == 0 {
				break
			}
			best := okScores[0]
			for _, cand := range okScores[1:] {
				if len(cand.Strategy.Options) < len(best.Strategy.Options) ||
					(len(cand.Strategy.Options) == len(best.Strategy.Options) && cand.Key().Less(best.Key())) {
					best = cand
				}
			}
			cur = best
		}
		opts.logf(sr, "Упрощение #%d: %d -> %d параметров", rank+1,
			len(start.Strategy.Options), len(cur.Strategy.Options))
	}

	// D0. Сначала сжимаем лучшего (затем эволюция и доводка): у короткого
	// родителя мутация чаще попадает в нужный параметр.
	shrink(0, opts.PreSimplifyRounds)
	if cancelled(ctx) {
		return sr.Ranked()
	}

	// D. Эволюция: мутации и скрещивание лучших; корпус остаётся источником групп.
	stale := 0
	for genNo := 1; genNo <= opts.Generations; genNo++ {
		if cancelled(ctx) {
			return sr.Ranked()
		}
		top := sr.Ranked()
		parents := []strategy.Strategy{}
		for i := 0; i < len(top) && i < opts.Pop; i++ {
			parents = append(parents, top[i].Strategy)
		}
		if len(parents) == 0 {
			for i := 0; i < len(corpusStrategies) && i < opts.Pop; i++ {
				parents = append(parents, corpusStrategies[i])
			}
		}
		if len(parents) == 0 || stopAt-sr.Used() <= 0 {
			break
		}
		kids := []strategy.Strategy{}
		for i := 0; i < opts.Children*3; i++ {
			if len(kids) >= opts.Children {
				break
			}
			p := parents[rng.Intn(len(parents))]
			r := rng.Float64()
			switch {
			case r < 0.1:
				kids = append(kids, gen.RandomStrategy(vocab, rng))
			case r < 0.35 && len(parents) > 1:
				b := parents[rng.Intn(len(parents))]
				kids = append(kids, gen.Crossover(p, b, rng, vocab))
			default:
				kids = append(kids, gen.Mutate(p, rng, vocab, nil))
			}
		}
		hasBefore := len(top) > 0
		before := eval.Key{}
		if hasBefore {
			before = top[0].Key()
		}
		opts.logf(sr, "Корпус D.%d: %d потомков", genNo, len(kids))
		if len(ev(kids)) == 0 {
			break
		}
		if cancelled(ctx) {
			return sr.Ranked()
		}
		newTop := sr.Ranked()
		improved := len(newTop) > 0 && (!hasBefore || newTop[0].Key().Less(before))
		if improved {
			stale = 0
		} else {
			stale++
		}
		if stale >= opts.Patience {
			break
		}
	}

	// Доводка чисел у лучшего: систематический перебор соседей, пока ключ улучшается.
	for rnd := 1; rnd <= opts.PolishRounds; rnd++ {
		if cancelled(ctx) {
			return sr.Ranked()
		}
		top := sr.Ranked()
		if len(top) == 0 || stopAt-sr.Used() <= 0 {
			break
		}
		cands := gen.Neighbors(top[0].Strategy, rng, opts.PolishLimit)
		opts.logf(sr, "Доводка %d: %d соседей лучшего", rnd, len(cands))
		if len(ev(cands)) == 0 {
			break
		}
		newTop := sr.Ranked()
		if len(newTop) == 0 || !newTop[0].Key().Less(top[0].Key()) {
			break
		}
	}

	// E. Финальное упрощение двух лучших.
	for rank := 0; rank < 2; rank++ {
		if cancelled(ctx) {
			return sr.Ranked()
		}
		shrink(rank, opts.SimplifyRounds)
	}
	return sr.Ranked()
}
