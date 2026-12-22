package cli

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseDiagnoseDefaults(t *testing.T) {
	o, err := parseDiagnose(nil)
	if err != nil {
		t.Fatalf("parseDiagnose: %v", err)
	}
	if o.groups != "" || o.urls != "" || len(o.sites) != 0 || o.timeout != 6.0 {
		t.Fatalf("диагностика по умолчанию = %+v", o)
	}
}

func TestParseSearchDefaults(t *testing.T) {
	o, err := parseSearch(nil)
	if err != nil {
		t.Fatalf("parseSearch: %v", err)
	}
	if o.groups != "" || o.urls != "" || len(o.sites) != 0 || o.timeout != 6.0 {
		t.Fatalf("общие опции search = %+v", o.commonOpts)
	}
	if o.ciadpi != "./ciadpi" || o.ciadpiSet || o.portBase != 21080 ||
		o.workers != 3 || o.siteConcurrency != 5 || o.repeats != 2 ||
		o.maxCandidates != 400 || o.top != 15 || o.out != "results" ||
		o.resume != "" || o.noVerify || o.preConfig != "" || o.corpus != "" ||
		o.corpusBudget != 300 || o.seed != 0 {
		t.Fatalf("search по умолчанию = %+v", o)
	}
}

func TestParseSearchAllFlagsAndEqualsForms(t *testing.T) {
	o, err := parseSearch([]string{
		"--groups", "youtube, discord",
		"--sites", "a=one.txt",
		"--sites=b=two.txt",
		"--urls", "./urls",
		"--timeout=2.5",
		"--ciadpi", "./bin/ciadpi",
		"--port-base=21100",
		"--workers=2",
		"--site-concurrency", "7",
		"--repeats=1",
		"--max-candidates", "0",
		"--top=-1",
		"--out", "myresults",
		"--resume", "./prev",
		"--no-verify",
		"--pre-config", "./pre.txt",
		"--corpus=./corpus.txt",
		"--corpus-budget", "12",
		"--seed", "-5",
	})
	if err != nil {
		t.Fatalf("parseSearch: %v", err)
	}
	if o.groups != "youtube, discord" || o.urls != "./urls" || o.timeout != 2.5 {
		t.Fatalf("общие опции = %+v", o.commonOpts)
	}
	if !reflect.DeepEqual(o.sites, []string{"a=one.txt", "b=two.txt"}) {
		t.Fatalf("sites = %v", o.sites)
	}
	if o.ciadpi != "./bin/ciadpi" || !o.ciadpiSet || o.portBase != 21100 ||
		o.workers != 2 || o.siteConcurrency != 7 || o.repeats != 1 ||
		o.maxCandidates != 0 || o.top != -1 || o.out != "myresults" ||
		o.resume != "./prev" || !o.noVerify || o.preConfig != "./pre.txt" ||
		o.corpus != "./corpus.txt" || o.corpusBudget != 12 || o.seed != -5 {
		t.Fatalf("search = %+v", o)
	}
}

func TestParseEvalBothForms(t *testing.T) {
	argsWithDash := []string{
		"--ciadpi", "x", "--urls", "d", "--timeout", "4", "--repeats", "1",
		"--groups", "youtube", "--sites", "a=b", "--sites", "c=d",
		"--port-base", "21081", "--", "--tlsrec", "1+s", "-o1",
	}
	o, err := parseEval(argsWithDash)
	if err != nil {
		t.Fatalf("parseEval с --: %v", err)
	}
	if o.ciadpi != "x" || !o.ciadpiSet || o.urls != "d" || o.timeout != 4 ||
		o.repeats != 1 || o.groups != "youtube" || o.portBase != 21081 ||
		!reflect.DeepEqual(o.sites, []string{"a=b", "c=d"}) {
		t.Fatalf("поля eval = %+v", o)
	}
	if want := []string{"--tlsrec", "1+s", "-o1"}; !reflect.DeepEqual(o.strategy, want) {
		t.Fatalf("strategy = %v, want %v", o.strategy, want)
	}

	// Без "--": известные флаги читаются, пока узнаются, первый неизвестный
	// токен начинает хвост стратегии.
	o, err = parseEval([]string{
		"--ciadpi", "x", "--timeout", "4", "--repeats", "1",
		"--tlsrec", "1+s", "--auto", "t,r,s", "-r-5+se", "--ciadpi", "literal",
	})
	if err != nil {
		t.Fatalf("parseEval без --: %v", err)
	}
	if o.ciadpi != "x" || o.timeout != 4 || o.repeats != 1 {
		t.Fatalf("известные флаги до хвоста = %+v", o)
	}
	want := []string{"--tlsrec", "1+s", "--auto", "t,r,s", "-r-5+se", "--ciadpi", "literal"}
	if !reflect.DeepEqual(o.strategy, want) {
		t.Fatalf("strategy без -- = %v, want %v", o.strategy, want)
	}

	// Токены "--" внутри хвоста отбрасываются, как в Python cmd_eval.
	o, err = parseEval([]string{"--", "--tlsrec", "--", "1+s"})
	if err != nil {
		t.Fatalf("parseEval с -- в хвосте: %v", err)
	}
	if want := []string{"--tlsrec", "1+s"}; !reflect.DeepEqual(o.strategy, want) {
		t.Fatalf("strategy = %v, want %v", o.strategy, want)
	}
}

