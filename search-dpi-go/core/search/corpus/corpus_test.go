package corpus_test

import (
	"context"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/gen"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/search"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/search/corpus"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// Строки из test_strategy_lang.py (LINES) — порядок как в Python-словаре.
var sampleLines = []struct {
	name string
	line string
}{
	{"ladder5", `-f-200 -Qr -s3:5+sm -a1 -As -d1 -s4+sm -s8+sh -f-300 -d6+sh -a1 -At,r,s -o2 -f-30 -As -r5 -Mh -r6+sh -f-250 -s2:7+s -s3:6+sm -a1 -At,r,s -s3:5+sm -s6+s -s7:9+s -q30+sm -a1`},
	{"sni", `-n "google.com" -Qr -f-204 -s1:5+sm -a1 -As -d1 -s3+s -s5+s -q7 -a1`},
	{"multifake", `-n "google.com" -Qr -f-205 -a1 -As -d3 -q7 -o2 -f-43 -f-85 -f-165 -r5 -Mh -a1`},
	{"ladder4", `-o1 -a1 -At,r,s -f-1 -a1 -Ar,s -o1 -a1 -At -r1+s -f-1 -t6 -a1`},
	{"nme", `-f1+nme -t6 -a1`},
	{"long", `--fake -1 --ttl 8 --split 1+s --disorder 3+s -a1`},
	{"plain", `-d1 -s1+s -d3+s -s6+s -a1`},
}

func parseClean(t *testing.T, line string) strategy.Strategy {
	t.Helper()
	s, err := strategy.Parse(line)
	if err != nil {
		t.Fatalf("Parse(%q): %v", line, err)
	}
	cleaned := strategy.Clean(s)
	if cleaned == nil {
		t.Fatalf("Clean(%q) = nil", line)
	}
	return *cleaned
}

func sampleCorpus(t *testing.T) []strategy.Strategy {
	t.Helper()
	out := make([]strategy.Strategy, 0, len(sampleLines))
	for _, item := range sampleLines {
		out = append(out, parseClean(t, item.line))
	}
	return out
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// stubSearcher — заглушка SearcherLike по образцу StubSearcher из
// test_strategy_lang.py: ok=10 у стратегии с >=2 группами и tlsrec ровно на
// позиции 7; чем ближе позиция к 7, тем выше балл. В корпусе позиции 7 нет,
// поэтому оптимум достижим только мутациями и доводкой.
type stubSearcher struct {
	maxCandidates int
	used          int
	scores        map[string]eval.Score
	order         []string
	logs          []string
}

func newStub(cap int) *stubSearcher {
	return &stubSearcher{
		maxCandidates: cap,
		scores:        map[string]eval.Score{},
	}
}

func stubQuality(s strategy.Strategy) int {
	groups := strategy.SplitGroups(s)
	rec := 0
	for _, g := range groups {
		for _, o := range g.Opts {
			if o.Name != "--tlsrec" {
				continue
			}
			p, ok := strategy.ParseFullPos(o.Arg())
			if !ok {
				continue
			}
			if p.Offset > 0 {
				v := 6 - absInt(p.Offset-7)
				if v < 0 {
					v = 0
				}
				if v > rec {
					rec = v
				}
			}
		}
	}
	if len(groups) > 1 {
		rec += 4
	}
	return rec
}

func stubScoreFor(s strategy.Strategy) eval.Score {
	ok := stubQuality(s)
	median := 100.0
	return eval.Score{
		Strategy:  s,
		Stage:     "full",
		OK:        ok,
		Total:     10,
		ByGroup:   eval.ByGroup{{Group: "youtube", OK: ok, Total: 10}},
		MedianMs:  &median,
		Stability: 1.0,
	}
}

func (s *stubSearcher) MaxCandidates() int { return s.maxCandidates }
func (s *stubSearcher) Used() int          { return s.used }
func (s *stubSearcher) LogLine(msg string) { s.logs = append(s.logs, msg) }

func (s *stubSearcher) Score(strat strategy.Strategy) (eval.Score, bool) {
	sc, ok := s.scores[strat.Key()]
	return sc, ok
}

func (s *stubSearcher) Eval(ctx context.Context, cands []strategy.Strategy, validate bool) []eval.Score {
	out := []eval.Score{}
	seen := map[string]bool{}
	for _, c := range cands {
		key := c.Key()
		if _, exists := s.scores[key]; exists || seen[key] || s.used >= s.maxCandidates {
			continue
		}
		seen[key] = true
		s.used++
		sc := stubScoreFor(c)
		s.scores[key] = sc
		s.order = append(s.order, key)
		out = append(out, sc)
	}
	return out
}

func (s *stubSearcher) Ranked() []eval.Score {
	out := make([]eval.Score, 0, len(s.scores))
	for _, key := range s.order {
		sc := s.scores[key]
		if sc.Stage == "full" && sc.OK > 0 {
			out = append(out, sc)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Key().Less(out[j].Key())
	})
	return out
}

func stubOpts(seed int64, budget int) corpus.Options {
	o := corpus.DefaultOptions()
	o.Seed = seed
	o.Budget = budget
	return o
}

func keysOf(scores []eval.Score) []string {
	out := make([]string, len(scores))
	for i, sc := range scores {
		out[i] = sc.Strategy.Key()
	}
	return out
}

func TestCorpusSearchFindsOptimumSimplifiesAndRespectsBudget(t *testing.T) {
	corpusStrategies := sampleCorpus(t)

	// Без мутаций оптимум недостижим: корпус и его лестницы его не дают.
	fromCorpus := append([]strategy.Strategy(nil), corpusStrategies...)
	bricks := []strategy.Group{}
	for _, s := range corpusStrategies {
		for _, g := range strategy.SplitGroups(s) {
			if len(g.Opts) > 0 {
				bricks = append(bricks, g)
			}
		}
	}
	fromCorpus = append(fromCorpus, gen.Ladders(bricks, gen.NewVocab(corpusStrategies), 24)...)
	for _, s := range fromCorpus {
		if q := stubQuality(s); q >= 10 {
			t.Fatalf("корпус/лестницы уже содержат оптимум (%d): %s", q, strategy.Fmt(s))
		}
	}

	sr := newStub(400)
	best := corpus.CorpusSearch(context.Background(), sr, corpusStrategies, stubOpts(1, 300))
	if sr.used > 300 {
		t.Fatalf("used = %d, want <= 300", sr.used)
	}
	if len(best) == 0 {
		t.Fatal("поиск не нашёл ни одной стратегии")
	}
	top := best[0]
	if top.OK != 10 {
		t.Fatalf("лучший ok = %d, want 10 (%s)", top.OK, strategy.Fmt(top.Strategy))
	}
	if len(top.Strategy.Options) > 5 {
		t.Fatalf("лучшая стратегия не упрощена: %d параметров (%s)", len(top.Strategy.Options), strategy.Fmt(top.Strategy))
	}
	hasSimplify := false
	for _, msg := range sr.logs {
		if strings.Contains(msg, "Упрощение") {
			hasSimplify = true
			break
		}
	}
	if !hasSimplify {
		t.Fatalf("в логе нет строк «Упрощение»: %v", sr.logs)
	}
	if !reflect.DeepEqual(keysOf(best), keysOf(sr.Ranked())) {
		t.Fatalf("результат не совпадает с sr.Ranked()")
	}
	for _, sc := range sr.scores {
		if why := strategy.WhyInvalid(sc.Strategy); why != "" {
			t.Fatalf("в scores невалидная стратегия (%s): %s", why, strategy.Fmt(sc.Strategy))
		}
	}
}

func TestCorpusSearchBudgetIsHardCap(t *testing.T) {
	corpusStrategies := sampleCorpus(t)
	cases := []struct {
		name   string
		cap    int
		budget int
	}{
		{"max_candidates", 15, 300},
		{"used_plus_budget", 400, 15},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sr := newStub(tc.cap)
			corpus.CorpusSearch(context.Background(), sr, corpusStrategies, stubOpts(2, tc.budget))
			if sr.used > 15 {
				t.Fatalf("used = %d, want <= 15", sr.used)
			}
			if len(sr.scores) != sr.used {
				t.Fatalf("scores = %d, used = %d", len(sr.scores), sr.used)
			}
		})
	}
}

