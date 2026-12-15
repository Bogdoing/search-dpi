package strategy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func goldenPath(name string) string {
	return filepath.Join("..", "..", "testdata", "golden", name)
}

func inputPath(name string) string {
	return filepath.Join("..", "..", "testdata", "inputs", name)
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

func optionsFromJSON(raw [][]string) []Option {
	out := make([]Option, len(raw))
	for i, toks := range raw {
		if len(toks) == 0 {
			out[i] = Option{}
			continue
		}
		out[i] = Option{Name: toks[0], Args: append([]string(nil), toks[1:]...)}
	}
	return out
}

func strategyFromJSON(raw [][]string) Strategy {
	return Strategy{Options: optionsFromJSON(raw)}
}

func optionsTokens(opts []Option) [][]string {
	out := make([][]string, len(opts))
	for i, o := range opts {
		out[i] = o.Tokens()
	}
	return out
}

func strategyTokens(s Strategy) [][]string {
	return optionsTokens(s.Options)
}

func requireEqual(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got: %#v\nwant: %#v", what, got, want)
	}
}

type goldenGroup struct {
	Trigger *string    `json:"trigger"`
	Opts    [][]string `json:"opts"`
}

func groupsToGolden(groups []Group) []goldenGroup {
	out := make([]goldenGroup, len(groups))
	for i, g := range groups {
		out[i] = goldenGroup{Trigger: g.Trigger, Opts: strategyTokens(Strategy{Options: g.Opts})}
	}
	return out
}

type goldenParseCase struct {
	Source          string        `json:"source"`
	Line            string        `json:"line"`
	Error           string        `json:"error"`
	Parsed          [][]string    `json:"parsed"`
	Short           string        `json:"short"`
	Long            string        `json:"long"`
	RoundtripShort  bool          `json:"roundtrip_short"`
	RoundtripLong   bool          `json:"roundtrip_long"`
	WhyInvalidRaw   *string       `json:"why_invalid_raw"`
	Clean           [][]string    `json:"clean"`
	CleanShort      string        `json:"clean_short"`
	CleanLong       string        `json:"clean_long"`
	CleanWhyInvalid *string       `json:"clean_why_invalid"`
	Groups          []goldenGroup `json:"groups"`
	Joined          [][]string    `json:"joined"`
	StrippedUDP     [][]string    `json:"stripped_udp"`
	WithUDPFake     [][]string    `json:"with_udp_fake"`
	WithUDPFakeSh   string        `json:"with_udp_fake_short"`
	AddTimeout      [][]string    `json:"add_timeout"`
	Repair          [][]string    `json:"repair"`
	Describe        string        `json:"describe"`
}

type goldenPosCase struct {
	Token string `json:"token"`
	SLPos *struct {
		Offset  int    `json:"offset"`
		Repeats *int   `json:"repeats"`
		Skip    *int   `json:"skip"`
		Flags   string `json:"flags"`
		String  string `json:"string"`
	} `json:"sl_pos"`
	DpiPos *struct {
		Offset int    `json:"offset"`
		Suffix string `json:"suffix"`
	} `json:"dpi_pos"`
}

type goldenValidityCase struct {
	Input      [][]string   `json:"input"`
	AutoGroups [][][]string `json:"auto_groups"`
	IsValid    bool         `json:"is_valid"`
	Canon      [][]string   `json:"canon"`
	CanonFmt   string       `json:"canon_fmt"`
}

type goldenQuoteCase struct {
	Input  string `json:"input"`
	Quoted string `json:"quoted"`
}

type goldenPreConfigCase struct {
	Raw  [][]string `json:"raw"`
	Fmt  string     `json:"fmt"`
	Line string     `json:"line"`
}

type goldenCorpusReport struct {
	Good      [][][]string `json:"good"`
	GoodShort []string     `json:"good_short"`
	Bad       [][]any      `json:"bad"`
}

type goldenStrategyFile struct {
	Parse       []goldenParseCase             `json:"parse"`
	ParseErrors []goldenParseCase             `json:"parse_errors"`
	Pos         []goldenPosCase               `json:"pos"`
	PreConfig   []goldenPreConfigCase         `json:"pre_config"`
	Corpus      map[string]goldenCorpusReport `json:"corpus"`
	Validity    []goldenValidityCase          `json:"validity"`
	ShlexQuote  []goldenQuoteCase             `json:"shlex_quote"`
	Constants   map[string]int                `json:"constants"`
}

