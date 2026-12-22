package eval

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

type goldenEvalRow struct {
	Group  string `json:"group"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
	Stage  string `json:"stage"`
	Ms     float64
	Status *int `json:"status"`
}

type goldenEvalExpected struct {
	Strategy         [][]string          `json:"strategy"`
	Stage            string              `json:"stage"`
	OK               int                 `json:"ok"`
	Total            int                 `json:"total"`
	Coverage         float64             `json:"coverage"`
	MajorityServices int                 `json:"majority_services"`
	ByGroupRaw       [][]json.RawMessage `json:"by_group"`
	MedianMs         *float64            `json:"median_ms"`
	Stability        float64             `json:"stability"`
	ReasonsRaw       [][]json.RawMessage `json:"reasons"`
	Error            *string             `json:"error"`
	Key              []any               `json:"key"`
	JSON             map[string]any      `json:"json"`
}

type goldenEvalCase struct {
	Name       string             `json:"name"`
	Stage      string             `json:"stage"`
	Strategy   [][]string         `json:"strategy"`
	Rows       []goldenEvalRow    `json:"rows"`
	Expected   goldenEvalExpected `json:"expected"`
	IsMajority map[string]bool    `json:"is_majority"`
	GroupCov   map[string]float64 `json:"group_cov"`
}

type goldenEvalFile struct {
	Aggregate []goldenEvalCase `json:"aggregate"`
}

type parsedGroup struct {
	Group string
	OK    int
	Total int
}

type parsedReason struct {
	Reason string
	Count  int
}

func parseExpectedByGroup(t *testing.T, raw [][]json.RawMessage) []parsedGroup {
	t.Helper()
	out := make([]parsedGroup, 0, len(raw))
	for _, row := range raw {
		if len(row) != 2 {
			t.Fatalf("by_group row = %s, want 2 elements", row)
		}
		var name string
		if err := json.Unmarshal(row[0], &name); err != nil {
			t.Fatalf("by_group name: %v", err)
		}
		var pair [2]int
		if err := json.Unmarshal(row[1], &pair); err != nil {
			t.Fatalf("by_group pair: %v", err)
		}
		out = append(out, parsedGroup{Group: name, OK: pair[0], Total: pair[1]})
	}
	return out
}

func parseExpectedReasons(t *testing.T, raw [][]json.RawMessage) []parsedReason {
	t.Helper()
	out := make([]parsedReason, 0, len(raw))
	for _, row := range raw {
		if len(row) != 2 {
			t.Fatalf("reasons row = %s, want 2 elements", row)
		}
		var name string
		if err := json.Unmarshal(row[0], &name); err != nil {
			t.Fatalf("reasons name: %v", err)
		}
		var count int
		if err := json.Unmarshal(row[1], &count); err != nil {
			t.Fatalf("reasons count: %v", err)
		}
		out = append(out, parsedReason{Reason: name, Count: count})
	}
	return out
}

func expectedKeyFromGolden(t *testing.T, raw []any) []any {
	t.Helper()
	// Приводим свой ключ к тем же типам, что даёт json.Unmarshal golden-файла
	// (числа — float64), и сравниваем как JSON-значения.
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	var out []any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal key: %v", err)
	}
	return out
}

func topLevelKeys(data []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, &json.UnsupportedValueError{}
	}
	var keys []string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, &json.UnmarshalTypeError{Value: "non-string key"}
		}
		keys = append(keys, key)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func TestGoldenEvalJSON(t *testing.T) {
	var g goldenEvalFile
	loadGolden(t, "eval.json", &g)
	if len(g.Aggregate) == 0 {
		t.Fatal("golden eval.json без aggregate")
	}
	for _, tc := range g.Aggregate {
		t.Run(tc.Name, func(t *testing.T) {
			strat := strategy.Strategy{}
			for _, rawOpt := range tc.Strategy {
				if len(rawOpt) == 0 {
					continue
				}
				strat.Options = append(strat.Options, strategy.Option{
					Name: rawOpt[0],
					Args: append([]string(nil), rawOpt[1:]...),
				})
			}
			results := make([]Result, 0, len(tc.Rows))
			for _, row := range tc.Rows {
				status := 0
				if row.Status != nil {
					status = *row.Status
				}
				results = append(results, Result{
					Target: Target{Group: row.Group, Host: row.Host, Port: row.Port},
					Check: check.CheckResult{
						OK:     row.OK,
						Reason: row.Reason,
						Stage:  row.Stage,
						Ms:     row.Ms,
						Status: status,
					},
				})
			}
			sc := Aggregate(strat, tc.Stage, results)
			want := tc.Expected

			if !reflect.DeepEqual(strategyTokens(sc.Strategy), want.Strategy) {
				t.Fatalf("strategy:\n got: %#v\nwant: %#v", strategyTokens(sc.Strategy), want.Strategy)
			}
			if sc.Stage != want.Stage || sc.OK != want.OK || sc.Total != want.Total {
				t.Fatalf("stage/ok/total = %q %d/%d, want %q %d/%d",
					sc.Stage, sc.OK, sc.Total, want.Stage, want.OK, want.Total)
			}
			if sc.Coverage() != want.Coverage {
				t.Fatalf("coverage = %v, want %v", sc.Coverage(), want.Coverage)
			}
			if sc.MajorityServices() != want.MajorityServices {
				t.Fatalf("majority_services = %d, want %d", sc.MajorityServices(), want.MajorityServices)
			}
			wantByGroup := parseExpectedByGroup(t, want.ByGroupRaw)
			gotByGroup := make([]parsedGroup, len(sc.ByGroup))
			for i, g := range sc.ByGroup {
				gotByGroup[i] = parsedGroup{Group: g.Group, OK: g.OK, Total: g.Total}
			}
			if !reflect.DeepEqual(gotByGroup, wantByGroup) {
				t.Fatalf("by_group:\n got: %#v\nwant: %#v", gotByGroup, wantByGroup)
			}
			if (sc.MedianMs == nil) != (want.MedianMs == nil) ||
				(sc.MedianMs != nil && *sc.MedianMs != *want.MedianMs) {
				t.Fatalf("median_ms = %#v, want %#v", sc.MedianMs, want.MedianMs)
			}
			if sc.Stability != want.Stability {
				t.Fatalf("stability = %v, want %v", sc.Stability, want.Stability)
			}
			wantReasons := parseExpectedReasons(t, want.ReasonsRaw)
			gotReasons := make([]parsedReason, len(sc.Reasons))
			for i, r := range sc.Reasons {
				gotReasons[i] = parsedReason{Reason: r.Reason, Count: r.Count}
			}
			if !reflect.DeepEqual(gotReasons, wantReasons) {
				t.Fatalf("reasons:\n got: %#v\nwant: %#v", gotReasons, wantReasons)
			}
			wantErr := ""
			if want.Error != nil {
				wantErr = *want.Error
			}
			if sc.Error != wantErr {
				t.Fatalf("error = %q, want %q", sc.Error, wantErr)
			}
			gotKey := expectedKeyFromGolden(t, sc.Key().Values())
			if !reflect.DeepEqual(gotKey, want.Key) {
				t.Fatalf("key:\n got: %#v\nwant: %#v", gotKey, want.Key)
			}
			for group, wantMajority := range tc.IsMajority {
				if got := sc.IsMajority(group); got != wantMajority {
					t.Fatalf("is_majority(%q) = %v, want %v", group, got, wantMajority)
				}
			}
			for group, wantCov := range tc.GroupCov {
				if got := sc.GroupCov(group); got != wantCov {
					t.Fatalf("group_cov(%q) = %v, want %v", group, got, wantCov)
				}
			}

			data, err := json.Marshal(sc)
			if err != nil {
				t.Fatalf("MarshalJSON: %v", err)
			}
			var gotJSON map[string]any
			if err := json.Unmarshal(data, &gotJSON); err != nil {
				t.Fatalf("unmarshal Score JSON: %v", err)
			}
			if !reflect.DeepEqual(gotJSON, want.JSON) {
				t.Fatalf("to_json:\n got: %#v\nwant: %#v", gotJSON, want.JSON)
			}
			wantKeys := []string{
				"args", "options", "stage", "ok", "total", "coverage", "by_group",
				"majority_services", "median_ms", "stability", "reasons", "error",
			}
			gotKeys, err := topLevelKeys(data)
			if err != nil {
				t.Fatalf("topLevelKeys: %v", err)
			}
			if !reflect.DeepEqual(gotKeys, wantKeys) {
				t.Fatalf("порядок ключей Score JSON = %v, want %v", gotKeys, wantKeys)
			}
			// Порядок by_group и reasons в JSON должен совпадать с порядком
			// срезов, а не быть случайным порядком map.
			prev := -1
			for _, g := range sc.ByGroup {
				marker := []byte(`"` + g.Group + `":[`)
				idx := bytes.Index(data, marker)
				if idx <= prev {
					t.Fatalf("by_group %q отсутствует или нарушен порядок в %s", g.Group, data)
				}
				prev = idx
			}
			prev = -1
			for _, r := range sc.Reasons {
				marker := []byte(`"` + r.Reason + `":`)
				idx := bytes.Index(data, marker)
				if idx <= prev {
					t.Fatalf("reasons %q отсутствует или нарушен порядок в %s", r.Reason, data)
				}
				prev = idx
			}
		})
	}
}

func strategyTokens(s strategy.Strategy) [][]string {
	out := make([][]string, len(s.Options))
	for i, o := range s.Options {
		out[i] = o.Tokens()
	}
	return out
}

func loadGolden(t *testing.T, name string, dst any) {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "golden", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("decode golden %s: %v", name, err)
	}
}

// Вспомогательная проверка отрицательного нуля в Key.Values: JSON может
// терять знак, поэтому проверяем явно.
func TestGoldenKeyNegativeZeroAndInf(t *testing.T) {
	var g goldenEvalFile
	loadGolden(t, "eval.json", &g)
	for _, tc := range g.Aggregate {
		if tc.Name != "all_failed" && tc.Name != "empty" {
			continue
		}
		t.Run(tc.Name, func(t *testing.T) {
			strat := strategy.Strategy{}
			for _, rawOpt := range tc.Strategy {
				if len(rawOpt) == 0 {
					continue
				}
				strat.Options = append(strat.Options, strategy.Option{
					Name: rawOpt[0], Args: append([]string(nil), rawOpt[1:]...),
				})
			}
			sc := Aggregate(strat, tc.Stage, nil)
			key := sc.Key()
			values := key.Values()
			if values[4] != "inf" {
				t.Fatalf("median в ключе = %#v, want \"inf\"", values[4])
			}
			negCov, ok := values[1].(float64)
			if !ok {
				t.Fatalf("coverage в ключе не float64: %T", values[1])
			}
			if !math.Signbit(negCov) {
				t.Fatalf("-round(coverage,6) = %v, want -0.0", negCov)
			}
			negStab, ok := values[2].(float64)
			if !ok || !math.Signbit(negStab) {
				t.Fatalf("-round(stability,6) = %#v, want -0.0", values[2])
			}
		})
	}
}
