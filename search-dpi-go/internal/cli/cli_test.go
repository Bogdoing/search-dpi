package cli

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/engine"
	"github.com/Bogdoing/search-dpi/search-dpi-go/internal/fakeciadpi"
	"github.com/Bogdoing/search-dpi/search-dpi-go/internal/version"
)

func TestMain(m *testing.M) {
	if code, ok := fakeciadpi.RunIfEnabled(); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func runCLI(ctx context.Context, args []string, deps Deps) (int, string, string) {
	var stdout, stderr bytes.Buffer
	deps.Stdout = &stdout
	deps.Stderr = &stderr
	code := Run(ctx, args, deps)
	return code, stdout.String(), stderr.String()
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("Close listener: %v", err)
	}
	return port
}

// fakeProxy запускает локальный HTTP-сервер и возвращает лончер, который
// поднимает тестовый бинарник как фальшивый SOCKS5-прокси ciadpi.
func fakeProxy(t *testing.T, proxyAlways bool) (string, engine.ExecLauncher) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "2")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", srv.URL, err)
	}
	_, httpPort, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", u.Host, err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	env := []string{
		fakeciadpi.EnvMode + "=" + fakeciadpi.ModeProxy,
		fakeciadpi.EnvHTTPPort + "=" + httpPort,
	}
	if proxyAlways {
		env = append(env, fakeciadpi.EnvProxyAlways+"=1")
	}
	return exe, engine.ExecLauncher{Env: env}
}

// searchCheck имитирует baseline без сети и реальную проверку через прокси:
// control доступен напрямую, blocked.test режется на TLS, а запросы через
// прокси уходят в локальный HTTP-сервер фальшивого ciadpi.
func searchCheck(blocked map[string]bool, afterProxyCall func(n int)) CheckFunc {
	var mu sync.Mutex
	proxyCalls := 0
	return func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		if opts.Proxy == "" {
			if host == "example.com" || host == "www.iana.org" {
				return check.CheckResult{OK: true, Reason: check.ReasonOK, Stage: check.StageHTTP, Ms: 1}
			}
			if blocked[host] {
				return check.CheckResult{OK: false, Reason: check.ReasonTimeout, Stage: check.StageTLS, Ms: 1}
			}
			return check.CheckResult{OK: true, Reason: check.ReasonOK, Stage: check.StageHTTP, Ms: 1}
		}
		opts.Plaintext = true
		res := check.Check(ctx, host, port, opts)
		if afterProxyCall != nil {
			mu.Lock()
			proxyCalls++
			n := proxyCalls
			mu.Unlock()
			afterProxyCall(n)
		}
		return res
	}
}

