package gen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

func goldenPath(name string) string {
	return filepath.Join("..", "..", "testdata", "golden", name)
}

func loadGolden(t *testing.T, name string, dst any) {
	t.Helper()
	data, err := os.ReadFile(goldenPath(name))
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("decode golden %s: %v", name, err)
	}
}

func requireEqual(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got: %#v\nwant: %#v", what, got, want)
	}
}

func strategyFromRaw(raw [][]string) strategy.Strategy {
	opts := make([]strategy.Option, len(raw))
	for i, toks := range raw {
		if len(toks) == 0 {
			continue
		}
		opts[i] = strategy.Option{Name: toks[0], Args: append([]string(nil), toks[1:]...)}
	}
	return strategy.Strategy{Options: opts}
}

func strategyTokens(s strategy.Strategy) [][]string {
	out := make([][]string, len(s.Options))
	for i, o := range s.Options {
		out[i] = o.Tokens()
	}
	return out
}

func strategiesTokens(items []strategy.Strategy) [][][]string {
	out := make([][][]string, len(items))
	for i, s := range items {
		out[i] = strategyTokens(s)
	}
	return out
}

func normalizeRaw(raw [][]string) [][]string {
	s := strategyFromRaw(raw)
	cleaned := strategy.Clean(s)
	if cleaned == nil {
		return nil
	}
	return strategyTokens(*cleaned)
}

func normalizeRawStrategies(raw [][][]string) [][][]string {
	out := make([][][]string, len(raw))
	for i, s := range raw {
		out[i] = normalizeRaw(s)
	}
	return out
}

type goldenGenSets struct {
	BaseOptionsNormalized [][][]string `json:"base_options_normalized"`
	PresetsNormalized     [][][]string `json:"presets_normalized"`
}

type goldenGenConstants struct {
	SplitKinds   []string   `json:"SPLIT_KINDS"`
	SplitPos     []string   `json:"SPLIT_POS"`
	FakePos      []string   `json:"FAKE_POS"`
	FakeTTL      []int      `json:"FAKE_TTL"`
	TLSRecPos    []string   `json:"TLSREC_POS"`
	FakeMods     [][]string `json:"FAKE_MODS"`
	ChainPos     []int      `json:"CHAIN_POS"`
	AutoTriggers []string   `json:"AUTO_TRIGGERS"`
	AutoTimeout  []string   `json:"AUTO_TIMEOUT"`
	ExtraOptions [][]string `json:"EXTRA_OPTIONS"`
	FallbackPool [][]string `json:"FALLBACK_POOL"`
}

type goldenGenMutate struct {
	Input   []string   `json:"input"`
	Outputs [][]string `json:"outputs"`
}

type goldenGenMutations struct {
	Strategy          [][]string   `json:"strategy"`
	Pool              [][]string   `json:"pool"`
	Outputs           [][][]string `json:"outputs"`
	OutputsNormalized [][][]string `json:"outputs_normalized"`
}

type goldenGenFile struct {
	CapsFalse    goldenGenSets        `json:"caps_false"`
	CapsTrue     goldenGenSets        `json:"caps_true"`
	Chains       [][][]string         `json:"chains"`
	ChainsFmt    []string             `json:"chains_fmt"`
	Constants    goldenGenConstants   `json:"constants"`
	MutateOption []goldenGenMutate    `json:"mutate_option"`
	Mutations    []goldenGenMutations `json:"mutations"`
}

