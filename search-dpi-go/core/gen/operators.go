package gen

import (
	"math/rand"
	"sort"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// FlagSets — допустимые наборы флагов позиции (для jitter и neighbors).
var FlagSets = []string{"", "+s", "+sm", "+sh", "+se", "+nme"}

// DefaultPos — запасные значения позиций, если корпус пуст.
var DefaultPos = map[string][]string{
	"--split":    {"1", "1+s", "3+s", "6+s", "3:5+sm", "1:6+sm"},
	"--disorder": {"1", "3+s", "6+s", "9+s", "5+sm"},
	"--oob":      {"1", "2", "1+s", "20+sm"},
	"--disoob":   {"1", "7", "30+sm"},
	"--fake":     {"-1", "-200", "1+s", "3+sm", "1+nme"},
	"--tlsrec":   {"1+s", "-5+se", "5", "6+sh"},
}

// DefaultMods — запасные значения модификаторов.
var DefaultMods = map[string][]string{
	"--ttl":          {"4", "6", "8"},
	"--fake-sni":     {"google.com"},
	"--fake-tls-mod": {"r", "rand", "orig"},
	"--mod-http":     {"h", "h,d,r"},
}

// DefaultModOrder сохраняет порядок DEFAULT_MODS из Python.
var DefaultModOrder = []string{"--ttl", "--fake-sni", "--fake-tls-mod", "--mod-http"}

// DefaultTriggers — запасные значения --auto.
var DefaultTriggers = []string{"t,r,s", "s", "r,s", "t"}

// Counter — счётчик с детерминированным порядком ключей. Порядок вставки
// важен для most_common и выбора значений (ADR-5).
type Counter struct {
	keys   []string
	values map[string]int
}

// NewCounter создаёт счётчик из начальных значений; каждый элемент считается
// один раз, как Counter(iterable) в Python.
func NewCounter(values ...string) *Counter {
	c := &Counter{values: make(map[string]int, len(values))}
	for _, v := range values {
		c.Add(v, 1)
	}
	return c
}

// Add увеличивает счётчик ключа, сохраняя порядок первого появления.
func (c *Counter) Add(key string, delta int) {
	if c.values == nil {
		c.values = map[string]int{}
	}
	if _, ok := c.values[key]; !ok {
		c.keys = append(c.keys, key)
	}
	c.values[key] += delta
}

// Get возвращает значение счётчика.
func (c *Counter) Get(key string) int {
	if c == nil {
		return 0
	}
	return c.values[key]
}

// Keys возвращает ключи в порядке вставки.
func (c *Counter) Keys() []string {
	if c == nil {
		return nil
	}
	return append([]string(nil), c.keys...)
}

// Len возвращает число ключей.
func (c *Counter) Len() int {
	if c == nil {
		return 0
	}
	return len(c.keys)
}

// MostCommon возвращает до n ключей по убыванию частоты; при равенстве
// сохраняется порядок вставки (как Python Counter.most_common).
func (c *Counter) MostCommon(n int) []string {
	if c == nil {
		return nil
	}
	items := make([]string, len(c.keys))
	copy(items, c.keys)
	sort.SliceStable(items, func(i, j int) bool {
		return c.values[items[i]] > c.values[items[j]]
	})
	if n >= 0 && n < len(items) {
		items = items[:n]
	}
	return items
}

// Vocab — частоты позиций, семейств, модификаторов и триггеров из корпуса.
// Без корпуса работает на запасных значениях.
type Vocab struct {
	pos         map[string]*Counter
	mods        map[string]*Counter
	triggers    *Counter
	fam         *Counter
	opsPerGroup *Counter
	ngroups     *Counter
	groups      []strategy.Group
}

// NewVocab создаёт словарь; corpus должен содержать уже нормализованные
// стратегии (после strategy.Clean), как в Python Vocab(corpus).
func NewVocab(corpus []strategy.Strategy) *Vocab {
	v := &Vocab{
		pos:         map[string]*Counter{},
		mods:        map[string]*Counter{},
		triggers:    NewCounter(DefaultTriggers...),
		fam:         &Counter{values: map[string]int{}},
		opsPerGroup: &Counter{values: map[string]int{}},
		ngroups:     &Counter{values: map[string]int{}},
	}
	for _, fam := range PosOps {
		v.pos[fam] = NewCounter(DefaultPos[fam]...)
		v.fam.Add(fam, 1)
	}
	for _, name := range DefaultModOrder {
		v.mods[name] = NewCounter(DefaultMods[name]...)
	}
	for _, n := range []string{"1", "2", "3", "5"} {
		v.opsPerGroup.Add(n, 1)
	}
	v.ngroups.Add("1", 1)
	v.ngroups.Add("2", 2)
	v.ngroups.Add("3", 1)
	for _, s := range corpus {
		v.learn(s)
	}
	return v
}

func (v *Vocab) learn(s strategy.Strategy) {
	groups := strategy.SplitGroups(s)
	nGroups := len(groups)
	if nGroups > strategy.MaxGroups {
		nGroups = strategy.MaxGroups
	}
	v.ngroups.Add(itoa(nGroups), 2)
	for _, g := range groups {
		if len(g.Opts) > 0 {
			v.groups = append(v.groups, strategy.Group{Trigger: cloneStringPtr(g.Trigger), Opts: cloneOptions(g.Opts)})
		}
		nPos := 0
		for _, o := range g.Opts {
			if isPosOp(o.Name) {
				nPos++
			}
		}
		if nPos > 0 {
			if nPos > 14 {
				nPos = 14
			}
			v.opsPerGroup.Add(itoa(nPos), 2)
		}
		if g.Trigger != nil {
			v.triggers.Add(*g.Trigger, 2)
		}
		for _, o := range g.Opts {
			if isPosOp(o.Name) {
				v.pos[o.Name].Add(o.Arg(), 2)
				v.fam.Add(o.Name, 1)
			} else if c, ok := v.mods[o.Name]; ok {
				c.Add(o.Arg(), 2)
			}
		}
	}
}

func cloneStringPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	digits := make([]byte, 0, 8)
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if neg {
		return "-" + string(digits)
	}
	return string(digits)
}