func TestGoldenStrategyJSON(t *testing.T) {
	var g goldenStrategyFile
	loadGolden(t, "strategy.json", &g)

	if g.Constants["MAX_OPTS_strict"] != MaxOptsStrict ||
		g.Constants["MAX_OPTS_why"] != MaxOptsWhy ||
		g.Constants["MAX_GROUPS"] != MaxGroups {
		t.Fatalf("constants mismatch: %#v", g.Constants)
	}

	for _, c := range g.Parse {
		c := c
		t.Run(c.Source+"/"+c.Line, func(t *testing.T) {
			s, err := Parse(c.Line)
			if err != nil {
				t.Fatalf("Parse(%q) error: %v", c.Line, err)
			}
			requireEqual(t, "parsed", strategyTokens(s), c.Parsed)

			short, err := FmtShort(s)
			if err != nil {
				t.Fatalf("FmtShort: %v", err)
			}
			requireEqual(t, "fmt_short", short, c.Short)
			requireEqual(t, "fmt_long", FmtLong(s), c.Long)

			s2, err := Parse(short)
			if err != nil {
				t.Fatalf("roundtrip short parse: %v", err)
			}
			requireEqual(t, "roundtrip_short", s2.Equal(s), c.RoundtripShort)
			s3, err := Parse(c.Long)
			if err != nil {
				t.Fatalf("roundtrip long parse: %v", err)
			}
			requireEqual(t, "roundtrip_long", s3.Equal(s), c.RoundtripLong)

			wantWhy := ""
			if c.WhyInvalidRaw != nil {
				wantWhy = *c.WhyInvalidRaw
			}
			requireEqual(t, "why_invalid_raw", WhyInvalid(s), wantWhy)

			cleaned := Clean(s)
			if c.Clean == nil {
				if cleaned != nil {
					t.Fatalf("Clean expected nil, got %#v", cleaned)
				}
				return
			}
			if cleaned == nil {
				t.Fatalf("Clean returned nil")
			}
			requireEqual(t, "clean", strategyTokens(*cleaned), c.Clean)
			cs, err := FmtShort(*cleaned)
			if err != nil {
				t.Fatalf("FmtShort(clean): %v", err)
			}
			requireEqual(t, "clean_short", cs, c.CleanShort)
			requireEqual(t, "clean_long", FmtLong(*cleaned), c.CleanLong)
			wantCleanWhy := ""
			if c.CleanWhyInvalid != nil {
				wantCleanWhy = *c.CleanWhyInvalid
			}
			requireEqual(t, "clean_why_invalid", WhyInvalid(*cleaned), wantCleanWhy)

			groups := SplitGroups(*cleaned)
			requireEqual(t, "groups", groupsToGolden(groups), c.Groups)
			joined := JoinGroups(groups)
			requireEqual(t, "joined", strategyTokens(joined), c.Joined)
			requireEqual(t, "stripped_udp", strategyTokens(StripUDP(*cleaned)), c.StrippedUDP)
			udp := WithUDPFake(*cleaned, 1)
			requireEqual(t, "with_udp_fake", strategyTokens(udp), c.WithUDPFake)
			udpShort, err := FmtShort(udp)
			if err != nil {
				t.Fatalf("FmtShort(with_udp_fake): %v", err)
			}
			requireEqual(t, "with_udp_fake_short", udpShort, c.WithUDPFakeSh)
			requireEqual(t, "add_timeout", strategyTokens(AddTimeout(*cleaned, "1")), c.AddTimeout)
			repaired := Repair(*cleaned)
			if c.Repair == nil {
				if repaired != nil {
					t.Fatalf("Repair expected nil, got %#v", repaired)
				}
			} else {
				if repaired == nil {
					t.Fatalf("Repair returned nil")
				}
				requireEqual(t, "repair", strategyTokens(*repaired), c.Repair)
			}
			requireEqual(t, "describe", Describe(*cleaned), c.Describe)
		})
	}

	for _, c := range g.ParseErrors {
		errCase := c
		t.Run("error/"+errCase.Line, func(t *testing.T) {
			_, err := Parse(errCase.Line)
			if err == nil {
				t.Fatalf("Parse(%q) succeeded, want error %q", errCase.Line, errCase.Error)
			}
			if err.Error() != errCase.Error {
				t.Fatalf("Parse(%q) error = %q, want %q", errCase.Line, err.Error(), errCase.Error)
			}
		})
	}

	for _, c := range g.Pos {
		c := c
		t.Run("pos/"+c.Token, func(t *testing.T) {
			p, ok := ParseFullPos(c.Token)
			if c.SLPos == nil {
				if ok {
					t.Fatalf("ParseFullPos(%q) = %#v, want nil", c.Token, p)
				}
			} else {
				if !ok {
					t.Fatalf("ParseFullPos(%q) failed", c.Token)
				}
				requireEqual(t, "offset", p.Offset, c.SLPos.Offset)
				requireEqual(t, "repeats", p.Repeats, c.SLPos.Repeats)
				requireEqual(t, "skip", p.Skip, c.SLPos.Skip)
				requireEqual(t, "flags", p.Flags, c.SLPos.Flags)
				requireEqual(t, "string", p.String(), c.SLPos.String)
			}
			off, suf, dpiOK := ParsePos(c.Token)
			if c.DpiPos == nil {
				if dpiOK {
					t.Fatalf("ParsePos(%q) = %d,%q, want false", c.Token, off, suf)
				}
			} else {
				if !dpiOK {
					t.Fatalf("ParsePos(%q) failed", c.Token)
				}
				requireEqual(t, "dpi_offset", off, c.DpiPos.Offset)
				requireEqual(t, "dpi_suffix", suf, c.DpiPos.Suffix)
			}
		})
	}

	for _, c := range g.Validity {
		input := strategyFromJSON(c.Input)
		gotGroups := [][][]string{}
		for _, grp := range AutoGroups(input) {
			gotGroups = append(gotGroups, optionsTokens(grp))
		}
		requireEqual(t, "auto_groups "+FmtLong(input), gotGroups, c.AutoGroups)
		requireEqual(t, "is_valid "+FmtLong(input), ValidStrict(input), c.IsValid)
		canon := Canon(input.Options)
		requireEqual(t, "canon "+FmtLong(input), strategyTokens(canon), c.Canon)
		requireEqual(t, "canon_fmt "+FmtLong(input), Fmt(canon), c.CanonFmt)
	}

	for _, c := range g.ShlexQuote {
		requireEqual(t, "shlex_quote "+c.Input, ShlexQuote(c.Input), c.Quoted)
	}

	pre, err := ReadStrategies(inputPath("pre-config.txt"))
	if err != nil {
		t.Fatalf("ReadStrategies(pre-config): %v", err)
	}
	if len(pre) != len(g.PreConfig) {
		t.Fatalf("ReadStrategies count = %d, want %d", len(pre), len(g.PreConfig))
	}
	for i, want := range g.PreConfig {
		requireEqual(t, "pre_config raw", strategyTokens(pre[i]), want.Raw)
		requireEqual(t, "pre_config fmt", Fmt(pre[i]), want.Fmt)
		requireEqual(t, "pre_config line", strings.Join(Flatten(pre[i]), " "), want.Line)
	}

	for name, want := range g.Corpus {
		good, bad, err := LoadCorpus(inputPath(name))
		if err != nil {
			t.Fatalf("LoadCorpus(%s): %v", name, err)
		}
		goodRaw := make([][][]string, 0, len(good))
		goodShort := make([]string, 0, len(good))
		for _, s := range good {
			goodRaw = append(goodRaw, strategyTokens(s))
			short, err := FmtShort(s)
			if err != nil {
				t.Fatalf("FmtShort corpus %s: %v", name, err)
			}
			goodShort = append(goodShort, short)
		}
		requireEqual(t, "corpus good "+name, goodRaw, want.Good)
		requireEqual(t, "corpus good_short "+name, goodShort, want.GoodShort)
		badGot := make([][]any, 0, len(bad))
		for _, b := range bad {
			badGot = append(badGot, []any{float64(b.Line), b.Why})
		}
		requireEqual(t, "corpus bad "+name, badGot, want.Bad)
	}
}
