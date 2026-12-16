package gen

import (
	"math/rand"
	"testing"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

func randNew(seed int64) *rand.Rand {
	return rand.New(rand.NewSource(seed))
}

func requireValid(t *testing.T, what string, s strategy.Strategy) {
	t.Helper()
	if why := strategy.WhyInvalid(s); why != "" {
		t.Fatalf("%s: invalid (%s): %s", what, why, strategy.Fmt(s))
	}
}

func TestOperatorProperties(t *testing.T) {
	corpus := testCorpus(t)
	v := NewVocab(corpus)

	// Mutate: валидно, отличается, без осиротевших модификаторов, детерминизм.
	base := corpus[0]
	a := Mutate(base, randNew(7), v, nil)
	b := Mutate(base, randNew(7), v, nil)
	requireEqual(t, "mutate deterministic", strategyTokens(a), strategyTokens(b))
	rng := randNew(1)
	for i := 0; i < 300; i++ {
		src := corpus[rng.Intn(len(corpus))]
		m := Mutate(src, rng, v, nil)
		requireValid(t, "mutate", m)
		if m.Equal(src) {
			t.Fatalf("mutate did not change %s", strategy.Fmt(src))
		}
		repaired := strategy.Repair(m)
		if repaired == nil {
			t.Fatalf("mutate left no options: %s", strategy.Fmt(m))
		}
		if !repaired.Equal(m) {
			t.Fatalf("mutate left orphan mods: %s -> %s", strategy.Fmt(m), strategy.Fmt(*repaired))
		}
	}

	// Jitter не должен выдавать «0» без привязки.
	jrng := randNew(0)
	for i := 0; i < 500; i++ {
		out := JitterPos("1", jrng)
		p, ok := strategy.ParseFullPos(out)
		if !ok {
			t.Fatalf("JitterPos produced invalid pos %q", out)
		}
		if p.Offset == 0 && p.Flags == "" {
			t.Fatalf("JitterPos produced bare zero: %q", out)
		}
	}

	// Crossover: валидно, у не первой группы есть триггер, группы не склеились.
	crng := randNew(5)
	for i := 0; i < 200; i++ {
		ia := crng.Intn(len(corpus))
		ib := crng.Intn(len(corpus) - 1)
		if ib >= ia {
			ib++
		}
		c := Crossover(corpus[ia], corpus[ib], crng, v)
		requireValid(t, "crossover", c)
		groups := strategy.SplitGroups(c)
		for k := 1; k < len(groups); k++ {
			if groups[k].Trigger == nil {
				t.Fatalf("crossover group %d without trigger: %s", k, strategy.Fmt(c))
			}
		}
		requireEqual(t, "crossover group roundtrip", len(strategy.SplitGroups(strategy.JoinGroups(groups))), len(groups))
	}

	// RandomStrategy всегда синтаксически валидна.
	rrng := randNew(9)
	for i := 0; i < 200; i++ {
		s := RandomStrategy(v, rrng)
		requireValid(t, "random_strategy", s)
	}

	// Ladders: уникальны, валидны, не меньше двух групп, -T при триггере t.
	bricks := []strategy.Group{}
	for _, s := range corpus {
		for _, g := range strategy.SplitGroups(s) {
			if len(g.Opts) > 0 {
				bricks = append(bricks, g)
			}
		}
	}
	if len(bricks) > 12 {
		bricks = bricks[:12]
	}
	ladders := Ladders(bricks, v, 24)
	if len(ladders) == 0 || len(ladders) > 24 {
		t.Fatalf("ladders count = %d", len(ladders))
	}
	seen := map[string]bool{}
	for _, s := range ladders {
		requireValid(t, "ladder", s)
		if seen[s.Key()] {
			t.Fatalf("duplicate ladder: %s", strategy.Fmt(s))
		}
		seen[s.Key()] = true
		if len(strategy.SplitGroups(s)) < 2 {
			t.Fatalf("ladder has <2 groups: %s", strategy.Fmt(s))
		}
		hasT := false
		for _, g := range strategy.SplitGroups(s) {
			if g.Trigger != nil && (len(*g.Trigger) > 0 && (*g.Trigger)[0] == 't' || containsSubstring(*g.Trigger, ",t")) {
				hasT = true
			}
		}
		if hasT {
			found := false
			for _, o := range s.Options {
				if o.Name == "-T" && o.Arg() == "1" {
					found = true
				}
			}
			if !found {
				t.Fatalf("ladder with t-trigger lacks -T 1: %s", strategy.Fmt(s))
			}
		}
	}

	// SimplifyCandidates: ожидаемые упрощения и отсутствие исходной стратегии.
	s := mustParse(t, "-d1 -s3 -As -f-1 -Qr")
	simplified := SimplifyCandidates(s)
	for _, want := range []string{"-d1 -s3", "-d1 -As -f-1 -Qr", "-d1 -s3 -As -f-1"} {
		ws := mustParse(t, want)
		found := false
		for _, got := range simplified {
			if got.Equal(ws) {
				found = true
			}
		}
		if !found {
			t.Fatalf("simplify missing %s in %s", want, strategy.Fmt(s))
		}
	}
	seenSimp := map[string]bool{}
	for _, got := range simplified {
		if got.Equal(s) {
			t.Fatalf("simplify returned original %s", strategy.Fmt(s))
		}
		if seenSimp[got.Key()] {
			t.Fatalf("duplicate simplify candidate %s", strategy.Fmt(got))
		}
		seenSimp[got.Key()] = true
	}
}

func mustParse(t *testing.T, line string) strategy.Strategy {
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

func containsSubstring(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestChainsLongAndValid(t *testing.T) {
	chains := Chains()
	if len(chains) == 0 {
		t.Fatal("Chains returned nothing")
	}
	long := false
	for _, s := range chains {
		if !strategy.ValidStrict(s) {
			t.Fatalf("chain invalid: %s", strategy.Fmt(s))
		}
		if len(s.Options) >= 10 {
			long = true
		}
	}
	if !long {
		t.Fatal("Chains has no strategy with >=10 options")
	}
}

func TestCapsFilterMD5Sig(t *testing.T) {
	for _, caps := range []Caps{{MD5Sig: false}, {MD5Sig: true}} {
		for _, s := range BaseOptions(caps) {
			for _, o := range s.Options {
				if !caps.MD5Sig && o.Name == "--md5sig" {
					t.Fatalf("BaseOptions(false) contains --md5sig: %s", strategy.Fmt(s))
				}
			}
		}
		for _, s := range Presets(caps) {
			hasAuto := false
			hasTimeout := false
			for _, o := range s.Options {
				if !caps.MD5Sig && o.Name == "--md5sig" {
					t.Fatalf("Presets(false) contains --md5sig: %s", strategy.Fmt(s))
				}
				if strategy.IsAuto(o) {
					hasAuto = true
				}
				if o.Name == "-T" || o.Name == "--timeout" {
					hasTimeout = true
				}
			}
			if hasAuto && !hasTimeout {
				t.Fatalf("preset with --auto lacks -T 1: %s", strategy.Fmt(s))
			}
		}
	}
}

func TestMutateReachesMultiGroupAndNewValues(t *testing.T) {
	corpus := testCorpus(t)
	v := NewVocab(corpus)
	rng := randNew(3)
	seenGroups := map[int]bool{}
	seen := map[string]bool{}
	for i := 0; i < 400; i++ {
		m := Mutate(corpus[rng.Intn(len(corpus))], rng, v, nil)
		seenGroups[len(strategy.SplitGroups(m))] = true
		seen[m.Key()] = true
	}
	maxGroups := 0
	for n := range seenGroups {
		if n > maxGroups {
			maxGroups = n
		}
	}
	if maxGroups < 3 {
		t.Fatalf("mutate never reached 3 groups, max = %d", maxGroups)
	}
	if len(seen) <= 200 {
		t.Fatalf("mutate produced only %d unique strategies", len(seen))
	}
}

func TestNeighborsProperties(t *testing.T) {
	src := mustParse(t, "-d1 -s1+s -As -f-1 -t8")
	a := Neighbors(src, randNew(11), 60)
	b := Neighbors(src, randNew(11), 60)
	requireEqual(t, "neighbors deterministic", strategiesTokens(a), strategiesTokens(b))
	if len(a) == 0 || len(a) > 60 {
		t.Fatalf("neighbors count = %d", len(a))
	}
	seen := map[string]bool{}
	for _, s := range a {
		requireValid(t, "neighbor", s)
		if seen[s.Key()] {
			t.Fatalf("duplicate neighbor: %s", strategy.Fmt(s))
		}
		seen[s.Key()] = true
		if s.Equal(src) {
			t.Fatalf("neighbors returned source: %s", strategy.Fmt(src))
		}
	}
}
