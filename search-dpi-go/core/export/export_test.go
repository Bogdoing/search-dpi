package export_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/export"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

func goldenPath(name string) string {
	return filepath.Join("..", "..", "testdata", "golden", name)
}

type goldenScore struct {
	Strategy  [][]string           `json:"strategy"`
	Stage     string               `json:"stage"`
	OK        int                  `json:"ok"`
	Total     int                  `json:"total"`
	ByGroup   [][2]json.RawMessage `json:"by_group"`
	MedianMs  *float64             `json:"median_ms"`
	Stability float64              `json:"stability"`
	Reasons   [][2]json.RawMessage `json:"reasons"`
	Error     *string              `json:"error"`
}

type goldenExportCase struct {
	Name   string            `json:"name"`
	Scores []goldenScore     `json:"scores"`
	Groups []string          `json:"groups"`
	Top    int               `json:"top"`
	Files  map[string]string `json:"files"`
	Logged []string          `json:"logged"`
}

type goldenExport struct {
	Cases  []goldenExportCase `json:"cases"`
	Verify struct {
		Rows []struct {
			Strategy [][]string `json:"strategy"`
			Group    string     `json:"group"`
			OK       int        `json:"ok"`
			Total    int        `json:"total"`
		} `json:"rows"`
		Text string `json:"text"`
	} `json:"verify"`
	JSONL struct {
		CleanLine           string      `json:"clean_line"`
		LegacyLine          string      `json:"legacy_line"`
		LegacySeparatedLine string      `json:"legacy_separated_line"`
		CleanScore          goldenScore `json:"clean_score"`
		LegacyScore         goldenScore `json:"legacy_score"`
	} `json:"jsonl"`
}

func strategyFromOptions(t *testing.T, options [][]string) strategy.Strategy {
	t.Helper()
	out := make([]strategy.Option, 0, len(options))
	for _, row := range options {
		if len(row) == 0 {
			t.Fatalf("пустая опция в golden: %#v", options)
		}
		out = append(out, strategy.Option{
			Name: row[0],
			Args: append([]string(nil), row[1:]...),
		})
	}
	return strategy.Strategy{Options: out}
}

func scoreFromGolden(t *testing.T, g goldenScore) eval.Score {
	t.Helper()
	byGroup := make(eval.ByGroup, 0, len(g.ByGroup))
	for _, pair := range g.ByGroup {
		var group string
		var counts []int
		if err := json.Unmarshal(pair[0], &group); err != nil {
			t.Fatalf("by_group key: %v", err)
		}
		if err := json.Unmarshal(pair[1], &counts); err != nil {
			t.Fatalf("by_group value: %v", err)
		}
		if len(counts) != 2 {
			t.Fatalf("by_group[%q] = %v, want [ok,total]", group, counts)
		}
		byGroup = append(byGroup, eval.GroupResult{Group: group, OK: counts[0], Total: counts[1]})
	}
	reasons := make([]eval.ReasonCount, 0, len(g.Reasons))
	for _, pair := range g.Reasons {
		var reason string
		var count int
		if err := json.Unmarshal(pair[0], &reason); err != nil {
			t.Fatalf("reasons key: %v", err)
		}
		if err := json.Unmarshal(pair[1], &count); err != nil {
			t.Fatalf("reasons value: %v", err)
		}
		reasons = append(reasons, eval.ReasonCount{Reason: reason, Count: count})
	}
	errText := ""
	if g.Error != nil {
		errText = *g.Error
	}
	return eval.Score{
		Strategy:  strategyFromOptions(t, g.Strategy),
		Stage:     g.Stage,
		OK:        g.OK,
		Total:     g.Total,
		ByGroup:   byGroup,
		MedianMs:  g.MedianMs,
		Stability: g.Stability,
		Reasons:   reasons,
		Error:     errText,
	}
}

func loadGoldenExport(t *testing.T) goldenExport {
	t.Helper()
	data, err := os.ReadFile(goldenPath("export.json"))
	if err != nil {
		t.Fatalf("ReadFile golden: %v", err)
	}
	var g goldenExport
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatalf("Unmarshal golden: %v", err)
	}
	return g
}