func TestCorpusSearchNeverReevaluates(t *testing.T) {
	corpusStrategies := sampleCorpus(t)
	sr := newStub(400)
	corpus.CorpusSearch(context.Background(), sr, corpusStrategies, stubOpts(4, 200))
	if sr.used != len(sr.scores) {
		t.Fatalf("used = %d, scores = %d", sr.used, len(sr.scores))
	}
}

func TestCorpusSearchSameSeedSameResult(t *testing.T) {
	corpusStrategies := sampleCorpus(t)
	r1, r2 := newStub(400), newStub(400)
	corpus.CorpusSearch(context.Background(), r1, corpusStrategies, stubOpts(11, 150))
	corpus.CorpusSearch(context.Background(), r2, corpusStrategies, stubOpts(11, 150))
	if !reflect.DeepEqual(r1.order, r2.order) {
		t.Fatalf("один сид дал разный порядок оценок:\n%v\n%v", r1.order, r2.order)
	}
	if !reflect.DeepEqual(r1.logs, r2.logs) {
		t.Fatalf("один сид дал разные логи")
	}
}

func TestCorpusSearchFindsOptimumAcrossSeeds(t *testing.T) {
	corpusStrategies := sampleCorpus(t)
	const totalSeeds = 30
	const required = 30 // Go: 30/30 сидов 1..30, как Python (журнал, этап 6.4)
	found := 0
	for seed := int64(1); seed <= totalSeeds; seed++ {
		sr := newStub(400)
		best := corpus.CorpusSearch(context.Background(), sr, corpusStrategies, stubOpts(seed, 300))
		if len(best) > 0 && best[0].OK == 10 {
			found++
		}
		if sr.used > 300 || sr.used != len(sr.scores) {
			t.Fatalf("seed %d: used=%d scores=%d", seed, sr.used, len(sr.scores))
		}
	}
	t.Logf("оптимум найден на %d из %d сидов", found, totalSeeds)
	if found < required {
		t.Fatalf("оптимум найден на %d из %d сидов, want >= %d", found, totalSeeds, required)
	}
}

