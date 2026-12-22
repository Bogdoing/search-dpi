// Package cli реализует консольный интерфейс dpi-tuner (этап 8): подкоманды
// diagnose, search, eval, разбор флагов, вывод прогресса и коды возврата
// Python-эталона. Пакет находится вне core/: здесь допустимы os.Interrupt,
// runtime.GOOS и запись в stdout/stderr.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/engine"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/export"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/search"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/search/corpus"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/targets"
	"github.com/Bogdoing/search-dpi/search-dpi-go/internal/version"
)

// CheckFunc — функция сетевой проверки цели; в тестах подменяется.
type CheckFunc = func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult

// ProbeFunc — проверка поддержки ключа бинарником (в тестах подменяется).
type ProbeFunc func(ctx context.Context, launcher engine.ProcessLauncher, binary string, flags ...string) (bool, error)

// Deps — зависимости CLI, которые можно подменить в тестах.
type Deps struct {
	Stdout   io.Writer
	Stderr   io.Writer
	Check    CheckFunc
	Launcher engine.ProcessLauncher
	Probe    ProbeFunc
	Now      func() time.Time
	GOOS     string
}

func (d Deps) normalized() Deps {
	if d.Stdout == nil {
		d.Stdout = os.Stdout
	}
	if d.Stderr == nil {
		d.Stderr = os.Stderr
	}
	if d.Check == nil {
		d.Check = check.Check
	}
	if d.Probe == nil {
		d.Probe = engine.Probe
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.GOOS == "" {
		d.GOOS = runtime.GOOS
	}
	return d
}

// Main — точка входа бинарника: ловит Ctrl+C и отменяет контекст.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return Run(ctx, args, Deps{})
}

// Run разбирает аргументы и выполняет подкоманду. Возвращает код возврата.
func Run(ctx context.Context, args []string, deps Deps) int {
	if ctx == nil {
		ctx = context.Background()
	}
	deps = deps.normalized()
	if len(args) == 0 {
		return usageError(deps.Stderr, rootUsage, "the following arguments are required: cmd")
	}
	switch args[0] {
	case "-h", "--help":
		fmt.Fprint(deps.Stdout, rootHelp)
		return 0
	case "--version":
		fmt.Fprintf(deps.Stdout, "dpi-tuner %s\n", version.String())
		return 0
	case "diagnose":
		opts, err := parseDiagnose(args[1:])
		if errors.Is(err, errHelp) {
			fmt.Fprint(deps.Stdout, diagnoseHelp)
			return 0
		}
		if err != nil {
			return usageError(deps.Stderr, diagnoseUsage, err.Error())
		}
		return runDiagnose(ctx, opts, deps)
	case "search":
		opts, err := parseSearch(args[1:])
		if errors.Is(err, errHelp) {
			fmt.Fprint(deps.Stdout, searchHelp)
			return 0
		}
		if err != nil {
			return usageError(deps.Stderr, searchUsage, err.Error())
		}
		return runSearch(ctx, opts, deps)
	case "eval":
		opts, err := parseEval(args[1:])
		if errors.Is(err, errHelp) {
			fmt.Fprint(deps.Stdout, evalHelp)
			return 0
		}
		if err != nil {
			return usageError(deps.Stderr, evalUsage, err.Error())
		}
		return runEval(ctx, opts, deps)
	default:
		return usageError(deps.Stderr, rootUsage,
			fmt.Sprintf("argument cmd: invalid choice: %s (choose from 'diagnose', 'search', 'eval')",
				strategy.PyRepr(args[0])))
	}
}

func usageError(w io.Writer, usage, msg string) int {
	fmt.Fprintf(w, "usage: %s\n", usage)
	fmt.Fprintf(w, "dpi-tuner: error: %s\n", msg)
	return 2
}

// progressPrinter печатает Line событий ProgressSink (этапы поиска и строки
// оценок) потокобезопасно. EventBest не печатается: в Python отдельной
// строки о лучшем нет.
type progressPrinter struct {
	mu sync.Mutex
	w  io.Writer
}

func (p *progressPrinter) Emit(ev eval.ProgressEvent) {
	if ev.Kind != eval.EventStage && ev.Kind != eval.EventProgress {
		return
	}
	if ev.Line == "" {
		return
	}
	p.mu.Lock()
	fmt.Fprintln(p.w, ev.Line)
	p.mu.Unlock()
}

func (p *progressPrinter) Println(line string) {
	p.mu.Lock()
	fmt.Fprintln(p.w, line)
	p.mu.Unlock()
}