func TestParseEvalHelpAndEmptyStrategy(t *testing.T) {
	if _, err := parseEval([]string{"--help"}); !errors.Is(err, errHelp) {
		t.Fatalf("--help: err = %v, want errHelp", err)
	}
	if _, err := parseEval([]string{"-h"}); !errors.Is(err, errHelp) {
		t.Fatalf("-h: err = %v, want errHelp", err)
	}
	o, err := parseEval([]string{"--", "--help"})
	if err != nil {
		t.Fatalf("-- --help: %v", err)
	}
	if want := []string{"--help"}; !reflect.DeepEqual(o.strategy, want) {
		t.Fatalf("-- --help: strategy = %v", o.strategy)
	}
	o, err = parseEval(nil)
	if err != nil {
		t.Fatalf("пустой eval: %v", err)
	}
	if o.ciadpi != "./ciadpi" || o.timeout != 6.0 || o.portBase != 21080 || o.repeats != 2 || len(o.strategy) != 0 {
		t.Fatalf("eval по умолчанию = %+v", o)
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		call func() error
		want string
	}{
		{"int", func() error { _, err := parseSearch([]string{"--workers", "abc"}); return err },
			"argument --workers: invalid int value: 'abc'"},
		{"int64", func() error { _, err := parseSearch([]string{"--seed", "x"}); return err },
			"argument --seed: invalid int value: 'x'"},
		{"float", func() error { _, err := parseDiagnose([]string{"--timeout", "nope"}); return err },
			"argument --timeout: invalid float value: 'nope'"},
		{"missing value", func() error { _, err := parseSearch([]string{"--groups"}); return err },
			"argument --groups: expected one argument"},
		{"unrecognized", func() error { _, err := parseSearch([]string{"--nope"}); return err },
			"unrecognized arguments: --nope"},
		{"bool with value", func() error { _, err := parseSearch([]string{"--no-verify=1"}); return err },
			"argument --no-verify: ignored explicit argument '1'"},
		{"diagnose unknown", func() error { _, err := parseDiagnose([]string{"--ciadpi", "x"}); return err },
			"unrecognized arguments: --ciadpi x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseDoubleDashOnNonEval(t *testing.T) {
	if _, err := parseSearch([]string{"--", "foo"}); err == nil || err.Error() != "unrecognized arguments: -- foo" {
		t.Fatalf("search -- foo: err = %v", err)
	}
	if _, err := parseSearch([]string{"--"}); err == nil || err.Error() != "unrecognized arguments: --" {
		t.Fatalf("search --: err = %v", err)
	}
}

func TestParseArgparseOptionValues(t *testing.T) {
	// Значение, похожее на опцию, не съедается, как в argparse.
	for _, args := range [][]string{
		{"--groups", "--urls"},
		{"--out", "--no-verify"},
	} {
		if _, err := parseSearch(args); err == nil ||
			err.Error() != "argument "+args[0]+": expected one argument" {
			t.Fatalf("search %v: err = %v", args, err)
		}
	}
	if _, err := parseEval([]string{"--ciadpi", "--", "--tlsrec"}); err == nil ||
		err.Error() != "argument --ciadpi: expected one argument" {
		t.Fatalf("eval --ciadpi --: err = %v", err)
	}

	// Отрицательные числа и одиночный "-" — допустимые значения.
	o, err := parseSearch([]string{
		"--workers", "-1", "--timeout", "-2.5", "--out", "-", "--seed", "-7",
	})
	if err != nil {
		t.Fatalf("отрицательные значения: %v", err)
	}
	if o.workers != -1 || o.timeout != -2.5 || o.out != "-" || o.seed != -7 {
		t.Fatalf("отрицательные значения: %+v", o)
	}
	if _, err := parseSearch([]string{"--timeout", "-.5"}); err != nil {
		t.Fatalf("--timeout -.5: %v", err)
	}

	if _, err := parseSearch([]string{"--top", "-"}); err == nil ||
		err.Error() != "argument --top: invalid int value: '-'" {
		t.Fatalf("--top -: err = %v", err)
	}
	if _, err := parseSearch([]string{"--help=x"}); err == nil ||
		err.Error() != "argument -h/--help: ignored explicit argument 'x'" {
		t.Fatalf("--help=x: err = %v", err)
	}

	// parse_known_args собирает все лишние токены, а известные опции
	// после них всё равно разбирает; --help срабатывает сразу.
	for _, tc := range []struct {
		call func() error
		want string
	}{
		{func() error { _, err := parseDiagnose([]string{"--ciadpi", "x", "--groups", "foo"}); return err },
			"unrecognized arguments: --ciadpi x"},
		{func() error { _, err := parseDiagnose([]string{"--nope", "--ciadpi", "x"}); return err },
			"unrecognized arguments: --nope --ciadpi x"},
		{func() error { _, err := parseDiagnose([]string{"pos", "--nope"}); return err },
			"unrecognized arguments: pos --nope"},
		{func() error { _, err := parseDiagnose([]string{"--nope=1"}); return err },
			"unrecognized arguments: --nope=1"},
	} {
		if err := tc.call(); err == nil || err.Error() != tc.want {
			t.Fatalf("err = %v, want %q", err, tc.want)
		}
	}
	if _, err := parseDiagnose([]string{"--nope", "--help"}); !errors.Is(err, errHelp) {
		t.Fatalf("--nope --help: err = %v, want errHelp", err)
	}
}

func TestParseGroups(t *testing.T) {
	if got := parseGroups(""); got != nil {
		t.Fatalf("parseGroups(\"\") = %v", got)
	}
	got := parseGroups("youtube, discord ,googlevideo")
	want := []string{"youtube", "discord", "googlevideo"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseGroups = %v, want %v", got, want)
	}
}
