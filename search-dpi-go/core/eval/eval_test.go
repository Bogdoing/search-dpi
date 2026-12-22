package eval

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/engine"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
	"github.com/Bogdoing/search-dpi/search-dpi-go/internal/fakeciadpi"
)

func TestMain(m *testing.M) {
	if code, ok := fakeciadpi.RunIfEnabled(); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func testFakeBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return exe
}

func testFakeLauncher(mode string) engine.ExecLauncher {
	return engine.ExecLauncher{Env: []string{fakeciadpi.EnvMode + "=" + mode}}
}

func testPortBase(t *testing.T) int {
	t.Helper()
	port, err := engine.FreePort()
	if err != nil {
		t.Fatalf("engine.FreePort: %v", err)
	}
	return port
}

type recordingSink struct {
	mu     sync.Mutex
	events []ProgressEvent
}

func (s *recordingSink) Emit(event ProgressEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
}

func (s *recordingSink) snapshot() []ProgressEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ProgressEvent(nil), s.events...)
}

func oneOption(name string, args ...string) strategy.Strategy {
	return strategy.New(strategy.Option{Name: name, Args: args})
}

func TestDefaultConfigMatchesPython(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Ciadpi != "./ciadpi" || cfg.Workers != 3 || cfg.SiteConcurrency != 5 ||
		cfg.Repeats != 2 || cfg.Timeout != 6 || cfg.BodyLimit != 32768 ||
		cfg.ScreenN != 6 || cfg.ScreenMin != 1 || cfg.TopK != 6 ||
		cfg.RefineTop != 2 || cfg.Rounds != 3 || cfg.MaxCandidates != 400 ||
		cfg.PortBase != 21080 || cfg.Top != 15 {
		t.Fatalf("DefaultConfig = %+v", cfg)
	}
	zero := Config{}.Normalized()
	if !reflect.DeepEqual(zero, cfg) {
		t.Fatalf("Config{}.Normalized() = %+v, want %+v", zero, cfg)
	}
	custom := Config{Workers: -1, Timeout: -5, TimeBudget: -time.Second}.Normalized()
	if custom.Workers != DefaultWorkers || custom.Timeout != DefaultTimeout || custom.TimeBudget != 0 {
		t.Fatalf("Normalized отрицательных значений = %+v", custom)
	}
}

func TestExplicitConfigPreservesZeroAndNegativeValues(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Workers = 0
	cfg.MaxCandidates = 0
	cfg.Top = -1
	cfg.Timeout = -2
	cfg.Explicit = true
	got := cfg.Normalized()
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("Explicit Normalized изменил конфигурацию: got %+v, want %+v", got, cfg)
	}
}

func TestScoreMajorityAndCoverageRules(t *testing.T) {
	sc := Score{
		Stage:   "full",
		OK:      13,
		Total:   24,
		ByGroup: ByGroup{{Group: "a", OK: 2, Total: 4}, {Group: "b", OK: 5, Total: 10}, {Group: "c", OK: 6, Total: 10}, {Group: "d", OK: 0, Total: 0}},
	}
	if got := sc.MajorityServices(); got != 1 {
		t.Fatalf("MajorityServices = %d, want 1 (только c; половина не считается)", got)
	}
	for _, group := range []string{"a", "b", "d", "missing"} {
		if sc.IsMajority(group) {
			t.Fatalf("IsMajority(%q) = true, want false", group)
		}
	}
	if !sc.IsMajority("c") {
		t.Fatal("IsMajority(c) = false, want true")
	}
	if got := sc.GroupCov("a"); got != 0.5 {
		t.Fatalf("GroupCov(a) = %v, want 0.5", got)
	}
	if got := sc.GroupCov("missing"); got != 0 {
		t.Fatalf("GroupCov(missing) = %v, want 0", got)
	}
	if got := (Score{}).Coverage(); got != 0 {
		t.Fatalf("Coverage пустого = %v, want 0", got)
	}
}

