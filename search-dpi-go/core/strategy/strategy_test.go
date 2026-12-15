package strategy

import (
	"os"
	"path/filepath"
	"testing"
)

// Строки из реального корпуса (byebyedpi-config.txt) — по одной на каждую особенность синтаксиса.
var corpusLines = []struct {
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

func opt(name string, args ...string) Option {
	return Option{Name: name, Args: args}
}

func strat(opts ...Option) Strategy {
	return Strategy{Options: opts}
}

func parseMust(t *testing.T, line string) Strategy {
	t.Helper()
	s, err := Parse(line)
	if err != nil {
		t.Fatalf("Parse(%q): %v", line, err)
	}
	return s
}

func cleanMust(t *testing.T, s Strategy) Strategy {
	t.Helper()
	c := Clean(s)
	if c == nil {
		t.Fatalf("Clean(%q) = nil", Fmt(s))
	}
	return *c
}

func requireEqualStrategy(t *testing.T, what string, got, want Strategy) {
	t.Helper()
	if !got.Equal(want) {
		t.Fatalf("%s:\n got: %s\nwant: %s", what, FmtLong(got), FmtLong(want))
	}
}

func TestParseShortForms(t *testing.T) {
	s := parseMust(t, `-n "google.com" -Qr -f-204 -s1:5+sm -At,r,s -T 1`)
	want := strat(
		opt("--fake-sni", "google.com"),
		opt("--fake-tls-mod", "r"),
		opt("--fake", "-204"),
		opt("--split", "1:5+sm"),
		opt("--auto", "t,r,s"),
		opt("-T", "1"),
	)
	requireEqualStrategy(t, "short forms", s, want)
}

func TestParseLongAndEqForms(t *testing.T) {
	requireEqualStrategy(t, "--auto=torst --mod-http=h,d",
		parseMust(t, "--auto=torst --mod-http=h,d"),
		strat(opt("--auto", "torst"), opt("--mod-http", "h,d")))
	requireEqualStrategy(t, "--fake -1 --ttl 8",
		parseMust(t, "--fake -1 --ttl 8"),
		strat(opt("--fake", "-1"), opt("--ttl", "8")))
	requireEqualStrategy(t, "--timeout 3",
		parseMust(t, "--timeout 3"),
		strat(opt("-T", "3")))
}

func TestFlagClusterWithoutArg(t *testing.T) {
	requireEqualStrategy(t, "-SY",
		parseMust(t, "-SY"),
		strat(opt("--md5sig"), opt("--drop-sack")))
}

func TestParseErrorsTable(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"-Z1", "неизвестный ключ -Z"},
		{"--nope 1", "неизвестный ключ --nope"},
		{"-s", "у -s нет аргумента"},
		{"stray", "лишний токен 'stray'"},
		{"-n \"unclosed", "No closing quotation"},
		{"--split", "у --split нет аргумента"},
		{"--md5sig=1", "--md5sig не принимает аргумент"},
		{"a\\", "No escaped character"},
	}
	for _, c := range cases {
		_, err := Parse(c.line)
		if err == nil {
			t.Fatalf("Parse(%q) succeeded, want error %q", c.line, c.want)
		}
		if err.Error() != c.want {
			t.Fatalf("Parse(%q) error = %q, want %q", c.line, err.Error(), c.want)
		}
	}
}