func TestRunHelpVersionAndErrors(t *testing.T) {
	oldVersion, oldCommit := version.Version, version.Commit
	version.Version, version.Commit = "1.2.3", "abc123"
	defer func() {
		version.Version, version.Commit = oldVersion, oldCommit
	}()

	code, out, errOut := runCLI(context.Background(), []string{"--version"}, Deps{})
	if code != 0 || out != "dpi-tuner 1.2.3 (abc123)\n" || errOut != "" {
		t.Fatalf("--version: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(context.Background(), nil, Deps{})
	if code != 2 || out != "" {
		t.Fatalf("без аргументов: code=%d out=%q", code, out)
	}
	if !strings.Contains(errOut, "usage: ") ||
		!strings.Contains(errOut, "the following arguments are required: cmd") {
		t.Fatalf("без аргументов stderr=%q", errOut)
	}

	code, _, errOut = runCLI(context.Background(), []string{"nope"}, Deps{})
	if code != 2 || !strings.Contains(errOut, "invalid choice: 'nope'") {
		t.Fatalf("неизвестная команда: code=%d err=%q", code, errOut)
	}

	for _, c := range []struct {
		args  []string
		check string
	}{
		{[]string{"--help"}, "Подкоманды:"},
		{[]string{"-h"}, "Подкоманды:"},
		{[]string{"diagnose", "--help"}, "Проверка целей без обхода"},
		{[]string{"search", "-h"}, "Подбор стратегий ByeDPI"},
		{[]string{"eval", "--help"}, "Проверка одной стратегии"},
	} {
		code, out, errOut := runCLI(context.Background(), c.args, Deps{})
		if code != 0 || !strings.Contains(out, c.check) || errOut != "" {
			t.Fatalf("%v: code=%d out=%q err=%q", c.args, code, out, errOut)
		}
	}

	code, _, errOut = runCLI(context.Background(), []string{"search", "--workers", "abc"}, Deps{})
	if code != 2 || !strings.Contains(errOut, "argument --workers: invalid int value: 'abc'") {
		t.Fatalf("ошибка разбора: code=%d err=%q", code, errOut)
	}
}

func TestResolveDefaultCiadpi(t *testing.T) {
	existsOnlyExe := func(p string) bool { return p == "./ciadpi.exe" }
	if got := resolveDefaultCiadpi("./ciadpi", "windows", existsOnlyExe); got != "./ciadpi.exe" {
		t.Fatalf("windows с .exe: %q", got)
	}
	if got := resolveDefaultCiadpi("./ciadpi", "windows", func(string) bool { return false }); got != "./ciadpi" {
		t.Fatalf("windows без .exe: %q", got)
	}
	if got := resolveDefaultCiadpi("./ciadpi", "linux", existsOnlyExe); got != "./ciadpi" {
		t.Fatalf("linux: %q", got)
	}
	if got := resolveDefaultCiadpi("./ciadpi.EXE", "windows", existsOnlyExe); got != "./ciadpi.EXE" {
		t.Fatalf("уже .EXE: %q", got)
	}

	dir := t.TempDir()
	if fileExists(dir) {
		t.Fatalf("fileExists(%q) = true для каталога", dir)
	}
	file := filepath.Join(dir, "ciadpi.exe")
	writeText(t, file, "")
	if !fileExists(file) {
		t.Fatalf("fileExists(%q) = false для файла", file)
	}
}

func TestDiagnoseFlowUrlsAndErrors(t *testing.T) {
	dir := t.TempDir()
	urlsDir := filepath.Join(dir, "urls")
	writeText(t, filepath.Join(urlsDir, "youtube.txt"), "blocked.test\ndead.test\n")
	checkFn := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		switch host {
		case "example.com", "www.iana.org":
			return check.CheckResult{OK: true, Reason: check.ReasonOK, Stage: check.StageHTTP, Ms: 12}
		case "blocked.test":
			return check.CheckResult{OK: false, Reason: check.ReasonTimeout, Stage: check.StageTLS, Ms: 6}
		default:
			return check.CheckResult{OK: false, Reason: check.ReasonDNS, Stage: check.StageConnect, Ms: 1}
		}
	}
	code, out, errOut := runCLI(context.Background(),
		[]string{"diagnose", "--urls", urlsDir}, Deps{Check: checkFn})
	if code != 0 || errOut != "" {
		t.Fatalf("diagnose --urls: code=%d err=%q", code, errOut)
	}
	for _, want := range []string{
		"группа",
		"timeout@tls",
		"dns@connect",
		"У 1 целей не разрешается DNS",
		"Доступно без обхода: 2/4; лечится десинхронизацией: 1.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("diagnose stdout не содержит %q:\n%s", want, out)
		}
	}

	// Недоступный control — код 2, даже если остальные цели не проверялись.
	failAll := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		return check.CheckResult{OK: false, Reason: check.ReasonTimeout, Stage: check.StageTLS, Ms: 3}
	}
	code, out, _ = runCLI(context.Background(),
		[]string{"diagnose", "--groups", "nope"}, Deps{Check: failAll})
	if code != 2 || !strings.Contains(out, "Контрольные сайты недоступны") {
		t.Fatalf("diagnose без control: code=%d out=%q", code, out)
	}

	missing := filepath.Join(dir, "no-such-dir")
	code, _, errOut = runCLI(context.Background(),
		[]string{"diagnose", "--urls", missing}, Deps{Check: checkFn})
	if code != 1 || !strings.Contains(errOut, "--urls: нет каталога "+missing) {
		t.Fatalf("diagnose --urls missing: code=%d err=%q", code, errOut)
	}
}