func TestGoldenGenJSON(t *testing.T) {
	var g goldenGenFile
	loadGolden(t, "gen.json", &g)

	requireEqual(t, "SPLIT_KINDS", strategy.SplitKinds, g.Constants.SplitKinds)
	requireEqual(t, "SPLIT_POS", SplitPositions, g.Constants.SplitPos)
	requireEqual(t, "FAKE_POS", FakePositions, g.Constants.FakePos)
	requireEqual(t, "FAKE_TTL", FakeTTL, g.Constants.FakeTTL)
	requireEqual(t, "TLSREC_POS", TLSRecPositions, g.Constants.TLSRecPos)
	requireEqual(t, "CHAIN_POS", ChainPositions, g.Constants.ChainPos)
	requireEqual(t, "AUTO_TRIGGERS", AutoTriggers, g.Constants.AutoTriggers)
	requireEqual(t, "AUTO_TIMEOUT", AutoTimeout.Tokens(), g.Constants.AutoTimeout)
	requireEqual(t, "EXTRA_OPTIONS", optionsTokens(FakeModOptions), g.Constants.ExtraOptions)

	gotFakeMods := make([][]string, len(FakeModOptions))
	for i, o := range FakeModOptions {
		gotFakeMods[i] = o.Tokens()
	}
	requireEqual(t, "FAKE_MODS", gotFakeMods, g.Constants.FakeMods)

	wantFallback := [][][]string{}
	for _, raw := range g.Constants.FallbackPool {
		wantFallback = append(wantFallback, normalizeRaw([][]string{raw}))
	}
	requireEqual(t, "FALLBACK_POOL", strategiesTokens(FallbackPool), wantFallback)

	for _, tc := range []struct {
		name string
		caps Caps
		want goldenGenSets
	}{
		{"caps_false", Caps{MD5Sig: false}, g.CapsFalse},
		{"caps_true", Caps{MD5Sig: true}, g.CapsTrue},
	} {
		base := BaseOptions(tc.caps)
		requireEqual(t, tc.name+" base count", len(base), len(tc.want.BaseOptionsNormalized))
		requireEqual(t, tc.name+" base", strategiesTokens(base), tc.want.BaseOptionsNormalized)
		presets := Presets(tc.caps)
		requireEqual(t, tc.name+" presets", strategiesTokens(presets), tc.want.PresetsNormalized)
		for _, p := range presets {
			for _, o := range p.Options {
				if !tc.caps.MD5Sig && o.Name == "--md5sig" {
					t.Fatalf("%s: preset contains --md5sig without caps: %s", tc.name, strategy.Fmt(p))
				}
			}
		}
	}

	chains := Chains()
	requireEqual(t, "chains count", len(chains), len(g.Chains))
	requireEqual(t, "chains", strategiesTokens(chains), g.Chains)
	gotFmt := make([]string, len(chains))
	for i, s := range chains {
		gotFmt[i] = strategy.Fmt(s)
	}
	requireEqual(t, "chains_fmt", gotFmt, g.ChainsFmt)

	for _, c := range g.MutateOption {
		opt := optionFromTokens(c.Input)
		got := MutateOption(opt)
		want := make([][]string, len(c.Outputs))
		for i, toks := range c.Outputs {
			want[i] = toks
		}
		gotTokens := make([][]string, len(got))
		for i, o := range got {
			gotTokens[i] = o.Tokens()
		}
		requireEqual(t, "mutate_option "+strategy.FmtLong(strategy.Strategy{Options: []strategy.Option{opt}}), gotTokens, want)
	}

	for _, c := range g.Mutations {
		s := strategyFromRaw(c.Strategy)
		got := Mutations(s, FallbackPool)
		want := normalizeRawStrategies(c.OutputsNormalized)
		requireEqual(t, "mutations "+strategy.Fmt(s), strategiesTokens(got), want)
	}
}

func optionsTokens(opts []strategy.Option) [][]string {
	out := make([][]string, len(opts))
	for i, o := range opts {
		out[i] = o.Tokens()
	}
	return out
}

type goldenGroup struct {
	Trigger *string    `json:"trigger"`
	Opts    [][]string `json:"opts"`
}

type goldenSimplifyCase struct {
	Input      [][]string   `json:"input"`
	InputShort string       `json:"input_short"`
	Outputs    [][][]string `json:"outputs"`
}

type goldenLadders struct {
	Bricks       []goldenGroup `json:"bricks"`
	Outputs      [][][]string  `json:"outputs"`
	OutputsShort []string      `json:"outputs_short"`
}