func TestShlexSplitCases(t *testing.T) {
	type splitCase struct {
		in   string
		want []string
		err  string
	}
	cases := []splitCase{
		{in: `-n "google.com"`, want: []string{"-n", "google.com"}},
		{in: `-n 'google.com'`, want: []string{"-n", "google.com"}},
		{in: "", want: []string{}},
		{in: "   ", want: []string{}},
		{in: `a\ b`, want: []string{"a b"}},
		{in: `"a\"b"`, want: []string{`a"b`}},
		{in: `"a\b"`, want: []string{`a\b`}},
		{in: `a"b c"d`, want: []string{"ab cd"}},
		{in: "it's", err: "No closing quotation"},
		{in: `"unterminated`, err: "No closing quotation"},
		{in: "a\tb\nc", want: []string{"a", "b", "c"}},
		{in: `"a b"c`, want: []string{"a bc"}},
		{in: `''`, want: []string{""}},
		{in: `a\`, err: "No escaped character"},
		{in: `\n`, want: []string{"n"}},
		{in: "\"a\nb\"", want: []string{"a\nb"}},
		{in: "a\\\nb", want: []string{"a\nb"}},
		{in: `"a\`, err: "No escaped character"},
		{in: `a\\`, want: []string{`a\`}},
		{in: `"a\\b"`, want: []string{`a\b`}},
		{in: `'a\b'`, want: []string{`a\b`}},
		{in: "a\rb", want: []string{"a", "b"}},
		{in: "a\\\r\nb", want: []string{"a\r", "b"}},
	}
	for _, c := range cases {
		got, err := ShlexSplit(c.in)
		if c.err != "" {
			if err == nil {
				t.Fatalf("ShlexSplit(%q) = %#v, want error %q", c.in, got, c.err)
			}
			if err.Error() != c.err {
				t.Fatalf("ShlexSplit(%q) error = %q, want %q", c.in, err.Error(), c.err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ShlexSplit(%q) error: %v", c.in, err)
		}
		requireEqual(t, "ShlexSplit "+c.in, got, c.want)
	}
}

func TestRoundTripAllSamples(t *testing.T) {
	for _, tc := range corpusLines {
		s := parseMust(t, tc.line)
		short, err := FmtShort(s)
		if err != nil {
			t.Fatalf("%s: FmtShort: %v", tc.name, err)
		}
		requireEqualStrategy(t, tc.name+" short", parseMust(t, short), s)
		requireEqualStrategy(t, tc.name+" long", parseMust(t, FmtLong(s)), s)
	}
}

func TestCorpusFilesRoundTrip(t *testing.T) {
	for _, name := range []string{"byebyedpi-config.txt", "pre-config.txt"} {
		good, bad, err := LoadCorpus(inputPath(name))
		if err != nil {
			t.Fatalf("LoadCorpus(%s): %v", name, err)
		}
		if len(bad) != 0 {
			t.Fatalf("LoadCorpus(%s) reported bad lines: %#v", name, bad)
		}
		if len(good) == 0 {
			t.Fatalf("LoadCorpus(%s) returned no strategies", name)
		}
		for i, s := range good {
			short, err := FmtShort(s)
			if err != nil {
				t.Fatalf("%s[%d]: FmtShort: %v", name, i, err)
			}
			requireEqualStrategy(t, name+" short", parseMust(t, short), s)
			requireEqualStrategy(t, name+" long", parseMust(t, FmtLong(s)), s)
		}
	}
}

func TestPos(t *testing.T) {
	p, ok := ParseFullPos("3:5+sm")
	if !ok {
		t.Fatal("ParseFullPos(3:5+sm) failed")
	}
	requireEqual(t, "offset", p.Offset, 3)
	if p.Repeats == nil || *p.Repeats != 5 {
		t.Fatalf("repeats = %v, want 5", p.Repeats)
	}
	requireEqual(t, "skip", p.Skip, (*int)(nil))
	requireEqual(t, "flags", p.Flags, "+sm")
	if got := p.String(); got != "3:5+sm" {
		t.Fatalf("String(3:5+sm) = %q", got)
	}

	for _, tok := range []string{"-200", "1:3:5+sm"} {
		p, ok := ParseFullPos(tok)
		if !ok {
			t.Fatalf("ParseFullPos(%q) failed", tok)
		}
		requireEqual(t, "pos string "+tok, p.String(), tok)
	}
	p, ok = ParseFullPos("1+nme")
	if !ok || p.Flags != "+nme" {
		t.Fatalf("ParseFullPos(1+nme) = %#v, %v", p, ok)
	}
	for _, bad := range []string{"abc", "1:"} {
		if _, ok := ParseFullPos(bad); ok {
			t.Fatalf("ParseFullPos(%q) succeeded", bad)
		}
	}

	for _, tc := range []struct {
		tok string
		n   int
		suf string
	}{
		{"3:5+sm", 3, ":5+sm"},
		{"1:3:5+sm", 1, ":3:5+sm"},
	} {
		n, suf, ok := ParsePos(tc.tok)
		if !ok {
			t.Fatalf("ParsePos(%q) failed", tc.tok)
		}
		requireEqual(t, "parse_pos n "+tc.tok, n, tc.n)
		requireEqual(t, "parse_pos suffix "+tc.tok, suf, tc.suf)
	}
	for _, tok := range []string{"1:", "abc", "1+x"} {
		if _, _, ok := ParsePos(tok); ok {
			t.Fatalf("ParsePos(%q) succeeded", tok)
		}
	}
	for tok, want := range map[string]int{"1+se": 1, "-5+se": -5, "3+sm": 3} {
		n, _, ok := ParsePos(tok)
		if !ok || n != want {
			t.Fatalf("ParsePos(%q) = %d, %v, want %d", tok, n, ok, want)
		}
	}
}

func TestGroupsRoundTrip(t *testing.T) {
	for _, tc := range corpusLines {
		s := cleanMust(t, parseMust(t, tc.line))
		got := JoinGroups(SplitGroups(s))
		requireEqualStrategy(t, tc.name, got, s)
	}
}

func TestLadderStructure(t *testing.T) {
	line := ""
	for _, tc := range corpusLines {
		if tc.name == "ladder5" {
			line = tc.line
		}
	}
	g := SplitGroups(cleanMust(t, parseMust(t, line)))
	gotTriggers := make([]any, len(g))
	for i, grp := range g {
		if grp.Trigger == nil {
			gotTriggers[i] = nil
		} else {
			gotTriggers[i] = *grp.Trigger
		}
	}
	requireEqual(t, "triggers", gotTriggers, []any{nil, "s", "t,r,s", "s", "t,r,s"})
	requireEqual(t, "group 2 opts", strategyTokens(strat(g[2].Opts...)), [][]string{{"--oob", "2"}, {"--fake", "-30"}})
}

func TestLeadingAuto(t *testing.T) {
	s := parseMust(t, "-At,r,s -d1")
	g := SplitGroups(s)
	requireEqual(t, "group count", len(g), 1)
	if g[0].Trigger == nil || *g[0].Trigger != "t,r,s" {
		t.Fatalf("trigger = %v, want t,r,s", g[0].Trigger)
	}
	requireEqualStrategy(t, "join leading auto", JoinGroups(g), s)
}

func TestUDPStrippedAndRestorable(t *testing.T) {
	line := ""
	for _, tc := range corpusLines {
		if tc.name == "ladder4" {
			line = tc.line
		}
	}
	s := cleanMust(t, parseMust(t, line))
	for _, o := range s.Options {
		if o.Name == "--udp-fake" {
			t.Fatalf("Clean left --udp-fake in %s", Fmt(s))
		}
	}
	back := WithUDPFake(s, 1)
	count := 0
	for _, o := range back.Options {
		if o.Name == "--udp-fake" {
			count++
		}
	}
	requireEqual(t, "udp-fake count", count, len(SplitGroups(s)))
	requireEqualStrategy(t, "strip udp", StripUDP(back), s)
}

func TestCleanSplitsLegacyMergedOptions(t *testing.T) {
	legacy := Strategy{Options: []Option{{Name: "--fake", Args: []string{"-1", "--ttl", "8"}}}}
	requireEqualStrategy(t, "merged fake+ttl", cleanMust(t, legacy),
		strat(opt("--fake", "-1"), opt("--ttl", "8")))
	legacy2 := Strategy{Options: []Option{{Name: "--fake", Args: []string{"-1", "--md5sig"}}}}
	requireEqualStrategy(t, "merged fake+md5sig", cleanMust(t, legacy2),
		strat(opt("--fake", "-1"), opt("--md5sig")))
	if got := Clean(strat(opt("--udp-fake", "1"))); got != nil {
		t.Fatalf("Clean(-a1) = %#v, want nil", got)
	}
}

func TestAddTimeout(t *testing.T) {
	s := parseMust(t, "-d1 -At,r,s -f-1")
	withT := AddTimeout(s, "1")
	if len(withT.Options) == 0 || !withT.Options[len(withT.Options)-1].Equal(opt("-T", "1")) {
		t.Fatalf("AddTimeout did not append -T 1: %s", Fmt(withT))
	}
	// Already present: unchanged.
	requireEqualStrategy(t, "add timeout idempotent", AddTimeout(withT, "1"), withT)
	onlyS := parseMust(t, "-d1 -As -f-1")
	requireEqualStrategy(t, "no timeout trigger", AddTimeout(onlyS, "1"), onlyS)
}

func TestValidityCorpusLines(t *testing.T) {
	for _, tc := range corpusLines {
		s := cleanMust(t, parseMust(t, tc.line))
		if why := WhyInvalid(s); why != "" {
			t.Fatalf("%s: why_invalid = %q, want empty", tc.name, why)
		}
	}
}

func TestRelaxedRulesAllowWhatStrictRejects(t *testing.T) {
	// несколько fake, несколько tlsrec, позиции не по возрастанию, повторы :N
	s := cleanMust(t, parseMust(t, "-f-43 -f-85 -r5 -r6+sh -s8+sh -d6+sh -s3:5+sm"))
	if !SyntaxOK(s) {
		t.Fatalf("syntax_ok = false, why = %q", WhyInvalid(s))
	}
	if ValidStrict(s) {
		t.Fatalf("ValidStrict accepted corpus-relaxed strategy: %s", Fmt(s))
	}
}

func TestWhyInvalidRejectsGarbage(t *testing.T) {
	cases := []Strategy{
		strat(opt("--split", "x")),
		strat(opt("--ttl", "-3")),
		strat(opt("--auto", "t,r,s")),
		func() Strategy {
			opts := make([]Option, MaxOptsWhy+1)
			for i := range opts {
				opts[i] = opt("--split", itoa(i+1))
			}
			return Strategy{Options: opts}
		}(),
	}
	for _, s := range cases {
		if WhyInvalid(s) == "" {
			t.Fatalf("WhyInvalid accepted %#v", strategyTokens(s))
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := make([]byte, 0, 8)
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func TestRepairDropsOrphanFakeMods(t *testing.T) {
	s := parseMust(t, "-d1 -Qr -t6 -As -f-1 -Qr")
	got := Repair(s)
	if got == nil {
		t.Fatal("Repair returned nil")
	}
	requireEqualStrategy(t, "repair", *got, parseMust(t, "-d1 -As -f-1 -Qr"))
	if Repair(strat(opt("--ttl", "5"))) != nil {
		t.Fatal("Repair should return nil when everything was orphan mods")
	}
}

func TestLoadCorpusSkipsCommentsDupesAndReportsBad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.txt")
	content := "# комментарий\n\n-d1 -s1+s -a1\n-d1 -s1+s\n-Z9\n-s abc\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	good, bad, err := LoadCorpus(p)
	if err != nil {
		t.Fatalf("LoadCorpus: %v", err)
	}
	if len(good) != 1 {
		t.Fatalf("good count = %d, want 1: %s", len(good), good)
	}
	requireEqualStrategy(t, "corpus good", good[0], parseMust(t, "-d1 -s1+s"))
	if len(bad) != 2 || bad[0].Line != 5 || bad[1].Line != 6 {
		t.Fatalf("bad = %#v, want lines 5 and 6", bad)
	}
	if bad[0].Why != "неизвестный ключ -Z" {
		t.Fatalf("bad[0].Why = %q", bad[0].Why)
	}
}

func TestReadStrategiesParsesShortSyntax(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pre.txt")
	content := "# комментарий\n\n-d1 -s1+s -n \"google.com\" -a1\n\n-o1 -f-1\n-o1 -f-1\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgs, err := ReadStrategies(p)
	if err != nil {
		t.Fatalf("ReadStrategies: %v", err)
	}
	if len(cfgs) != 2 {
		t.Fatalf("count = %d, want 2", len(cfgs))
	}
	requireEqual(t, "cfg[0] tokens", strategyTokens(cfgs[0]),
		[][]string{{"-d1"}, {"-s1+s"}, {"-n"}, {"google.com"}, {"-a1"}})
	requireEqual(t, "cfg[0] raw", cfgs[0].Raw,
		[]string{"-d1", "-s1+s", "-n", "google.com", "-a1"})
	requireEqual(t, "cfg[0] fmt", Fmt(cfgs[0]), "-d1 -s1+s -n google.com -a1")
	requireEqual(t, "cfg[1] flatten", Flatten(cfgs[1]), []string{"-o1", "-f-1"})
}

func TestStrictValidatorRules(t *testing.T) {
	// descending positions rejected, canon fixes order
	bad := strat(opt("--disorder", "3"), opt("--split", "1"))
	if ValidStrict(bad) {
		t.Fatal("descending positions accepted")
	}
	if !ValidStrict(Canon(bad.Options)) {
		t.Fatal("canon(descending) rejected")
	}
	// same position rejected
	if ValidStrict(strat(opt("--split", "1"), opt("--disorder", "1"))) {
		t.Fatal("same position accepted")
	}
	// mixed suffixes allowed
	if !ValidStrict(strat(opt("--split", "1"), opt("--disorder", "3+s"))) {
		t.Fatal("mixed suffix rejected")
	}
	// only one fake and tlsrec in a group
	if ValidStrict(strat(opt("--fake", "-1"), opt("--ttl", "5"), opt("--fake", "1"), opt("--ttl", "8"))) {
		t.Fatal("two fakes accepted")
	}
	if ValidStrict(strat(opt("--tlsrec", "1+s"), opt("--tlsrec", "3+s"))) {
		t.Fatal("two tlsrecs accepted")
	}
	// fake modifier requires fake
	sni := opt("--fake-sni", "google.com")
	if ValidStrict(strat(sni)) {
		t.Fatal("fake-sni without fake accepted")
	}
	if !ValidStrict(strat(opt("--fake", "-1"), opt("--ttl", "8"), sni)) {
		t.Fatal("fake with modifiers rejected")
	}
	// long chain valid
	long := strat(
		opt("--oob", "1"), opt("--tlsrec", "-5+se"), opt("--disorder", "3"),
		opt("--fake", "-1"), opt("--ttl", "8"), sni,
		opt("--fake-tls-mod", "rand"),
		opt("--split", "1+s"), opt("--split", "6+s"),
		opt("--split", "12+s"), opt("--split", "20+s"),
	)
	if !ValidStrict(long) {
		t.Fatal("long chain rejected")
	}
	// MAX_OPTS boundary
	sixteen := make([]Option, 0, 17)
	for i := 1; i <= 16; i++ {
		sixteen = append(sixteen, opt("--oob", itoa(i)))
	}
	if !ValidStrict(Strategy{Options: sixteen}) {
		t.Fatal("16 options rejected")
	}
	withExtra := append(append([]Option(nil), sixteen...), opt("--split", "99"))
	if ValidStrict(Strategy{Options: withExtra}) {
		t.Fatal("17 options accepted")
	}
}

func TestCanonPutsFakeModifierRightAfterFake(t *testing.T) {
	in := []Option{
		opt("--tlsrec", "-5+se"),
		opt("--fake-sni", "google.com"),
		opt("--fake", "-1"),
		opt("--ttl", "8"),
	}
	got := Canon(in)
	// ADR-1: --fake и --ttl — два отдельных параметра; --ttl (other) идёт после tlsrec.
	want := strat(
		opt("--fake", "-1"),
		opt("--fake-sni", "google.com"),
		opt("--tlsrec", "-5+se"),
		opt("--ttl", "8"),
	)
	requireEqualStrategy(t, "canon", got, want)
}

func TestStrictValidatorAutoGroups(t *testing.T) {
	auto := opt("--auto", "t,r,s")
	validGroups := strat(
		opt("--oob", "1"), opt("--tlsrec", "-5+se"), auto,
		opt("--disorder", "1"), opt("--fake", "-1"),
		opt("--fake-sni", "google.com"), opt("--fake-tls-mod", "rand"),
	)
	if !ValidStrict(validGroups) {
		t.Fatal("valid auto groups rejected")
	}
	if ValidStrict(strat(opt("--tlsrec", "1+s"), auto)) {
		t.Fatal("trailing --auto accepted")
	}
	if ValidStrict(strat(auto, opt("--tlsrec", "1+s"), opt("--auto", "torst"))) {
		t.Fatal("--auto with trailing empty group accepted")
	}
	if !ValidStrict(strat(opt("--disorder", "1"), auto, opt("--disorder", "1"))) {
		t.Fatal("same position in different auto groups rejected")
	}
	if ValidStrict(strat(opt("--disorder", "1"), opt("--disorder", "1"))) {
		t.Fatal("duplicate in same group accepted")
	}
	if !IsAuto(opt("-At,r,s")) || !IsAuto(opt("--auto", "t,r,s")) || IsAuto(opt("--tlsrec", "1")) {
		t.Fatal("IsAuto classification mismatch")
	}
}

func TestKeyUsesCanonicalLongForm(t *testing.T) {
	a := cleanMust(t, Strategy{Options: []Option{{Name: "--fake", Args: []string{"-1", "--ttl", "8"}}}})
	b := cleanMust(t, parseMust(t, "--fake -1 --ttl 8"))
	requireEqual(t, "key merged vs parsed", a.Key(), b.Key())
	requireEqual(t, "key long form", a.Key(), "--fake -1 --ttl 8")

	quoted := parseMust(t, `--fake-sni "google.com"`)
	requireEqual(t, "key quoting", quoted.Key(), "--fake-sni google.com")
	spaced := parseMust(t, `--fake-sni "a b"`)
	requireEqual(t, "key quoting space", spaced.Key(), `--fake-sni 'a b'`)

	c := a.Clone()
	c.Options[0].Args[0] = "42"
	if a.Options[0].Args[0] != "-1" {
		t.Fatal("Clone shares option args")
	}
}

func TestDescribe(t *testing.T) {
	s := parseMust(t, "-d1 -At,r,s -f-1")
	got := Describe(s)
	want := "  0. по умолчанию: -d1\n  1. после события t,r,s: -f-1"
	requireEqual(t, "describe", got, want)
}