func TestExportGolden(t *testing.T) {
	g := loadGoldenExport(t)
	expectedFiles := []string{
		"by_group.txt", "combined.txt", "report.csv",
		"report.json", "strategies.txt", "strategies_phone.txt",
	}
	for _, tc := range g.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			out := t.TempDir()
			scores := make([]eval.Score, 0, len(tc.Scores))
			for _, gs := range tc.Scores {
				scores = append(scores, scoreFromGolden(t, gs))
			}
			logged := []string{}
			if err := export.Export(out, scores, tc.Groups, tc.Top, func(msg string) {
				logged = append(logged, msg)
			}); err != nil {
				t.Fatalf("Export: %v", err)
			}
			if !reflect.DeepEqual(logged, append([]string{}, tc.Logged...)) {
				t.Fatalf("log = %#v, want %#v", logged, tc.Logged)
			}
			entries, err := os.ReadDir(out)
			if err != nil {
				t.Fatalf("ReadDir: %v", err)
			}
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			sort.Strings(names)
			if !reflect.DeepEqual(names, expectedFiles) {
				t.Fatalf("files = %v, want %v", names, expectedFiles)
			}
			for _, name := range expectedFiles {
				data, err := os.ReadFile(filepath.Join(out, name))
				if err != nil {
					t.Fatalf("ReadFile(%s): %v", name, err)
				}
				// Python-эталон в golden нормализован к \n (read_text); Go
				// обязан писать UTF-8 без BOM и только \n на всех ОС.
				if strings.Contains(string(data), "\r") {
					t.Fatalf("%s содержит CR: %q", name, data)
				}
				if strings.HasPrefix(string(data), "\xef\xbb\xbf") {
					t.Fatalf("%s содержит BOM", name)
				}
				if string(data) != tc.Files[name] {
					t.Fatalf("%s не совпадает с golden:\n got %q\nwant %q",
						name, string(data), tc.Files[name])
				}
			}
		})
	}
}

