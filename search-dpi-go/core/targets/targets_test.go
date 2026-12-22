package targets_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/targets"
)

func goldenPath(name string) string {
	return filepath.Join("..", "..", "testdata", "golden", name)
}

func inputPath(parts ...string) string {
	all := append([]string{"..", "..", "testdata", "inputs"}, parts...)
	return filepath.Join(all...)
}

type goldenTargets struct {
	DefaultGroups []struct {
		Name  string   `json:"name"`
		Hosts []string `json:"hosts"`
	} `json:"default_groups"`
	Builtin    [][]any             `json:"builtin"`
	Filtered   [][]any             `json:"filtered"`
	Replace    [][]any             `json:"replace"`
	SiteFiles  map[string]string   `json:"site_files"`
	SiteHosts  map[string][]string `json:"site_hosts"`
	SitesCases []struct {
		Name    string      `json:"name"`
		Groups  []string    `json:"groups"`
		Sites   [][2]string `json:"sites"`
		Replace bool        `json:"replace"`
		Targets [][]any     `json:"targets"`
	} `json:"sites_cases"`
	URLsDir [][]any `json:"urls_dir"`
	Pick    struct {
		Blocked  []string `json:"blocked"`
		Hopeless []string `json:"hopeless"`
	} `json:"pick"`
}

func decodeGoldenTargets(t *testing.T, rows [][]any) []targets.Target {
	t.Helper()
	out := make([]targets.Target, 0, len(rows))
	for _, row := range rows {
		if len(row) != 3 {
			t.Fatalf("строка цели не из 3 полей: %#v", row)
		}
		group, ok1 := row[0].(string)
		host, ok2 := row[1].(string)
		port, ok3 := row[2].(float64)
		if !ok1 || !ok2 || !ok3 {
			t.Fatalf("неожиданные типы цели: %#v", row)
		}
		out = append(out, targets.Target{Group: group, Host: host, Port: int(port)})
	}
	return out
}

func loadGoldenTargets(t *testing.T) goldenTargets {
	t.Helper()
	data, err := os.ReadFile(goldenPath("targets.json"))
	if err != nil {
		t.Fatalf("ReadFile golden: %v", err)
	}
	var g goldenTargets
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatalf("Unmarshal golden: %v", err)
	}
	return g
}

