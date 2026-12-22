// Package targets собирает цели проверки из встроенных групп, файлов
// --sites и каталога --urls, а также делает предварительную проверку без
// обхода (baseline) и отбор целей для поиска.
package targets

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// Target — одна цель проверки (dpi_tuner.Target).
type Target struct {
	Group string
	Host  string
	Port  int
}

// Group — именованный список хостов в порядке появления.
type Group struct {
	Name  string
	Hosts []string
}

// DefaultGroups — встроенные группы в порядке dpi_tuner.DEFAULT_GROUPS.
// Срез и вложенные Hosts не изменяются функциями пакета: BuildTargets
// делает копии. Наружу лучше не мутировать.
var DefaultGroups = []Group{
	{Name: "control", Hosts: []string{"example.com", "www.iana.org"}},
	{Name: "youtube", Hosts: []string{"www.youtube.com", "i.ytimg.com", "yt3.ggpht.com", "m.youtube.com"}},
	{Name: "discord", Hosts: []string{"discord.com", "gateway.discord.gg", "cdn.discordapp.com", "media.discordapp.net"}},
	{Name: "telegram", Hosts: []string{"telegram.org", "web.telegram.org", "t.me"}},
	{Name: "general", Hosts: []string{"www.instagram.com", "x.com", "www.facebook.com"}},
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Split(text, "\n")
}

// ParseSites разбирает содержимое .sites/.txt: по строке на хост; пустые
// строки и комментарии # пропускаются; схема и путь отрезаются
// (dpi_tuner.read_sites_file).
func ParseSites(data []byte) []string {
	out := []string{}
	for _, line := range splitLines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, "://"); i >= 0 {
			line = line[i+3:]
		}
		if i := strings.IndexByte(line, '/'); i >= 0 {
			line = line[:i]
		}
		out = append(out, line)
	}
	return out
}

// ReadSitesFile читает файл со списком хостов (dpi_tuner.read_sites_file).
func ReadSitesFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseSites(data), nil
}

// ReadURLsDir читает каталог --urls: каждый *.txt становится группой с
// именем файла без расширения. Возвращает спецификации NAME=PATH,
// отсортированные по имени файла, как dpi_tuner._targets_from.
func ReadURLsDir(dir string) ([]string, error) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("--urls: нет каталога %s", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".txt") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("--urls: в %s нет *.txt со списками", dir)
	}
	specs := make([]string, 0, len(names))
	for _, name := range names {
		stem := strings.TrimSuffix(name, ".txt")
		specs = append(specs, stem+"="+filepath.Join(dir, name))
	}
	return specs, nil
}

// BuildTargetsFromLists собирает цели из встроенных групп и явных списков.
// replace=true (--urls) оставляет из встроенных только control. При
// совпадении имени список заменяется на месте (порядок групп как в Python
// dict). groups == nil означает все группы; control включается всегда.
func BuildTargetsFromLists(groups []string, lists []Group, replace bool) []Target {
	type entry struct {
		name  string
		hosts []string
	}
	entries := []entry{}
	index := map[string]int{}
	if replace {
		for _, g := range DefaultGroups {
			if g.Name == "control" {
				hosts := append([]string(nil), g.Hosts...)
				index["control"] = len(entries)
				entries = append(entries, entry{name: "control", hosts: hosts})
				break
			}
		}
	} else {
		for _, g := range DefaultGroups {
			hosts := append([]string(nil), g.Hosts...)
			index[g.Name] = len(entries)
			entries = append(entries, entry{name: g.Name, hosts: hosts})
		}
	}
	for _, list := range lists {
		hosts := append([]string(nil), list.Hosts...)
		if i, ok := index[list.Name]; ok {
			entries[i].hosts = hosts
		} else {
			index[list.Name] = len(entries)
			entries = append(entries, entry{name: list.Name, hosts: hosts})
		}
	}
	allowed := map[string]bool{}
	for _, g := range groups {
		allowed[g] = true
	}
	out := []Target{}
	for _, e := range entries {
		if groups != nil && !allowed[e.name] && e.name != "control" {
			continue
		}
		seen := map[string]bool{}
		for _, h := range e.hosts {
			if seen[h] {
				continue
			}
			seen[h] = true
			out = append(out, Target{Group: e.name, Host: h, Port: 443})
		}
	}
	return out
}

