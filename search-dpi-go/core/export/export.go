// Package export сохраняет результаты подбора в файлы для телефона и
// отчётов: strategies*.txt, by_group.txt, combined.txt, report.json,
// report.csv, verify.txt. Формат совпадает с dpi_tuner.export, кроме
// согласованного перевода строки \n на всех платформах (этап 7.5).
package export

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/eval"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// ResultsDir возвращает каталог результатов results/<YYYYMMDD-HHMMSS>
// (dpi_tuner.cmd_search: Path(args.out) / time.strftime("%Y%m%d-%H%M%S")).
// Время передаётся снаружи, чтобы не зависеть от глобальных часов.
func ResultsDir(base string, now time.Time) string {
	return filepath.Join(base, now.Format("20060102-150405"))
}

// LoadJSONL читает results.jsonl в порядке файла (обёртка над eval.LoadJSONL,
// как dpi_tuner.load_jsonl для --resume). Повторы ключа заменяются на месте
// первого появления.
func LoadJSONL(path string) ([]eval.Score, error) {
	return eval.LoadJSONL(path)
}

// BestForGroup возвращает лучший результат для группы среди scores с
// ненулевым покрытием группы: максимум group_cov, затем минимум Score.Key,
// при равенстве — первый (dpi_tuner.best_for_group).
func BestForGroup(scores []eval.Score, group string) (eval.Score, bool) {
	var best eval.Score
	var bestCov float64
	var bestKey eval.Key
	found := false
	for _, sc := range scores {
		cov := sc.GroupCov(group)
		if cov <= 0 {
			continue
		}
		key := sc.Key()
		if !found || cov > bestCov || (cov == bestCov && key.Less(bestKey)) {
			best = sc
			bestCov = cov
			bestKey = key
			found = true
		}
	}
	return best, found
}

// Export записывает файлы результатов в каталог out (создаёт его).
// scores — результаты в порядке вставки (как dict в Python); full сортируется
// стабильно по Score.Key. log получает сообщения о пропущенных строках
// strategies_phone.txt (nil — молча пропускать).
func Export(out string, scores []eval.Score, groups []string, top int, log func(string)) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}

	full := make([]eval.Score, 0, len(scores))
	for _, sc := range scores {
		if sc.Stage == "full" {
			full = append(full, sc)
		}
	}
	sort.SliceStable(full, func(i, j int) bool {
		return full[i].Key().Less(full[j].Key())
	})
	good := make([]eval.Score, 0, len(full))
	for _, sc := range full {
		if sc.OK > 0 {
			good = append(good, sc)
		}
	}

	// Один вариант на строку, только аргументы (без --ip/--port).
	topGood := sliceTop(good, top)
	lines := make([]string, 0, len(topGood))
	for _, sc := range topGood {
		lines = append(lines, strategy.Fmt(sc.Strategy))
	}
	strategiesText := strings.Join(lines, "\n")
	if len(good) > 0 {
		strategiesText += "\n"
	}
	if err := os.WriteFile(filepath.Join(out, "strategies.txt"), []byte(strategiesText), 0o644); err != nil {
		return err
	}

	phoneLines := make([]string, 0, len(topGood))
	for _, sc := range topGood {
		// Старые пресеты и --pre-config хранят аргументы в другом разбиении
		// на Option, поэтому пересобираем через ParseTokens.
		parsed, err := strategy.ParseTokens(sc.Strategy.Flatten())
		if err != nil {
			if log != nil {
				log(fmt.Sprintf("strategies_phone.txt: пропущено (%s): %s", err.Error(), strategy.Fmt(sc.Strategy)))
			}
			continue
		}
		short, err := strategy.FmtShort(strategy.WithUDPFake(parsed, 1))
		if err != nil {
			if log != nil {
				log(fmt.Sprintf("strategies_phone.txt: пропущено (%s): %s", err.Error(), strategy.Fmt(sc.Strategy)))
			}
			continue
		}
		phoneLines = append(phoneLines, short)
	}
	phoneText := strings.Join(phoneLines, "\n")
	if len(phoneLines) > 0 {
		phoneText += "\n"
	}
	if err := os.WriteFile(filepath.Join(out, "strategies_phone.txt"), []byte(phoneText), 0o644); err != nil {
		return err
	}

	byGroupLines := make([]string, 0, len(groups))
	combinedParts := make([]string, 0, len(groups))
	for _, g := range groups {
		b, ok := BestForGroup(good, g)
		if !ok {
			continue
		}
		verdict := "меньшинство"
		if b.IsMajority(g) {
			verdict = "работает"
		}
		args := strategy.Fmt(b.Strategy)
		byGroupLines = append(byGroupLines,
			fmt.Sprintf("%s\t%s\t%s\t%s", g, formatPercent(b.GroupCov(g)), verdict, args))
		if b.IsMajority(g) {
			combinedParts = append(combinedParts, fmt.Sprintf(`-H:"{list:%s}" %s`, g, args))
		}
	}
	byGroupText := strings.Join(byGroupLines, "\n")
	if len(byGroupLines) > 0 {
		byGroupText += "\n"
	}
	if err := os.WriteFile(filepath.Join(out, "by_group.txt"), []byte(byGroupText), 0o644); err != nil {
		return err
	}

	// ЭКСПЕРИМЕНТАЛЬНО: формат с {list:...} взят из заметок к релизам
	// ByeByeDPI, проверить на телефоне.
	combinedText := strings.Join(combinedParts, " -An ")
	if len(combinedParts) > 0 {
		combinedText += "\n"
	}
	if err := os.WriteFile(filepath.Join(out, "combined.txt"), []byte(combinedText), 0o644); err != nil {
		return err
	}

	reportJSON, err := MarshalReportJSON(full)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "report.json"), reportJSON, 0o644); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(out, "report.csv"), []byte(buildReportCSV(full, groups)), 0o644); err != nil {
		return err
	}
	return nil
}

