package strategy

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Spec описывает ключ ciadpi: короткое и каноническое имя, наличие аргумента и роль.
type Spec struct {
	Short string
	Canon string
	Arg   bool
	Role  string // pos | mod | udp | auto | scope
}

// Specs — таблица ключей срезом, чтобы порядок был детерминированным.
var Specs = []Spec{
	{"-s", "--split", true, "pos"}, {"-d", "--disorder", true, "pos"},
	{"-o", "--oob", true, "pos"}, {"-q", "--disoob", true, "pos"},
	{"-f", "--fake", true, "pos"}, {"-r", "--tlsrec", true, "pos"},
	{"-t", "--ttl", true, "mod"}, {"-S", "--md5sig", false, "mod"},
	{"-O", "--fake-offset", true, "mod"}, {"-l", "--fake-data", true, "mod"},
	{"-e", "--oob-data", true, "mod"}, {"-n", "--fake-sni", true, "mod"},
	{"-Q", "--fake-tls-mod", true, "mod"}, {"-M", "--mod-http", true, "mod"},
	{"-m", "--tlsminor", true, "mod"}, {"-Y", "--drop-sack", false, "mod"},
	{"-a", "--udp-fake", true, "udp"},
	{"-A", "--auto", true, "auto"},
	{"-T", "-T", true, "scope"}, {"-K", "--proto", true, "scope"},
	{"-H", "--hosts", true, "scope"}, {"-j", "--ipset", true, "scope"},
	{"-V", "--pf", true, "scope"}, {"-R", "--round", true, "scope"},
	{"-L", "--auto-mode", true, "scope"},
}

var (
	shortSpecs = map[string]Spec{}
	longSpecs  = map[string]Spec{}
	byCanon    = map[string]Spec{}
	posDpiRe   = regexp.MustCompile(`^(-?\d+)((?::\d+){0,2}(?:\+[shnem]+)*)$`)
	posFullRe  = regexp.MustCompile(`^(-?\d+)(?::(\d+)(?::(\d+))?)?((?:\+[shnem]+)*)$`)
	timeoutRe  = regexp.MustCompile(`^\d+(\.\d+)?$`)
	triggerRe  = regexp.MustCompile(`^[a-z_,]+$`)
	digitsRe   = regexp.MustCompile(`^[0-9]+$`)
	safeQuote  = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
)

func init() {
	for _, sp := range Specs {
		shortSpecs[sp.Short] = sp
		longSpecs[sp.Canon] = sp
		byCanon[sp.Canon] = sp
	}
	longSpecs["--timeout"] = shortSpecs["-T"]
}

// ParseError — ошибка разбора строки/токенов; текст совпадает с Python.
type ParseError struct {
	Msg string
}

func (e *ParseError) Error() string { return e.Msg }

// FlattenOptions разворачивает только параметры (без Raw).
func FlattenOptions(opts []Option) []string {
	out := make([]string, 0, len(opts))
	for _, o := range opts {
		out = append(out, o.Tokens()...)
	}
	return out
}

// ParsePos повторяет dpi_tuner.parse_pos: offset и суффикс вида ":5+sm" / "+se".
func ParsePos(tok string) (offset int, suffix string, ok bool) {
	m := posDpiRe.FindStringSubmatch(tok)
	if m == nil {
		return 0, "", false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, "", false
	}
	return n, m[2], true
}

// Pos — позиция ciadpi: offset[:repeats[:skip]][+flags].
type Pos struct {
	Offset  int
	Repeats *int
	Skip    *int
	Flags   string
}

// ParseFullPos разбирает позицию с повторами, skip и флагами.
func ParseFullPos(tok string) (*Pos, bool) {
	m := posFullRe.FindStringSubmatch(tok)
	if m == nil {
		return nil, false
	}
	off, err := strconv.Atoi(m[1])
	if err != nil {
		return nil, false
	}
	p := &Pos{Offset: off, Flags: m[4]}
	if m[2] != "" {
		n, err := strconv.Atoi(m[2])
		if err != nil {
			return nil, false
		}
		p.Repeats = &n
	}
	if m[3] != "" {
		n, err := strconv.Atoi(m[3])
		if err != nil {
			return nil, false
		}
		p.Skip = &n
	}
	return p, true
}

// String печатает позицию в каноническом виде.
func (p Pos) String() string {
	s := strconv.Itoa(p.Offset)
	if p.Repeats != nil {
		s += ":" + strconv.Itoa(*p.Repeats)
		if p.Skip != nil {
			s += ":" + strconv.Itoa(*p.Skip)
		}
	}
	return s + p.Flags
}

// ShlexQuote повторяет shlex.quote из Python.
func ShlexQuote(s string) string {
	if s == "" {
		return "''"
	}
	if safeQuote.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// ShlexSplit повторяет shlex.split(line, posix=True, comments=False).
func ShlexSplit(line string) ([]string, error) {
	const (
		stNone = iota
		stSingle
		stDouble
	)
	out := []string{}
	var cur strings.Builder
	started := false
	state := stNone
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch state {
		case stSingle:
			if r == '\'' {
				state = stNone
			} else {
				cur.WriteRune(r)
			}
		case stDouble:
			if r == '"' {
				state = stNone
			} else if r == '\\' {
				if i+1 >= len(rs) {
					return nil, &ParseError{Msg: "No escaped character"}
				}
				next := rs[i+1]
				if next == '"' || next == '\\' {
					cur.WriteRune(next)
				} else {
					cur.WriteRune('\\')
					cur.WriteRune(next)
				}
				i++
			} else {
				cur.WriteRune(r)
			}
		default:
			switch r {
			case ' ', '\t', '\r', '\n':
				if started {
					out = append(out, cur.String())
					cur.Reset()
					started = false
				}
			case '\'':
				state = stSingle
				started = true
			case '"':
				state = stDouble
				started = true
			case '\\':
				if i+1 >= len(rs) {
					return nil, &ParseError{Msg: "No escaped character"}
				}
				started = true
				i++
				cur.WriteRune(rs[i])
			default:
				cur.WriteRune(r)
				started = true
			}
		}
	}
	if state != stNone {
		return nil, &ParseError{Msg: "No closing quotation"}
	}
	if started {
		out = append(out, cur.String())
	}
	return out, nil
}

