package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

var errHelp = errors.New("cli: help requested")

type parseError struct{ msg string }

func (e *parseError) Error() string { return e.msg }

func perr(format string, args ...any) error {
	return &parseError{msg: fmt.Sprintf(format, args...)}
}

type commonOpts struct {
	groups  string
	sites   []string
	urls    string
	timeout float64
}

type diagnoseOpts struct {
	commonOpts
}

type searchOpts struct {
	commonOpts
	ciadpi          string
	ciadpiSet       bool
	portBase        int
	workers         int
	siteConcurrency int
	repeats         int
	maxCandidates   int
	top             int
	out             string
	resume          string
	noVerify        bool
	preConfig       string
	corpus          string
	corpusBudget    int
	seed            int64
}

type evalOpts struct {
	commonOpts
	ciadpi    string
	ciadpiSet bool
	portBase  int
	repeats   int
	strategy  []string
}

type flagSpec struct {
	hasValue bool
	apply    func(value string) error
}

type flagParser struct {
	args          []string
	i             int
	stopAtUnknown bool
	specs         map[string]flagSpec
	tail          []string
	extras        []string
}

// parse проходит args до конца (или до первого неизвестного токена/-- при
// stopAtUnknown), вызывая apply для распознанных флагов.
func (p *flagParser) parse() error {
	for p.i < len(p.args) {
		tok := p.args[p.i]
		if tok == "--" {
			if p.stopAtUnknown {
				p.tail = append(p.tail, p.args[p.i+1:]...)
				p.i = len(p.args)
				return nil
			}
			// argparse без позиционных аргументов возвращает "--" в
			// unrecognized, а не молча отбрасывает.
			p.extras = append(p.extras, p.args[p.i:]...)
			p.i = len(p.args)
			break
		}
		name, val, hasEq := tok, "", false
		if strings.HasPrefix(tok, "--") {
			if k := strings.IndexByte(tok, '='); k >= 0 {
				name, val, hasEq = tok[:k], tok[k+1:], true
			}
		}
		if name == "-h" || name == "--help" {
			if hasEq {
				return perr("argument -h/--help: ignored explicit argument %s", strategy.PyRepr(val))
			}
			return errHelp
		}
		spec, ok := p.specs[name]
		if !ok {
			if p.stopAtUnknown {
				p.tail = append(p.tail, p.args[p.i:]...)
				p.i = len(p.args)
				return nil
			}
			// Как parse_known_args: неизвестная опция попадает в
			// unrecognized, а следующее за ней значение (если оно не похоже
			// на опцию) — тоже.
			p.extras = append(p.extras, tok)
			p.i++
			if strings.HasPrefix(tok, "-") && tok != "-" && !hasEq &&
				p.i < len(p.args) && !looksLikeOption(p.args[p.i]) {
				p.extras = append(p.extras, p.args[p.i])
				p.i++
			}
			continue
		}
		p.i++
		if spec.hasValue {
			if !hasEq {
				if p.i >= len(p.args) {
					return perr("argument %s: expected one argument", name)
				}
				next := p.args[p.i]
				// Как argparse: значение, похожее на опцию, не съедается.
				// Отрицательные числа и одиночный "-" — допустимые значения.
				if strings.HasPrefix(next, "-") && next != "-" && !looksNegativeNumber(next) {
					return perr("argument %s: expected one argument", name)
				}
				val = next
				p.i++
			}
			if err := spec.apply(val); err != nil {
				return err
			}
		} else {
			if hasEq {
				return perr("argument %s: ignored explicit argument %s", name, strategy.PyRepr(val))
			}
			if err := spec.apply(""); err != nil {
				return err
			}
		}
	}
	if len(p.extras) > 0 {
		return perr("unrecognized arguments: %s", strings.Join(p.extras, " "))
	}
	return nil
}

// looksLikeOption повторяет проверку argparse: значение, начинающееся с "-",
// не считается обычным значением, кроме одиночного "-" и отрицательных чисел.
func looksLikeOption(s string) bool {
	if s == "-" || !strings.HasPrefix(s, "-") {
		return false
	}
	return !looksNegativeNumber(s)
}

// looksNegativeNumber повторяет _negative_number_matcher argparse:
// ^-\d+$ или ^-\d*\.\d+$.
func looksNegativeNumber(s string) bool {
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	body := s[1:]
	dot := strings.IndexByte(body, '.')
	if dot < 0 {
		for i := 0; i < len(body); i++ {
			if body[i] < '0' || body[i] > '9' {
				return false
			}
		}
		return true
	}
	frac := body[dot+1:]
	if frac == "" {
		return false
	}
	for i := 0; i < len(frac); i++ {
		if frac[i] < '0' || frac[i] > '9' {
			return false
		}
	}
	for i := 0; i < dot; i++ {
		if body[i] < '0' || body[i] > '9' {
			return false
		}
	}
	return true
}