func TestSearchExportsVerifyAndNoVerify(t *testing.T) {
	exe, launcher := fakeProxy(t, true)
	dir := t.TempDir()
	sites := filepath.Join(dir, "youtube.txt")
	writeText(t, sites, "blocked.test\n")
	now := func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	deps := Deps{
		Check:    searchCheck(map[string]bool{"blocked.test": true}, nil),
		Launcher: launcher,
		Now:      now,
	}
	baseArgs := []string{
		"search", "--ciadpi", exe, "--out", filepath.Join(dir, "out"),
		"--groups", "youtube", "--sites", "youtube=" + sites,
		"--workers", "1", "--site-concurrency", "1", "--repeats", "1",
		"--max-candidates", "5", "--top", "3", "--timeout", "1",
		"--port-base", strconv.Itoa(freePort(t)),
	}
	code, out, errOut := runCLI(context.Background(), baseArgs, deps)
	if code != 0 || errOut != "" {
		t.Fatalf("search: code=%d err=%q\nout:\n%s", code, errOut, out)
	}
	for _, want := range []string{
		"Шаг 1: проверка без обхода",
		"Шаг 2: проверка самого ciadpi",
		"Шаг 3: поиск",
		"Готово. Рабочих стратегий:",
		"По сервисам",
		"Шаг 4:",
		"youtube    1/1 URL\tработает",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("search stdout не содержит %q:\n%s", want, out)
		}
	}
	outDir := filepath.Join(dir, "out", "20260102-030405")
	for _, name := range []string{
		"strategies.txt", "strategies_phone.txt", "by_group.txt",
		"combined.txt", "report.csv", "report.json", "results.jsonl", "verify.txt",
	} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("нет файла %s: %v", name, err)
		}
	}
	strategies, err := os.ReadFile(filepath.Join(outDir, "strategies.txt"))
	if err != nil {
		t.Fatalf("ReadFile strategies: %v", err)
	}
	if !strings.Contains(string(strategies), "--disorder 1") {
		t.Fatalf("strategies.txt не содержит победителя:\n%s", strategies)
	}
	verify, err := os.ReadFile(filepath.Join(outDir, "verify.txt"))
	if err != nil {
		t.Fatalf("ReadFile verify: %v", err)
	}
	if !strings.Contains(string(verify), "youtube\t1/1\tработает") {
		t.Fatalf("verify.txt:\n%s", verify)
	}

	// --no-verify не проверяет шаг 4 и не создаёт verify.txt.
	// --out повторяется намеренно: последнее значение побеждает, как в argparse.
	noVerifyArgs := append(append([]string{}, baseArgs...),
		"--out", filepath.Join(dir, "out2"),
		"--no-verify", "--max-candidates", "1", "--port-base", strconv.Itoa(freePort(t)))
	code, out, errOut = runCLI(context.Background(), noVerifyArgs, deps)
	if code != 0 || errOut != "" {
		t.Fatalf("search --no-verify: code=%d err=%q\nout:\n%s", code, errOut, out)
	}
	if strings.Contains(out, "Шаг 4:") {
		t.Fatalf("--no-verify выполнил шаг 4:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "out2", "20260102-030405", "verify.txt")); err == nil {
		t.Fatalf("--no-verify не должен писать verify.txt")
	}

	// --resume читает результаты и продолжает их нумерацию.
	resumeDir := filepath.Join(dir, "resume")
	writeText(t, filepath.Join(resumeDir, "results.jsonl"), "")
	resumeArgs := append(append([]string{}, baseArgs...),
		"--resume", resumeDir, "--no-verify", "--max-candidates", "1",
		"--port-base", strconv.Itoa(freePort(t)))
	code, out, errOut = runCLI(context.Background(), resumeArgs, deps)
	if code != 0 || errOut != "" {
		t.Fatalf("search --resume: code=%d err=%q\nout:\n%s", code, errOut, out)
	}
	if !strings.Contains(out, "Продолжаем "+resumeDir+": уже оценено 0") {
		t.Fatalf("--resume вывод:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(resumeDir, "strategies.txt")); err != nil {
		t.Fatalf("--resume не экспортировал в свой каталог: %v", err)
	}
}

func TestSearchControlBlockedEmptyAndEngineFailures(t *testing.T) {
	dir := t.TempDir()
	sites := filepath.Join(dir, "youtube.txt")
	writeText(t, sites, "blocked.test\n")

	// Контроль недоступен — код 2, движок не нужен.
	failAll := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		return check.CheckResult{OK: false, Reason: check.ReasonTimeout, Stage: check.StageTLS}
	}
	code, out, _ := runCLI(context.Background(),
		[]string{"search", "--groups", "nope", "--out", dir}, Deps{Check: failAll, Now: time.Now})
	if code != 2 || !strings.Contains(out, "Контрольные сайты недоступны напрямую") {
		t.Fatalf("search без control: code=%d out=%q", code, out)
	}

	// Все цели доступны напрямую — подбирать нечего, код 0.
	okAll := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		return check.CheckResult{OK: true, Reason: check.ReasonOK, Stage: check.StageHTTP}
	}
	code, out, _ = runCLI(context.Background(),
		[]string{"search", "--groups", "youtube", "--out", dir}, Deps{Check: okAll, Now: time.Now})
	if code != 0 || !strings.Contains(out, "подбирать нечего") {
		t.Fatalf("search без blocked: code=%d out=%q", code, out)
	}

	// Несуществующий ciadpi — ошибка запуска на шаге 2, код 3.
	baseCheck := searchCheck(map[string]bool{"blocked.test": true}, nil)
	missing := filepath.Join(dir, "no-ciadpi")
	code, out, _ = runCLI(context.Background(), []string{
		"search", "--ciadpi", missing, "--out", dir, "--groups", "youtube",
		"--sites", "youtube=" + sites, "--workers", "1", "--max-candidates", "1",
		"--timeout", "1", "--port-base", strconv.Itoa(freePort(t)), "--no-verify",
	}, Deps{Check: baseCheck, Now: time.Now})
	if code != 3 || !strings.Contains(out, "ciadpi не запустился:") {
		t.Fatalf("search с плохим ciadpi: code=%d out=%q", code, out)
	}

	// ciadpi запустился, но не проксирует control — код 3.
	exe, launcher := fakeProxy(t, false)
	code, out, _ = runCLI(context.Background(), []string{
		"search", "--ciadpi", exe, "--out", dir, "--groups", "youtube",
		"--sites", "youtube=" + sites, "--workers", "1", "--max-candidates", "1",
		"--timeout", "1", "--port-base", strconv.Itoa(freePort(t)), "--no-verify",
	}, Deps{Check: baseCheck, Launcher: launcher, Now: time.Now})
	if code != 3 || !strings.Contains(out, "Через ciadpi контрольный сайт не открылся") {
		t.Fatalf("search с непроксирующим ciadpi: code=%d out=%q", code, out)
	}
}