// PyRepr — упрощённый аналог repr(str) из Python для сообщений об ошибках.
func PyRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case rune(quote):
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			if r < 0x20 || r == 0x7f {
				b.WriteString(`\x`)
				const hex = "0123456789abcdef"
				b.WriteByte(hex[byte(r)>>4])
				b.WriteByte(hex[byte(r)&0xf])
			} else if r == utf8.RuneError {
				b.WriteRune(r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte(quote)
	return b.String()
}

// ParseTokens превращает токены ciadpi в нормализованную Strategy.
func ParseTokens(toks []string) (Strategy, error) {
	toks = append([]string(nil), toks...)
	out := make([]Option, 0, len(toks))
	for i := 0; i < len(toks); {
		t := toks[i]
		i++
		if strings.HasPrefix(t, "--") {
			name, val, hasEq := t, "", false
			if k := strings.IndexByte(t, '='); k >= 0 {
				name, val, hasEq = t[:k], t[k+1:], true
			}
			sp, ok := longSpecs[name]
			if !ok {
				return Strategy{}, &ParseError{Msg: "неизвестный ключ " + name}
			}
			if sp.Arg {
				if !hasEq {
					if i >= len(toks) {
						return Strategy{}, &ParseError{Msg: "у " + name + " нет аргумента"}
					}
					val = toks[i]
					i++
				}
				out = append(out, Option{Name: sp.Canon, Args: []string{val}})
			} else if hasEq {
				return Strategy{}, &ParseError{Msg: name + " не принимает аргумент"}
			} else {
				out = append(out, Option{Name: sp.Canon})
			}
		} else if strings.HasPrefix(t, "-") && len(t) > 1 {
			short := t[:2]
			sp, ok := shortSpecs[short]
			if !ok {
				return Strategy{}, &ParseError{Msg: "неизвестный ключ " + short}
			}
			rest := t[2:]
			if sp.Arg {
				if rest == "" {
					if i >= len(toks) {
						return Strategy{}, &ParseError{Msg: "у " + t + " нет аргумента"}
					}
					rest = toks[i]
					i++
				}
				out = append(out, Option{Name: sp.Canon, Args: []string{rest}})
			} else {
				out = append(out, Option{Name: sp.Canon})
				if rest != "" {
					// Кластер флагов без аргумента: -SY -> -S затем -Y.
					next := append([]string{"-" + rest}, toks[i:]...)
					toks = append(toks[:i], next...)
				}
			}
		} else {
			return Strategy{}, &ParseError{Msg: "лишний токен " + PyRepr(t)}
		}
	}
	return Strategy{Options: out}, nil
}

// Parse разбирает строку как shlex.split + ParseTokens.
func Parse(line string) (Strategy, error) {
	toks, err := ShlexSplit(line)
	if err != nil {
		return Strategy{}, &ParseError{Msg: err.Error()}
	}
	return ParseTokens(toks)
}

// FmtLong печатает параметры через shlex.quote.
func FmtLong(s Strategy) string {
	toks := s.Flatten()
	for i, t := range toks {
		toks[i] = ShlexQuote(t)
	}
	return strings.Join(toks, " ")
}

// Key — каноническая строка стратегии для словарей (ADR-4).
func (s Strategy) Key() string {
	return FmtLong(s)
}

// FmtLong печатает стратегию в длинной форме с экранированием.
func (s Strategy) FmtLong() string {
	return FmtLong(s)
}

// Fmt печатает стратегию без экранирования, как dpi_tuner.fmt.
func Fmt(s Strategy) string {
	return strings.Join(s.Flatten(), " ")
}

// Fmt печатает стратегию как dpi_tuner.fmt.
func (s Strategy) Fmt() string {
	return Fmt(s)
}

// FmtShort печатает стратегию короткими ключами, как строки ByeByeDPI.
func FmtShort(s Strategy) (string, error) {
	parts := make([]string, 0, len(s.Options))
	for _, o := range s.Options {
		sp, ok := byCanon[o.Name]
		if !ok {
			return "", &ParseError{Msg: "неизвестный ключ " + o.Name}
		}
		if !sp.Arg {
			parts = append(parts, sp.Short)
			continue
		}
		if len(o.Args) != 1 {
			return "", &ParseError{Msg: "неверное число аргументов у " + o.Name}
		}
		if sp.Short == "-n" || sp.Short == "-l" || sp.Short == "-e" {
			parts = append(parts, sp.Short+" "+ShlexQuote(o.Args[0]))
		} else {
			parts = append(parts, sp.Short+ShlexQuote(o.Args[0]))
		}
	}
	return strings.Join(parts, " "), nil
}

// FmtShortShortcut — helper для golden/экспорта, возвращающий ошибку.
func (s Strategy) FmtShort() (string, error) {
	return FmtShort(s)
}