func intSetter(name string, dst *int) flagSpec {
	return flagSpec{hasValue: true, apply: func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil {
			return perr("argument %s: invalid int value: %s", name, strategy.PyRepr(v))
		}
		*dst = n
		return nil
	}}
}

func int64Setter(name string, dst *int64) flagSpec {
	return flagSpec{hasValue: true, apply: func(v string) error {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return perr("argument %s: invalid int value: %s", name, strategy.PyRepr(v))
		}
		*dst = n
		return nil
	}}
}

func floatSetter(name string, dst *float64) flagSpec {
	return flagSpec{hasValue: true, apply: func(v string) error {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return perr("argument %s: invalid float value: %s", name, strategy.PyRepr(v))
		}
		*dst = n
		return nil
	}}
}

func stringSetter(dst *string) flagSpec {
	return flagSpec{hasValue: true, apply: func(v string) error {
		*dst = v
		return nil
	}}
}

func commonFlags(c *commonOpts) map[string]flagSpec {
	return map[string]flagSpec{
		"--groups":  stringSetter(&c.groups),
		"--urls":    stringSetter(&c.urls),
		"--timeout": floatSetter("--timeout", &c.timeout),
		"--sites": {hasValue: true, apply: func(v string) error {
			c.sites = append(c.sites, v)
			return nil
		}},
	}
}

func parseDiagnose(args []string) (diagnoseOpts, error) {
	o := diagnoseOpts{commonOpts: commonOpts{timeout: eval.DefaultTimeout}}
	p := flagParser{args: args, specs: commonFlags(&o.commonOpts)}
	if err := p.parse(); err != nil {
		return o, err
	}
	return o, nil
}

func parseSearch(args []string) (searchOpts, error) {
	o := searchOpts{
		commonOpts:      commonOpts{timeout: eval.DefaultTimeout},
		ciadpi:          eval.DefaultCiadpi,
		portBase:        eval.DefaultPortBase,
		workers:         eval.DefaultWorkers,
		siteConcurrency: eval.DefaultSiteConcurrency,
		repeats:         eval.DefaultRepeats,
		maxCandidates:   eval.DefaultMaxCandidates,
		top:             eval.DefaultTop,
		out:             "results",
		corpusBudget:    300,
	}
	specs := commonFlags(&o.commonOpts)
	specs["--ciadpi"] = flagSpec{hasValue: true, apply: func(v string) error {
		o.ciadpi = v
		o.ciadpiSet = true
		return nil
	}}
	specs["--port-base"] = intSetter("--port-base", &o.portBase)
	specs["--workers"] = intSetter("--workers", &o.workers)
	specs["--site-concurrency"] = intSetter("--site-concurrency", &o.siteConcurrency)
	specs["--repeats"] = intSetter("--repeats", &o.repeats)
	specs["--max-candidates"] = intSetter("--max-candidates", &o.maxCandidates)
	specs["--top"] = intSetter("--top", &o.top)
	specs["--out"] = stringSetter(&o.out)
	specs["--resume"] = stringSetter(&o.resume)
	specs["--pre-config"] = stringSetter(&o.preConfig)
	specs["--corpus"] = stringSetter(&o.corpus)
	specs["--corpus-budget"] = intSetter("--corpus-budget", &o.corpusBudget)
	specs["--seed"] = int64Setter("--seed", &o.seed)
	specs["--no-verify"] = flagSpec{hasValue: false, apply: func(string) error {
		o.noVerify = true
		return nil
	}}
	p := flagParser{args: args, specs: specs}
	if err := p.parse(); err != nil {
		return o, err
	}
	return o, nil
}

func parseEval(args []string) (evalOpts, error) {
	o := evalOpts{
		commonOpts: commonOpts{timeout: eval.DefaultTimeout},
		ciadpi:     eval.DefaultCiadpi,
		portBase:   eval.DefaultPortBase,
		repeats:    eval.DefaultRepeats,
	}
	specs := commonFlags(&o.commonOpts)
	specs["--ciadpi"] = flagSpec{hasValue: true, apply: func(v string) error {
		o.ciadpi = v
		o.ciadpiSet = true
		return nil
	}}
	specs["--port-base"] = intSetter("--port-base", &o.portBase)
	specs["--repeats"] = intSetter("--repeats", &o.repeats)
	p := flagParser{args: args, stopAtUnknown: true, specs: specs}
	if err := p.parse(); err != nil {
		return o, err
	}
	// Python cmd_eval отбрасывает все токены "--" из хвоста стратегии.
	for _, t := range p.tail {
		if t != "--" {
			o.strategy = append(o.strategy, t)
		}
	}
	return o, nil
}