func TestSearchCancellationExportsAndExitZero(t *testing.T) {
	exe, launcher := fakeProxy(t, true)
	dir := t.TempDir()
	sites := filepath.Join(dir, "youtube.txt")
	writeText(t, sites, "blocked.test\n")
	pre := filepath.Join(dir, "pre.txt")
	writeText(t, pre, "-d1\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// 1-й вызов прокси — шаг 2, 2-й — скрининг, 3-й — полная проверка.
	// Отменяем после успешной полной проверки, чтобы найденное попало в экспорт.
	checkFn := searchCheck(map[string]bool{"blocked.test": true}, func(n int) {
		if n == 3 {
			cancel()
		}
	})
	deps := Deps{
		Check:    checkFn,
		Launcher: launcher,
		Now:      func() time.Time { return time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC) },
	}
	code, out, errOut := runCLI(ctx, []string{
		"search", "--ciadpi", exe, "--out", filepath.Join(dir, "out"),
		"--groups", "youtube", "--sites", "youtube=" + sites,
		"--pre-config", pre, "--workers", "1", "--site-concurrency", "1",
		"--repeats", "1", "--max-candidates", "5", "--timeout", "1",
		"--port-base", strconv.Itoa(freePort(t)), "--no-verify",
	}, deps)
	if code != 0 || errOut != "" {
		t.Fatalf("search Ctrl+C: code=%d err=%q\nout:\n%s", code, errOut, out)
	}
	if !strings.Contains(out, "Шаг 3.0: проверка 1 готовых конфигураций из "+pre) ||
		!strings.Contains(out, "Прервано, сохраняем найденное") ||
		!strings.Contains(out, "Готово.") {
		t.Fatalf("вывод при отмене:\n%s", out)
	}
	if strings.Contains(out, "Шаг 4:") {
		t.Fatalf("после отмены не должен запускаться шаг 4:\n%s", out)
	}
	outDir := filepath.Join(dir, "out", "20260203-040506")
	strategies, err := os.ReadFile(filepath.Join(outDir, "strategies.txt"))
	if err != nil {
		t.Fatalf("ReadFile strategies: %v", err)
	}
	if !strings.Contains(string(strategies), "-d1") {
		t.Fatalf("найденная стратегия не экспортирована:\n%s", strategies)
	}
}

