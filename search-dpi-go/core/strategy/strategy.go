package strategy

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

const (
	// MaxOptsStrict — потолок строгого валидатора генератора (dpi_tuner.MAX_OPTS).
	MaxOptsStrict = 16
	// MaxOptsWhy — потолок мягкого валидатора корпуса (strategy_lang.MAX_OPTS).
	MaxOptsWhy = 48
	// MaxGroups — максимум групп --auto в мягком валидаторе.
	MaxGroups = 6
)

// SPLIT_KINDS — семейства split-приёмов в модели dpi_tuner.
var SplitKinds = []string{"--split", "--disorder", "--oob", "--disoob"}

// Splits — семейства split-приёмов в модели strategy_lang.
var Splits = []string{"--split", "--disorder", "--oob", "--disoob"}

// FakeMods — модификаторы fake, которые без --fake в группе ничего не делают.
var FakeMods = []string{"--ttl", "--md5sig", "--fake-offset", "--fake-data", "--fake-sni", "--fake-tls-mod"}

// Group — группа параметров между --auto.
type Group struct {
	Trigger *string
	Opts    []Option
}

// SplitGroups делит стратегию на группы по --auto.
func SplitGroups(s Strategy) []Group {
	groups := []Group{}
	var trig *string
	cur := []Option{}
	for _, o := range s.Options {
		if o.Name == "--auto" {
			if len(cur) > 0 || trig != nil || len(groups) > 0 {
				groups = append(groups, Group{Trigger: trig, Opts: cur})
			}
			v := o.Arg()
			trig = &v
			cur = []Option{}
		} else {
			cur = append(cur, o)
		}
	}
	groups = append(groups, Group{Trigger: trig, Opts: cur})
	return groups
}

// JoinGroups собирает стратегию из групп.
func JoinGroups(groups []Group) Strategy {
	out := []Option{}
	for _, g := range groups {
		if g.Trigger != nil {
			out = append(out, Option{Name: "--auto", Args: []string{*g.Trigger}})
		}
		out = append(out, g.Opts...)
	}
	return Strategy{Options: out}
}

// StripUDP убирает --udp-fake (-a): тест проверяет только TCP/443.
func StripUDP(s Strategy) Strategy {
	out := make([]Option, 0, len(s.Options))
	for _, o := range s.Options {
		if o.Name == "--udp-fake" {
			continue
		}
		out = append(out, o)
	}
	return Strategy{Options: out}
}

// WithUDPFake добавляет -aN в конец каждой группы (формат строк ByeByeDPI).
func WithUDPFake(s Strategy, n int) Strategy {
	s = StripUDP(s)
	if n <= 0 {
		return s
	}
	groups := SplitGroups(s)
	for i := range groups {
		opts := append([]Option(nil), groups[i].Opts...)
		opts = append(opts, Option{Name: "--udp-fake", Args: []string{strconv.Itoa(n)}})
		groups[i].Opts = opts
	}
	return JoinGroups(groups)
}