func timeoutDuration(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

func parseGroups(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

func buildTargets(groups []string, sites []string, urls string) ([]targets.Target, error) {
	return targets.TargetsFrom(groups, sites, urls)
}

func printBaseline(w io.Writer, rows []targets.BaselineRow) {
	fmt.Fprintf(w, "%-12s%-28s%-20s%6s\n", "группа", "хост", "результат", "мс")
	for _, row := range rows {
		verdict := "доступен"
		if !row.Result.OK {
			verdict = row.Result.Reason + "@" + row.Result.Stage
		}
		fmt.Fprintf(w, "%-12s%-28s%-20s%6.0f\n", row.Target.Group, row.Target.Host, verdict, row.Result.Ms)
	}
}

func runDiagnose(ctx context.Context, o diagnoseOpts, deps Deps) int {
	ts, err := buildTargets(parseGroups(o.groups), o.sites, o.urls)
	if err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	rows := targets.BaselineWithOptions(ctx, ts, targets.BaselineOptions{
		Timeout: timeoutDuration(o.timeout),
		Check:   deps.Check,
	})
	printBaseline(deps.Stdout, rows)
	if ctx.Err() != nil {
		fmt.Fprintln(deps.Stdout, "\nПрервано")
		return 0
	}
	control := []targets.BaselineRow{}
	okCount := 0
	dnsCount := 0
	for _, row := range rows {
		if row.Target.Group == "control" {
			control = append(control, row)
		}
		if row.Result.OK {
			okCount++
		} else if row.Result.Reason == check.ReasonDNS {
			dnsCount++
		}
	}
	anyControlOK := false
	for _, row := range control {
		if row.Result.OK {
			anyControlOK = true
			break
		}
	}
	if len(control) > 0 && !anyControlOK {
		fmt.Fprintln(deps.Stdout, "\nКонтрольные сайты недоступны: нет интернета или включён чужой VPN/прокси.")
		return 2
	}
	if dnsCount > 0 {
		fmt.Fprintf(deps.Stdout, "\nУ %d целей не разрешается DNS. Это не лечится параметрами ByeDPI; проверьте DNS (DoH/DoT).\n", dnsCount)
	}
	picked, hopeless := targets.PickSearchTargets(rows)
	dead := 0
	for _, row := range hopeless {
		if row.Result.Reason != check.ReasonDNS {
			dead++
		}
	}
	if dead > 0 {
		fmt.Fprintf(deps.Stdout, "\nУ %d целей не устанавливается TCP-соединение (блокировка по IP). Параметры ByeDPI это не исправляют, такие цели в поиск не идут.\n", dead)
	}
	fmt.Fprintf(deps.Stdout, "\nДоступно без обхода: %d/%d; лечится десинхронизацией: %d.\n",
		okCount, len(rows), len(picked))
	return 0
}

// resolveDefaultCiadpi подставляет .exe к пути по умолчанию на Windows, если
// файл с таким именем существует (этап 8.6). Остальные пути не меняются.
func resolveDefaultCiadpi(path, goos string, exists func(string) bool) string {
	if goos == "windows" && !strings.HasSuffix(strings.ToLower(path), ".exe") {
		exe := path + ".exe"
		if exists(exe) {
			return exe
		}
	}
	return path
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func runSearch(ctx context.Context, o searchOpts, deps Deps) int {
	ciadpi := o.ciadpi
	if !o.ciadpiSet {
		ciadpi = resolveDefaultCiadpi(ciadpi, deps.GOOS, fileExists)
	}
	cfg := eval.DefaultConfig()
	cfg.Ciadpi = ciadpi
	cfg.Workers = o.workers
	cfg.SiteConcurrency = o.siteConcurrency
	cfg.Repeats = o.repeats
	cfg.Timeout = o.timeout
	cfg.MaxCandidates = o.maxCandidates
	cfg.Top = o.top
	cfg.PortBase = o.portBase
	cfg.Explicit = true

	ts, err := buildTargets(parseGroups(o.groups), o.sites, o.urls)
	if err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	fmt.Fprintln(deps.Stdout, "Шаг 1: проверка без обхода")
	rows := targets.BaselineWithOptions(ctx, ts, targets.BaselineOptions{
		Timeout: timeoutDuration(cfg.Timeout),
		Check:   deps.Check,
	})
	printBaseline(deps.Stdout, rows)
	if ctx.Err() != nil {
		fmt.Fprintln(deps.Stdout, "\nПрервано, сохраняем найденное")
		return 0
	}
	control := []targets.Target{}
	for _, row := range rows {
		if row.Target.Group == "control" && row.Result.OK {
			control = append(control, row.Target)
		}
	}
	if len(control) == 0 {
		fmt.Fprintln(deps.Stdout, "\nКонтрольные сайты недоступны напрямую: нет интернета или включён VPN/прокси. Стоп.")
		return 2
	}
	picked, hopeless := targets.PickSearchTargets(rows)
	blocked := make([]eval.Target, 0, len(picked))
	for _, row := range picked {
		blocked = append(blocked, row.Target)
	}
	if len(hopeless) > 0 {
		reasons := []string{}
		seen := map[string]bool{}
		for _, row := range hopeless {
			if !seen[row.Result.Reason] {
				seen[row.Result.Reason] = true
				reasons = append(reasons, row.Result.Reason)
			}
		}
		sort.Strings(reasons)
		fmt.Fprintf(deps.Stdout, "\nНе берём в поиск %d целей, умерших на connect (%s): блокировка по DNS/IP, десинхронизация тут не помогает.\n",
			len(hopeless), strings.Join(reasons, ", "))
	}
	if len(blocked) == 0 {
		fmt.Fprintln(deps.Stdout, "\nВсе цели либо доступны без обхода, либо блокируются до TLS: подбирать нечего.")
		return 0
	}
	groups := make([]string, 0, len(blocked))
	seenGroups := map[string]bool{}
	for _, t := range blocked {
		if !seenGroups[t.Group] {
			seenGroups[t.Group] = true
			groups = append(groups, t.Group)
		}
	}
	fmt.Fprintf(deps.Stdout, "\nЗаблокировано целей: %d в группах: %s\n", len(blocked), strings.Join(groups, ", "))

	fmt.Fprintln(deps.Stdout, "Шаг 2: проверка самого ciadpi (без параметров, контрольные сайты)")
	eng := &engine.Engine{
		Launcher: deps.Launcher,
		Binary:   cfg.Ciadpi,
		Port:     cfg.PortBase,
	}
	if err := eng.Start(ctx); err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(deps.Stdout, "\nПрервано, сохраняем найденное")
			return 0
		}
		fmt.Fprintf(deps.Stdout, "ciadpi не запустился: %v\n", err)
		return 3
	}
	proxyAddr := "127.0.0.1:" + strconv.Itoa(cfg.PortBase)
	res := deps.Check(ctx, control[0].Host, 443, check.Options{
		Proxy:     proxyAddr,
		Timeout:   timeoutDuration(cfg.Timeout),
		BodyLimit: cfg.BodyLimit,
	})
	_ = eng.Close()
	if ctx.Err() != nil {
		fmt.Fprintln(deps.Stdout, "\nПрервано, сохраняем найденное")
		return 0
	}
	if !res.OK {
		fmt.Fprintf(deps.Stdout, "Через ciadpi контрольный сайт не открылся (%s@%s). Проверьте бинарник и порт.\n", res.Reason, res.Stage)
		return 3
	}

	// Caps определяется по факту поддержки ключа конкретным бинарником
	// (этап 5.7): в Windows-сборке --md5sig нет, в Linux есть. Ошибка Probe
	// не фатальна (шаг 2 уже подтвердил запуск); тогда ключ считается
	// неподдерживаемым.
	if ok, perr := deps.Probe(ctx, deps.Launcher, cfg.Ciadpi, "--md5sig"); perr == nil {
		cfg.Caps.MD5Sig = ok
	} else if ctx.Err() != nil {
		fmt.Fprintln(deps.Stdout, "\nПрервано, сохраняем найденное")
		return 0
	}

	out := export.ResultsDir(o.out, deps.Now())
	seed := []eval.Score{}
	if o.resume != "" {
		out = o.resume
		seed, err = export.LoadJSONL(filepath.Join(out, "results.jsonl"))
		if err != nil {
			fmt.Fprintln(deps.Stderr, err)
			return 1
		}
		fmt.Fprintf(deps.Stdout, "Продолжаем %s: уже оценено %d\n", out, len(seed))
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}

	progress := &progressPrinter{w: deps.Stdout}
	ev, err := eval.NewRealEvaluator(cfg, blocked,
		eval.WithJSONL(filepath.Join(out, "results.jsonl")),
		eval.WithProgressSink(progress),
		eval.WithChecker(eval.Checker(deps.Check)),
		eval.WithLauncher(deps.Launcher))
	if err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	defer ev.Close()
	searcher := search.NewSearcher(ev, cfg, search.WithSeed(seed), search.WithProgressSink(progress))
	known, err := readPreConfig(o.preConfig)
	if err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}

	interrupted := false
	if len(known) > 0 {
		fmt.Fprintf(deps.Stdout, "\nШаг 3.0: проверка %d готовых конфигураций из %s (полностью, без скрининга)\n",
			len(known), o.preConfig)
		searcher.EvalKnown(ctx, known)
		if ctx.Err() != nil {
			interrupted = true
		}
	}
	if !interrupted {
		fmt.Fprintf(deps.Stdout, "Шаг 3: поиск (до %d кандидатов, результаты в %s)\n", cfg.MaxCandidates, out)
	}
	if !interrupted && o.corpus != "" {
		corpusStrategies, bad, cerr := strategy.LoadCorpus(o.corpus)
		if cerr != nil {
			fmt.Fprintln(deps.Stderr, cerr)
			return 1
		}
		for _, b := range bad {
			fmt.Fprintf(deps.Stdout, "%s:%d: пропущено (%s)\n", o.corpus, b.Line, b.Why)
		}
		fmt.Fprintf(deps.Stdout, "\nШаг 3.1: корпус %d стратегий из %s, бюджет %d\n",
			len(corpusStrategies), o.corpus, o.corpusBudget)
		searcher.Cfg.MaxCandidates += o.corpusBudget
		copts := corpus.DefaultOptions()
		copts.Seed = o.seed
		copts.Budget = o.corpusBudget
		corpus.CorpusSearch(ctx, searcher, corpusStrategies, copts)
		if ctx.Err() != nil {
			interrupted = true
		}
	}
	if !interrupted {
		searcher.Run(ctx)
		if ctx.Err() != nil {
			interrupted = true
		}
	}
	if interrupted {
		fmt.Fprintln(deps.Stdout, "\nПрервано, сохраняем найденное")
	}
	if err := ev.Err(); err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	if err := export.Export(out, searcher.Scores(), groups, cfg.Top, func(msg string) {
		fmt.Fprintln(deps.Stdout, msg)
	}); err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	best := searcher.Ranked()
	fmt.Fprintf(deps.Stdout, "\nГотово. Рабочих стратегий: %d. Файлы: %s\n", len(best), out)
	for i, sc := range best {
		if i >= 5 {
			break
		}
		fmt.Fprintf(deps.Stdout, "  %.0f%% (%d сервисов)  %s\n",
			sc.Coverage()*100, sc.MajorityServices(), strategy.Fmt(sc.Strategy))
	}
	good := best
	fmt.Fprintln(deps.Stdout, "\nПо сервисам (большинство URL = сервис работает):")
	for _, g := range groups {
		b, ok := export.BestForGroup(good, g)
		if !ok {
			fmt.Fprintf(deps.Stdout, "  %-10s не работает ни один вариант\n", g)
			continue
		}
		okN, tot := groupCounts(b, g)
		verdict := "меньшинство"
		if b.IsMajority(g) {
			verdict = "работает"
		}
		fmt.Fprintf(deps.Stdout, "  %-10s %d/%d URL\t%s\t%s\n", g, okN, tot, verdict, strategy.Fmt(b.Strategy))
	}
	if len(best) == 0 {
		fmt.Fprintln(deps.Stdout, "Ничего не найдено: см. report.csv (колонка top_failures) и AGENTS.md.")
	}
	// При отмене (Ctrl+C) найденное уже экспортировано; шаг 4 не запускаем,
	// чтобы не начинать новые сетевые проверки после сигнала.
	if interrupted || len(best) == 0 || o.noVerify {
		return 0
	}

	// Пул портов основного evaluator'а больше не нужен; verifier получит свой
	// с тем же port_base, как RealEvaluator в Python.
	ev.Close()
	alive := []eval.Target{}
	for _, row := range rows {
		if row.Target.Group == "control" {
			continue
		}
		if !row.Result.OK && row.Result.Stage == check.StageConnect {
			continue
		}
		alive = append(alive, row.Target)
	}
	winners := []eval.Score{}
	seen := map[string]bool{}
	for _, g := range groups {
		b, ok := export.BestForGroup(good, g)
		if !ok {
			continue
		}
		key := b.Strategy.Key()
		if seen[key] {
			continue
		}
		seen[key] = true
		winners = append(winners, b)
	}
	if len(winners) == 0 || len(alive) == 0 {
		return 0
	}
	fmt.Fprintf(deps.Stdout, "\nШаг 4: эти же варианты через прокси на всех %d URL, включая доступные напрямую (проверка регрессий)\n", len(alive))
	verifier, err := eval.NewRealEvaluator(cfg, alive,
		eval.WithChecker(eval.Checker(deps.Check)),
		eval.WithLauncher(deps.Launcher))
	if err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	defer verifier.Close()
	verifyRows := []export.VerifyRow{}
	verifyInterrupted := false
	for _, b := range winners {
		if ctx.Err() != nil {
			verifyInterrupted = true
			break
		}
		sc := verifier.EvaluateFull(ctx, b.Strategy, "verify")
		// При отмене посреди проверки EvaluateFull вернёт частичный Score
		// с причиной aborted; такие строки не пишем в verify.txt, как и
		// Python, который при Ctrl+C до записи файла его не создаёт.
		if ctx.Err() != nil {
			verifyInterrupted = true
			break
		}
		for _, g := range groups {
			okN, tot, found := groupCountsOK(sc, g)
			if !found {
				continue
			}
			verdict := "меньшинство"
			if sc.IsMajority(g) {
				verdict = "работает"
			}
			verifyRows = append(verifyRows, export.VerifyRow{
				Strategy: b.Strategy,
				Group:    g,
				OK:       okN,
				Total:    tot,
			})
			fmt.Fprintf(deps.Stdout, "  %-10s %d/%d URL\t%s\t%s\n", g, okN, tot, verdict, strategy.Fmt(b.Strategy))
		}
	}
	if verifyInterrupted {
		fmt.Fprintln(deps.Stdout, "\nПрервано")
		return 0
	}
	if err := export.WriteVerify(out, verifyRows); err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	return 0
}