func isPosOp(name string) bool {
	for _, p := range PosOps {
		if p == name {
			return true
		}
	}
	return false
}

func isSplit(name string) bool {
	for _, p := range Splits {
		if p == name {
			return true
		}
	}
	return false
}

func pickCounter(c *Counter, rng *rand.Rand) string {
	keys := c.Keys()
	if len(keys) == 0 {
		return ""
	}
	total := 0
	for _, k := range keys {
		total += c.Get(k)
	}
	if total <= 0 {
		return keys[rng.Intn(len(keys))]
	}
	r := rng.Float64() * float64(total)
	for _, k := range keys {
		r -= float64(c.Get(k))
		if r < 0 {
			return k
		}
	}
	return keys[len(keys)-1]
}

func weightedChoice(weights []int, rng *rand.Rand) int {
	total := 0
	for _, w := range weights {
		total += w
	}
	if total <= 0 {
		return rng.Intn(len(weights))
	}
	r := rng.Float64() * float64(total)
	for i, w := range weights {
		r -= float64(w)
		if r < 0 {
			return i
		}
	}
	return len(weights) - 1
}

func choiceString(items []string, rng *rand.Rand) string {
	if len(items) == 0 {
		return ""
	}
	return items[rng.Intn(len(items))]
}

func choiceGroup(items []strategy.Group, rng *rand.Rand) strategy.Group {
	g := items[rng.Intn(len(items))]
	return strategy.Group{Trigger: cloneStringPtr(g.Trigger), Opts: cloneOptions(g.Opts)}
}

type mutableGroup struct {
	trigger *string
	opts    []strategy.Option
}

func thaw(s strategy.Strategy) []mutableGroup {
	groups := strategy.SplitGroups(s)
	out := make([]mutableGroup, len(groups))
	for i, g := range groups {
		out[i] = mutableGroup{trigger: cloneStringPtr(g.Trigger), opts: cloneOptions(g.Opts)}
	}
	return out
}