func TestKeyComparisonOrder(t *testing.T) {
	one := oneOption("--disorder", "1")
	two := strategy.New(
		strategy.Option{Name: "--disorder", Args: []string{"1"}},
		strategy.Option{Name: "--tlsrec", Args: []string{"1+s"}},
	)
	mk := func(stage string, ok, total int, groupOK, groupTotal int, options int, median *float64, stability float64) Score {
		var strat strategy.Strategy
		if options == 1 {
			strat = one
		} else {
			strat = two
		}
		return Score{
			Strategy:  strat,
			Stage:     stage,
			OK:        ok,
			Total:     total,
			ByGroup:   ByGroup{{Group: "youtube", OK: groupOK, Total: groupTotal}},
			MedianMs:  median,
			Stability: stability,
		}
	}
	m := func(v float64) *float64 { return &v }

	simpler := mk("full", 10, 10, 10, 10, 1, m(200), 1)
	complex := mk("full", 10, 10, 10, 10, 2, m(100), 1)
	if !simpler.Key().Less(complex.Key()) {
		t.Fatal("при равном покрытии простая стратегия должна быть лучше, даже с большей задержкой")
	}
	twoServices := mk("full", 11, 21, 11, 21, 1, m(200), 1)
	oneService := mk("full", 5, 10, 5, 10, 1, m(100), 1)
	if !twoServices.Key().Less(oneService.Key()) {
		t.Fatal("сервисы с большинством важнее общего покрытия")
	}
	betterCov := mk("full", 10, 10, 10, 10, 1, m(100), 1)
	worseCov := mk("full", 8, 10, 8, 10, 1, m(100), 1)
	if !betterCov.Key().Less(worseCov.Key()) {
		t.Fatal("большее покрытие должно быть лучше")
	}
	stable := mk("full", 10, 10, 10, 10, 1, m(100), 1)
	unstable := mk("full", 10, 10, 10, 10, 1, m(100), 0.5)
	if !stable.Key().Less(unstable.Key()) {
		t.Fatal("стабильность должна быть лучше при равном покрытии")
	}
	fast := mk("full", 10, 10, 10, 10, 1, m(100), 1)
	slow := mk("full", 10, 10, 10, 10, 1, m(200), 1)
	if !fast.Key().Less(slow.Key()) {
		t.Fatal("меньшая задержка должна быть лучше при равных прочих")
	}
	noMedian := mk("full", 10, 10, 10, 10, 1, nil, 1)
	if !fast.Key().Less(noMedian.Key()) {
		t.Fatal("отсутствие медианы (+Inf) должно быть хуже конечной задержки")
	}
	if !math.IsInf(noMedian.Key().MedianMs, 1) {
		t.Fatalf("MedianMs без медианы = %v, want +Inf", noMedian.Key().MedianMs)
	}
	if fast.Key().Compare(fast.Key()) != 0 || fast.Key().Less(fast.Key()) {
		t.Fatal("Compare ключа с самим собой должен быть 0")
	}
}

func TestRoundToAndAggregateMedianStability(t *testing.T) {
	if got := RoundTo(0.8333333333333334, 6); got != 0.833333 {
		t.Fatalf("RoundTo(5/6, 6) = %v", got)
	}
	if got := RoundTo(0.8333333333333334, 4); got != 0.8333 {
		t.Fatalf("RoundTo(5/6, 4) = %v", got)
	}
	if got := RoundTo(1, 4); got != 1 {
		t.Fatalf("RoundTo(1, 4) = %v", got)
	}
	results := []Result{
		{Target: Target{Group: "youtube", Host: "a.test", Port: 443}, Check: check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 100}},
		{Target: Target{Group: "youtube", Host: "a.test", Port: 443}, Check: check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 140}},
		{Target: Target{Group: "youtube", Host: "b.test", Port: 443}, Check: check.CheckResult{OK: false, Reason: "timeout", Stage: "tls", Ms: 90}},
		{Target: Target{Group: "youtube", Host: "b.test", Port: 443}, Check: check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 500}},
	}
	sc := Aggregate(strategy.New(), "full", results)
	if sc.OK != 3 || sc.Total != 4 {
		t.Fatalf("ok/total = %d/%d, want 3/4", sc.OK, sc.Total)
	}
	if sc.MedianMs == nil || *sc.MedianMs != 140 {
		t.Fatalf("median_ms = %v, want 140", sc.MedianMs)
	}
	if sc.Stability != 0.5 {
		t.Fatalf("stability = %v, want 0.5 (из двух целей полностью прошла одна)", sc.Stability)
	}
	if len(sc.Reasons) != 1 || sc.Reasons[0].Reason != "timeout@tls" || sc.Reasons[0].Count != 1 {
		t.Fatalf("reasons = %+v", sc.Reasons)
	}
}