func TestExportVerifyGolden(t *testing.T) {
	g := loadGoldenExport(t)
	rows := make([]export.VerifyRow, 0, len(g.Verify.Rows))
	for _, r := range g.Verify.Rows {
		rows = append(rows, export.VerifyRow{
			Strategy: strategyFromOptions(t, r.Strategy),
			Group:    r.Group,
			OK:       r.OK,
			Total:    r.Total,
		})
	}
	out := t.TempDir()
	if err := export.WriteVerify(out, rows); err != nil {
		t.Fatalf("WriteVerify: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(out, "verify.txt"))
	if err != nil {
		t.Fatalf("ReadFile verify.txt: %v", err)
	}
	if string(data) != g.Verify.Text {
		t.Fatalf("verify.txt = %q, want %q", data, g.Verify.Text)
	}

	empty := t.TempDir()
	if err := export.WriteVerify(empty, nil); err != nil {
		t.Fatalf("WriteVerify(empty): %v", err)
	}
	data, err = os.ReadFile(filepath.Join(empty, "verify.txt"))
	if err != nil || len(data) != 0 {
		t.Fatalf("verify.txt пустой: data=%q err=%v", data, err)
	}
}

func assertScoreMatchesGolden(t *testing.T, got eval.Score, want goldenScore, label string) {
	t.Helper()
	wantScore := scoreFromGolden(t, want)
	if strategy.Fmt(got.Strategy) != strategy.Fmt(wantScore.Strategy) {
		t.Fatalf("%s: args = %q, want %q", label, strategy.Fmt(got.Strategy), strategy.Fmt(wantScore.Strategy))
	}
	if got.Stage != wantScore.Stage || got.OK != wantScore.OK || got.Total != wantScore.Total ||
		got.Stability != wantScore.Stability {
		t.Fatalf("%s: поля не совпали: %#v vs %#v", label, got, wantScore)
	}
	if !reflect.DeepEqual(got.ByGroup, wantScore.ByGroup) {
		t.Fatalf("%s: by_group = %#v, want %#v", label, got.ByGroup, wantScore.ByGroup)
	}
	if (got.MedianMs == nil) != (wantScore.MedianMs == nil) ||
		(got.MedianMs != nil && *got.MedianMs != *wantScore.MedianMs) {
		t.Fatalf("%s: median_ms = %v, want %v", label, got.MedianMs, wantScore.MedianMs)
	}
	if !reflect.DeepEqual(got.Reasons, wantScore.Reasons) {
		t.Fatalf("%s: reasons = %#v, want %#v", label, got.Reasons, wantScore.Reasons)
	}
	if got.Error != wantScore.Error {
		t.Fatalf("%s: error = %q, want %q", label, got.Error, wantScore.Error)
	}
}

func TestJSONLCompatibilityWithPython(t *testing.T) {
	g := loadGoldenExport(t)

	clean, err := eval.ParseScore([]byte(g.JSONL.CleanLine))
	if err != nil {
		t.Fatalf("ParseScore(clean_line): %v", err)
	}
	assertScoreMatchesGolden(t, clean, g.JSONL.CleanScore, "clean")
	cleanJSON, err := clean.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON(clean): %v", err)
	}
	if string(cleanJSON) != g.JSONL.CleanLine {
		t.Fatalf("clean JSONL не совпал:\n got %s\nwant %s", cleanJSON, g.JSONL.CleanLine)
	}

	// Строка старого Python-формата хранит слитную опцию --fake -1 --ttl 8.
	legacy, err := eval.ParseScore([]byte(g.JSONL.LegacyLine))
	if err != nil {
		t.Fatalf("ParseScore(legacy_line): %v", err)
	}
	assertScoreMatchesGolden(t, legacy, g.JSONL.LegacyScore, "legacy")
	wantLegacyOptions := []strategy.Option{
		{Name: "--fake", Args: []string{"-1"}},
		{Name: "--ttl", Args: []string{"8"}},
	}
	if !reflect.DeepEqual(legacy.Strategy.Options, wantLegacyOptions) {
		t.Fatalf("legacy options = %#v, want %#v", legacy.Strategy.Options, wantLegacyOptions)
	}
	legacyJSON, err := legacy.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON(legacy): %v", err)
	}
	if string(legacyJSON) != g.JSONL.LegacySeparatedLine {
		t.Fatalf("legacy JSONL (раздельная модель) не совпал:\n got %s\nwant %s",
			legacyJSON, g.JSONL.LegacySeparatedLine)
	}
	// Файл, записанный Go (раздельные options), читается обратно без потерь.
	reparsed, err := eval.ParseScore(legacyJSON)
	if err != nil {
		t.Fatalf("ParseScore(Go legacy JSON): %v", err)
	}
	assertScoreMatchesGolden(t, reparsed, g.JSONL.LegacyScore, "legacy reparsed")
	if !reflect.DeepEqual(reparsed.Strategy.Options, wantLegacyOptions) {
		t.Fatalf("reparsed options = %#v, want %#v", reparsed.Strategy.Options, wantLegacyOptions)
	}

	// Файл, созданный Python-версией (две строки разных форматов), и
	// замена повтора ключа на месте первого появления.
	file := filepath.Join(t.TempDir(), "results.jsonl")
	dupScore := clean
	dupScore.OK++
	dupLine, err := dupScore.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Join([]string{g.JSONL.CleanLine, "", g.JSONL.LegacyLine, string(dupLine)}, "\n") + "\n"
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := export.LoadJSONL(file)
	if err != nil {
		t.Fatalf("LoadJSONL: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("LoadJSONL len = %d, want 2", len(loaded))
	}
	if loaded[0].OK != dupScore.OK || loaded[1].Strategy.Key() != legacy.Strategy.Key() {
		t.Fatalf("LoadJSONL порядок/замена: %#v", loaded)
	}

	missing := filepath.Join(t.TempDir(), "absent.jsonl")
	emptyLoaded, err := export.LoadJSONL(missing)
	if err != nil || len(emptyLoaded) != 0 {
		t.Fatalf("LoadJSONL(absent) = %#v, %v", emptyLoaded, err)
	}
}

func TestLoadJSONLKeepsPreConfigTokens(t *testing.T) {
	line := `{"args":"-d1 -a2","options":[["-d1"],["-a2"]],"stage":"full","ok":1,"total":1}`
	sc, err := eval.ParseScore([]byte(line))
	if err != nil {
		t.Fatalf("ParseScore: %v", err)
	}
	if got := strategy.Fmt(sc.Strategy); got != "-d1 -a2" {
		t.Fatalf("args = %q", got)
	}
	want := []strategy.Option{{Name: "-d1"}, {Name: "-a2"}}
	if !reflect.DeepEqual(sc.Strategy.Options, want) {
		t.Fatalf("options = %#v, want %#v (Clean не должен применяться)", sc.Strategy.Options, want)
	}
}

func TestBestForGroup(t *testing.T) {
	ms := func(v float64) *float64 { return &v }
	a := eval.Score{
		Strategy: strategyFromOptions(t, [][]string{{"--split", "1"}}),
		Stage:    "full", OK: 1, Total: 2,
		ByGroup:  eval.ByGroup{{Group: "g", OK: 1, Total: 2}},
		MedianMs: ms(100), Stability: 1,
	}
	b := eval.Score{
		Strategy: strategyFromOptions(t, [][]string{{"--split", "2"}}),
		Stage:    "full", OK: 2, Total: 3,
		ByGroup:  eval.ByGroup{{Group: "g", OK: 2, Total: 2}, {Group: "other", OK: 0, Total: 1}},
		MedianMs: ms(500), Stability: 1,
	}
	best, ok := export.BestForGroup([]eval.Score{a, b}, "g")
	if !ok || best.Strategy.Key() != b.Strategy.Key() {
		t.Fatalf("BestForGroup по покрытию = %#v, %v", best, ok)
	}
	c := a
	c.Strategy = strategyFromOptions(t, [][]string{{"--split", "9"}})
	best, ok = export.BestForGroup([]eval.Score{a, c}, "g")
	if !ok || best.Strategy.Key() != a.Strategy.Key() {
		t.Fatalf("BestForGroup при равенстве должен брать первый: %#v", best)
	}
	if _, ok := export.BestForGroup([]eval.Score{a}, "missing"); ok {
		t.Fatal("BestForGroup для отсутствующей группы должен вернуть false")
	}

	// Стабильная сортировка Export: при равном ключе сохраняется порядок входа.
	s1 := eval.Score{
		Strategy: strategyFromOptions(t, [][]string{{"--fake-sni", "first"}}),
		Stage:    "full", OK: 1, Total: 1,
	}
	s2 := s1
	s2.Strategy = strategyFromOptions(t, [][]string{{"--fake-sni", "second"}})
	out := t.TempDir()
	if err := export.Export(out, []eval.Score{s1, s2}, nil, 10, nil); err != nil {
		t.Fatalf("Export: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(out, "strategies.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "--fake-sni first\n--fake-sni second\n"; string(data) != want {
		t.Fatalf("strategies.txt = %q, want %q (стабильная сортировка)", data, want)
	}
}

func TestResultsDir(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 5, 7, 123, time.Local)
	got := export.ResultsDir("results", now)
	want := filepath.Join("results", "20261222-090507")
	if got != want {
		t.Fatalf("ResultsDir = %q, want %q", got, want)
	}
	if got := export.ResultsDir("", now); got != "20261222-090507" {
		t.Fatalf("ResultsDir(empty) = %q", got)
	}
}

func TestExportTopAndNilLog(t *testing.T) {
	s := eval.Score{
		Strategy: strategyFromOptions(t, [][]string{{"--split", "1"}, {"--split", "2"}}),
		Stage:    "full", OK: 1, Total: 1,
	}
	out := t.TempDir()
	if err := export.Export(out, []eval.Score{s}, nil, -1, nil); err != nil {
		t.Fatalf("Export(top=-1): %v", err)
	}
	// Python good[:-1] при одном элементе даёт пустой список, но good
	// непуст, поэтому strategies.txt содержит один \n (как в top_zero).
	data, err := os.ReadFile(filepath.Join(out, "strategies.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "\n" {
		t.Fatalf("strategies.txt = %q, want %q", data, "\n")
	}
	phone, err := os.ReadFile(filepath.Join(out, "strategies_phone.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(phone) != 0 {
		t.Fatalf("strategies_phone.txt = %q, want empty", phone)
	}
}
