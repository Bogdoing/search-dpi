package search

import (
	"context"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/engine"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/gen"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
	"github.com/Bogdoing/search-dpi/search-dpi-go/internal/fakeciadpi"
)

func TestMain(m *testing.M) {
	if code, ok := fakeciadpi.RunIfEnabled(); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func opt(name string, args ...string) strategy.Option {
	return strategy.Option{Name: name, Args: args}
}

func single(name string, args ...string) strategy.Strategy {
	return strategy.New(opt(name, args...))
}

func hasOptionNamed(s strategy.Strategy, name string) bool {
	for _, o := range s.Options {
		if o.Name == name {
			return true
		}
	}
	return false
}

func hasOptionEqual(s strategy.Strategy, want strategy.Option) bool {
	for _, o := range s.Options {
		if o.Equal(want) {
			return true
		}
	}
	return false
}

func strategyTTL(s strategy.Strategy) (int, bool) {
	for _, o := range s.Options {
		if o.Name != "--ttl" || len(o.Args) == 0 {
			continue
		}
		n, err := strconv.Atoi(o.Args[0])
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

func fakeCov(s strategy.Strategy) float64 {
	for _, group := range strategy.AutoGroups(s) {
		hasFake := false
		ttl := -1
		for _, o := range group {
			if o.Name == "--fake" {
				hasFake = true
			}
			if o.Name == "--ttl" && len(o.Args) > 0 {
				if n, err := strconv.Atoi(o.Args[0]); err == nil {
					ttl = n
				}
			}
		}
		if !hasFake || ttl < 0 {
			continue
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

func fakeScoreFor(s strategy.Strategy) eval.Score {
	c := fakeCov(s)
	if c == 0 {
		return eval.Score{Strategy: s, Stage: "screen", OK: 0, Total: 6}
	}
	ok := int(math.Round(c * 10))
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

// fakeProvider — Go-перенос FakeProvider из test_dpi_tuner.py: работает
// только fake с TTL 6 или 7; TTL 5 и 8 дают частичный результат.
type fakeProvider struct {
	calls int
	seen  []string
}

func (f *fakeProvider) EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []eval.Score {
	out := make([]eval.Score, 0, len(strategies))
	for _, s := range strategies {
		f.calls++
		f.seen = append(f.seen, s.Key())
		out = append(out, fakeScoreFor(s))
	}
	return out
}

type recordingEval struct {
	mu      sync.Mutex
	batches [][]strategy.Strategy
	full    []recordedFull
}

type recordedFull struct {
	strat strategy.Strategy
	stage string
}

func (r *recordingEval) EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []eval.Score {
	r.mu.Lock()
	r.batches = append(r.batches, append([]strategy.Strategy(nil), strategies...))
	r.mu.Unlock()
	out := make([]eval.Score, 0, len(strategies))
	for _, s := range strategies {
		out = append(out, eval.Score{Strategy: s, Stage: "screen", OK: 0, Total: 0})
	}
	return out
}

func (r *recordingEval) EvaluateFull(ctx context.Context, strat strategy.Strategy, stage string) eval.Score {
	r.mu.Lock()
	r.full = append(r.full, recordedFull{strat: strat, stage: stage})
	r.mu.Unlock()
	median := 100.0
	return eval.Score{
		Strategy:  strat,
		Stage:     "full",
		OK:        5,
		Total:     5,
		ByGroup:   eval.ByGroup{{Group: "youtube", OK: 5, Total: 5}},
		MedianMs:  &median,
		Stability: 1.0,
	}
}

func fullScore(s strategy.Strategy, ok, total int, median float64) eval.Score {
	return eval.Score{
		Strategy:  s,
		Stage:     "full",
		OK:        ok,
		Total:     total,
		ByGroup:   eval.ByGroup{{Group: "youtube", OK: ok, Total: total}},
		MedianMs:  &median,
		Stability: 1.0,
	}
}

func TestEvalDeduplicatesValidatesAndRespectsBudget(t *testing.T) {
	cfg := eval.Config{MaxCandidates: 3}
	ev := &fakeProvider{}
	s := NewSearcher(ev, cfg, WithLog(func(string) {}))
	a := single("--disorder", "1")
	invalid := strategy.New(opt("--disorder", "1"), opt("--disorder", "1"))
	fakeTTL := strategy.New(opt("--fake", "-1"), opt("--ttl", "8"))
	b := single("--tlsrec", "1+s")
	c := single("--oob", "1")

	got := s.Eval(context.Background(), []strategy.Strategy{a, a, invalid, fakeTTL, b, c}, true)
	if len(got) != 3 {
		t.Fatalf("Eval вернул %d оценок, want 3", len(got))
	}
	if s.Used() != 3 {
		t.Fatalf("Used = %d, want 3", s.Used())
	}
	if ev.calls != 3 || len(ev.seen) != 3 {
		t.Fatalf("evaluator вызван %d раз (seen %d), want 3", ev.calls, len(ev.seen))
	}
	wantSeen := []string{a.Key(), fakeTTL.Key(), b.Key()}
	if !reflect.DeepEqual(ev.seen, wantSeen) {
		t.Fatalf("оценённые ключи = %v, want %v", ev.seen, wantSeen)
	}
	if _, ok := s.Score(invalid); ok {
		t.Fatal("невалидная стратегия не должна попадать в scores")
	}
	// Бюджет исчерпан: повторный вызов ничего не оценивает.
	if again := s.Eval(context.Background(), []strategy.Strategy{a, c}, true); len(again) != 0 {
		t.Fatalf("Eval после бюджета вернул %d, want 0", len(again))
	}
	if ev.calls != 3 {
		t.Fatalf("evaluator вызван повторно: %d", ev.calls)
	}

	// validate=false пропускает невалидные кандидаты (пресеты так и делают).
	ev2 := &fakeProvider{}
	s2 := NewSearcher(ev2, eval.Config{MaxCandidates: 10})
	res := s2.Eval(context.Background(), []strategy.Strategy{invalid, invalid, a}, false)
	if len(res) != 2 || ev2.calls != 2 {
		t.Fatalf("validate=false: len=%d calls=%d, want 2/2", len(res), ev2.calls)
	}
}

func TestRefinementFindsHiddenTTL(t *testing.T) {
	ev := &fakeProvider{}
	cfg := eval.Config{MaxCandidates: 300}
	s := NewSearcher(ev, cfg, WithLog(func(string) {}))
	ranked := s.Run(context.Background())
	if len(ranked) == 0 {
		t.Fatal("поиск не нашёл ни одной рабочей стратегии")
	}
	best := ranked[0]
	if best.Coverage() != 1.0 {
		t.Fatalf("покрытие лучшего = %v, want 1.0", best.Coverage())
	}
	ttl, ok := strategyTTL(best.Strategy)
	if !ok || (ttl != 6 && ttl != 7) {
		t.Fatalf("TTL лучшего = %d (%v), want 6 или 7; стратегия %s", ttl, ok, best.Strategy.Key())
	}
	if ev.calls > cfg.MaxCandidates {
		t.Fatalf("вызовов evaluator = %d, больше max_candidates=%d", ev.calls, cfg.MaxCandidates)
	}
}

func TestBudgetIsRespected(t *testing.T) {
	ev := &fakeProvider{}
	cfg := eval.Config{MaxCandidates: 10}
	s := NewSearcher(ev, cfg, WithLog(func(string) {}))
	s.Run(context.Background())
	if ev.calls > 10 {
		t.Fatalf("вызовов evaluator = %d, want <= 10", ev.calls)
	}
	if s.Used() > 10 {
		t.Fatalf("Used = %d, want <= 10", s.Used())
	}
}

func TestNoRepeatEvaluationsWithSeed(t *testing.T) {
	cfg := eval.Config{MaxCandidates: 40}
	ev1 := &fakeProvider{}
	s1 := NewSearcher(ev1, cfg, WithLog(func(string) {}))
	s1.Run(context.Background())
	first := ev1.calls
	if first == 0 {
		t.Fatal("первый поиск ничего не оценил")
	}
	seed := s1.Scores()
	seeded := map[string]bool{}
	for _, sc := range seed {
		seeded[sc.Strategy.Key()] = true
	}

	ev2 := &fakeProvider{}
	s2 := NewSearcher(ev2, cfg, WithLog(func(string) {}), WithSeed(seed))
	s2.Run(context.Background())
	if ev2.calls > first {
		t.Fatalf("второй поиск оценил %d стратегий, больше первого (%d)", ev2.calls, first)
	}
	for _, key := range ev2.seen {
		if seeded[key] {
			t.Fatalf("стратегия из seed оценена повторно: %s", key)
		}
	}
}

func TestGrowthBuildsLongChains(t *testing.T) {
	// fake даёт 4/10, полностью — только связка fake + fake-sni + tlsrec.
	type evaluator struct{}
	evaluate := func(strategies []strategy.Strategy) []eval.Score {
		out := make([]eval.Score, 0, len(strategies))
		for _, s := range strategies {
			hasFake := hasOptionNamed(s, "--fake")
			hasSNI := hasOptionEqual(s, opt("--fake-sni", "google.com"))
			hasTLS := hasOptionNamed(s, "--tlsrec")
			ok := 0
			if hasFake && hasSNI && hasTLS {
				ok = 10
			} else if hasFake {
				ok = 4
			}
			stage := "screen"
			if ok > 0 {
				stage = "full"
			}
			median := 100.0
			out = append(out, eval.Score{
				Strategy:  s,
				Stage:     stage,
				OK:        ok,
				Total:     10,
				ByGroup:   eval.ByGroup{{Group: "youtube", OK: ok, Total: 10}},
				MedianMs:  &median,
				Stability: 1.0,
			})
		}
		return out
	}
	ev := evaluatorFunc(evaluate)
	cfg := eval.Config{MaxCandidates: 400}
	s := NewSearcher(ev, cfg, WithLog(func(string) {}))
	ranked := s.Run(context.Background())
	if len(ranked) == 0 {
		t.Fatal("поиск не нашёл стратегий")
	}
	best := ranked[0]
	if best.Coverage() != 1.0 {
		t.Fatalf("покрытие лучшего = %v, want 1.0 (%s)", best.Coverage(), best.Strategy.Key())
	}
	if !hasOptionEqual(best.Strategy, opt("--fake-sni", "google.com")) {
		t.Fatalf("в лучшем нет --fake-sni google.com: %s", best.Strategy.Key())
	}
	if len(best.Strategy.Options) <= 2 {
		t.Fatalf("лучшая стратегия слишком короткая: %s", best.Strategy.Key())
	}
	if !strategy.ValidStrict(best.Strategy) {
		t.Fatalf("лучшая стратегия невалидна: %s", best.Strategy.Key())
	}
	for _, other := range ranked[1:] {
		if other.Coverage() == best.Coverage() && other.Stability == best.Stability {
			if len(best.Strategy.Options) > len(other.Strategy.Options) {
				t.Fatalf("при равном покрытии лучшая длиннее другой: %s vs %s",
					best.Strategy.Key(), other.Strategy.Key())
			}
		}
	}
}

type evaluatorFunc func([]strategy.Strategy) []eval.Score

func (f evaluatorFunc) EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []eval.Score {
	return f(strategies)
}

func TestSearchFindsSplitChain(t *testing.T) {
	evaluate := func(strategies []strategy.Strategy) []eval.Score {
		out := make([]eval.Score, 0, len(strategies))
		for _, s := range strategies {
			n := 0
			for _, o := range s.Options {
				if o.Kind() == "split" {
					n++
				}
			}
			ok := 0
			if n >= 6 {
				ok = 10
			} else if n > 0 {
				ok = 2
			}
			stage := "screen"
			if ok > 0 {
				stage = "full"
			}
			median := 100.0
			out = append(out, eval.Score{
				Strategy:  s,
				Stage:     stage,
				OK:        ok,
				Total:     10,
				ByGroup:   eval.ByGroup{{Group: "youtube", OK: ok, Total: 10}},
				MedianMs:  &median,
				Stability: 1.0,
			})
		}
		return out
	}
	s := NewSearcher(evaluatorFunc(evaluate), eval.Config{MaxCandidates: 400}, WithLog(func(string) {}))
	ranked := s.Run(context.Background())
	if len(ranked) == 0 {
		t.Fatal("поиск не нашёл стратегий")
	}
	best := ranked[0]
	if best.Coverage() != 1.0 {
		t.Fatalf("покрытие лучшего = %v, want 1.0", best.Coverage())
	}
	splits := 0
	for _, o := range best.Strategy.Options {
		if o.Kind() == "split" {
			splits++
		}
	}
	if splits < 6 {
		t.Fatalf("в лучшей стратегии %d split-параметров, want >= 6: %s", splits, best.Strategy.Key())
	}
}

func TestRankingPrefersSimplerOnTie(t *testing.T) {
	a := eval.Score{Strategy: single("--disorder", "1"), Stage: "full", OK: 10, Total: 10, MedianMs: ptr(200), Stability: 1}
	b := eval.Score{
		Strategy:  strategy.New(opt("--disorder", "1"), opt("--tlsrec", "1+s")),
		Stage:     "full",
		OK:        10,
		Total:     10,
		MedianMs:  ptr(100),
		Stability: 1,
	}
	if !a.Key().Less(b.Key()) {
		t.Fatal("при равном покрытии простая стратегия должна быть лучше")
	}
}

func ptr(v float64) *float64 { return &v }

func TestMajorityServicesCountsServicesNotURLs(t *testing.T) {
	s := eval.Score{
		Strategy: single("--tlsrec", "2+s"),
		Stage:    "full",
		OK:       19,
		Total:    34,
		ByGroup: eval.ByGroup{
			{Group: "youtube", OK: 8, Total: 13},
			{Group: "discord", OK: 11, Total: 21},
			{Group: "googlevideo", OK: 0, Total: 19},
		},
		MedianMs:  ptr(200),
		Stability: 1,
	}
	if got := s.MajorityServices(); got != 2 {
		t.Fatalf("MajorityServices = %d, want 2", got)
	}
	if !s.IsMajority("youtube") || !s.IsMajority("discord") || s.IsMajority("googlevideo") {
		t.Fatalf("IsMajority = youtube:%v discord:%v googlevideo:%v",
			s.IsMajority("youtube"), s.IsMajority("discord"), s.IsMajority("googlevideo"))
	}
}

func TestHalfIsNotMajority(t *testing.T) {
	s := eval.Score{
		Stage:     "full",
		OK:        2,
		Total:     4,
		ByGroup:   eval.ByGroup{{Group: "discord", OK: 2, Total: 4}},
		MedianMs:  ptr(100),
		Stability: 1,
	}
	if s.IsMajority("discord") {
		t.Fatal("ровно половина не должна считаться большинством")
	}
	if got := s.MajorityServices(); got != 0 {
		t.Fatalf("MajorityServices = %d, want 0", got)
	}
}

func TestRankingPrefersMoreWorkingServices(t *testing.T) {
	two := eval.Score{
		Stage: "full", OK: 19, Total: 34,
		ByGroup: eval.ByGroup{
			{Group: "youtube", OK: 8, Total: 13},
			{Group: "discord", OK: 11, Total: 21},
			{Group: "googlevideo", OK: 0, Total: 19},
		},
		MedianMs: ptr(200), Stability: 1,
	}
	one := eval.Score{
		Stage: "full", OK: 13, Total: 34,
		ByGroup: eval.ByGroup{
			{Group: "youtube", OK: 13, Total: 13},
			{Group: "discord", OK: 0, Total: 21},
			{Group: "googlevideo", OK: 0, Total: 19},
		},
		MedianMs: ptr(100), Stability: 1,
	}
	if !two.Key().Less(one.Key()) {
		t.Fatal("два сервиса с большинством должны быть лучше одного полного")
	}
}

func TestAutoLayersComposeMainAndBackup(t *testing.T) {
	a := single("--tlsrec", "1+s")
	b := strategy.New(opt("--fake", "-1"), opt("--ttl", "8"))
	seed := []eval.Score{
		fullScore(a, 10, 10, 100),
		fullScore(b, 8, 10, 100),
	}
	s := NewSearcher(&fakeProvider{}, eval.Config{MaxCandidates: 10}, WithSeed(seed))
	layers := s.AutoLayers(3)
	if len(layers) == 0 {
		t.Fatal("AutoLayers вернул пустой список")
	}
	timeout := opt("-T", "1")
	wantOpts := []strategy.Option{}
	wantOpts = append(wantOpts, a.Options...)
	wantOpts = append(wantOpts, opt("--auto", "t,r,s"))
	wantOpts = append(wantOpts, b.Options...)
	wantOpts = append(wantOpts, timeout)
	want := strategy.New(wantOpts...)
	found := false
	for _, layer := range layers {
		if !strategy.ValidStrict(layer) {
			t.Fatalf("двухслойная стратегия невалидна: %s", layer.Key())
		}
		if !hasOptionEqual(layer, timeout) {
			t.Fatalf("в двухслойной нет -T 1: %s", layer.Key())
		}
		if layer.Equal(want) {
			found = true
		}
	}
	if !found {
		t.Fatalf("среди слоёв нет %s", want.Key())
	}
}

func TestAutoLayersNeedTwoStrategies(t *testing.T) {
	a := single("--tlsrec", "1+s")
	seed := []eval.Score{fullScore(a, 10, 10, 100)}
	s := NewSearcher(&fakeProvider{}, eval.Config{MaxCandidates: 10}, WithSeed(seed))
	if layers := s.AutoLayers(3); len(layers) != 0 {
		t.Fatalf("AutoLayers с одной стратегией вернул %d вариантов, want 0", len(layers))
	}
}

func TestAutoLayersLimit(t *testing.T) {
	seed := []eval.Score{}
	for i := 1; i <= 10; i++ {
		seed = append(seed, fullScore(single("--oob", strconv.Itoa(i)), 10, 10, 100))
	}
	s := NewSearcher(&fakeProvider{}, eval.Config{MaxCandidates: 10}, WithSeed(seed))
	layers := s.AutoLayers(10)
	if len(layers) != AutoLayerLimit {
		t.Fatalf("AutoLayers len = %d, want %d", len(layers), AutoLayerLimit)
	}
	for _, layer := range layers {
		if !strategy.ValidStrict(layer) {
			t.Fatalf("невалидный слой: %s", layer.Key())
		}
	}
}

func TestRunTriesTwoLayerStrategies(t *testing.T) {
	s := NewSearcher(&fakeProvider{}, eval.Config{MaxCandidates: 300}, WithLog(func(string) {}))
	s.Run(context.Background())
	found := false
	for _, sc := range s.Scores() {
		for _, o := range sc.Strategy.Options {
			if strategy.IsAuto(o) {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("Run не попробовал ни одной двухслойной стратегии с --auto")
	}
}

func TestSearcherCapsAndBudget(t *testing.T) {
	for _, caps := range []gen.Caps{{MD5Sig: false}, {MD5Sig: true}} {
		hasBase := false
		for _, s := range gen.BaseOptions(caps) {
			if hasOptionNamed(s, "--md5sig") {
				hasBase = true
			}
		}
		hasPreset := false
		for _, s := range gen.Presets(caps) {
			if hasOptionNamed(s, "--md5sig") {
				hasPreset = true
			}
		}
		if hasBase != caps.MD5Sig || hasPreset != caps.MD5Sig {
			t.Fatalf("Caps.MD5Sig=%v: base=%v preset=%v", caps.MD5Sig, hasBase, hasPreset)
		}
	}

	// Без поддержки --md5sig генератор не тратит на него бюджет.
	evNo := &fakeProvider{}
	cfgNo := eval.Config{MaxCandidates: 80, Caps: gen.Caps{MD5Sig: false}}
	sNo := NewSearcher(evNo, cfgNo, WithLog(func(string) {}))
	sNo.Run(context.Background())
	for _, sc := range sNo.Scores() {
		if hasOptionNamed(sc.Strategy, "--md5sig") {
			t.Fatalf("--md5sig попал в поиск при Caps.MD5Sig=false: %s", sc.Strategy.Key())
		}
	}

	// С поддержкой --md5sig те же кандидаты появляются в пределах бюджета.
	evYes := &fakeProvider{}
	cfgYes := eval.Config{MaxCandidates: 80, Caps: gen.Caps{MD5Sig: true}}
	sYes := NewSearcher(evYes, cfgYes, WithLog(func(string) {}))
	sYes.Run(context.Background())
	found := false
	for _, sc := range sYes.Scores() {
		if hasOptionNamed(sc.Strategy, "--md5sig") {
			found = true
		}
	}
	if !found {
		t.Fatal("при Caps.MD5Sig=true --md5sig не попал в оценённые кандидаты")
	}
}

func TestEvalKnownChecksFullyBeforeSearch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pre.txt")
	if err := os.WriteFile(path, []byte("-d1 -s1+s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	known, err := strategy.ReadStrategies(path)
	if err != nil {
		t.Fatalf("ReadStrategies: %v", err)
	}
	if len(known) != 1 {
		t.Fatalf("ReadStrategies len = %d, want 1", len(known))
	}
	ev := &recordingEval{}
	s := NewSearcher(ev, eval.Config{MaxCandidates: 10}, WithLog(func(string) {}))
	s.EvalKnown(context.Background(), known)
	if len(ev.full) != 1 {
		t.Fatalf("EvaluateFull вызван %d раз, want 1", len(ev.full))
	}
	if ev.full[0].stage != "full" || !ev.full[0].strat.Equal(known[0]) {
		t.Fatalf("EvaluateFull вызов = %+v, want known/full", ev.full[0])
	}
	if len(ev.batches) != 0 {
		t.Fatalf("EvalKnown не должен вызывать EvaluateBatch: %d", len(ev.batches))
	}
	if _, ok := s.Score(known[0]); !ok {
		t.Fatal("известная конфигурация не попала в scores")
	}

	s.Run(context.Background())
	if len(ev.batches) == 0 {
		t.Fatal("Run не вызвал EvaluateBatch")
	}
	for _, batch := range ev.batches {
		for _, strat := range batch {
			if strat.Key() == known[0].Key() {
				t.Fatalf("известная конфигурация оценена повторно в batch: %s", strat.Key())
			}
		}
	}
	if s.Used() > 10 {
		t.Fatalf("Used = %d, want <= 10", s.Used())
	}
}

func TestEvalKnownRespectsBudget(t *testing.T) {
	ev := &recordingEval{}
	s := NewSearcher(ev, eval.Config{MaxCandidates: 2}, WithLog(func(string) {}))
	cands := []strategy.Strategy{
		single("--disorder", "1"),
		single("--oob", "1"),
		single("--fake", "-1"),
	}
	done := s.EvalKnown(context.Background(), cands)
	if len(done) != 2 {
		t.Fatalf("EvalKnown вернул %d, want 2", len(done))
	}
	if s.Used() != 2 {
		t.Fatalf("Used = %d, want 2", s.Used())
	}
	if s.Len() != 2 {
		t.Fatalf("Len = %d, want 2", s.Len())
	}
}

func TestEvalKnownFallsBackToBatchWithoutFull(t *testing.T) {
	ev := &fakeProvider{}
	s := NewSearcher(ev, eval.Config{MaxCandidates: 10}, WithLog(func(string) {}))
	known := strategy.New(opt("--fake", "-1"), opt("--ttl", "8"))
	done := s.EvalKnown(context.Background(), []strategy.Strategy{known})
	if len(done) != 1 {
		t.Fatalf("EvalKnown вернул %d, want 1", len(done))
	}
	sc, ok := s.Score(known)
	if !ok {
		t.Fatal("известная конфигурация не попала в scores")
	}
	if sc.Stage != "full" {
		t.Fatalf("stage = %q, want full", sc.Stage)
	}
}

func TestReadStrategiesShortConfigCountsAsManyOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pre.txt")
	content := "# комментарий\n\n-d1 -s1+s -n \"google.com\" -a1\n\n-o1 -f-1\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgs, err := strategy.ReadStrategies(path)
	if err != nil {
		t.Fatalf("ReadStrategies: %v", err)
	}
	if len(cfgs) != 2 {
		t.Fatalf("ReadStrategies len = %d, want 2", len(cfgs))
	}
	wantFirst := [][]string{{"-d1"}, {"-s1+s"}, {"-n"}, {"google.com"}, {"-a1"}}
	gotFirst := make([][]string, len(cfgs[0].Options))
	for i, o := range cfgs[0].Options {
		gotFirst[i] = o.Tokens()
	}
	if !reflect.DeepEqual(gotFirst, wantFirst) {
		t.Fatalf("options первой строки = %v, want %v", gotFirst, wantFirst)
	}
	if got := strategy.Fmt(cfgs[0]); got != "-d1 -s1+s -n google.com -a1" {
		t.Fatalf("Fmt = %q", got)
	}
	wantSecond := []string{"-o1", "-f-1"}
	if got := strategy.Flatten(cfgs[1]); !reflect.DeepEqual(got, wantSecond) {
		t.Fatalf("Flatten второй строки = %v, want %v", got, wantSecond)
	}
	if got := cfgs[0].Raw; !reflect.DeepEqual(got, []string{"-d1", "-s1+s", "-n", "google.com", "-a1"}) {
		t.Fatalf("Raw = %v", got)
	}

	longOpts := make([]strategy.Option, 0, 10)
	for i := 0; i < 10; i++ {
		longOpts = append(longOpts, opt("-d1"))
	}
	longCfg := eval.Score{
		Strategy:  strategy.New(longOpts...),
		Stage:     "full",
		OK:        10,
		Total:     10,
		ByGroup:   eval.ByGroup{{Group: "youtube", OK: 10, Total: 10}},
		MedianMs:  ptr(300),
		Stability: 1,
	}
	simple := eval.Score{
		Strategy:  single("--tlsrec", "1+s"),
		Stage:     "full",
		OK:        10,
		Total:     10,
		ByGroup:   eval.ByGroup{{Group: "youtube", OK: 10, Total: 10}},
		MedianMs:  ptr(300),
		Stability: 1,
	}
	if len(longCfg.Strategy.Options) <= len(simple.Strategy.Options) {
		t.Fatalf("длинный конфиг должен считаться длиннее: %d vs %d",
			len(longCfg.Strategy.Options), len(simple.Strategy.Options))
	}
	if !simple.Key().Less(longCfg.Key()) {
		t.Fatal("короткий конфиг должен быть лучше длинного при равных метриках")
	}
}

func TestGrowCanonsUnlessOrderedOther(t *testing.T) {
	s := NewSearcher(&fakeProvider{}, eval.Config{MaxCandidates: 10})
	base := eval.Score{Strategy: single("--tlsrec", "1+s")}
	ext := []strategy.Strategy{
		single("--split", "1"),
		single("--tlsrec", "1+s"), // уже есть — пропустить
		strategy.New(opt("--fake", "-1"), opt("--ttl", "8")),
		{},
	}
	got := s.Grow(base, ext)
	if len(got) != 2 {
		t.Fatalf("Grow вернул %d кандидатов, want 2", len(got))
	}
	if got[0].Options[0].Name != "--split" {
		t.Fatalf("Grow должен канонизировать порядок: %s", got[0].Key())
	}
	if !strategy.ValidStrict(got[0]) || !strategy.ValidStrict(got[1]) {
		t.Fatalf("Grow вернул невалидную стратегию: %s / %s", got[0].Key(), got[1].Key())
	}
	if !hasOptionNamed(got[1], "--fake") || !hasOptionNamed(got[1], "--ttl") ||
		!hasOptionNamed(got[1], "--tlsrec") {
		t.Fatalf("Grow потерял параметры составного элемента: %s", got[1].Key())
	}

	ordered := eval.Score{Strategy: strategy.New(
		opt("--tlsrec", "1+s"),
		opt("--auto", "t,r,s"),
		opt("--disorder", "1"),
		opt("-T", "1"),
	)}
	gotOrdered := s.Grow(ordered, []strategy.Strategy{single("--split", "3+s")})
	if len(gotOrdered) != 1 {
		t.Fatalf("Grow для --auto вернул %d, want 1", len(gotOrdered))
	}
	wantOpts := append(append([]strategy.Option(nil), ordered.Strategy.Options...), opt("--split", "3+s"))
	if !strategy.New(wantOpts...).Equal(gotOrdered[0]) {
		t.Fatalf("Grow переупорядочил стратегию с --auto: %s", gotOrdered[0].Key())
	}
}

func TestFrontierPicksBestPerLengthAndOrders(t *testing.T) {
	len1 := single("--disorder", "1")
	len2low := strategy.New(opt("--disorder", "1"), opt("--tlsrec", "1+s"))
	len2high := strategy.New(opt("--disorder", "3+s"), opt("--tlsrec", "2+s"))
	len3 := strategy.New(opt("--disorder", "1"), opt("--disorder", "3+s"), opt("--disorder", "6+s"))
	seed := []eval.Score{
		fullScore(len1, 5, 10, 100),
		fullScore(len2low, 5, 10, 100),
		fullScore(len2high, 10, 10, 100),
		fullScore(len3, 5, 10, 100),
	}
	s := NewSearcher(&fakeProvider{}, eval.Config{MaxCandidates: 10}, WithSeed(seed))
	front := s.Frontier(2)
	if len(front) != 2 {
		t.Fatalf("Frontier(2) len = %d, want 2", len(front))
	}
	if !front[0].Strategy.Equal(len2high) {
		t.Fatalf("Frontier[0] = %s, want лучшую длины 2 (%s)", front[0].Strategy.Key(), len2high.Key())
	}
	if !front[1].Strategy.Equal(len3) {
		t.Fatalf("Frontier[1] = %s, want длину 3 (%s) при равном покрытии", front[1].Strategy.Key(), len3.Key())
	}
	one := s.Frontier(1)
	if len(one) != 1 || !one[0].Strategy.Equal(len2high) {
		t.Fatalf("Frontier(1) = %+v", one)
	}
}

func TestPoolPrefersRankedSinglesThenFallback(t *testing.T) {
	multi := strategy.New(opt("--tlsrec", "1+s"), opt("--disorder", "1"))
	singleDisorder := single("--disorder", "1")
	fakeTTL := strategy.New(opt("--fake", "-1"), opt("--ttl", "8"))
	seed := []eval.Score{
		fullScore(multi, 10, 10, 100),
		fullScore(singleDisorder, 5, 10, 100),
		fullScore(fakeTTL, 3, 10, 100),
	}
	s := NewSearcher(&fakeProvider{}, eval.Config{MaxCandidates: 10, TopK: 3}, WithSeed(seed))
	pool := s.Pool()
	if len(pool) != 3 {
		t.Fatalf("Pool len = %d, want 3 (%v)", len(pool), pool)
	}
	if !pool[0].Equal(singleDisorder) {
		t.Fatalf("pool[0] = %s, want %s", pool[0].Key(), singleDisorder.Key())
	}
	// fake+ttl в раздельной модели — одна базовая группа, как слитная в Python.
	if !pool[1].Equal(fakeTTL) {
		t.Fatalf("pool[1] = %s, want %s", pool[1].Key(), fakeTTL.Key())
	}
	if !pool[2].Equal(gen.FallbackPool[1]) {
		t.Fatalf("pool[2] = %s, want fallback %s", pool[2].Key(), gen.FallbackPool[1].Key())
	}
}

type concurrentFake struct {
	parity int
	mu     sync.Mutex
	calls  int
}

func (c *concurrentFake) EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []eval.Score {
	out := make([]eval.Score, len(strategies))
	var wg sync.WaitGroup
	for i := range strategies {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == c.parity {
				time.Sleep(2 * time.Millisecond)
			}
			out[i] = fakeScoreFor(strategies[i])
		}(i)
	}
	wg.Wait()
	c.mu.Lock()
	c.calls += len(strategies)
	c.mu.Unlock()
	return out
}

func TestRunDeterministicAcrossEvaluatorCompletionOrder(t *testing.T) {
	run := func(parity int) ([]string, int) {
		ev := &concurrentFake{parity: parity}
		cfg := eval.Config{MaxCandidates: 150}
		s := NewSearcher(ev, cfg, WithLog(func(string) {}))
		ranked := s.Run(context.Background())
		keys := make([]string, len(ranked))
		for i, sc := range ranked {
			keys[i] = sc.Strategy.Key()
		}
		return keys, ev.calls
	}
	keysA, callsA := run(0)
	keysB, callsB := run(1)
	if len(keysA) == 0 {
		t.Fatal("поиск не нашёл стратегий")
	}
	if !reflect.DeepEqual(keysA, keysB) {
		t.Fatalf("результат зависит от порядка завершения горутин:\n A: %v\n B: %v", keysA, keysB)
	}
	if callsA != callsB {
		t.Fatalf("число оценок зависит от порядка завершения: %d vs %d", callsA, callsB)
	}
}

func TestRunHonorsTimeBudget(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	cfg := eval.Config{MaxCandidates: 400, TimeBudget: 2 * time.Second}
	var logs []string
	s := NewSearcher(&fakeProvider{}, cfg, WithLog(func(msg string) { logs = append(logs, msg) }))
	s.now = func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	ranked := s.Run(context.Background())
	presets := len(gen.Presets(gen.Caps{}))
	if s.Used() != presets {
		t.Fatalf("Used = %d, want %d (только первая пачка пресетов)", s.Used(), presets)
	}
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "Этап 1:") {
		t.Fatalf("логи этапов = %v, want только этап 1", logs)
	}
	if len(ranked) == 0 {
		t.Fatal("частичный результат после TimeBudget потерян")
	}
}

type cancelAfterEval struct {
	cancel context.CancelFunc
}

func (c *cancelAfterEval) EvaluateBatch(ctx context.Context, strategies []strategy.Strategy) []eval.Score {
	c.cancel()
	out := []eval.Score{}
	for i, s := range strategies {
		if i >= 2 {
			break
		}
		median := 42.0
		out = append(out, eval.Score{
			Strategy:  s,
			Stage:     "full",
			OK:        10,
			Total:     10,
			ByGroup:   eval.ByGroup{{Group: "youtube", OK: 10, Total: 10}},
			MedianMs:  &median,
			Stability: 1.0,
		})
	}
	return out
}

func TestRunReturnsPartialRankingOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var logs []string
	s := NewSearcher(&cancelAfterEval{cancel: cancel}, eval.Config{MaxCandidates: 300},
		WithLog(func(msg string) { logs = append(logs, msg) }))
	ranked := s.Run(ctx)
	if ctx.Err() == nil {
		t.Fatal("ctx должен быть отменён оценщиком")
	}
	if len(ranked) != 2 {
		t.Fatalf("после отмены вернулось %d стратегий, want 2", len(ranked))
	}
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "Этап 1:") {
		t.Fatalf("после отмены логи этапов = %v, want только этап 1", logs)
	}
	for _, sc := range ranked {
		if sc.Coverage() != 1.0 || sc.Stage != "full" {
			t.Fatalf("частичный score = %+v", sc)
		}
	}
}

type sinkRecorder struct {
	mu     sync.Mutex
	events []eval.ProgressEvent
}

func (r *sinkRecorder) Emit(ev eval.ProgressEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *sinkRecorder) snapshot() []eval.ProgressEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]eval.ProgressEvent(nil), r.events...)
}

func TestProgressEventsStageAndBest(t *testing.T) {
	sink := &sinkRecorder{}
	var logs []string
	cfg := eval.Config{MaxCandidates: 300}
	s := NewSearcher(&fakeProvider{}, cfg,
		WithLog(func(msg string) { logs = append(logs, msg) }),
		WithProgressSink(sink),
	)
	ranked := s.Run(context.Background())
	if len(ranked) == 0 {
		t.Fatal("поиск не нашёл стратегий")
	}
	if len(logs) < 3 {
		t.Fatalf("логов этапов слишком мало: %v", logs)
	}
	events := sink.snapshot()
	var stageMsgs []string
	var bestEvents []eval.ProgressEvent
	for _, ev := range events {
		switch ev.Kind {
		case eval.EventStage:
			if ev.Stage != ev.Line {
				t.Fatalf("EventStage Stage=%q != Line=%q", ev.Stage, ev.Line)
			}
			stageMsgs = append(stageMsgs, ev.Stage)
		case eval.EventBest:
			bestEvents = append(bestEvents, ev)
		}
	}
	if !reflect.DeepEqual(stageMsgs, logs) {
		t.Fatalf("события этапов не совпадают с логом:\n events: %v\n log: %v", stageMsgs, logs)
	}
	if len(bestEvents) == 0 {
		t.Fatal("не было ни одного события EventBest")
	}
	for _, ev := range bestEvents {
		if ev.Best == nil || ev.Score == nil || ev.Result.Key() != ev.Best.Strategy.Key() {
			t.Fatalf("неполное событие EventBest: %+v", ev)
		}
		if ev.Best.Stage != "full" || ev.Best.OK <= 0 {
			t.Fatalf("EventBest не для полной рабочей стратегии: %+v", ev.Best)
		}
		if ev.Line != strategy.Fmt(ev.Result) {
			t.Fatalf("EventBest Line=%q, want %q", ev.Line, strategy.Fmt(ev.Result))
		}
	}
	last := bestEvents[len(bestEvents)-1]
	if last.Best.Key().Compare(ranked[0].Key()) != 0 {
		t.Fatalf("последний EventBest = %v, want лучший ranked %v", last.Best.Key(), ranked[0].Key())
	}
}

func TestEndToEndSearchFindsDisorderWithFakeProxy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "2")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	_, httpPort, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", u.Host, err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	launcher := engine.ExecLauncher{Env: []string{
		fakeciadpi.EnvMode + "=" + fakeciadpi.ModeProxy,
		fakeciadpi.EnvHTTPPort + "=" + httpPort,
	}}
	checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		opts.Plaintext = true
		return check.Check(ctx, host, port, opts)
	}

	outDir := t.TempDir()
	jsonlPath := filepath.Join(outDir, "results.jsonl")
	cfg := eval.Config{
		Ciadpi:          exe,
		Workers:         2,
		SiteConcurrency: 3,
		Repeats:         1,
		Timeout:         1,
		MaxCandidates:   80,
		DynamicPorts:    true,
	}
	targets := []eval.Target{
		{Group: "youtube", Host: "a.test"},
		{Group: "youtube", Host: "b.test"},
		{Group: "discord", Host: "c.test"},
	}
	ev, err := eval.NewRealEvaluator(cfg, targets,
		eval.WithJSONL(jsonlPath),
		eval.WithChecker(checker),
		eval.WithLauncher(launcher),
	)
	if err != nil {
		t.Fatalf("NewRealEvaluator: %v", err)
	}
	defer ev.Close()

	s := NewSearcher(ev, cfg, WithLog(func(string) {}))
	ranked := s.Run(context.Background())
	if len(ranked) == 0 {
		t.Fatal("сквозной поиск не нашёл стратегий")
	}
	if ranked[0].Coverage() != 1.0 {
		t.Fatalf("покрытие лучшего = %v, want 1.0", ranked[0].Coverage())
	}
	if !hasOptionNamed(ranked[0].Strategy, "--disorder") {
		t.Fatalf("лучшая стратегия без --disorder: %s", ranked[0].Strategy.Key())
	}
	for _, sc := range s.Scores() {
		if sc.Stage == "full" && !hasOptionNamed(sc.Strategy, "--disorder") {
			t.Fatalf("без --disorder стратегия прошла полную проверку: %s", sc.Strategy.Key())
		}
	}
	if err := ev.Err(); err != nil {
		t.Fatalf("Err evaluator = %v", err)
	}

	loaded, err := eval.LoadJSONL(jsonlPath)
	if err != nil {
		t.Fatalf("LoadJSONL: %v", err)
	}
	scores := s.Scores()
	if len(loaded) != len(scores) {
		t.Fatalf("LoadJSONL вернул %d записей, в поиске %d", len(loaded), len(scores))
	}
	wantKeys := map[string]bool{}
	for _, sc := range scores {
		wantKeys[sc.Strategy.Key()] = true
	}
	for _, sc := range loaded {
		if !wantKeys[sc.Strategy.Key()] {
			t.Fatalf("ключ из results.jsonl не совпал с поиском: %s", sc.Strategy.Key())
		}
	}

	// Resume: загруженные результаты идут seed и не оцениваются повторно.
	ev2 := &fakeProvider{}
	s2 := NewSearcher(ev2, cfg, WithLog(func(string) {}), WithSeed(loaded))
	if s2.Len() != len(scores) {
		t.Fatalf("Len после WithSeed = %d, want %d", s2.Len(), len(scores))
	}
	if got := s2.Eval(context.Background(), []strategy.Strategy{loaded[0].Strategy}, true); len(got) != 0 {
		t.Fatalf("Eval seed-стратегии вернул %d оценок, want 0", len(got))
	}
	if ev2.calls != 0 {
		t.Fatalf("seed-стратегия оценена повторно (%d вызовов)", ev2.calls)
	}
}