func freeze(groups []mutableGroup) *strategy.Strategy {
	joined := make([]strategy.Group, 0, len(groups))
	for _, g := range groups {
		if len(g.opts) == 0 {
			continue
		}
		joined = append(joined, strategy.Group{Trigger: cloneStringPtr(g.trigger), Opts: cloneOptions(g.opts)})
	}
	if len(joined) == 0 {
		return nil
	}
	s := strategy.JoinGroups(joined)
	return &s
}

// JitterPos двигает позицию, повторы или флаги; «0» без привязки не выдаёт.
func JitterPos(tok string, rng *rand.Rand) string {
	p, ok := strategy.ParseFullPos(tok)
	if !ok {
		return tok
	}
	r := rng.Float64()
	if r < 0.5 {
		step := choiceInt([]int{-3, -2, -1, 1, 2, 3}, rng) * maxInt(1, absInt(p.Offset)/10)
		p.Offset += step
	} else if r < 0.75 {
		if p.Repeats == nil {
			n := rng.Intn(7) + 2 // randint(2, 8)
			p.Repeats = &n
		} else if rng.Float64() < 0.2 {
			p.Repeats = nil
			p.Skip = nil
		} else {
			n := maxInt(1, *p.Repeats+choiceInt([]int{-2, -1, 1, 2}, rng))
			p.Repeats = &n
		}
	} else {
		p.Flags = choiceString(FlagSets, rng)
	}
	if p.Offset == 0 && p.Flags == "" {
		p.Offset = 1
	}
	return p.String()
}