// BuildTargets собирает цели из встроенных групп, спецификаций --sites
// вида NAME=PATH и фильтра групп (dpi_tuner.build_targets).
func BuildTargets(groups []string, sites []string, replace bool) ([]Target, error) {
	lists := make([]Group, 0, len(sites))
	for _, spec := range sites {
		name, path, found := strings.Cut(spec, "=")
		if !found || path == "" {
			return nil, fmt.Errorf("--sites ожидает NAME=PATH, получено: %s", strategy.PyRepr(spec))
		}
		hosts, err := ReadSitesFile(path)
		if err != nil {
			return nil, err
		}
		lists = append(lists, Group{Name: name, Hosts: hosts})
	}
	return BuildTargetsFromLists(groups, lists, replace), nil
}

// TargetsFrom повторяет dpi_tuner._targets_from: при заданном urls читает
// каталог (заменяя встроенные группы), затем добавляет --sites.
func TargetsFrom(groups []string, sites []string, urls string) ([]Target, error) {
	if urls != "" {
		fromDir, err := ReadURLsDir(urls)
		if err != nil {
			return nil, err
		}
		combined := append(fromDir, sites...)
		return BuildTargets(groups, combined, true)
	}
	return BuildTargets(groups, sites, false)
}

// BaselineRow — результат прямой проверки одной цели.
type BaselineRow struct {
	Target Target
	Result check.CheckResult
}

// CheckFunc — функция проверки для Baseline; позволяет подменять сеть в тестах.
type CheckFunc func(ctx context.Context, host string, port int, opts check.Options) check.CheckResult

// BaselineOptions — параметры BaselineWithOptions. Нулевые Attempts/Workers
// означают значения Python (2 попытки, пул из 8), нулевой Timeout — умолчание
// check.DefaultTimeout, nil Check — check.Check.
type BaselineOptions struct {
	Timeout  time.Duration
	Attempts int
	Workers  int
	Check    CheckFunc
}

const (
	defaultBaselineAttempts = 2
	defaultBaselineWorkers  = 8
)

// Baseline проверяет цели напрямую: до двух попыток на цель, пул из 8,
// результаты в исходном порядке (dpi_tuner.baseline).
func Baseline(ctx context.Context, targets []Target, timeout time.Duration) []BaselineRow {
	return BaselineWithOptions(ctx, targets, BaselineOptions{Timeout: timeout})
}

// BaselineWithOptions — Baseline с явными попытками, числом горутин и
// подменяемой функцией проверки.
func BaselineWithOptions(ctx context.Context, targets []Target, opts BaselineOptions) []BaselineRow {
	attempts := opts.Attempts
	if attempts <= 0 {
		attempts = defaultBaselineAttempts
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = defaultBaselineWorkers
	}
	checkFn := opts.Check
	if checkFn == nil {
		checkFn = check.Check
	}
	rows := make([]BaselineRow, len(targets))
	if len(targets) == 0 {
		return rows
	}
	if workers > len(targets) {
		workers = len(targets)
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range jobs {
				t := targets[i]
				port := t.Port
				if port <= 0 {
					port = 443
				}
				var r check.CheckResult
				for attempt := 0; attempt < attempts; attempt++ {
					r = checkFn(ctx, t.Host, port, check.Options{Timeout: opts.Timeout})
					if r.OK || ctx.Err() != nil {
						break
					}
				}
				rows[i] = BaselineRow{Target: t, Result: r}
			}
		}()
	}
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return rows
}

// PickSearchTargets делит недоступные цели: умершие на этапе connect
// (DNS/IP) в поиск не идут (dpi_tuner.pick_search_targets). control и
// доступные напрямую цели пропускаются.
func PickSearchTargets(rows []BaselineRow) (blocked []BaselineRow, hopeless []BaselineRow) {
	blocked = []BaselineRow{}
	hopeless = []BaselineRow{}
	for _, row := range rows {
		if row.Target.Group == "control" || row.Result.OK {
			continue
		}
		if row.Result.Stage == check.StageConnect {
			hopeless = append(hopeless, row)
		} else {
			blocked = append(blocked, row)
		}
	}
	return blocked, hopeless
}