// MarshalReportJSON сериализует полные результаты как report.json Python:
// json.dumps([s.to_json() ...], ensure_ascii=False, indent=1), без перевода
// строки в конце. Поля и числа берутся из Score.MarshalJSON, затем
// выравниваются json.Indent (он сохраняет лексемы чисел вроде 1.0).
func MarshalReportJSON(full []eval.Score) ([]byte, error) {
	if len(full) == 0 {
		return []byte("[]"), nil
	}
	var oneLine []byte
	oneLine = append(oneLine, '[')
	for i, sc := range full {
		if i > 0 {
			oneLine = append(oneLine, ',', ' ')
		}
		data, err := sc.MarshalJSON()
		if err != nil {
			return nil, err
		}
		oneLine = append(oneLine, data...)
	}
	oneLine = append(oneLine, ']')
	var buf bytes.Buffer
	if err := json.Indent(&buf, oneLine, "", " "); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// sliceTop повторяет срез Python good[:top], включая top=0 и отрицательный.
func sliceTop(scores []eval.Score, top int) []eval.Score {
	if top >= 0 {
		if top > len(scores) {
			top = len(scores)
		}
		return scores[:top]
	}
	idx := len(scores) + top
	if idx < 0 {
		idx = 0
	}
	return scores[:idx]
}

func formatPercent(v float64) string {
	return strconv.FormatFloat(v*100, 'f', 0, 64) + "%"
}

func formatFixed(v float64, digits int) string {
	return strconv.FormatFloat(v, 'f', digits, 64)
}

func buildReportCSV(full []eval.Score, groups []string) string {
	header := []string{"args", "coverage", "ok", "total", "services", "stability", "median_ms"}
	for _, g := range groups {
		header = append(header, "cov_"+g)
	}
	header = append(header, "top_failures")
	rows := [][]string{header}
	for _, sc := range full {
		median := ""
		if sc.MedianMs != nil && *sc.MedianMs != 0 {
			median = formatFixed(*sc.MedianMs, 0)
		}
		row := []string{
			strategy.Fmt(sc.Strategy),
			formatFixed(sc.Coverage(), 3),
			strconv.Itoa(sc.OK),
			strconv.Itoa(sc.Total),
			strconv.Itoa(sc.MajorityServices()),
			formatFixed(sc.Stability, 3),
			median,
		}
		for _, g := range groups {
			row = append(row, formatFixed(sc.GroupCov(g), 3))
		}
		reasons := append([]eval.ReasonCount(nil), sc.Reasons...)
		sort.SliceStable(reasons, func(i, j int) bool {
			return reasons[i].Count > reasons[j].Count
		})
		if len(reasons) > 3 {
			reasons = reasons[:3]
		}
		fails := make([]string, 0, len(reasons))
		for _, r := range reasons {
			fails = append(fails, r.Reason+"="+strconv.Itoa(r.Count))
		}
		row = append(row, strings.Join(fails, "; "))
		rows = append(rows, row)
	}
	var b strings.Builder
	for _, row := range rows {
		for i, field := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(csvField(field))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func csvField(s string) string {
	if strings.ContainsAny(s, ",\"\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// VerifyRow — одна строка verify.txt: вариант стратегии и результат группы
// после повторной проверки по всем URL (шаг 4 Python).
type VerifyRow struct {
	Strategy strategy.Strategy
	Group    string
	OK       int
	Total    int
}

// WriteVerify записывает verify.txt (dpi_tuner.cmd_search, шаг 4).
// Строки идут в переданном порядке; пустой список даёт пустой файл.
func WriteVerify(out string, rows []VerifyRow) error {
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		verdict := "меньшинство"
		if row.Total > 0 && row.OK*2 > row.Total {
			verdict = "работает"
		}
		lines = append(lines, fmt.Sprintf("%s\t%s\t%d/%d\t%s",
			strategy.Fmt(row.Strategy), row.Group, row.OK, row.Total, verdict))
	}
	text := strings.Join(lines, "\n")
	if len(lines) > 0 {
		text += "\n"
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "verify.txt"), []byte(text), 0o644)
}