func TestTargetsGolden(t *testing.T) {
	g := loadGoldenTargets(t)

	// DEFAULT_GROUPS в порядке и составе Python.
	gotDefaults := make([]struct {
		Name  string
		Hosts []string
	}, len(targets.DefaultGroups))
	for i, grp := range targets.DefaultGroups {
		gotDefaults[i].Name = grp.Name
		gotDefaults[i].Hosts = grp.Hosts
	}
	if len(gotDefaults) != len(g.DefaultGroups) {
		t.Fatalf("DefaultGroups len = %d, want %d", len(gotDefaults), len(g.DefaultGroups))
	}
	for i := range gotDefaults {
		if gotDefaults[i].Name != g.DefaultGroups[i].Name ||
			!reflect.DeepEqual(gotDefaults[i].Hosts, g.DefaultGroups[i].Hosts) {
			t.Fatalf("DefaultGroups[%d] = %#v, want %#v", i, gotDefaults[i], g.DefaultGroups[i])
		}
	}

	gotBuiltin, err := targets.BuildTargets(nil, nil, false)
	if err != nil {
		t.Fatalf("BuildTargets builtin: %v", err)
	}
	if want := decodeGoldenTargets(t, g.Builtin); !reflect.DeepEqual(gotBuiltin, want) {
		t.Fatalf("builtin = %#v, want %#v", gotBuiltin, want)
	}
	gotFiltered, err := targets.BuildTargets([]string{"youtube", "general"}, nil, false)
	if err != nil {
		t.Fatalf("BuildTargets filtered: %v", err)
	}
	if want := decodeGoldenTargets(t, g.Filtered); !reflect.DeepEqual(gotFiltered, want) {
		t.Fatalf("filtered = %#v, want %#v", gotFiltered, want)
	}
	gotReplace, err := targets.BuildTargets(nil, nil, true)
	if err != nil {
		t.Fatalf("BuildTargets replace: %v", err)
	}
	if want := decodeGoldenTargets(t, g.Replace); !reflect.DeepEqual(gotReplace, want) {
		t.Fatalf("replace = %#v, want %#v", gotReplace, want)
	}

	// ReadSitesFile / ParseSites / BuildTargets с файлами --sites.
	dir := t.TempDir()
	for name, content := range g.SiteFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
	for name, wantHosts := range g.SiteHosts {
		hosts, err := targets.ReadSitesFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("ReadSitesFile(%s): %v", name, err)
		}
		if !reflect.DeepEqual(hosts, wantHosts) {
			t.Fatalf("ReadSitesFile(%s) = %#v, want %#v", name, hosts, wantHosts)
		}
		parsed := targets.ParseSites([]byte(g.SiteFiles[name]))
		if !reflect.DeepEqual(parsed, wantHosts) {
			t.Fatalf("ParseSites(%s) = %#v, want %#v", name, parsed, wantHosts)
		}
	}
	for _, tc := range g.SitesCases {
		specs := make([]string, 0, len(tc.Sites))
		for _, pair := range tc.Sites {
			specs = append(specs, pair[0]+"="+filepath.Join(dir, pair[1]))
		}
		got, err := targets.BuildTargets(tc.Groups, specs, tc.Replace)
		if err != nil {
			t.Fatalf("%s: BuildTargets: %v", tc.Name, err)
		}
		if want := decodeGoldenTargets(t, tc.Targets); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %#v, want %#v", tc.Name, got, want)
		}
	}

	// Каталог --urls из замороженных testdata/inputs/urls.
	urlTargets, err := targets.TargetsFrom(nil, nil, inputPath("urls"))
	if err != nil {
		t.Fatalf("TargetsFrom urls: %v", err)
	}
	if want := decodeGoldenTargets(t, g.URLsDir); !reflect.DeepEqual(urlTargets, want) {
		t.Fatalf("urls targets = %#v, want %#v", urlTargets, want)
	}

	// PickSearchTargets на фиксированных строках.
	rows := []targets.BaselineRow{
		{Target: targets.Target{Group: "control", Host: "c.test"}, Result: check.CheckResult{OK: true, Reason: "ok", Stage: "http"}},
		{Target: targets.Target{Group: "youtube", Host: "available.test"}, Result: check.CheckResult{OK: true, Reason: "ok", Stage: "http"}},
		{Target: targets.Target{Group: "youtube", Host: "nodns.test"}, Result: check.CheckResult{Reason: "dns", Stage: "connect"}},
		{Target: targets.Target{Group: "telegram", Host: "noip.test"}, Result: check.CheckResult{Reason: "timeout", Stage: "connect"}},
		{Target: targets.Target{Group: "discord", Host: "blocked.test"}, Result: check.CheckResult{Reason: "timeout", Stage: "tls"}},
		{Target: targets.Target{Group: "youtube", Host: "reset.test"}, Result: check.CheckResult{Reason: "reset", Stage: "tls"}},
	}
	blocked, hopeless := targets.PickSearchTargets(rows)
	gotBlocked := []string{}
	for _, r := range blocked {
		gotBlocked = append(gotBlocked, r.Target.Host)
	}
	gotHopeless := []string{}
	for _, r := range hopeless {
		gotHopeless = append(gotHopeless, r.Target.Host)
	}
	if !reflect.DeepEqual(gotBlocked, g.Pick.Blocked) || !reflect.DeepEqual(gotHopeless, g.Pick.Hopeless) {
		t.Fatalf("pick = %v/%v, want %v/%v", gotBlocked, gotHopeless, g.Pick.Blocked, g.Pick.Hopeless)
	}
}