func readPreConfig(path string) ([]strategy.Strategy, error) {
	if path == "" {
		return nil, nil
	}
	return strategy.ReadStrategies(path)
}

func groupCounts(sc eval.Score, group string) (int, int) {
	ok, tot, _ := groupCountsOK(sc, group)
	return ok, tot
}

func groupCountsOK(sc eval.Score, group string) (int, int, bool) {
	for _, g := range sc.ByGroup {
		if g.Group == group {
			return g.OK, g.Total, true
		}
	}
	return 0, 0, false
}

func runEval(ctx context.Context, o evalOpts, deps Deps) int {
	ciadpi := o.ciadpi
	if !o.ciadpiSet {
		ciadpi = resolveDefaultCiadpi(ciadpi, deps.GOOS, fileExists)
	}
	ts, err := buildTargets(parseGroups(o.groups), o.sites, o.urls)
	if err != nil {
		fmt.Fprintln(deps.Stderr, err)
		return 1
	}
	cfg := eval.DefaultConfig()
	cfg.Ciadpi = ciadpi
	cfg.Repeats = o.repeats
	cfg.Timeout = o.timeout
	cfg.PortBase = o.portBase
	cfg.Explicit = true

	eng := &engine.Engine{
		Launcher: deps.Launcher,
		Binary:   cfg.Ciadpi,
		Port:     cfg.PortBase,
		Args:     o.strategy,
	}
	if err := eng.Start(ctx); err != nil {
		if ctx.Err() != nil {
			return 0
		}
		fmt.Fprintf(deps.Stdout, "ciadpi не запустился: %v\n", err)
		return 3
	}
	results := []eval.Result{}
	proxyAddr := "127.0.0.1:" + strconv.Itoa(cfg.PortBase)
	for _, t := range ts {
		if ctx.Err() != nil {
			break
		}
		for r := 0; r < cfg.Repeats; r++ {
			if ctx.Err() != nil {
				break
			}
			port := t.Port
			if port <= 0 {
				port = 443
			}
			res := deps.Check(ctx, t.Host, port, check.Options{
				Proxy:     proxyAddr,
				Timeout:   timeoutDuration(cfg.Timeout),
				BodyLimit: cfg.BodyLimit,
			})
			results = append(results, eval.Result{Target: t, Check: res})
		}
	}
	_ = eng.Close()
	for _, row := range results {
		verdict := "ok"
		if !row.Check.OK {
			verdict = row.Check.Reason + "@" + row.Check.Stage
		}
		fmt.Fprintf(deps.Stdout, "%-10s%-28s%-18s%6.0fms\n",
			row.Target.Group, row.Target.Host, verdict, row.Check.Ms)
	}
	tokOpts := make([]strategy.Option, len(o.strategy))
	for i, tok := range o.strategy {
		tokOpts[i] = strategy.Option{Name: tok}
	}
	sc := eval.Aggregate(strategy.Strategy{Options: tokOpts}, "full", results)
	fmt.Fprintf(deps.Stdout, "\nИтого %d/%d (%.0f%%), стабильность %.0f%%\n",
		sc.OK, sc.Total, sc.Coverage()*100, sc.Stability*100)
	return 0
}