func TestCorpusSearchCancellationStops(t *testing.T) {
	corpusStrategies := sampleCorpus(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sr := newStub(400)
	best := corpus.CorpusSearch(ctx, sr, corpusStrategies, stubOpts(1, 300))
	if sr.used != 0 || len(sr.scores) != 0 || len(best) != 0 {
		t.Fatalf("после отмены: used=%d scores=%d best=%d", sr.used, len(sr.scores), len(best))
	}
	if len(sr.logs) != 0 {
		t.Fatalf("после отмены не должно быть логов: %v", sr.logs)
	}
}

// Проверка на этапе компиляции: настоящий Searcher удовлетворяет SearcherLike.
var _ corpus.SearcherLike = (*search.Searcher)(nil)

func TestCorpusSearchCustomLogAndTimeoutVariants(t *testing.T) {
	corpusStrategies := sampleCorpus(t)
	sr := newStub(400)
	logs := []string{}
	o := corpus.DefaultOptions()
	o.Seed = 1
	o.Budget = 100
	o.Generations = 0
	o.PreSimplifyRounds = 0
	o.PolishRounds = 0
	o.SimplifyRounds = 0
	o.Log = func(msg string) { logs = append(logs, msg) }
	corpus.CorpusSearch(context.Background(), sr, corpusStrategies, o)

	if len(sr.logs) != 0 {
		t.Fatalf("при заданном Options.Log sr.LogLine вызываться не должен: %v", sr.logs)
	}
	if len(logs) < 3 || !strings.HasPrefix(logs[0], "Корпус A:") ||
		!strings.HasPrefix(logs[1], "Корпус B:") || !strings.HasPrefix(logs[2], "Корпус C:") {
		t.Fatalf("неожиданные строки этапов A/B/C: %v", logs)
	}
	timeoutVariant := strategy.AddTimeout(corpusStrategies[0], "1")
	if timeoutVariant.Equal(corpusStrategies[0]) {
		t.Fatal("у первой строки корпуса должен появиться вариант с -T 1")
	}
	foundTimeout := false
	for _, sc := range sr.scores {
		for _, opt := range sc.Strategy.Options {
			if (opt.Name == "-T" || opt.Name == "--timeout") && opt.Arg() == "1" {
				foundTimeout = true
			}
		}
	}
	if !foundTimeout {
		t.Fatal("вариант с -T 1 не попал в оценки этапа A")
	}
}

// corpusProvider — Go-перенос CorpusProvider из test_dpi_tuner.py: корпус
// хранит --fake и --ttl раздельно, провайдер склеивает их в группе и отдаёт
// 1.0 при TTL 6/7, 0.3 при 5/8, иначе 0.
type corpusProvider struct {
	calls int
}

func corpusCoverage(s strategy.Strategy) float64 {
	for _, group := range strategy.SplitGroups(s) {
		tokens := []string{}
		for _, o := range group.Opts {
			if o.Name == "--fake" || o.Name == "--ttl" {
				tokens = append(tokens, o.Tokens()...)
			}
		}
		if len(tokens) == 0 || tokens[0] != "--fake" {
			continue
		}
		ttlIdx := -1
		for i, tok := range tokens {
			if tok == "--ttl" {
				ttlIdx = i
				break
			}
		}
		if ttlIdx < 0 || ttlIdx+1 >= len(tokens) {
			continue
		}
		ttl, err := strconv.Atoi(tokens[ttlIdx+1])
		if err != nil {
			return 0
		}
		switch ttl {
		case 6, 7:
			return 1.0
		case 5, 8:
			return 0.3
		default:
			return 0.0
		}
	}
	return 0.0
}

func (p *corpusProvider) EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []eval.Score {
	out := make([]eval.Score, 0, len(strategies))
	for _, s := range strategies {
		p.calls++
		c := corpusCoverage(s)
		if c == 0 {
			out = append(out, eval.Score{Strategy: s, Stage: "screen", OK: 0, Total: 6})
			continue
		}
		ok := int(math.Round(c * 10))
		median := 100.0
		out = append(out, eval.Score{
			Strategy:  s,
			Stage:     "full",
			OK:        ok,
			Total:     10,
			ByGroup:   eval.ByGroup{{Group: "youtube", OK: ok, Total: 10}},
			MedianMs:  &median,
			Stability: 1.0,
		})
	}
	return out
}

func TestCorpusSearchWithRealSearcher(t *testing.T) {
	ev := &corpusProvider{}
	cfg := eval.Config{MaxCandidates: 90}
	logs := []string{}
	searcher := search.NewSearcher(ev, cfg, search.WithLog(func(m string) { logs = append(logs, m) }))
	searcher.Eval(context.Background(), []strategy.Strategy{parseClean(t, "-d1")}, true)
	usedBefore := searcher.Used()

	candidate := parseClean(t, "-f-1 -t6 -r5 -r6+sh -At,r,s -s3:5+sm")
	if strategy.ValidStrict(candidate) {
		t.Fatal("кандидат не должен проходить строгий валидатор генератора")
	}
	ranked := corpus.CorpusSearch(context.Background(), searcher, []strategy.Strategy{candidate}, stubOpts(7, 70))

	sc, ok := searcher.Score(candidate)
	if !ok || sc.Stage != "full" {
		t.Fatalf("кандидат не проверен полностью: %+v ok=%v", sc, ok)
	}
	if !reflect.DeepEqual(keysOf(ranked), keysOf(searcher.Ranked())) {
		t.Fatal("ranked не совпадает с searcher.Ranked()")
	}
	if len(ranked) == 0 {
		t.Fatal("поиск не нашёл рабочую стратегию")
	}
	if ranked[0].Coverage() != 1.0 {
		t.Fatalf("покрытие лучшего = %v, want 1.0", ranked[0].Coverage())
	}
	if ranked[0].MajorityServices() != 1 {
		t.Fatalf("majority_services = %d, want 1", ranked[0].MajorityServices())
	}
	if len(ranked[0].Strategy.Options) >= len(candidate.Options) {
		t.Fatalf("стратегия не укорочена: %s -> %s",
			strategy.Fmt(candidate), strategy.Fmt(ranked[0].Strategy))
	}
	if searcher.Used() != ev.calls {
		t.Fatalf("used=%d, calls=%d", searcher.Used(), ev.calls)
	}
	if searcher.Used() != searcher.Len() {
		t.Fatalf("used=%d, len(scores)=%d", searcher.Used(), searcher.Len())
	}
	if searcher.Used()-usedBefore > 70 {
		t.Fatalf("корпусный этап потратил %d, want <= 70", searcher.Used()-usedBefore)
	}
	if searcher.Used() > cfg.MaxCandidates {
		t.Fatalf("used=%d, max_candidates=%d", searcher.Used(), cfg.MaxCandidates)
	}
	found := false
	for _, msg := range logs {
		if strings.HasPrefix(msg, "Упрощение") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("в логе нет строки, начинающейся с «Упрощение»: %v", logs)
	}
}