func TestSearchCorpusMessages(t *testing.T) {
	exe, launcher := fakeProxy(t, true)
	dir := t.TempDir()
	sites := filepath.Join(dir, "youtube.txt")
	writeText(t, sites, "blocked.test\n")
	corpusPath := filepath.Join(dir, "corpus.txt")
	writeText(t, corpusPath, "-d1\n!!bad!!\n")

	deps := Deps{
		Check:    searchCheck(map[string]bool{"blocked.test": true}, nil),
		Launcher: launcher,
		Now:      func() time.Time { return time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC) },
	}
	code, out, errOut := runCLI(context.Background(), []string{
		"search", "--ciadpi", exe, "--out", filepath.Join(dir, "out"),
		"--groups", "youtube", "--sites", "youtube=" + sites,
		"--corpus", corpusPath, "--corpus-budget", "1", "--seed", "7",
		"--workers", "1", "--site-concurrency", "1", "--repeats", "1",
		"--max-candidates", "1", "--timeout", "1",
		"--port-base", strconv.Itoa(freePort(t)), "--no-verify",
	}, deps)
	if code != 0 || errOut != "" {
		t.Fatalf("search --corpus: code=%d err=%q\nout:\n%s", code, errOut, out)
	}
	for _, want := range []string{
		corpusPath + ":2: пропущено (",
		"Шаг 3.1: корпус 1 стратегий из " + corpusPath + ", бюджет 1",
		"Шаг 3: поиск",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("вывод --corpus не содержит %q:\n%s", want, out)
		}
	}
}

func TestEvalFlowAndEngineFailures(t *testing.T) {
	exe, launcher := fakeProxy(t, true)
	dir := t.TempDir()
	sites := filepath.Join(dir, "youtube.txt")
	writeText(t, sites, "blocked.test\n")
	checkFn := searchCheck(map[string]bool{"blocked.test": true}, nil)

	// Известные флаги до хвоста и аргументы стратегии без "--".
	code, out, errOut := runCLI(context.Background(), []string{
		"eval", "--ciadpi", exe, "--groups", "youtube", "--sites", "youtube=" + sites,
		"--repeats", "1", "--timeout", "1", "--port-base", strconv.Itoa(freePort(t)),
		"--tlsrec", "1+s", "-o1",
	}, Deps{Check: checkFn, Launcher: launcher})
	if code != 0 || errOut != "" {
		t.Fatalf("eval: code=%d err=%q\nout:\n%s", code, errOut, out)
	}
	// eval проверяет все цели выбранных групп, включая control (как Python).
	for _, want := range []string{
		"control   example.com", "youtube   blocked.test", "ok",
		"Итого 3/3 (100%), стабильность 100%",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("eval stdout не содержит %q:\n%s", want, out)
		}
	}

	// Вариант с "--": хвост стратегии может содержать что угодно.
	code, out, errOut = runCLI(context.Background(), []string{
		"eval", "--ciadpi", exe, "--groups", "youtube", "--sites", "youtube=" + sites,
		"--repeats", "1", "--timeout", "1", "--port-base", strconv.Itoa(freePort(t)),
		"--", "--tlsrec", "1+s", "--auto", "t,r,s",
	}, Deps{Check: checkFn, Launcher: launcher})
	if code != 0 || errOut != "" || !strings.Contains(out, "Итого 3/3") {
		t.Fatalf("eval с --: code=%d err=%q\nout:\n%s", code, errOut, out)
	}

	// Фальшивый ciadpi отвергает --bad и сразу выходит: код 3.
	code, out, _ = runCLI(context.Background(), []string{
		"eval", "--ciadpi", exe, "--groups", "nope", "--timeout", "1",
		"--port-base", strconv.Itoa(freePort(t)), "--", "--bad",
	}, Deps{Check: checkFn, Launcher: launcher})
	if code != 3 || !strings.Contains(out, "ciadpi не запустился:") {
		t.Fatalf("eval с --bad: code=%d out=%q", code, out)
	}

	// Несуществующий бинарник — тоже код 3.
	code, out, _ = runCLI(context.Background(), []string{
		"eval", "--ciadpi", filepath.Join(dir, "missing"), "--groups", "nope",
		"--port-base", strconv.Itoa(freePort(t)), "--", "-d1",
	}, Deps{Check: checkFn})
	if code != 3 || !strings.Contains(out, "ciadpi не запустился:") {
		t.Fatalf("eval с отсутствующим ciadpi: code=%d out=%q", code, out)
	}
}
