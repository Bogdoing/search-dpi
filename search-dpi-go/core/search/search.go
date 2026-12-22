// Package search реализует подбор стратегий ByeDPI: этапы генерации,
// дедупликация, бюджет, ранжирование и события прогресса. Сетевой оценки
// здесь нет — она приходит через интерфейс Evaluator (dpi_tuner.Searcher).
package search

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/gen"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// AutoLayerLimit — максимум двухслойных кандидатов за один вызов AutoLayers
// (dpi_tuner.Searcher.auto_layers(limit=16)).
const AutoLayerLimit = 16

// Evaluator оценивает пачку стратегий. Результаты должны быть в порядке
// входных стратегий; при отмене часть кандидатов может отсутствовать.
type Evaluator interface {
	EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []eval.Score
}

// FullEvaluator — необязательная возможность полностью проверить одну
// стратегию без скрининга (RealEvaluator.EvaluateFull).
type FullEvaluator interface {
	EvaluateFull(ctx context.Context, strat strategy.Strategy, stage string) eval.Score
}

// SearcherOption настраивает Searcher.
type SearcherOption func(*Searcher)

// WithLog задаёт приёмник текстовых строк этапов (может быть nil).
func WithLog(log func(string)) SearcherOption {
	return func(s *Searcher) { s.Log = log }
}

// WithProgressSink задаёт приёмник структурных событий этапов и лучшего
// результата. События оценок кандидатов приходят от RealEvaluator.
func WithProgressSink(sink eval.ProgressSink) SearcherOption {
	return func(s *Searcher) { s.Sink = sink }
}

// WithSeed задаёт ранее оценённые результаты (--resume). Повторные ключи
// обновляются на месте первого появления, как dict в Python.
func WithSeed(seed []eval.Score) SearcherOption {
	return func(s *Searcher) {
		for _, sc := range seed {
			key := sc.Strategy.Key()
			if i, ok := s.index[key]; ok {
				s.scores[i] = sc
			} else {
				s.index[key] = len(s.scores)
				s.scores = append(s.scores, sc)
			}
		}
	}
}

// Searcher — состояние поиска (dpi_tuner.Searcher). Порядок scores — порядок
// вставки (ADR-5), ключ словаря — Strategy.Key() (ADR-4).
type Searcher struct {
	Ev   Evaluator
	Cfg  eval.Config
	Log  func(string)
	Sink eval.ProgressSink

	scores []eval.Score
	index  map[string]int
	used   int

	deadline time.Time
	now      func() time.Time
}