func TestScoreJSONRoundTripAndLegacyOptions(t *testing.T) {
	median := 120.0
	strat := strategy.New(
		strategy.Option{Name: "--disorder", Args: []string{"1"}},
		strategy.Option{Name: "--tlsrec", Args: []string{"1+s"}},
	)
	sc := Score{
		Strategy:  strat,
		Stage:     "full",
		OK:        3,
		Total:     4,
		ByGroup:   ByGroup{{Group: "youtube", OK: 2, Total: 3}, {Group: "discord", OK: 1, Total: 1}},
		MedianMs:  &median,
		Stability: 0.5,
		Reasons:   []ReasonCount{{Reason: "timeout@tls", Count: 1}},
		Error:     "",
	}
	data, err := json.Marshal(sc)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	back, err := ParseScore(data)
	if err != nil {
		t.Fatalf("ParseScore: %v", err)
	}
	if !reflect.DeepEqual(back, sc) {
		t.Fatalf("roundtrip:\n got: %#v\nwant: %#v", back, sc)
	}

	// Старая слитная запись Python в одной строке options разделяется на
	// отдельные Option (ADR-1); однотокенные короткие флаги pre-config
	// сохраняются как есть.
	legacy := []byte(`{"args":"--fake -1 --ttl 8 -d1 -a1 --nope","options":[["--fake","-1","--ttl","8"],["-d1"],["-a1"],["--nope"]],"stage":"full","ok":1,"total":1,"coverage":1,"by_group":{"youtube":[1,1]},"majority_services":1,"median_ms":1,"stability":1,"reasons":{},"error":null}`)
	legacyScore, err := ParseScore(legacy)
	if err != nil {
		t.Fatalf("ParseScore legacy: %v", err)
	}
	wantOptions := [][]string{
		{"--fake", "-1"},
		{"--ttl", "8"},
		{"-d1"},
		{"-a1"},
		{"--nope"},
	}
	if got := strategyTokens(legacyScore.Strategy); !reflect.DeepEqual(got, wantOptions) {
		t.Fatalf("legacy options:\n got: %#v\nwant: %#v", got, wantOptions)
	}
	if strings.Contains(legacyScore.Strategy.Key(), "--udp-fake") {
		t.Fatalf("-a1 не должен превращаться в --udp-fake при чтении JSONL: %q", legacyScore.Strategy.Key())
	}
}