type goldenNeighbors struct {
	Input              [][]string   `json:"input"`
	InputShort         string       `json:"input_short"`
	Count              int          `json:"count"`
	SortedOutputs      [][][]string `json:"sorted_outputs"`
	SortedOutputsShort []string     `json:"sorted_outputs_short"`
}

type goldenOperatorsFile struct {
	Simplify  []goldenSimplifyCase `json:"simplify_candidates"`
	Ladders   goldenLadders        `json:"ladders"`
	Neighbors goldenNeighbors      `json:"neighbors"`
}

// corpusLines — те же строки, что LINES в test_strategy_lang.py; нужны для
// Vocab в golden ladders.
var corpusLines = []string{
	`-f-200 -Qr -s3:5+sm -a1 -As -d1 -s4+sm -s8+sh -f-300 -d6+sh -a1 -At,r,s -o2 -f-30 -As -r5 -Mh -r6+sh -f-250 -s2:7+s -s3:6+sm -a1 -At,r,s -s3:5+sm -s6+s -s7:9+s -q30+sm -a1`,
	`-n "google.com" -Qr -f-204 -s1:5+sm -a1 -As -d1 -s3+s -s5+s -q7 -a1`,
	`-n "google.com" -Qr -f-205 -a1 -As -d3 -q7 -o2 -f-43 -f-85 -f-165 -r5 -Mh -a1`,
	`-o1 -a1 -At,r,s -f-1 -a1 -Ar,s -o1 -a1 -At -r1+s -f-1 -t6 -a1`,
	`-f1+nme -t6 -a1`,
	`--fake -1 --ttl 8 --split 1+s --disorder 3+s -a1`,
	`-d1 -s1+s -d3+s -s6+s -a1`,
}

func testCorpus(t *testing.T) []strategy.Strategy {
	t.Helper()
	out := make([]strategy.Strategy, 0, len(corpusLines))
	for _, line := range corpusLines {
		s, err := strategy.Parse(line)
		if err != nil {
			t.Fatalf("Parse(%q): %v", line, err)
		}
		cleaned := strategy.Clean(s)
		if cleaned == nil {
			t.Fatalf("Clean(%q) = nil", line)
		}
		out = append(out, *cleaned)
	}
	return out
}

func groupsFromGolden(in []goldenGroup) []strategy.Group {
	out := make([]strategy.Group, len(in))
	for i, g := range in {
		out[i] = strategy.Group{Trigger: g.Trigger, Opts: strategyFromRaw(g.Opts).Options}
	}
	return out
}

func TestGoldenOperatorsJSON(t *testing.T) {
	var g goldenOperatorsFile
	loadGolden(t, "operators.json", &g)

	for _, c := range g.Simplify {
		s := strategyFromRaw(c.Input)
		got := SimplifyCandidates(s)
		requireEqual(t, "simplify "+c.InputShort, strategiesTokens(got), c.Outputs)
	}

	corpus := testCorpus(t)
	v := NewVocab(corpus)
	bricks := groupsFromGolden(g.Ladders.Bricks)
	gotLadders := Ladders(bricks, v, 24)
	requireEqual(t, "ladders", strategiesTokens(gotLadders), g.Ladders.Outputs)
	gotShort := make([]string, len(gotLadders))
	for i, s := range gotLadders {
		short, err := strategy.FmtShort(s)
		if err != nil {
			t.Fatalf("FmtShort ladder %d: %v", i, err)
		}
		gotShort[i] = short
	}
	requireEqual(t, "ladders short", gotShort, g.Ladders.OutputsShort)

	input := strategyFromRaw(g.Neighbors.Input)
	gotNeigh := Neighbors(input, randNew(0), 10000)
	sort.SliceStable(gotNeigh, func(i, j int) bool { return gotNeigh[i].Key() < gotNeigh[j].Key() })
	requireEqual(t, "neighbors count", len(gotNeigh), g.Neighbors.Count)
	requireEqual(t, "neighbors", strategiesTokens(gotNeigh), g.Neighbors.SortedOutputs)
}