// Clean нормализует стратегию: разделяет слитные параметры, убирает -a и пустые группы.
// Возвращает nil при ошибке разбора или если ничего не осталось (как Python clean -> None).
func Clean(s Strategy) *Strategy {
	parsed, err := ParseTokens(s.Flatten())
	if err != nil {
		return nil
	}
	stripped := StripUDP(parsed)
	groups := SplitGroups(stripped)
	kept := make([]Group, 0, len(groups))
	for _, g := range groups {
		if len(g.Opts) > 0 {
			kept = append(kept, g)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	out := JoinGroups(kept)
	return &out
}

// WhyInvalid проверяет только синтаксис (мягкий валидатор корпуса).
// Пустая строка означает, что стратегия валидна.
func WhyInvalid(s Strategy) string {
	if len(s.Options) == 0 {
		return "пусто"
	}
	if len(s.Options) > MaxOptsWhy {
		return fmt.Sprintf("больше %d параметров", MaxOptsWhy)
	}
	groups := SplitGroups(s)
	if len(groups) > MaxGroups {
		return fmt.Sprintf("больше %d групп", MaxGroups)
	}
	for _, g := range groups {
		if len(g.Opts) == 0 {
			return "пустая группа"
		}
	}
	for _, o := range s.Options {
		sp, ok := byCanon[o.Name]
		if !ok {
			return "неизвестный ключ " + o.Name
		}
		want := 1
		if sp.Arg {
			want = 2
		}
		if 1+len(o.Args) != want {
			return "неверное число аргументов у " + o.Name
		}
		if !sp.Arg {
			continue
		}
		arg := o.Args[0]
		if sp.Role == "pos" {
			if _, ok := ParseFullPos(arg); !ok {
				return "не позиция: " + PyRepr(arg)
			}
		}
		if o.Name == "--ttl" || o.Name == "--udp-fake" {
			if !digitsRe.MatchString(arg) {
				return "не число: " + PyRepr(arg)
			}
		}
		if o.Name == "-T" && !timeoutRe.MatchString(arg) {
			return "не таймаут: " + PyRepr(arg)
		}
		if sp.Role == "auto" && !triggerRe.MatchString(arg) {
			return "не триггер: " + PyRepr(arg)
		}
	}
	return ""
}

// SyntaxOK сообщает, проходит ли стратегия мягкий валидатор.
func SyntaxOK(s Strategy) bool {
	return WhyInvalid(s) == ""
}

// Repair убирает модификаторы fake в группах без --fake и пустые группы.
func Repair(s Strategy) *Strategy {
	mods := make(map[string]bool, len(FakeMods))
	for _, m := range FakeMods {
		mods[m] = true
	}
	groups := SplitGroups(s)
	out := make([]Group, 0, len(groups))
	for _, g := range groups {
		hasFake := false
		for _, o := range g.Opts {
			if o.Name == "--fake" {
				hasFake = true
				break
			}
		}
		opts := make([]Option, 0, len(g.Opts))
		for _, o := range g.Opts {
			if hasFake || !mods[o.Name] {
				opts = append(opts, o)
			}
		}
		if len(opts) > 0 {
			out = append(out, Group{Trigger: g.Trigger, Opts: opts})
		}
	}
	if len(out) == 0 {
		return nil
	}
	res := JoinGroups(out)
	return &res
}

// HasTimeoutTrigger проверяет, есть ли в триггере события t (таймаут).
func hasT(trig *string) bool {
	if trig == nil {
		return false
	}
	return strings.HasPrefix(*trig, "t") || strings.Contains(*trig, ",t")
}

// AddTimeout добавляет -T value, если в стратегии есть триггер таймаута и нет -T.
func AddTimeout(s Strategy, value string) Strategy {
	for _, o := range s.Options {
		if o.Name == "-T" {
			return s.Clone()
		}
	}
	has := false
	for _, g := range SplitGroups(s) {
		if hasT(g.Trigger) {
			has = true
			break
		}
	}
	if !has {
		return s.Clone()
	}
	out := s.Clone()
	out.Options = append(out.Options, Option{Name: "-T", Args: []string{value}})
	out.Raw = nil
	return out
}

// Describe печатает группы стратегии для strategy_lang.py describe.
func Describe(s Strategy) string {
	var lines []string
	for k, g := range SplitGroups(s) {
		when := "по умолчанию"
		if g.Trigger != nil {
			when = "после события " + *g.Trigger
		}
		short, err := FmtShort(Strategy{Options: g.Opts})
		if err != nil {
			short = Fmt(Strategy{Options: g.Opts})
		}
		lines = append(lines, fmt.Sprintf("  %d. %s: %s", k, when, short))
	}
	return strings.Join(lines, "\n")
}

// IsAuto — --auto, включая короткую запись -At,r,s.
func IsAuto(o Option) bool {
	t := o.Name
	if t == "--auto" || t == "-A" || strings.HasPrefix(t, "--auto=") {
		return true
	}
	return strings.HasPrefix(t, "-A") && len(t) > 2
}

// HasOrderOther сообщает, фиксирует ли стратегия порядок параметров из-за
// «прочих» параметров (--auto, -T, --mod-http и т. п.). В слитной модели
// Python --ttl/--md5sig входили в Option с --fake и имели kind=fake, поэтому
// в раздельной модели Go рядом с --fake они «прочими» не считаются (ADR-1).
func HasOrderOther(s Strategy) bool {
	hasFake := false
	for _, o := range s.Options {
		if o.Name == "--fake" {
			hasFake = true
			break
		}
	}
	for _, o := range s.Options {
		if o.Kind() != "other" {
			continue
		}
		if hasFake && (o.Name == "--ttl" || o.Name == "--md5sig") {
			continue
		}
		return true
	}
	return false
}

// AutoGroups делит параметры на группы между --auto (сами --auto не входят).
func AutoGroups(s Strategy) [][]Option {
	groups := [][]Option{}
	cur := []Option{}
	for _, o := range s.Options {
		if IsAuto(o) {
			groups = append(groups, cur)
			cur = []Option{}
		} else {
			cur = append(cur, o)
		}
	}
	groups = append(groups, cur)
	return groups
}

// ValidStrict — строгий валидатор генератора (dpi_tuner.is_valid).
func ValidStrict(s Strategy) bool {
	if len(s.Options) == 0 || len(s.Options) > MaxOptsStrict {
		return false
	}
	groups := AutoGroups(s)
	for _, grp := range groups {
		if len(grp) == 0 {
			return false
		}
		seen := make(map[string]bool, len(grp))
		fakes, tlsrecs := 0, 0
		hasFake, hasFakeMod := false, false
		last := map[string]int{}
		for _, o := range grp {
			k := o.Key()
			if seen[k] {
				return false
			}
			seen[k] = true
			switch o.Kind() {
			case "fake":
				fakes++
				hasFake = true
			case "tlsrec":
				tlsrecs++
			case "fakemod":
				hasFakeMod = true
			}
			if o.Kind() == "split" {
				if len(o.Args) == 0 {
					return false
				}
				off, suf, ok := ParsePos(o.Args[0])
				if !ok || off < 1 {
					return false
				}
				if prev, exists := last[suf]; exists && off <= prev {
					return false
				}
				last[suf] = off
			}
		}
		if fakes > 1 || tlsrecs > 1 {
			return false
		}
		if hasFakeMod && !hasFake {
			return false
		}
	}
	return true
}

var kindOrder = map[string]int{
	"split": 0, "fake": 1, "fakemod": 2, "tlsrec": 3, "other": 4,
}

func compareTokens(a, b []string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	default:
		return 0
	}
}

// Canon возвращает канонический порядок параметров (dpi_tuner.canon):
// split-семейство по возрастанию позиции, затем fake, его модификаторы, tlsrec.
func Canon(opts []Option) Strategy {
	uniq := make([]Option, 0, len(opts))
	seen := make(map[string]bool, len(opts))
	for _, o := range opts {
		k := o.Key()
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, o)
	}
	type keyInfo struct {
		group    int
		suffix   string
		offset   int
		kind     string
		tokens   []string
		splitPos bool
	}
	type item struct {
		opt Option
		ki  keyInfo
	}
	items := make([]item, 0, len(uniq))
	for _, o := range uniq {
		kind := o.Kind()
		info := keyInfo{group: kindOrder[kind], kind: kind, tokens: o.Tokens()}
		if kind == "split" && len(o.Tokens()) > 1 {
			if off, suf, ok := ParsePos(o.Tokens()[1]); ok {
				info.group = 0
				info.suffix = suf
				info.offset = off
				info.splitPos = true
			}
		}
		items = append(items, item{opt: o, ki: info})
	}
	less := func(a, b keyInfo) bool {
		if a.group != b.group {
			return a.group < b.group
		}
		if a.suffix != b.suffix {
			return a.suffix < b.suffix
		}
		if a.offset != b.offset {
			return a.offset < b.offset
		}
		return compareTokens(a.tokens, b.tokens) < 0
	}
	sort.SliceStable(items, func(i, j int) bool { return less(items[i].ki, items[j].ki) })
	out := make([]Option, len(items))
	for i := range items {
		out[i] = items[i].opt
	}
	return Strategy{Options: out}
}