// NewSearcher создаёт поиск с нормализованной конфигурацией.
func NewSearcher(ev Evaluator, cfg eval.Config, opts ...SearcherOption) *Searcher {
	s := &Searcher{
		Ev:    ev,
		Cfg:   cfg.Normalized(),
		index: map[string]int{},
		now:   time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Used — сколько кандидатов израсходовано из max_candidates.
func (s *Searcher) Used() int { return s.used }

// MaxCandidates — потолок числа кандидатов (cfg.max_candidates в Python).
func (s *Searcher) MaxCandidates() int { return s.Cfg.MaxCandidates }

// Len — число известных результатов (включая seed).
func (s *Searcher) Len() int { return len(s.scores) }

// LogLine пишет строку этапа через Log и ProgressSink (для корпусного поиска
// и других клиентов, которым нужен sr.log из Python).
func (s *Searcher) LogLine(msg string) { s.stageLog(msg) }

// Scores возвращает результаты в порядке вставки (копия среза).
func (s *Searcher) Scores() []eval.Score {
	return append([]eval.Score(nil), s.scores...)
}

// Score находит результат по ключу стратегии.
func (s *Searcher) Score(strat strategy.Strategy) (eval.Score, bool) {
	if i, ok := s.index[strat.Key()]; ok {
		return s.scores[i], true
	}
	return eval.Score{}, false
}

func (s *Searcher) bestFull() (eval.Score, bool) {
	var best eval.Score
	found := false
	for _, sc := range s.scores {
		if sc.Stage != "full" || sc.OK <= 0 {
			continue
		}
		if !found || sc.Key().Less(best.Key()) {
			best = sc
			found = true
		}
	}
	return best, found
}

func scoreNote(sc eval.Score) string {
	med := "-"
	if sc.MedianMs != nil {
		med = fmt.Sprintf("%.0fms", *sc.MedianMs)
	}
	return fmt.Sprintf("%d/%d (%.0f%%) %s", sc.OK, sc.Total, sc.Coverage()*100, med)
}

func (s *Searcher) emitBest(sc eval.Score) {
	if s.Sink == nil {
		return
	}
	cp := sc
	s.Sink.Emit(eval.ProgressEvent{
		Kind:   eval.EventBest,
		Stage:  sc.Stage,
		Note:   scoreNote(sc),
		Line:   strategy.Fmt(sc.Strategy),
		Score:  &cp,
		Best:   &cp,
		Result: sc.Strategy,
	})
}

func (s *Searcher) put(sc eval.Score) {
	prev, hadPrev := s.bestFull()
	key := sc.Strategy.Key()
	if i, ok := s.index[key]; ok {
		s.scores[i] = sc
	} else {
		s.index[key] = len(s.scores)
		s.scores = append(s.scores, sc)
	}
	if sc.Stage != "full" || sc.OK <= 0 {
		return
	}
	now, hasNow := s.bestFull()
	if hasNow && (!hadPrev || now.Key().Less(prev.Key())) {
		s.emitBest(now)
	}
}

func (s *Searcher) stopped(ctx context.Context) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	if !s.deadline.IsZero() && !s.now().Before(s.deadline) {
		return true
	}
	return false
}

func (s *Searcher) stageLog(msg string) {
	if s.Log != nil {
		s.Log(msg)
	}
	if s.Sink != nil {
		s.Sink.Emit(eval.ProgressEvent{Kind: eval.EventStage, Stage: msg, Line: msg})
	}
}

// Eval повторяет Searcher._eval: дедупликация по Strategy.Key(), проверка
// ValidStrict при validate=true, обрезка по остатку max_candidates и оценка
// одной пачкой. Возвращает новые результаты в порядке кандидатов.
func (s *Searcher) Eval(ctx context.Context, cands []strategy.Strategy, validate bool) []eval.Score {
	if len(cands) == 0 || s.stopped(ctx) {
		return []eval.Score{}
	}
	seen := map[string]bool{}
	fresh := make([]strategy.Strategy, 0, len(cands))
	for _, c := range cands {
		key := c.Key()
		if _, exists := s.index[key]; exists || seen[key] {
			continue
		}
		if validate && !strategy.ValidStrict(c) {
			continue
		}
		seen[key] = true
		fresh = append(fresh, c)
	}
	remaining := s.Cfg.MaxCandidates - s.used
	if remaining <= 0 {
		return []eval.Score{}
	}
	if len(fresh) > remaining {
		fresh = fresh[:remaining]
	}
	if len(fresh) == 0 {
		return []eval.Score{}
	}
	s.used += len(fresh)
	res := s.Ev.EvaluateBatch(ctx, fresh)
	for _, sc := range res {
		s.put(sc)
	}
	return res
}

// EvalFull повторяет Searcher._eval_full: если Evaluator умеет EvaluateFull,
// проверяет стратегию полностью, иначе вызывает EvaluateBatch.
func (s *Searcher) EvalFull(ctx context.Context, strat strategy.Strategy) eval.Score {
	if fe, ok := s.Ev.(FullEvaluator); ok {
		return fe.EvaluateFull(ctx, strat, "full")
	}
	res := s.Ev.EvaluateBatch(ctx, []strategy.Strategy{strat})
	if len(res) > 0 {
		return res[0]
	}
	return eval.Score{Strategy: strat, Stage: "screen", OK: 0, Total: 0}
}

// EvalKnown повторяет Searcher.eval_known: готовые конфигурации до поиска
// проверяются полностью, без скрининга, с учётом бюджета и дедупликации.
func (s *Searcher) EvalKnown(ctx context.Context, cands []strategy.Strategy) []eval.Score {
	out := []eval.Score{}
	for _, c := range cands {
		if _, exists := s.index[c.Key()]; exists || s.used >= s.Cfg.MaxCandidates {
			continue
		}
		if s.stopped(ctx) {
			break
		}
		s.used++
		sc := s.EvalFull(ctx, c)
		s.put(sc)
		out = append(out, sc)
	}
	return out
}

// Ranked возвращает полностью прошедшие стратегии с ok>0 по ключу Score.Key
// (меньше = лучше), стабильно сохраняя порядок вставки при равенстве.
func (s *Searcher) Ranked() []eval.Score {
	out := make([]eval.Score, 0, len(s.scores))
	for _, sc := range s.scores {
		if sc.Stage == "full" && sc.OK > 0 {
			out = append(out, sc)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Key().Less(out[j].Key())
	})
	return out
}

func cloneStrategy(s strategy.Strategy) strategy.Strategy {
	return s.Clone()
}

func strategiesEqual(a, b strategy.Strategy) bool {
	return a.Equal(b)
}

func containsStrategy(list []strategy.Strategy, item strategy.Strategy) bool {
	for _, existing := range list {
		if strategiesEqual(existing, item) {
			return true
		}
	}
	return false
}

func appendUniqueStrategy(list []strategy.Strategy, item strategy.Strategy) []strategy.Strategy {
	if containsStrategy(list, item) {
		return list
	}
	return append(list, item)
}

func containsAllOptions(have, need []strategy.Option) bool {
	for _, want := range need {
		found := false
		for _, o := range have {
			if o.Equal(want) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// isSingleGroup — адаптация len(strategy)==1 Python к раздельной модели ADR-1.
// Слитная опция Python ("--fake","-1","--ttl","8") или
// ("--fake","-1","--md5sig") в Go хранится как --fake плюс модификатор,
// поэтому такой набор из двух параметров считается одной базовой группой.
func isSingleGroup(s strategy.Strategy) bool {
	switch len(s.Options) {
	case 0:
		return false
	case 1:
		return true
	case 2:
		if s.Options[0].Name == "--fake" {
			second := s.Options[1].Name
			return second == "--ttl" || second == "--md5sig"
		}
	}
	return false
}

func singleGroupKind(s strategy.Strategy) string {
	if !isSingleGroup(s) {
		return ""
	}
	return s.Options[0].Kind()
}

// Pool повторяет Searcher.pool: лучшие одиночные приёмы (не больше top_k),
// добранные FALLBACK_POOL в порядке Python. Возвращает элементы-стратегии,
// чтобы пара/наращивание добавляли все параметры элемента.
func (s *Searcher) Pool() []strategy.Strategy {
	pool := []strategy.Strategy{}
	for _, sc := range s.Ranked() {
		if len(pool) >= s.Cfg.TopK {
			break
		}
		if !isSingleGroup(sc.Strategy) {
			continue
		}
		item := cloneStrategy(sc.Strategy)
		if !containsStrategy(pool, item) {
			pool = append(pool, item)
		}
	}
	for _, item := range gen.FallbackPool {
		if len(pool) >= s.Cfg.TopK {
			break
		}
		cloned := cloneStrategy(item)
		if !containsStrategy(pool, cloned) {
			pool = append(pool, cloned)
		}
	}
	return pool
}

// Frontier возвращает до n лучших стратегий каждой длины (числа параметров).
func (s *Searcher) Frontier(n int) []eval.Score {
	if n <= 0 {
		return []eval.Score{}
	}
	type entry struct {
		sc       eval.Score
		majority int
		cov      float64
		stab     float64
		length   int
	}
	best := map[int]entry{}
	lengths := []int{}
	for _, sc := range s.Ranked() {
		k := sc.Key()
		cur, ok := best[k.Options]
		cand := entry{sc: sc, majority: k.MajorityServices, cov: k.Coverage, stab: k.Stability, length: k.Options}
		if !ok {
			best[k.Options] = cand
			lengths = append(lengths, k.Options)
			continue
		}
		greater := false
		switch {
		case cand.majority != cur.majority:
			greater = cand.majority > cur.majority
		case cand.cov != cur.cov:
			greater = cand.cov > cur.cov
		case cand.stab != cur.stab:
			greater = cand.stab > cur.stab
		}
		if greater {
			best[k.Options] = cand
		}
	}
	entries := make([]entry, 0, len(lengths))
	for _, length := range lengths {
		entries = append(entries, best[length])
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.majority != b.majority {
			return a.majority > b.majority
		}
		if a.cov != b.cov {
			return a.cov > b.cov
		}
		if a.stab != b.stab {
			return a.stab > b.stab
		}
		return a.length > b.length
	})
	if len(entries) > n {
		entries = entries[:n]
	}
	out := make([]eval.Score, len(entries))
	for i, e := range entries {
		out[i] = e.sc
	}
	return out
}

// KindBest возвращает до n лучших стратегий каждого вида (split, fake,
// tlsrec, other) даже среди результатов скрининга с нулём успехов.
// Возвращённые элементы — целые стратегии (группы параметров).
func (s *Searcher) KindBest(n int) []strategy.Strategy {
	if n <= 0 {
		return []strategy.Strategy{}
	}
	byKind := map[string][]eval.Score{}
	for _, sc := range s.scores {
		if sc.Stage != "full" && sc.Stage != "screen" {
			continue
		}
		if !isSingleGroup(sc.Strategy) {
			continue
		}
		k := singleGroupKind(sc.Strategy)
		if k == "" || k == "fakemod" {
			continue
		}
		byKind[k] = append(byKind[k], sc)
	}
	out := []strategy.Strategy{}
	for _, name := range []string{"split", "fake", "tlsrec", "other"} {
		cands := append([]eval.Score(nil), byKind[name]...)
		sort.SliceStable(cands, func(i, j int) bool {
			return cands[i].Key().Less(cands[j].Key())
		})
		if len(cands) > n {
			cands = cands[:n]
		}
		for _, sc := range cands {
			item := cloneStrategy(sc.Strategy)
			out = appendUniqueStrategy(out, item)
		}
	}
	return out
}

// ExtendPool — чем наращивать рабочие стратегии: модификаторы fake, параметры
// лучших по длине, пул и лучшие одиночные каждого вида.
func (s *Searcher) ExtendPool() []strategy.Strategy {
	out := []strategy.Strategy{}
	for _, o := range gen.FakeModOptions {
		out = appendUniqueStrategy(out, strategy.Strategy{Options: []strategy.Option{cloneOption(o)}})
	}
	for _, sc := range s.Frontier(s.Cfg.RefineTop) {
		for _, o := range sc.Strategy.Options {
			item := strategy.Strategy{Options: []strategy.Option{cloneOption(o)}}
			out = appendUniqueStrategy(out, item)
		}
	}
	for _, item := range s.Pool() {
		out = appendUniqueStrategy(out, cloneStrategy(item))
	}
	for _, item := range s.KindBest(1) {
		out = appendUniqueStrategy(out, cloneStrategy(item))
	}
	return out
}

func cloneOption(o strategy.Option) strategy.Option {
	return strategy.Option{Name: o.Name, Args: append([]string(nil), o.Args...)}
}

// AutoLayers строит двухслойные стратегии: основной набор A и фолбэк B через
// --auto <триггер> ... -T 1. Не больше AutoLayerLimit штук.
func (s *Searcher) AutoLayers(n int) []strategy.Strategy {
	if n <= 0 {
		return []strategy.Strategy{}
	}
	ranked := s.Ranked()
	if len(ranked) == 0 {
		return []strategy.Strategy{}
	}
	best := ranked
	if len(best) > n {
		best = best[:n]
	}
	backups := append([]eval.Score(nil), best...)
	for _, kindName := range []string{"fake", "split", "tlsrec"} {
		var minScore *eval.Score
		for i := range s.scores {
			sc := s.scores[i]
			if sc.Stage != "full" && sc.Stage != "screen" {
				continue
			}
			match := false
			for _, o := range sc.Strategy.Options {
				if o.Kind() == kindName {
					match = true
					break
				}
			}
			if !match {
				continue
			}
			if minScore == nil || sc.Key().Less(minScore.Key()) {
				cp := sc
				minScore = &cp
			}
		}
		if minScore != nil {
			backups = append(backups, *minScore)
		}
	}
	out := []strategy.Strategy{}
	appendOut := func(cand strategy.Strategy) bool {
		if !strategy.ValidStrict(cand) {
			return false
		}
		if containsStrategy(out, cand) {
			return false
		}
		out = append(out, cand)
		return true
	}
	for _, a := range best {
		for _, b := range backups {
			if a.Strategy.Equal(b.Strategy) {
				continue
			}
			for _, trig := range gen.AutoTriggers {
				opts := make([]strategy.Option, 0, len(a.Strategy.Options)+1+len(b.Strategy.Options)+1)
				opts = append(opts, cloneOptions(a.Strategy.Options)...)
				opts = append(opts, strategy.Option{Name: "--auto", Args: []string{trig}})
				opts = append(opts, cloneOptions(b.Strategy.Options)...)
				opts = append(opts, cloneOption(gen.AutoTimeout))
				cand := strategy.Strategy{Options: opts}
				appendOut(cand)
				if len(out) >= AutoLayerLimit {
					return out
				}
			}
		}
	}
	return out
}

func cloneOptions(opts []strategy.Option) []strategy.Option {
	out := make([]strategy.Option, len(opts))
	for i, o := range opts {
		out[i] = cloneOption(o)
	}
	return out
}

// Grow добавляет к стратегии ещё один элемент из ext (все его параметры).
// Элементы, все параметры которых уже есть в стратегии, пропускаются.
// Стратегии с параметром вида other (--auto и т. п.) не переупорядочиваются.
func (s *Searcher) Grow(sc eval.Score, ext []strategy.Strategy) []strategy.Strategy {
	hasOther := strategy.HasOrderOther(sc.Strategy)
	out := []strategy.Strategy{}
	for _, item := range ext {
		if len(item.Options) == 0 || containsAllOptions(sc.Strategy.Options, item.Options) {
			continue
		}
		opts := make([]strategy.Option, 0, len(sc.Strategy.Options)+len(item.Options))
		opts = append(opts, cloneOptions(sc.Strategy.Options)...)
		opts = append(opts, cloneOptions(item.Options)...)
		if hasOther {
			out = append(out, strategy.Strategy{Options: opts})
		} else {
			out = append(out, strategy.Canon(opts))
		}
	}
	return out
}

func combinationsPair(items []strategy.Strategy) []strategy.Strategy {
	out := []strategy.Strategy{}
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			opts := make([]strategy.Option, 0, len(items[i].Options)+len(items[j].Options))
			opts = append(opts, cloneOptions(items[i].Options)...)
			opts = append(opts, cloneOptions(items[j].Options)...)
			out = append(out, strategy.Canon(opts))
		}
	}
	return out
}

func (s *Searcher) topRanked(n int) []eval.Score {
	ranked := s.Ranked()
	if len(ranked) > n {
		ranked = ranked[:n]
	}
	return ranked
}

// Run выполняет этапы поиска в порядке Python: пресеты и одиночные приёмы →
// цепочки → пары → двухслойные → доводка → наращивание связок. При отмене
// ctx или исчерпании TimeBudget возвращает Ranking найденного (ADR-8).
func (s *Searcher) Run(ctx context.Context) []eval.Score {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.Cfg.TimeBudget > 0 {
		s.deadline = s.now().Add(s.Cfg.TimeBudget)
	} else {
		s.deadline = time.Time{}
	}
	finish := func() []eval.Score { return s.Ranked() }

	s.stageLog("Этап 1: пресеты и одиночные приёмы")
	s.Eval(ctx, gen.Presets(s.Cfg.Caps), false)
	if s.stopped(ctx) {
		return finish()
	}
	s.Eval(ctx, gen.BaseOptions(s.Cfg.Caps), true)
	if s.stopped(ctx) {
		return finish()
	}

	chains := gen.Chains()
	s.stageLog(fmt.Sprintf("Этап 1.5: цепочки split-приёмов (%d шаблонов)", len(chains)))
	s.Eval(ctx, chains, true)
	if s.stopped(ctx) {
		return finish()
	}

	pool := s.Pool()
	s.stageLog(fmt.Sprintf("Этап 2: комбинации из %d лучших приёмов", len(pool)))
	s.Eval(ctx, combinationsPair(pool), true)
	if s.stopped(ctx) {
		return finish()
	}

	layers := s.AutoLayers(s.Cfg.RefineTop)
	if len(layers) > 0 {
		s.stageLog(fmt.Sprintf("Этап 2.5: двухслойные стратегии (--auto, %d вариантов)", len(layers)))
		s.Eval(ctx, layers, true)
		if s.stopped(ctx) {
			return finish()
		}
	}

	for rnd := 1; rnd <= s.Cfg.Rounds; rnd++ {
		if s.stopped(ctx) {
			return finish()
		}
		top := s.topRanked(s.Cfg.RefineTop)
		if len(top) == 0 {
			break
		}
		s.stageLog(fmt.Sprintf("Этап 3.%d: доводка лучших", rnd))
		prev := top[0].Key()
		cands := []strategy.Strategy{}
		for _, sc := range top {
			cands = append(cands, gen.Mutations(sc.Strategy, pool)...)
		}
		fresh := s.Eval(ctx, cands, true)
		if s.stopped(ctx) {
			return finish()
		}
		if len(fresh) == 0 {
			break
		}
		newRanked := s.Ranked()
		if len(newRanked) == 0 || !newRanked[0].Key().Less(prev) {
			break
		}
	}

	for rnd := 1; rnd <= s.Cfg.Rounds; rnd++ {
		if s.stopped(ctx) {
			return finish()
		}
		top := s.Frontier(s.Cfg.RefineTop)
		if len(top) == 0 {
			break
		}
		s.stageLog(fmt.Sprintf("Этап 3.2.%d: наращивание связок", rnd))
		ext := s.ExtendPool()
		cands := []strategy.Strategy{}
		for _, sc := range top {
			cands = append(cands, s.Grow(sc, ext)...)
		}
		fresh := s.Eval(ctx, cands, true)
		if s.stopped(ctx) {
			return finish()
		}
		if len(fresh) == 0 {
			break
		}
	}
	return finish()
}