func TestScoreMarshalJSONMatchesPythonBytes(t *testing.T) {
	median140 := 140.0
	median143 := 143.25
	cases := []struct {
		name  string
		score Score
		want  string
	}{
		{
			name: "группы, причины и кириллица",
			score: Score{
				Strategy:  oneOption("--tlsrec", "1+s"),
				Stage:     "full",
				OK:        3,
				Total:     4,
				ByGroup:   ByGroup{{Group: "youtube", OK: 2, Total: 3}, {Group: "discord", OK: 1, Total: 1}},
				MedianMs:  &median140,
				Stability: 0.5,
				Reasons:   []ReasonCount{{Reason: "timeout@tls", Count: 1}},
				Error:     "ошибка",
			},
			want: `{"args": "--tlsrec 1+s", "options": [["--tlsrec", "1+s"]], "stage": "full", "ok": 3, "total": 4, "coverage": 0.75, "by_group": {"youtube": [2, 3], "discord": [1, 1]}, "majority_services": 2, "median_ms": 140.0, "stability": 0.5, "reasons": {"timeout@tls": 1}, "error": "ошибка"}`,
		},
		{
			name: "пустой score",
			score: Score{
				Stage: "screen",
			},
			want: `{"args": "", "options": [], "stage": "screen", "ok": 0, "total": 0, "coverage": 0.0, "by_group": {}, "majority_services": 0, "median_ms": null, "stability": 0.0, "reasons": {}, "error": null}`,
		},
		{
			name: "несколько параметров и округление",
			score: Score{
				Strategy: strategy.New(
					strategy.Option{Name: "--fake", Args: []string{"-1"}},
					strategy.Option{Name: "--ttl", Args: []string{"8"}},
					strategy.Option{Name: "--tlsrec", Args: []string{"1+s"}},
				),
				Stage:     "full",
				OK:        2,
				Total:     3,
				ByGroup:   ByGroup{{Group: "youtube", OK: 1, Total: 2}, {Group: "discord", OK: 1, Total: 1}},
				MedianMs:  &median143,
				Stability: 0.8333333333333334,
				Reasons:   []ReasonCount{{Reason: "timeout@tls", Count: 1}, {Reason: "reset@http", Count: 0}},
			},
			want: `{"args": "--fake -1 --ttl 8 --tlsrec 1+s", "options": [["--fake", "-1"], ["--ttl", "8"], ["--tlsrec", "1+s"]], "stage": "full", "ok": 2, "total": 3, "coverage": 0.6667, "by_group": {"youtube": [1, 2], "discord": [1, 1]}, "majority_services": 1, "median_ms": 143.25, "stability": 0.8333, "reasons": {"timeout@tls": 1, "reset@http": 0}, "error": null}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.score.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("JSON не совпал с json.dumps(ensure_ascii=False):\n got: %s\nwant: %s", got, tc.want)
			}
		})
	}

	// appendScoreJSONL пишет ту же строку и ровно "\n" в конце.
	path := filepath.Join(t.TempDir(), "results.jsonl")
	if err := appendScoreJSONL(path, cases[0].score); err != nil {
		t.Fatalf("appendScoreJSONL: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != cases[0].want+"\n" {
		t.Fatalf("JSONL =\n%q\nwant\n%q", data, cases[0].want+"\n")
	}
}

func TestLoadJSONLOrderDuplicatesAndErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.jsonl")
	if got, err := LoadJSONL(missing); err != nil || len(got) != 0 {
		t.Fatalf("LoadJSONL(missing) = %v, %v; want empty, nil", got, err)
	}
	a := strategy.New(strategy.Option{Name: "--disorder", Args: []string{"1"}})
	b := strategy.New(strategy.Option{Name: "--tlsrec", Args: []string{"1+s"}})
	line := func(s strategy.Strategy, ok int) string {
		data, err := json.Marshal(Score{Strategy: s, Stage: "full", OK: ok, Total: 10})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	path := filepath.Join(dir, "results.jsonl")
	content := line(a, 1) + "\n\n" + line(b, 2) + "\n" + line(a, 3) + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadJSONL(path)
	if err != nil {
		t.Fatalf("LoadJSONL: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadJSONL len = %d, want 2", len(got))
	}
	if got[0].Strategy.Key() != a.Key() || got[0].OK != 3 {
		t.Fatalf("первая запись должна обновиться на месте: %+v", got[0])
	}
	if got[1].Strategy.Key() != b.Key() || got[1].OK != 2 {
		t.Fatalf("вторая запись = %+v", got[1])
	}
	badPath := filepath.Join(dir, "bad.jsonl")
	if err := os.WriteFile(badPath, []byte(line(a, 1)+"\n{broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadJSONL(badPath)
	if err == nil || !strings.Contains(err.Error(), badPath+":2:") {
		t.Fatalf("LoadJSONL ошибка = %v, want путь:2", err)
	}
}

func TestPickScreenRoundRobin(t *testing.T) {
	targets := []Target{
		{Group: "youtube", Host: "y1", Port: 443},
		{Group: "youtube", Host: "y2", Port: 443},
		{Group: "youtube", Host: "y3", Port: 443},
		{Group: "discord", Host: "d1", Port: 443},
		{Group: "discord", Host: "d2", Port: 443},
		{Group: "telegram", Host: "t1", Port: 443},
	}
	got := pickScreen(targets, 4)
	wantHosts := []string{"y1", "d1", "t1", "y2"}
	gotHosts := make([]string, len(got))
	for i, target := range got {
		gotHosts[i] = target.Host
	}
	if !reflect.DeepEqual(gotHosts, wantHosts) {
		t.Fatalf("pickScreen(n=4) = %v, want %v", gotHosts, wantHosts)
	}
	all := pickScreen(targets, 100)
	if len(all) != len(targets) {
		t.Fatalf("pickScreen(n=100) len = %d, want %d", len(all), len(targets))
	}
	if got := pickScreen(targets, 0); len(got) != 0 {
		t.Fatalf("pickScreen(n=0) = %v, want empty", got)
	}
	if got := pickScreen(nil, 5); len(got) != 0 {
		t.Fatalf("pickScreen(nil) = %v, want empty", got)
	}
}

func TestEvaluateFullUsesAllTargetsAndRepeats(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		mu.Lock()
		calls = append(calls, host)
		mu.Unlock()
		return check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 1, Status: 200}
	}
	cfg := DefaultConfig()
	cfg.Ciadpi = testFakeBinary(t)
	cfg.Workers = 1
	cfg.PortBase = testPortBase(t)
	cfg.Repeats = 2
	cfg.Timeout = 1
	targets := []Target{{Group: "youtube", Host: "a.test"}, {Group: "discord", Host: "b.test"}}
	ev, err := NewRealEvaluator(cfg, targets,
		WithChecker(checker),
		WithLauncher(testFakeLauncher(fakeciadpi.ModeEngine)),
	)
	if err != nil {
		t.Fatalf("NewRealEvaluator: %v", err)
	}
	defer ev.Close()
	sc := ev.EvaluateFull(context.Background(), oneOption("--tlsrec", "1+s"), "")
	if sc.Stage != "verify" {
		t.Fatalf("stage = %q, want verify", sc.Stage)
	}
	if sc.OK != 4 || sc.Total != 4 {
		t.Fatalf("ok/total = %d/%d, want 4/4", sc.OK, sc.Total)
	}
	sort.Strings(calls)
	wantCalls := []string{"a.test", "a.test", "b.test", "b.test"}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("вызовы checker = %v, want %v", calls, wantCalls)
	}
	if err := ev.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
	// Проверка без скрининга: второй вызов с явным stage тоже идёт по всем
	// целям.
	sc2 := ev.EvaluateFull(context.Background(), oneOption("--disorder", "1"), "full")
	if sc2.Stage != "full" || sc2.OK != 4 || sc2.Total != 4 {
		t.Fatalf("EvaluateFull stage=full: %+v", sc2)
	}
}

func TestEvaluateBatchScreenThenFullAndRecord(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		mu.Lock()
		counts[host]++
		mu.Unlock()
		return check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 10, Status: 200}
	}
	jsonlPath := filepath.Join(t.TempDir(), "results.jsonl")
	sink := &recordingSink{}
	cfg := DefaultConfig()
	cfg.Ciadpi = testFakeBinary(t)
	cfg.Workers = 1
	cfg.PortBase = testPortBase(t)
	cfg.SiteConcurrency = 2
	cfg.ScreenN = 2
	cfg.ScreenMin = 1
	cfg.Repeats = 2
	cfg.Timeout = 1
	targets := []Target{
		{Group: "youtube", Host: "a.test"},
		{Group: "youtube", Host: "b.test"},
		{Group: "discord", Host: "c.test"},
		{Group: "discord", Host: "d.test"},
	}
	ev, err := NewRealEvaluator(cfg, targets,
		WithChecker(checker),
		WithLauncher(testFakeLauncher(fakeciadpi.ModeEngine)),
		WithJSONL(jsonlPath),
		WithProgressSink(sink),
	)
	if err != nil {
		t.Fatalf("NewRealEvaluator: %v", err)
	}
	defer ev.Close()
	strat := oneOption("--disorder", "1")
	got := ev.EvaluateBatch(context.Background(), []strategy.Strategy{strat})
	if len(got) != 1 {
		t.Fatalf("EvaluateBatch len = %d, want 1", len(got))
	}
	sc := got[0]
	if sc.Stage != "full" || sc.OK != 8 || sc.Total != 8 {
		t.Fatalf("score = stage %q %d/%d, want full 8/8", sc.Stage, sc.OK, sc.Total)
	}
	if sc.MajorityServices() != 2 || sc.Stability != 1 {
		t.Fatalf("majority/stability = %d/%v", sc.MajorityServices(), sc.Stability)
	}
	// Скрининг: 2 цели (a.test и c.test) по 1 повтору; полная: 4 цели × 2.
	if counts["a.test"] != 1+2 || counts["c.test"] != 1+2 || counts["b.test"] != 2 || counts["d.test"] != 2 {
		t.Fatalf("counts = %v", counts)
	}
	events := sink.snapshot()
	if len(events) != 1 {
		t.Fatalf("событий прогресса = %d, want 1", len(events))
	}
	evt := events[0]
	if evt.Kind != EventProgress || evt.Done != 1 || evt.Total != 1 || evt.Stage != "full" {
		t.Fatalf("событие = %+v", evt)
	}
	if !strings.Contains(evt.Note, "8/8 (100%)") {
		t.Fatalf("note = %q", evt.Note)
	}
	if !strings.HasPrefix(evt.Line, "[1/1] ") || !strings.Contains(evt.Line, "--disorder 1") {
		t.Fatalf("line = %q", evt.Line)
	}
	if evt.Score == nil || evt.Result.Key() != strat.Key() {
		t.Fatalf("в событии нет score/strategy: %+v", evt)
	}
	loaded, err := LoadJSONL(jsonlPath)
	if err != nil {
		t.Fatalf("LoadJSONL: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Stage != "full" || loaded[0].OK != 8 || loaded[0].Total != 8 {
		t.Fatalf("JSONL после оценки = %+v", loaded)
	}
	if err := ev.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
}

func TestEvaluateBatchScreenFailureSkipsFull(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		mu.Lock()
		calls++
		mu.Unlock()
		return check.CheckResult{OK: false, Reason: "timeout", Stage: "tls", Ms: 5}
	}
	sink := &recordingSink{}
	cfg := DefaultConfig()
	cfg.Ciadpi = testFakeBinary(t)
	cfg.Workers = 1
	cfg.PortBase = testPortBase(t)
	cfg.SiteConcurrency = 3
	cfg.ScreenN = 6
	cfg.Repeats = 2
	cfg.Timeout = 1
	targets := []Target{
		{Group: "youtube", Host: "a.test"},
		{Group: "discord", Host: "b.test"},
	}
	ev, err := NewRealEvaluator(cfg, targets,
		WithChecker(checker),
		WithLauncher(testFakeLauncher(fakeciadpi.ModeEngine)),
		WithProgressSink(sink),
	)
	if err != nil {
		t.Fatalf("NewRealEvaluator: %v", err)
	}
	defer ev.Close()
	got := ev.EvaluateBatch(context.Background(), []strategy.Strategy{oneOption("--fake", "-1")})
	if len(got) != 1 {
		t.Fatalf("EvaluateBatch len = %d, want 1", len(got))
	}
	sc := got[0]
	if sc.Stage != "screen" || sc.OK != 0 || sc.Total != 2 {
		t.Fatalf("score = stage %q %d/%d, want screen 0/2", sc.Stage, sc.OK, sc.Total)
	}
	if calls != 2 {
		t.Fatalf("checker вызван %d раз, want 2 (полная проверка не должна запускаться)", calls)
	}
	if len(sc.Reasons) != 1 || sc.Reasons[0].Reason != "timeout@tls" || sc.Reasons[0].Count != 2 {
		t.Fatalf("reasons = %+v", sc.Reasons)
	}
	events := sink.snapshot()
	if len(events) != 1 || events[0].Note != "отсев" {
		t.Fatalf("events = %+v", events)
	}
	if !strings.Contains(events[0].Line, "отсев") {
		t.Fatalf("line = %q", events[0].Line)
	}
}

func TestEvaluateBatchRetriesEngineErrorAndRecordsInvalid(t *testing.T) {
	checkerCalled := false
	checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		checkerCalled = true
		return check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 1, Status: 200}
	}
	sink := &recordingSink{}
	cfg := DefaultConfig()
	cfg.Ciadpi = testFakeBinary(t)
	cfg.Workers = 1
	cfg.PortBase = testPortBase(t)
	cfg.Timeout = 1
	targets := []Target{{Group: "youtube", Host: "a.test"}}
	ev, err := NewRealEvaluator(cfg, targets,
		WithChecker(checker),
		WithLauncher(testFakeLauncher(fakeciadpi.ModeEngine)),
		WithProgressSink(sink),
	)
	if err != nil {
		t.Fatalf("NewRealEvaluator: %v", err)
	}
	defer ev.Close()
	bad := strategy.New(strategy.Option{Name: "--bad"})
	got := ev.EvaluateBatch(context.Background(), []strategy.Strategy{bad})
	if len(got) != 1 {
		t.Fatalf("EvaluateBatch len = %d, want 1", len(got))
	}
	sc := got[0]
	if sc.Stage != "invalid" {
		t.Fatalf("stage = %q, want invalid", sc.Stage)
	}
	if !strings.Contains(sc.Error, "завершился с кодом 2") || !strings.Contains(sc.Error, "unknown option") {
		t.Fatalf("error = %q", sc.Error)
	}
	if checkerCalled {
		t.Fatal("checker не должен вызываться при ошибке запуска ciadpi")
	}
	events := sink.snapshot()
	if len(events) != 1 || !strings.HasPrefix(events[0].Note, "invalid: ") {
		t.Fatalf("events = %+v", events)
	}
}

func TestEvaluateBatchCancellation(t *testing.T) {
	t.Run("отменённый ctx до старта", func(t *testing.T) {
		checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
			t.Fatal("checker не должен вызываться")
			return check.CheckResult{}
		}
		cfg := DefaultConfig()
		cfg.Ciadpi = testFakeBinary(t)
		cfg.Workers = 1
		cfg.PortBase = testPortBase(t)
		ev, err := NewRealEvaluator(cfg, []Target{{Group: "youtube", Host: "a.test"}},
			WithChecker(checker), WithLauncher(testFakeLauncher(fakeciadpi.ModeEngine)))
		if err != nil {
			t.Fatalf("NewRealEvaluator: %v", err)
		}
		defer ev.Close()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got := ev.EvaluateBatch(ctx, []strategy.Strategy{oneOption("--disorder", "1"), oneOption("--tlsrec", "1+s")})
		if len(got) != 0 {
			t.Fatalf("отменённая пачка вернула %d результатов, want 0", len(got))
		}
	})

	t.Run("отмена во время проверки даёт aborted", func(t *testing.T) {
		started := make(chan struct{})
		var once sync.Once
		checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
			once.Do(func() { close(started) })
			<-ctx.Done()
			return check.CheckResult{OK: false, Reason: check.ReasonAborted, Stage: check.StageConnect}
		}
		cfg := DefaultConfig()
		cfg.Ciadpi = testFakeBinary(t)
		cfg.Workers = 1
		cfg.PortBase = testPortBase(t)
		cfg.SiteConcurrency = 1
		cfg.Timeout = 1
		ev, err := NewRealEvaluator(cfg, []Target{{Group: "youtube", Host: "a.test"}},
			WithChecker(checker), WithLauncher(testFakeLauncher(fakeciadpi.ModeEngine)))
		if err != nil {
			t.Fatalf("NewRealEvaluator: %v", err)
		}
		defer ev.Close()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan []Score, 1)
		go func() {
			done <- ev.EvaluateBatch(ctx, []strategy.Strategy{oneOption("--disorder", "1")})
		}()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("checker не начал проверку")
		}
		cancel()
		select {
		case got := <-done:
			if len(got) != 1 {
				t.Fatalf("ожидался один частичный score, got %d", len(got))
			}
			if got[0].Stage != "screen" || got[0].OK != 0 || got[0].Total != 1 {
				t.Fatalf("score при отмене = %+v", got[0])
			}
			if len(got[0].Reasons) != 1 || got[0].Reasons[0].Reason != "aborted@connect" {
				t.Fatalf("reasons при отмене = %+v", got[0].Reasons)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("EvaluateBatch не завершился после отмены ctx")
		}
	})
}

func TestEvaluateBatchDeterministicAggregationWithReorderedChecks(t *testing.T) {
	// Медленная цель завершается позже быстрой; агрегат и порядок стратегий
	// не должны зависеть от порядка завершения проверок.
	checker := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		if host == "slow.test" {
			time.Sleep(30 * time.Millisecond)
		}
		return check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 10, Status: 200}
	}
	cfg := DefaultConfig()
	cfg.Ciadpi = testFakeBinary(t)
	cfg.Workers = 1
	cfg.DynamicPorts = true
	cfg.PortBase = 21080
	cfg.SiteConcurrency = 2
	cfg.ScreenN = 2
	cfg.Repeats = 1
	cfg.Timeout = 1
	targets := []Target{
		{Group: "youtube", Host: "slow.test"},
		{Group: "discord", Host: "fast.test"},
	}
	ev, err := NewRealEvaluator(cfg, targets,
		WithChecker(checker), WithLauncher(testFakeLauncher(fakeciadpi.ModeEngine)))
	if err != nil {
		t.Fatalf("NewRealEvaluator: %v", err)
	}
	defer ev.Close()
	strategies := []strategy.Strategy{
		oneOption("--disorder", "1"),
		oneOption("--split", "1+s"),
		oneOption("--tlsrec", "1+s"),
	}
	got := ev.EvaluateBatch(context.Background(), strategies)
	if len(got) != len(strategies) {
		t.Fatalf("len = %d, want %d", len(got), len(strategies))
	}
	for i, sc := range got {
		if !sc.Strategy.Equal(strategies[i]) {
			t.Fatalf("score[%d].strategy = %q, want %q", i, sc.Strategy.Key(), strategies[i].Key())
		}
		if sc.OK != 2 || sc.Total != 2 || sc.MedianMs == nil || *sc.MedianMs != 10 {
			t.Fatalf("score[%d] = %+v", i, sc)
		}
	}
	// Повторный прогон даёт те же значения (порядок входных стратегий).
	got2 := ev.EvaluateBatch(context.Background(), strategies)
	if len(got2) != len(got) {
		t.Fatalf("повтор len = %d", len(got2))
	}
	for i := range got {
		if !got2[i].Strategy.Equal(got[i].Strategy) || got2[i].OK != got[i].OK ||
			got2[i].Total != got[i].Total || got2[i].Stability != got[i].Stability {
			t.Fatalf("повтор score[%d] = %+v, want %+v", i, got2[i], got[i])
		}
	}
}

func TestRealEvaluatorErrOnClosedPool(t *testing.T) {
	checkerCalled := false
	cfg := DefaultConfig()
	cfg.Workers = 1
	ev, err := NewRealEvaluator(cfg, []Target{{Group: "youtube", Host: "a.test"}},
		WithChecker(func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
			checkerCalled = true
			return check.CheckResult{OK: true, Reason: "ok", Stage: "http", Ms: 1, Status: 200}
		}))
	if err != nil {
		t.Fatalf("NewRealEvaluator: %v", err)
	}
	ev.Close()
	// Повторный Close безопасен.
	ev.Close()

	// EvaluateBatch после Close не паникует: кандидаты пропускаются, ошибка
	// пула сохраняется в Err.
	got := ev.EvaluateBatch(context.Background(), []strategy.Strategy{oneOption("--disorder", "1")})
	if len(got) != 0 {
		t.Fatalf("EvaluateBatch после Close вернул %d оценок, want 0", len(got))
	}
	if !errors.Is(ev.Err(), engine.ErrPoolClosed) {
		t.Fatalf("Err() = %v, want ErrPoolClosed", ev.Err())
	}
	if checkerCalled {
		t.Fatal("checker не должен вызываться после закрытия пула")
	}

	// EvaluateFull после Close возвращает invalid с причиной, а не падает.
	sc := ev.EvaluateFull(context.Background(), oneOption("--tlsrec", "1+s"), "full")
	if sc.Stage != "invalid" || !strings.Contains(sc.Error, engine.ErrPoolClosed.Error()) {
		t.Fatalf("EvaluateFull после Close = %+v, want invalid с ошибкой пула", sc)
	}
	if checkerCalled {
		t.Fatal("checker не должен вызываться в EvaluateFull после Close")
	}
}