// BadLine — строка корпуса, не прошедшая разбор/проверку.
type BadLine struct {
	Line int
	Why  string
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Split(text, "\n")
}

func tokensKey(toks []string) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(strconv.Itoa(len(t)))
		b.WriteByte(':')
		b.WriteString(t)
		b.WriteByte('|')
	}
	return b.String()
}

// ReadStrategies читает --pre-config: одна строка = аргументы ciadpi.
// Каждый токен становится отдельным Option (как dpi_tuner.read_strategies),
// а исходные токены сохраняются в Raw для запуска (ADR-2).
func ReadStrategies(path string) ([]Strategy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := []Strategy{}
	seen := map[string]bool{}
	for _, line := range splitLines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		toks, err := ShlexSplit(line)
		if err != nil {
			return nil, err
		}
		if len(toks) == 0 {
			continue
		}
		key := tokensKey(toks)
		if seen[key] {
			continue
		}
		seen[key] = true
		opts := make([]Option, len(toks))
		for i, t := range toks {
			opts[i] = Option{Name: t}
		}
		out = append(out, Strategy{Options: opts, Raw: append([]string(nil), toks...)})
	}
	return out, nil
}

// LoadCorpus читает корпус строк ciadpi -> (стратегии без дублей, плохие строки).
func LoadCorpus(path string) ([]Strategy, []BadLine, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	good := []Strategy{}
	bad := []BadLine{}
	seen := map[string]bool{}
	for idx, line := range splitLines(string(data)) {
		no := idx + 1
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parsed, err := Parse(line)
		if err != nil {
			bad = append(bad, BadLine{Line: no, Why: err.Error()})
			continue
		}
		cleaned := Clean(parsed)
		if cleaned == nil {
			bad = append(bad, BadLine{Line: no, Why: "пусто"})
			continue
		}
		if why := WhyInvalid(*cleaned); why != "" {
			bad = append(bad, BadLine{Line: no, Why: why})
			continue
		}
		key := FmtLong(*cleaned)
		if seen[key] {
			continue
		}
		seen[key] = true
		good = append(good, *cleaned)
	}
	return good, bad, nil
}