func TestTargetsErrorsAndURLsDir(t *testing.T) {
	if _, err := targets.BuildTargets(nil, []string{"bad-spec"}, false); err == nil ||
		!strings.Contains(err.Error(), "--sites ожидает NAME=PATH") {
		t.Fatalf("BuildTargets bad spec err = %v", err)
	}
	if _, err := targets.BuildTargets(nil, []string{"x="}, false); err == nil {
		t.Fatal("BuildTargets empty path должен вернуть ошибку")
	}
	if _, err := targets.ReadSitesFile(filepath.Join(t.TempDir(), "missing.txt")); err == nil {
		t.Fatal("ReadSitesFile missing должен вернуть ошибку")
	}

	missing := filepath.Join(t.TempDir(), "nope")
	if _, err := targets.TargetsFrom(nil, nil, missing); err == nil ||
		!strings.Contains(err.Error(), "--urls: нет каталога") {
		t.Fatalf("TargetsFrom missing urls err = %v", err)
	}
	empty := t.TempDir()
	if _, err := targets.TargetsFrom(nil, nil, empty); err == nil ||
		!strings.Contains(err.Error(), "нет *.txt со списками") {
		t.Fatalf("TargetsFrom empty urls err = %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b.test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a.test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	specs, err := targets.ReadURLsDir(dir)
	if err != nil {
		t.Fatalf("ReadURLsDir: %v", err)
	}
	if len(specs) != 2 || !strings.HasPrefix(specs[0], "a=") || !strings.HasPrefix(specs[1], "b=") {
		t.Fatalf("ReadURLsDir specs = %#v", specs)
	}
	// При --urls встроенные группы заменяются, control остаётся, --sites добавляется.
	extra := filepath.Join(t.TempDir(), "extra.txt")
	if err := os.WriteFile(extra, []byte("extra.test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := targets.TargetsFrom([]string{"a", "b", "extra"}, []string{"extra=" + extra}, dir)
	if err != nil {
		t.Fatalf("TargetsFrom: %v", err)
	}
	gotHosts := []string{}
	gotGroups := map[string]bool{}
	for _, tg := range got {
		gotHosts = append(gotHosts, tg.Group+":"+tg.Host)
		gotGroups[tg.Group] = true
	}
	want := []string{"control:example.com", "control:www.iana.org", "a:a.test", "b:b.test", "extra:extra.test"}
	if !reflect.DeepEqual(gotHosts, want) {
		t.Fatalf("TargetsFrom hosts = %v, want %v", gotHosts, want)
	}
	if gotGroups["youtube"] || gotGroups["discord"] {
		t.Fatalf("--urls не должен оставлять встроенные группы: %v", gotGroups)
	}
}

func TestBaselineRetriesOrderAndPool(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	var current, peak int32
	checkFn := func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		cur := atomic.AddInt32(&current, 1)
		for {
			old := atomic.LoadInt32(&peak)
			if cur <= old || atomic.CompareAndSwapInt32(&peak, old, cur) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		mu.Lock()
		calls[host]++
		n := calls[host]
		mu.Unlock()
		atomic.AddInt32(&current, -1)
		if opts.Timeout != 123*time.Millisecond {
			t.Errorf("timeout = %v, want 123ms", opts.Timeout)
		}
		if port != 443 {
			t.Errorf("port = %d, want 443", port)
		}
		if host == "retry.test" && n < 2 {
			return check.CheckResult{Reason: "timeout", Stage: "connect"}
		}
		return check.CheckResult{OK: true, Reason: "ok", Stage: "http"}
	}
	ts := []targets.Target{
		{Group: "a", Host: "ok.test"},
		{Group: "b", Host: "retry.test"},
		{Group: "c", Host: "alwaysfail.test"},
	}
	// alwaysfail: 2 попытки и провал.
	original := checkFn
	checkFn = func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
		if host == "alwaysfail.test" {
			r := original(ctx, host, port, opts)
			return check.CheckResult{OK: false, Reason: "dns", Stage: "connect", Ms: r.Ms}
		}
		return original(ctx, host, port, opts)
	}
	rows := targets.BaselineWithOptions(context.Background(), ts, targets.BaselineOptions{
		Timeout:  123 * time.Millisecond,
		Attempts: 2,
		Workers:  3,
		Check:    checkFn,
	})
	if len(rows) != 3 {
		t.Fatalf("rows len = %d", len(rows))
	}
	for i, want := range []string{"ok.test", "retry.test", "alwaysfail.test"} {
		if rows[i].Target.Host != want {
			t.Fatalf("rows[%d].host = %s, want %s (порядок должен сохраняться)", i, rows[i].Target.Host, want)
		}
	}
	if !rows[0].Result.OK || !rows[1].Result.OK || rows[2].Result.OK || rows[2].Result.Stage != "connect" {
		t.Fatalf("неожиданные результаты: %#v", rows)
	}
	mu.Lock()
	gotCalls := map[string]int{}
	for k, v := range calls {
		gotCalls[k] = v
	}
	mu.Unlock()
	if gotCalls["ok.test"] != 1 || gotCalls["retry.test"] != 2 || gotCalls["alwaysfail.test"] != 2 {
		t.Fatalf("calls = %v, want ok=1 retry=2 alwaysfail=2", gotCalls)
	}
	if peak > 3 {
		t.Fatalf("параллельных проверок %d, want <= 3", peak)
	}

	// Пустой список и отмена контекста не падают.
	if got := targets.Baseline(context.Background(), nil, time.Second); len(got) != 0 {
		t.Fatalf("Baseline(nil) = %#v", got)
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	callsCanceled := 0
	cancelRows := targets.BaselineWithOptions(cctx, []targets.Target{{Group: "x", Host: "x.test"}}, targets.BaselineOptions{
		Check: func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult {
			callsCanceled++
			return check.CheckResult{Reason: "aborted", Stage: "connect"}
		},
	})
	if len(cancelRows) != 1 || cancelRows[0].Result.Reason != "aborted" || callsCanceled != 1 {
		t.Fatalf("отмена: rows=%#v calls=%d", cancelRows, callsCanceled)
	}
}