func choiceInt(items []int, rng *rand.Rand) int {
	return items[rng.Intn(len(items))]
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// InsertSorted вставляет split-приём по возрастанию позиции в рамках флагов.
func InsertSorted(opts []strategy.Option, newOpt strategy.Option) []strategy.Option {
	p, ok := strategy.ParseFullPos(newOpt.Arg())
	if isSplit(newOpt.Name) && ok && p.Offset > 0 {
		type place struct {
			idx int
			off int
		}
		same := []place{}
		for i, o := range opts {
			if !isSplit(o.Name) {
				continue
			}
			q, ok := strategy.ParseFullPos(o.Arg())
			if ok && q.Flags == p.Flags {
				same = append(same, place{i, q.Offset})
			}
		}
		if len(same) > 0 {
			for _, sp := range same {
				if sp.off > p.Offset {
					out := make([]strategy.Option, 0, len(opts)+1)
					out = append(out, opts[:sp.idx]...)
					out = append(out, newOpt)
					out = append(out, opts[sp.idx:]...)
					return out
				}
			}
			at := same[len(same)-1].idx + 1
			out := make([]strategy.Option, 0, len(opts)+1)
			out = append(out, opts[:at]...)
			out = append(out, newOpt)
			out = append(out, opts[at:]...)
			return out
		}
	}
	return append(opts, newOpt)
}

func opJitter(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	g := &(*G)[rng.Intn(len(*G))]
	ix := []int{}
	for i, o := range g.opts {
		if isPosOp(o.Name) {
			ix = append(ix, i)
		}
	}
	if len(ix) > 0 {
		i := ix[rng.Intn(len(ix))]
		g.opts[i] = strategy.Option{Name: g.opts[i].Name, Args: []string{JitterPos(g.opts[i].Arg(), rng)}}
	}
}

func opFamily(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	g := &(*G)[rng.Intn(len(*G))]
	ix := []int{}
	for i, o := range g.opts {
		if isSplit(o.Name) || o.Name == "--fake" {
			ix = append(ix, i)
		}
	}
	if len(ix) == 0 {
		return
	}
	i := ix[rng.Intn(len(ix))]
	candidates := []string{}
	for _, fam := range append(append([]string(nil), Splits...), "--fake") {
		if fam != g.opts[i].Name {
			candidates = append(candidates, fam)
		}
	}
	g.opts[i] = strategy.Option{Name: choiceString(candidates, rng), Args: cloneOptions([]strategy.Option{g.opts[i]})[0].Args}
}

func opAdd(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	g := &(*G)[rng.Intn(len(*G))]
	nPos := 0
	for _, o := range g.opts {
		if isPosOp(o.Name) {
			nPos++
		}
	}
	if nPos >= 14 {
		return
	}
	fam := pickCounter(v.fam, rng)
	newOpt := strategy.Option{Name: fam, Args: []string{pickCounter(v.pos[fam], rng)}}
	if !hasOptionEqual(g.opts, newOpt) {
		g.opts = InsertSorted(g.opts, newOpt)
	}
}

func opDel(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	g := &(*G)[rng.Intn(len(*G))]
	if len(g.opts) > 1 {
		i := rng.Intn(len(g.opts))
		g.opts = append(g.opts[:i], g.opts[i+1:]...)
	}
}

func opMod(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	g := &(*G)[rng.Intn(len(*G))]
	name := choiceString(v.modOrder(), rng)
	cur := []int{}
	for i, o := range g.opts {
		if o.Name == name {
			cur = append(cur, i)
		}
	}
	if len(cur) > 0 && rng.Float64() < 0.35 {
		i := cur[0]
		g.opts = append(g.opts[:i], g.opts[i+1:]...)
		return
	}
	val := pickCounter(v.mods[name], rng)
	if name == "--ttl" && len(cur) > 0 && rng.Float64() < 0.7 {
		if n, err := atoi(g.opts[cur[0]].Arg()); err == nil {
			val = itoa(maxInt(1, n+choiceInt([]int{-2, -1, 1, 2}, rng)))
		}
	}
	if len(cur) > 0 {
		g.opts[cur[0]] = strategy.Option{Name: name, Args: []string{val}}
	} else {
		g.opts = append(g.opts, strategy.Option{Name: name, Args: []string{val}})
	}
	if isFakeMod(name) && !hasOption(g.opts, "--fake") {
		g.opts = append(g.opts, strategy.Option{Name: "--fake", Args: []string{pickCounter(v.pos["--fake"], rng)}})
	}
}

func (v *Vocab) modOrder() []string {
	return DefaultModOrder
}

func isFakeMod(name string) bool {
	for _, m := range strategy.FakeMods {
		if m == name {
			return true
		}
	}
	return false
}

func opTrigger(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	cand := []*mutableGroup{}
	for i := range *G {
		if (*G)[i].trigger != nil {
			cand = append(cand, &(*G)[i])
		}
	}
	if len(cand) > 0 {
		g := cand[rng.Intn(len(cand))]
		trig := pickCounter(v.triggers, rng)
		g.trigger = &trig
	}
}

// RandomGroup строит одну случайную группу параметров.
func RandomGroup(v *Vocab, rng *rand.Rand) strategy.Group {
	n := minInt(atoiMust(pickCounter(v.opsPerGroup, rng)), 12)
	opts := []strategy.Option{}
	for i := 0; i < n; i++ {
		fam := pickCounter(v.fam, rng)
		newOpt := strategy.Option{Name: fam, Args: []string{pickCounter(v.pos[fam], rng)}}
		if !hasOptionEqual(opts, newOpt) {
			opts = InsertSorted(opts, newOpt)
		}
	}
	if hasOption(opts, "--fake") {
		for _, name := range []string{"--fake-tls-mod", "--fake-sni", "--ttl"} {
			if rng.Float64() < 0.4 {
				opts = append(opts, strategy.Option{Name: name, Args: []string{pickCounter(v.mods[name], rng)}})
			}
		}
	}
	return strategy.Group{Trigger: nil, Opts: opts}
}

func atoiMust(s string) int {
	n, err := atoi(s)
	if err != nil {
		return 0
	}
	return n
}

func opGroupAdd(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	if len(*G) >= strategy.MaxGroups {
		return
	}
	var src strategy.Group
	if len(v.groups) > 0 && rng.Float64() < 0.7 {
		src = choiceGroup(v.groups, rng)
	} else {
		src = RandomGroup(v, rng)
	}
	trig := pickCounter(v.triggers, rng)
	*G = append(*G, mutableGroup{trigger: &trig, opts: cloneOptions(src.Opts)})
}

func opGroupDel(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	if len(*G) > 1 {
		i := rng.Intn(len(*G))
		*G = append((*G)[:i], (*G)[i+1:]...)
	}
}

func opGroupSwap(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	if len(*G) > 1 {
		i := rng.Intn(len(*G))
		j := rng.Intn(len(*G) - 1)
		if j >= i {
			j++
		}
		(*G)[i].opts, (*G)[j].opts = (*G)[j].opts, (*G)[i].opts
	}
}

func opGroupReplace(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	if len(v.groups) > 0 {
		g := &(*G)[rng.Intn(len(*G))]
		src := choiceGroup(v.groups, rng)
		g.opts = cloneOptions(src.Opts)
	}
}

func opTimeout(G *[]mutableGroup, rng *rand.Rand, v *Vocab) {
	last := &(*G)[len(*G)-1]
	cur := []int{}
	for i, o := range last.opts {
		if o.Name == "-T" {
			cur = append(cur, i)
		}
	}
	if len(cur) > 0 {
		i := cur[0]
		last.opts = append(last.opts[:i], last.opts[i+1:]...)
	} else {
		last.opts = append(last.opts, strategy.Option{Name: "-T", Args: []string{choiceString([]string{"1", "2", "3"}, rng)}})
	}
}

var ops = []struct {
	fn     func(*[]mutableGroup, *rand.Rand, *Vocab)
	weight int
}{
	{opJitter, 6}, {opFamily, 2}, {opAdd, 3}, {opDel, 3}, {opMod, 3},
	{opTrigger, 1}, {opGroupAdd, 1}, {opGroupDel, 1}, {opGroupSwap, 1},
	{opGroupReplace, 2}, {opTimeout, 1},
}

// Mutate делает 1–3 случайных изменения; до 8 попыток, пока результат не
// станет валидным и отличным от исходного.
func Mutate(s strategy.Strategy, rng *rand.Rand, v *Vocab, steps *int) strategy.Strategy {
	base := s
	if cleaned := strategy.Clean(s); cleaned != nil {
		base = *cleaned
	}
	for attempt := 0; attempt < 8; attempt++ {
		G := thaw(base)
		n := 0
		if steps != nil && *steps != 0 {
			n = *steps
		} else {
			n = weightedChoice([]int{6, 3, 1}, rng) + 1
		}
		for i := 0; i < n; i++ {
			weights := make([]int, len(ops))
			for j := range ops {
				weights[j] = ops[j].weight
			}
			idx := weightedChoice(weights, rng)
			ops[idx].fn(&G, rng, v)
		}
		frozen := freeze(G)
		if frozen == nil {
			continue
		}
		out := strategy.Repair(*frozen)
		if out != nil && !out.Equal(base) && strategy.SyntaxOK(*out) {
			return *out
		}
	}
	return base
}

// Crossover смешивает две стратегии; у не первой группы обязателен триггер.
func Crossover(a, b strategy.Strategy, rng *rand.Rand, v *Vocab) strategy.Strategy {
	ga := strategy.SplitGroups(a)
	gb := strategy.SplitGroups(b)
	groups := []strategy.Group{}
	if rng.Float64() < 0.5 {
		n := rng.Intn(len(ga)) + 1
		start := rng.Intn(len(gb))
		groups = append(groups, cloneGroups(ga[:n])...)
		groups = append(groups, cloneGroups(gb[start:])...)
	} else {
		groups = cloneGroups(ga)
		i := rng.Intn(len(groups))
		pick := choiceGroup(gb, rng)
		groups[i] = strategy.Group{Trigger: cloneStringPtr(groups[i].Trigger), Opts: pick.Opts}
	}
	if len(groups) > strategy.MaxGroups {
		groups = groups[:strategy.MaxGroups]
	}
	for k := range groups {
		if k > 0 && groups[k].Trigger == nil {
			trig := DefaultTriggers[rng.Intn(len(DefaultTriggers))]
			groups[k].Trigger = &trig
		}
	}
	out := strategy.Repair(strategy.JoinGroups(groups))
	if out != nil && strategy.SyntaxOK(*out) {
		return *out
	}
	return a
}

func cloneGroups(groups []strategy.Group) []strategy.Group {
	out := make([]strategy.Group, len(groups))
	for i, g := range groups {
		out[i] = strategy.Group{Trigger: cloneStringPtr(g.Trigger), Opts: cloneOptions(g.Opts)}
	}
	return out
}

// RandomStrategy строит случайную валидную стратегию; после 20 неудач
// возвращает простой запасной вариант.
func RandomStrategy(v *Vocab, rng *rand.Rand) strategy.Strategy {
	for attempt := 0; attempt < 20; attempt++ {
		nGroups := atoiMust(pickCounter(v.ngroups, rng))
		groups := []strategy.Group{}
		for k := 0; k < nGroups; k++ {
			g := RandomGroup(v, rng)
			var trig *string
			if k > 0 {
				t := pickCounter(v.triggers, rng)
				trig = &t
			}
			groups = append(groups, strategy.Group{Trigger: trig, Opts: g.Opts})
		}
		out := strategy.Repair(strategy.JoinGroups(groups))
		if out != nil && strategy.SyntaxOK(*out) {
			return strategy.AddTimeout(*out, "1")
		}
	}
	return strategy.Strategy{Options: []strategy.Option{{Name: "--disorder", Args: []string{"1"}}}}
}

func sig(g strategy.Group) map[string]bool {
	out := map[string]bool{}
	for _, o := range g.Opts {
		if isPosOp(o.Name) {
			out[o.Name] = true
		}
	}
	return out
}

func sigEqual(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func groupsEqual(a, b []strategy.Option) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

// Ladders строит лестницы: лучшая группа по умолчанию, фолбэки другого вида
// приёмов — по триггерам.
func Ladders(bricks []strategy.Group, v *Vocab, limit int) []strategy.Strategy {
	trig := v.triggers.MostCommon(4)
	if len(trig) == 0 {
		trig = append([]string(nil), DefaultTriggers...)
	}
	two, three := []strategy.Strategy{}, []strategy.Strategy{}
	seen := map[string]bool{}
	add := func(dst *[]strategy.Strategy, groups []strategy.Group) {
		s := strategy.Repair(strategy.JoinGroups(groups))
		if s == nil {
			return
		}
		withTimeout := strategy.AddTimeout(*s, "1")
		if seen[withTimeout.Key()] || !strategy.SyntaxOK(withTimeout) {
			return
		}
		seen[withTimeout.Key()] = true
		*dst = append(*dst, withTimeout)
	}
	nBricks := minInt(3, len(bricks))
	for d := 0; d < nBricks; d++ {
		others := []strategy.Group{}
		for _, b := range bricks {
			if groupsEqual(b.Opts, bricks[d].Opts) || sigEqual(sig(b), sig(bricks[d])) {
				continue
			}
			others = append(others, b)
			if len(others) >= 4 {
				break
			}
		}
		for _, b := range others {
			for _, t := range trig {
				tt := t
				add(&two, []strategy.Group{
					{Trigger: nil, Opts: cloneOptions(bricks[d].Opts)},
					{Trigger: &tt, Opts: cloneOptions(b.Opts)},
				})
			}
		}
		nPerm := minInt(3, len(others))
		for i := 0; i < nPerm; i++ {
			for j := 0; j < nPerm; j++ {
				if i == j {
					continue
				}
				t0 := trig[0]
				t1 := trig[1%len(trig)]
				add(&three, []strategy.Group{
					{Trigger: nil, Opts: cloneOptions(bricks[d].Opts)},
					{Trigger: &t0, Opts: cloneOptions(others[i].Opts)},
					{Trigger: &t1, Opts: cloneOptions(others[j].Opts)},
				})
			}
		}
	}
	k := maxInt(limit*2/3, 1)
	out := []strategy.Strategy{}
	if k > len(two) {
		k = len(two)
	}
	out = append(out, two[:k]...)
	out = append(out, three...)
	if limit < len(out) {
		out = out[:limit]
	}
	return out
}

// SimplifyCandidates убирает по одному параметру или группу целиком.
func SimplifyCandidates(s strategy.Strategy) []strategy.Strategy {
	groups := strategy.SplitGroups(s)
	out := []strategy.Strategy{}
	seen := map[string]bool{s.Key(): true}
	for gi, g := range groups {
		variants := [][]strategy.Group{}
		if gi > 0 {
			vg := make([]strategy.Group, 0, len(groups)-1)
			vg = append(vg, groups[:gi]...)
			vg = append(vg, groups[gi+1:]...)
			variants = append(variants, vg)
		}
		if len(g.Opts) > 1 {
			for oi := range g.Opts {
				opts := make([]strategy.Option, 0, len(g.Opts)-1)
				opts = append(opts, g.Opts[:oi]...)
				opts = append(opts, g.Opts[oi+1:]...)
				ng := strategy.Group{Trigger: cloneStringPtr(g.Trigger), Opts: opts}
				vg := make([]strategy.Group, 0, len(groups))
				vg = append(vg, groups[:gi]...)
				vg = append(vg, ng)
				vg = append(vg, groups[gi+1:]...)
				variants = append(variants, vg)
			}
		}
		for _, vg := range variants {
			repaired := strategy.Repair(strategy.JoinGroups(vg))
			if repaired == nil {
				continue
			}
			cleaned := strategy.Clean(*repaired)
			if cleaned == nil || seen[cleaned.Key()] || !strategy.SyntaxOK(*cleaned) {
				continue
			}
			seen[cleaned.Key()] = true
			out = append(out, *cleaned)
		}
	}
	return out
}

// Neighbors — систематические соседи по одному числу: позиция ±1/±2,
// повторы ±1, флаги, TTL ±1/±2.
func Neighbors(s strategy.Strategy, rng *rand.Rand, limit int) []strategy.Strategy {
	out := []strategy.Strategy{}
	seen := map[string]bool{s.Key(): true}
	groups := strategy.SplitGroups(s)
	for gi, g := range groups {
		for oi, o := range g.Opts {
			vals := []string{}
			if isPosOp(o.Name) {
				p, ok := strategy.ParseFullPos(o.Arg())
				if ok {
					poss := []*strategy.Pos{}
					for _, d := range []int{-2, -1, 1, 2} {
						q := clonePos(p)
						q.Offset += d
						poss = append(poss, q)
					}
					if p.Repeats != nil {
						for _, d := range []int{-1, 1} {
							q := clonePos(p)
							n := maxInt(1, *p.Repeats+d)
							q.Repeats = &n
							poss = append(poss, q)
						}
					}
					for _, f := range FlagSets {
						if f == p.Flags {
							continue
						}
						q := clonePos(p)
						q.Flags = f
						poss = append(poss, q)
					}
					for _, q := range poss {
						if q.Offset == 0 && q.Flags == "" {
							continue
						}
						vals = append(vals, q.String())
					}
				}
			} else if o.Name == "--ttl" && isDigits(o.Arg()) {
				n, err := atoi(o.Arg())
				if err == nil {
					for _, d := range []int{-2, -1, 1, 2} {
						if n+d >= 1 {
							vals = append(vals, itoa(n+d))
						}
					}
				}
			}
			for _, val := range vals {
				opts := cloneOptions(g.Opts)
				opts[oi] = strategy.Option{Name: o.Name, Args: []string{val}}
				ng := strategy.Group{Trigger: cloneStringPtr(g.Trigger), Opts: opts}
				vg := make([]strategy.Group, 0, len(groups))
				vg = append(vg, groups[:gi]...)
				vg = append(vg, ng)
				vg = append(vg, groups[gi+1:]...)
				c := strategy.JoinGroups(vg)
				if seen[c.Key()] || !strategy.SyntaxOK(c) {
					continue
				}
				seen[c.Key()] = true
				out = append(out, c)
			}
		}
	}
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	if limit >= 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func clonePos(p *strategy.Pos) *strategy.Pos {
	q := &strategy.Pos{Offset: p.Offset, Flags: p.Flags}
	if p.Repeats != nil {
		n := *p.Repeats
		q.Repeats = &n
	}
	if p.Skip != nil {
		n := *p.Skip
		q.Skip = &n
	}
	return q
}
