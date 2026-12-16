// Package gen строит кандидатов для поиска ByeDPI: базовые наборы, цепочки,
// пресеты, локальные мутации и операторы корпусного поиска.
package gen

import (
	"fmt"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// Caps — возможности конкретного бинарника/устройства. В core нет runtime.GOOS:
// платформа передаёт возможности снаружи (ADR-1, ADR-6).
type Caps struct {
	// MD5Sig — доступен ли --md5sig в сборке ciadpi.
	MD5Sig bool
}

// Позиции и значения из Python-генератора. Порядок срезов значим: он задаёт
// порядок кандидатов и детерминизм golden-сверки.
var (
	SplitPositions  = []string{"1", "2", "3", "5", "1+s", "2+s", "3+s", "5+s", "1+se", "1+sm"}
	FakePositions   = []string{"-1", "1", "1+s", "2+s"}
	FakeTTL         = []int{3, 5, 8, 10}
	TLSRecPositions = []string{"1+s", "2+s", "3+s", "5+s", "-5+se", "1+se"}
	ChainPositions  = []int{1, 3, 6, 9, 12, 15, 20, 25, 30, 35}
	AutoTriggers    = []string{"t,r,s", "torst"}
	AutoTimeout     = strategy.Option{Name: "-T", Args: []string{"1"}}
)

// PosOps — канонические имена позиционных приёмов в порядке _SPECS.
var PosOps = []string{"--split", "--disorder", "--oob", "--disoob", "--fake", "--tlsrec"}

// Splits — семейство split-приёмов (--split, --disorder, --oob, --disoob).
var Splits = []string{"--split", "--disorder", "--oob", "--disoob"}

// FakeModOptions — параметры, которые имеют смысл только вместе с --fake и
// добавляются к найденным стратегиям (EXTRA_OPTIONS в Python).
var FakeModOptions = []strategy.Option{
	{Name: "--fake-sni", Args: []string{"google.com"}},
	{Name: "--fake-sni", Args: []string{"www.google.com"}},
	{Name: "--fake-tls-mod", Args: []string{"rand"}},
	{Name: "--fake-tls-mod", Args: []string{"orig"}},
}

// FallbackPool — кандидаты для пар/связок, когда одиночные приёмы ничего не дали.
// В Python элемент --fake -1 --ttl 8 записан слитно; в Go это две Option (ADR-1).
var FallbackPool = []strategy.Strategy{
	{Options: []strategy.Option{{Name: "--disorder", Args: []string{"1"}}}},
	{Options: []strategy.Option{{Name: "--split", Args: []string{"1+s"}}}},
	{Options: []strategy.Option{{Name: "--disorder", Args: []string{"3+s"}}}},
	{Options: []strategy.Option{{Name: "--tlsrec", Args: []string{"1+s"}}}},
	{Options: []strategy.Option{
		{Name: "--fake", Args: []string{"-1"}},
		{Name: "--ttl", Args: []string{"8"}},
	}},
	{Options: []strategy.Option{{Name: "--oob", Args: []string{"1"}}}},
}

// PresetSpecs — пресеты из документации ByeDPI в нормализованном раздельном виде.
var PresetSpecs = [][]strategy.Option{
	{{Name: "--disorder", Args: []string{"1"}}},
	{
		{Name: "--split", Args: []string{"1"}},
		{Name: "--disorder", Args: []string{"3+s"}},
		{Name: "--mod-http", Args: []string{"h,d"}},
		{Name: "--auto", Args: []string{"torst"}},
		{Name: "--tlsrec", Args: []string{"1+s"}},
	},
	{
		{Name: "--disorder", Args: []string{"1"}},
		{Name: "--auto", Args: []string{"torst"}},
		{Name: "--tlsrec", Args: []string{"1+s"}},
	},
	{
		{Name: "--fake", Args: []string{"-1"}},
		{Name: "--ttl", Args: []string{"8"}},
	},
	{
		{Name: "--split", Args: []string{"1+s"}},
		{Name: "--disorder", Args: []string{"3+s"}},
	},
	{
		{Name: "--disorder", Args: []string{"1"}},
		{Name: "--fake", Args: []string{"-1"}},
	},
	{
		{Name: "--fake", Args: []string{"-1"}},
		{Name: "--md5sig"},
	},
}

func cloneOption(o strategy.Option) strategy.Option {
	return strategy.Option{Name: o.Name, Args: append([]string(nil), o.Args...)}
}

func cloneOptions(opts []strategy.Option) []strategy.Option {
	out := make([]strategy.Option, len(opts))
	for i, o := range opts {
		out[i] = cloneOption(o)
	}
	return out
}

func cloneStrategy(s strategy.Strategy) strategy.Strategy {
	return strategy.Strategy{Options: cloneOptions(s.Options)}
}

func hasOption(opts []strategy.Option, name string) bool {
	for _, o := range opts {
		if o.Name == name {
			return true
		}
	}
	return false
}

func hasOptionEqual(opts []strategy.Option, want strategy.Option) bool {
	for _, o := range opts {
		if o.Equal(want) {
			return true
		}
	}
	return false
}

func containsAllOptions(haystack, needle []strategy.Option) bool {
	for _, o := range needle {
		if !hasOptionEqual(haystack, o) {
			return false
		}
	}
	return true
}

// BaseOptions — одиночные приёмы, которые проверяются первыми. В Go каждый
// кандидат — Strategy; fake+ttl здесь две Option, а не слитная запись Python.
func BaseOptions(caps Caps) []strategy.Strategy {
	out := make([]strategy.Strategy, 0, 66)
	for _, fam := range strategy.SplitKinds {
		for _, p := range SplitPositions {
			out = append(out, strategy.Strategy{Options: []strategy.Option{
				{Name: fam, Args: []string{p}},
			}})
		}
	}
	for _, p := range FakePositions {
		for _, ttl := range FakeTTL {
			out = append(out, strategy.Strategy{Options: []strategy.Option{
				{Name: "--fake", Args: []string{p}},
				{Name: "--ttl", Args: []string{fmt.Sprintf("%d", ttl)}},
			}})
		}
		if caps.MD5Sig {
			out = append(out, strategy.Strategy{Options: []strategy.Option{
				{Name: "--fake", Args: []string{p}},
				{Name: "--md5sig"},
			}})
		}
	}
	for _, p := range TLSRecPositions {
		out = append(out, strategy.Strategy{Options: []strategy.Option{
			{Name: "--tlsrec", Args: []string{p}},
		}})
	}
	return out
}

// Chains — длинные цепочки split/disorder, которые не строятся парами и
// доводкой. Длины 10–12 взяты из конфигураций владельца с телефона.
func Chains() []strategy.Strategy {
	out := []strategy.Strategy{}
	for _, fam := range []string{"--disorder", "--split"} {
		for _, suf := range []string{"", "+s"} {
			for _, k := range []int{2, 3, 4, 6, 8, 10, 12} {
				n := k
				if n > len(ChainPositions) {
					n = len(ChainPositions)
				}
				opts := make([]strategy.Option, 0, n)
				for _, p := range ChainPositions[:n] {
					opts = append(opts, strategy.Option{Name: fam, Args: []string{fmt.Sprintf("%d%s", p, suf)}})
				}
				out = appendUniqueValid(out, strategy.Strategy{Options: opts})
			}
		}
	}
	for _, k := range []int{3, 5, 7, 9} {
		opts := []strategy.Option{
			{Name: "--disorder", Args: []string{"1"}},
			{Name: "--split", Args: []string{"1+s"}},
		}
		for i, p := range ChainPositions[1:k] {
			fam := "--split"
			if i%2 == 0 {
				fam = "--disorder"
			}
			opts = append(opts, strategy.Option{Name: fam, Args: []string{fmt.Sprintf("%d+s", p)}})
		}
		out = appendUniqueValid(out, strategy.Strategy{Options: opts})
	}
	mixed := []strategy.Option{{Name: "--disorder", Args: []string{"1"}}}
	for _, p := range ChainPositions[1:] {
		mixed = append(mixed, strategy.Option{Name: "--split", Args: []string{fmt.Sprintf("%d+s", p)}})
	}
	out = appendUniqueValid(out, strategy.Strategy{Options: mixed})
	return out
}

func appendUniqueValid(out []strategy.Strategy, s strategy.Strategy) []strategy.Strategy {
	key := s.Key()
	for _, existing := range out {
		if existing.Key() == key {
			return out
		}
	}
	if !strategy.ValidStrict(s) {
		return out
	}
	return append(out, s)
}

// Presets — пресеты из документации; платформенный фильтр --md5sig и -T 1 для
// пресетов с --auto (без него триггер таймаута не срабатывает).
func Presets(caps Caps) []strategy.Strategy {
	out := make([]strategy.Strategy, 0, len(PresetSpecs))
	for _, raw := range PresetSpecs {
		opts := cloneOptions(raw)
		if !caps.MD5Sig && hasOption(opts, "--md5sig") {
			continue
		}
		hasAuto := false
		hasTimeout := false
		for _, o := range opts {
			if strategy.IsAuto(o) {
				hasAuto = true
			}
			if o.Name == "-T" || o.Name == "--timeout" {
				hasTimeout = true
			}
		}
		if hasAuto && !hasTimeout {
			opts = append(opts, cloneOption(AutoTimeout))
		}
		out = append(out, strategy.Strategy{Options: opts})
	}
	return out
}

// MutateOption — соседние значения позиции и TTL для локальной доводки.
// Работает на уровне одного Option; слитная запись --fake -1 --ttl 8 тоже
// поддерживается, как в Python.
func MutateOption(opt strategy.Option) []strategy.Option {
	toks := opt.Tokens()
	out := []strategy.Option{}
	kind := opt.Kind()
	for i, tok := range toks {
		if i == 1 && kind != "other" {
			if n, suffix, ok := strategy.ParsePos(tok); ok {
				for _, d := range []int{-2, -1, 1, 2} {
					m := n + d
					if m != 0 {
						newToks := append([]string(nil), toks...)
						newToks[i] = fmt.Sprintf("%d%s", m, suffix)
						out = append(out, optionFromTokens(newToks))
					}
				}
			}
		}
		if i > 0 && toks[i-1] == "--ttl" && isDigits(tok) {
			n, err := atoi(tok)
			if err != nil {
				continue
			}
			for _, d := range []int{-2, -1, 1, 2} {
				m := n + d
				if m >= 1 && m <= 64 {
					newToks := append([]string(nil), toks...)
					newToks[i] = fmt.Sprintf("%d", m)
					out = append(out, optionFromTokens(newToks))
				}
			}
		}
	}
	return out
}

func optionFromTokens(toks []string) strategy.Option {
	if len(toks) == 0 {
		return strategy.Option{}
	}
	return strategy.Option{Name: toks[0], Args: append([]string(nil), toks[1:]...)}
}

// Mutations — все варианты замены одного параметра плюс добавление кандидатов
// из pool. У стратегий с --auto (kind other) порядок групп не меняется.
func Mutations(s strategy.Strategy, pool []strategy.Strategy) []strategy.Strategy {
	out := []strategy.Strategy{}
	hasOther := false
	for _, o := range s.Options {
		if o.Kind() == "other" {
			hasOther = true
			break
		}
	}
	for i, o := range s.Options {
		for _, newOpt := range MutateOption(o) {
			opts := cloneOptions(s.Options)
			opts[i] = newOpt
			out = append(out, strategy.Strategy{Options: opts})
		}
	}
	if !hasOther {
		for _, p := range pool {
			if containsAllOptions(s.Options, p.Options) {
				continue
			}
			opts := append(cloneOptions(s.Options), cloneOptions(p.Options)...)
			out = append(out, strategy.Canon(opts))
		}
	}
	return out
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func atoi(s string) (int, error) {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not a number")
		}
		n = n*10 + int(r-'0')
	}
	return n, nil
}
