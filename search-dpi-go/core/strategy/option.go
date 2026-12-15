// Package strategy реализует единую модель стратегии ByeDPI (ADR-1):
// разбор, печать, нормализацию, группы --auto, валидаторы и работу с корпусом.
package strategy

import (
	"strconv"
	"strings"
)

// Option — один параметр ciadpi: имя и аргументы (обычно один аргумент).
type Option struct {
	Name string   `json:"name"`
	Args []string `json:"args,omitempty"`
}

// Strategy — упорядоченный набор параметров. Если Raw задан (готовые строки
// --pre-config), именно он используется для запуска ciadpi (ADR-2).
type Strategy struct {
	Options []Option
	Raw     []string
}

// New собирает стратегию из переданных параметров.
func New(opts ...Option) Strategy {
	return Strategy{Options: opts}
}

// FromOptions копирует срез параметров в стратегию.
func FromOptions(opts []Option) Strategy {
	if len(opts) == 0 {
		return Strategy{}
	}
	out := make([]Option, len(opts))
	copy(out, opts)
	return Strategy{Options: out}
}

// Clone возвращает независимую копию стратегии.
func (s Strategy) Clone() Strategy {
	out := Strategy{Options: make([]Option, len(s.Options))}
	for i, o := range s.Options {
		out.Options[i] = Option{Name: o.Name, Args: append([]string(nil), o.Args...)}
	}
	if len(s.Raw) > 0 {
		out.Raw = append([]string(nil), s.Raw...)
	}
	return out
}

// Tokens возвращает токены одного параметра.
func (o Option) Tokens() []string {
	out := make([]string, 0, 1+len(o.Args))
	out = append(out, o.Name)
	out = append(out, o.Args...)
	return out
}

// Equal сравнивает параметры по имени и аргументам.
func (o Option) Equal(other Option) bool {
	if o.Name != other.Name || len(o.Args) != len(other.Args) {
		return false
	}
	for i := range o.Args {
		if o.Args[i] != other.Args[i] {
			return false
		}
	}
	return true
}

// Key — однозначная строка параметра для множеств/дедупликации.
func (o Option) Key() string {
	toks := o.Tokens()
	for i, t := range toks {
		toks[i] = strconv.Itoa(len(t)) + ":" + t
	}
	return strings.Join(toks, "|")
}

// Arg возвращает первый аргумент или пустую строку.
func (o Option) Arg() string {
	if len(o.Args) == 0 {
		return ""
	}
	return o.Args[0]
}

// Kind повторяет dpi_tuner.kind на нормализованных параметрах.
func (o Option) Kind() string {
	switch o.Name {
	case "--split", "--disorder", "--oob", "--disoob":
		return "split"
	case "--fake":
		return "fake"
	case "--fake-sni", "--fake-tls-mod", "--fake-offset", "--fake-data":
		return "fakemod"
	case "--tlsrec":
		return "tlsrec"
	default:
		return "other"
	}
}

// Flatten разворачивает стратегию в токены.
func (s Strategy) Flatten() []string {
	out := make([]string, 0, len(s.Options)+len(s.Options)*2)
	for _, o := range s.Options {
		out = append(out, o.Tokens()...)
	}
	return out
}

// Flatten разворачивает стратегию в токены.
func Flatten(s Strategy) []string {
	return s.Flatten()
}

// Equal сравнивает стратегии по параметрам (Raw не учитывается).
func (s Strategy) Equal(other Strategy) bool {
	if len(s.Options) != len(other.Options) {
		return false
	}
	for i := range s.Options {
		if !s.Options[i].Equal(other.Options[i]) {
			return false
		}
	}
	return true
}

const (
	KindSplit   = "split"
	KindFake    = "fake"
	KindFakeMod = "fakemod"
	KindTLSRec  = "tlsrec"
	KindOther   = "other"
)
