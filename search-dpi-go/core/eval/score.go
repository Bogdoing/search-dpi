package eval

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/check"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
)

// Result — одна строка проверки цели (Target + CheckResult), как пара
// (t, r) в dpi_tuner.aggregate.
type Result struct {
	Target Target
	Check  check.CheckResult
}

// GroupResult — счётчик ok/total одной группы. Порядок среза ByGroup — порядок
// первого появления группы в результатах (как dict Python).
type GroupResult struct {
	Group string
	OK    int
	Total int
}

// ByGroup — упорядоченная таблица групп.
type ByGroup []GroupResult

func (b ByGroup) get(group string) (ok, total int) {
	for _, g := range b {
		if g.Group == group {
			return g.OK, g.Total
		}
	}
	return 0, 0
}

// ReasonCount — счётчик причины отказа вида "reason@stage".
type ReasonCount struct {
	Reason string
	Count  int
}

// Score — результат оценки стратегии (dpi_tuner.Score).
type Score struct {
	Strategy  strategy.Strategy
	Stage     string
	OK        int
	Total     int
	ByGroup   ByGroup
	MedianMs  *float64
	Stability float64
	Reasons   []ReasonCount
	Error     string
}

// Coverage — доля успешных проверок; 0 при пустом total.
func (s Score) Coverage() float64 {
	if s.Total == 0 {
		return 0
	}
	return float64(s.OK) / float64(s.Total)
}

// MajorityServices — сколько групп проходят строгим большинством своих URL
// (ok*2 > total). Ровно половина не считается.
func (s Score) MajorityServices() int {
	n := 0
	for _, g := range s.ByGroup {
		if g.Total > 0 && g.OK*2 > g.Total {
			n++
		}
	}
	return n
}

// IsMajority сообщает, проходит ли группа строгим большинством.
func (s Score) IsMajority(group string) bool {
	ok, total := s.ByGroup.get(group)
	return total > 0 && ok*2 > total
}

// GroupCov — покрытие группы (ok/total), 0 для отсутствующей группы.
func (s Score) GroupCov(group string) float64 {
	ok, total := s.ByGroup.get(group)
	if total == 0 {
		return 0
	}
	return float64(ok) / float64(total)
}

// Key — ключ ранжирования «меньше = лучше» (dpi_tuner.Score.key): число
// сервисов с большинством (больше лучше), покрытие и стабильность с
// округлением до 6 знаков (больше лучше), число параметров (меньше лучше),
// медианная задержка (+Inf при отсутствии). Сравнивается функцией Compare, а
// не преобразованием в одно число.
type Key struct {
	MajorityServices int
	Coverage         float64 // round(coverage, 6)
	Stability        float64 // round(stability, 6)
	Options          int
	MedianMs         float64 // +Inf, если медианы нет
}

// Key вычисляет ключ ранжирования.
func (s Score) Key() Key {
	m := math.Inf(1)
	if s.MedianMs != nil {
		m = *s.MedianMs
	}
	return Key{
		MajorityServices: s.MajorityServices(),
		Coverage:         roundTo(s.Coverage(), 6),
		Stability:        roundTo(s.Stability, 6),
		Options:          len(s.Strategy.Options),
		MedianMs:         m,
	}
}

// Compare сравнивает ключи: -1 если k лучше (меньше), 0 при равенстве, 1 если
// хуже.
func (k Key) Compare(other Key) int {
	if k.MajorityServices != other.MajorityServices {
		if k.MajorityServices > other.MajorityServices {
			return -1
		}
		return 1
	}
	if k.Coverage != other.Coverage {
		if k.Coverage > other.Coverage {
			return -1
		}
		return 1
	}
	if k.Stability != other.Stability {
		if k.Stability > other.Stability {
			return -1
		}
		return 1
	}
	if k.Options != other.Options {
		if k.Options < other.Options {
			return -1
		}
		return 1
	}
	if k.MedianMs != other.MedianMs {
		if k.MedianMs < other.MedianMs {
			return -1
		}
		return 1
	}
	return 0
}

// Less сообщает, лучше ли k, чем other.
func (k Key) Less(other Key) bool {
	return k.Compare(other) < 0
}

// Values возвращает представление ключа как кортежа Python
// (-majority, -coverage, -stability, len, median|"inf"). Нужно для сверки с
// golden и сериализации; сравнение идёт через Compare/Less.
func (k Key) Values() []any {
	var median any = k.MedianMs
	if math.IsInf(k.MedianMs, 1) {
		median = "inf"
	}
	return []any{
		-k.MajorityServices,
		-k.Coverage,
		-k.Stability,
		k.Options,
		median,
	}
}

// Aggregate повторяет dpi_tuner.aggregate: порядок by_group и reasons —
// первого появления; медиана по успешным проверкам; стабильность — доля
// целей с хотя бы одним успехом, где все повторы успешны.
func Aggregate(strat strategy.Strategy, stage string, results []Result) Score {
	byGroup := ByGroup{}
	groupIndex := map[string]int{}
	type targetState struct {
		oks []bool
	}
	perTarget := []targetState{}
	targetIndex := map[Target]int{}

	lat := make([]float64, 0, len(results))
	reasons := []ReasonCount{}
	reasonIndex := map[string]int{}
	for _, row := range results {
		t, r := row.Target, row.Check
		gi, ok := groupIndex[t.Group]
		if !ok {
			gi = len(byGroup)
			groupIndex[t.Group] = gi
			byGroup = append(byGroup, GroupResult{Group: t.Group})
		}
		byGroup[gi].Total++
		ti, ok := targetIndex[t]
		if !ok {
			ti = len(perTarget)
			targetIndex[t] = ti
			perTarget = append(perTarget, targetState{})
		}
		perTarget[ti].oks = append(perTarget[ti].oks, r.OK)
		if r.OK {
			byGroup[gi].OK++
			lat = append(lat, r.Ms)
		} else {
			key := r.Reason + "@" + r.Stage
			ri, exist := reasonIndex[key]
			if !exist {
				ri = len(reasons)
				reasonIndex[key] = ri
				reasons = append(reasons, ReasonCount{Reason: key})
			}
			reasons[ri].Count++
		}
	}
	okCount, total := 0, 0
	for _, g := range byGroup {
		okCount += g.OK
		total += g.Total
	}
	working := 0
	stable := 0
	for _, ts := range perTarget {
		anyOK := false
		allOK := true
		for _, ok := range ts.oks {
			if ok {
				anyOK = true
			} else {
				allOK = false
			}
		}
		if anyOK {
			working++
			if allOK {
				stable++
			}
		}
	}
	stability := 0.0
	if working > 0 {
		stability = float64(stable) / float64(working)
	}
	var median *float64
	if len(lat) > 0 {
		sort.Float64s(lat)
		var m float64
		n := len(lat)
		if n%2 == 1 {
			m = lat[n/2]
		} else {
			m = (lat[n/2-1] + lat[n/2]) / 2
		}
		median = &m
	}
	return Score{
		Strategy:  strat,
		Stage:     stage,
		OK:        okCount,
		Total:     total,
		ByGroup:   byGroup,
		MedianMs:  median,
		Stability: stability,
		Reasons:   reasons,
	}
}

// roundTo повторяет round(x, digits) Python для конечных чисел: десятичное
// округление half-even. Для полей покрытия/стабильности (0..1) достаточно
// strconv.FormatFloat.
func roundTo(v float64, digits int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	s := strconv.FormatFloat(v, 'f', digits, 64)
	r, err := strconv.ParseFloat(s, 64)
	if err != nil {
		p := math.Pow10(digits)
		return math.RoundToEven(v*p) / p
	}
	return r
}

// RoundTo экспортирует округление для search (round(..., 6) в Frontier и
// round(..., 4) при сериализации).
func RoundTo(v float64, digits int) float64 { return roundTo(v, digits) }

func marshalString(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

// MarshalJSON сериализует Score в схему dpi_tuner.Score.to_json:
// args,options,stage,ok,total,coverage,by_group,majority_services,median_ms,
// stability,reasons,error. coverage/stability округляются до 4 знаков;
// by_group и reasons — объекты в порядке срезов. Форматирование повторяет
// json.dumps(..., ensure_ascii=False) Python: пробелы после ',' и ':', а
// float выводятся как в Python (целые значения с «.0»), чтобы results.jsonl
// Go и Python совпадали побайтно (кроме перевода строки на Windows).
func (s Score) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	writeField := func(name string, value string) {
		if !first {
			b.WriteString(", ")
		}
		first = false
		b.Write(marshalString(name))
		b.WriteString(": ")
		b.WriteString(value)
	}
	writeField("args", string(marshalString(strategy.Fmt(s.Strategy))))

	var ob bytes.Buffer
	ob.WriteByte('[')
	for i, o := range s.Strategy.Options {
		if i > 0 {
			ob.WriteString(", ")
		}
		ob.WriteByte('[')
		for j, tok := range o.Tokens() {
			if j > 0 {
				ob.WriteString(", ")
			}
			ob.Write(marshalString(tok))
		}
		ob.WriteByte(']')
	}
	ob.WriteByte(']')
	writeField("options", ob.String())
	writeField("stage", string(marshalString(s.Stage)))
	writeField("ok", strconv.Itoa(s.OK))
	writeField("total", strconv.Itoa(s.Total))
	writeField("coverage", formatPyFloat(roundTo(s.Coverage(), 4)))

	var gb bytes.Buffer
	gb.WriteByte('{')
	for i, g := range s.ByGroup {
		if i > 0 {
			gb.WriteString(", ")
		}
		gb.Write(marshalString(g.Group))
		gb.WriteString(": [")
		gb.WriteString(strconv.Itoa(g.OK))
		gb.WriteString(", ")
		gb.WriteString(strconv.Itoa(g.Total))
		gb.WriteByte(']')
	}
	gb.WriteByte('}')
	writeField("by_group", gb.String())
	writeField("majority_services", strconv.Itoa(s.MajorityServices()))
	if s.MedianMs == nil {
		writeField("median_ms", "null")
	} else {
		writeField("median_ms", formatPyFloat(*s.MedianMs))
	}
	writeField("stability", formatPyFloat(roundTo(s.Stability, 4)))

	var rb bytes.Buffer
	rb.WriteByte('{')
	for i, r := range s.Reasons {
		if i > 0 {
			rb.WriteString(", ")
		}
		rb.Write(marshalString(r.Reason))
		rb.WriteString(": ")
		rb.WriteString(strconv.Itoa(r.Count))
	}
	rb.WriteByte('}')
	writeField("reasons", rb.String())
	if s.Error == "" {
		writeField("error", "null")
	} else {
		writeField("error", string(marshalString(s.Error)))
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// formatPyFloat повторяет repr(float) Python для значений, встречающихся в
// Score (округлённые coverage/stability и миллисекунды): фиксированная запись
// без экспоненты, целые значения с «.0». NaN/Inf — имена Python.
func formatPyFloat(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Infinity"
	case math.IsInf(v, -1):
		return "-Infinity"
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// UnmarshalJSON читает схему to_json (включая старые results.jsonl Python с
// краткими/слитными параметрами в options). Порядок by_group и reasons
// сохраняется; options разбираются ParseTokens без Clean (см. ниже).
func (s *Score) UnmarshalJSON(data []byte) error {
	var wire struct {
		Options   [][]string      `json:"options"`
		Stage     string          `json:"stage"`
		OK        int             `json:"ok"`
		Total     int             `json:"total"`
		ByGroup   json.RawMessage `json:"by_group"`
		MedianMs  *float64        `json:"median_ms"`
		Stability float64         `json:"stability"`
		Reasons   json.RawMessage `json:"reasons"`
		Error     *string         `json:"error"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	byGroup, err := decodeByGroup(wire.ByGroup)
	if err != nil {
		return err
	}
	reasons, err := decodeReasons(wire.Reasons)
	if err != nil {
		return err
	}
	strat, err := strategyFromJSONOptions(wire.Options)
	if err != nil {
		return err
	}
	errText := ""
	if wire.Error != nil {
		errText = *wire.Error
	}
	*s = Score{
		Strategy:  strat,
		Stage:     wire.Stage,
		OK:        wire.OK,
		Total:     wire.Total,
		ByGroup:   byGroup,
		MedianMs:  wire.MedianMs,
		Stability: wire.Stability,
		Reasons:   reasons,
		Error:     errText,
	}
	return nil
}

// strategyFromJSONOptions восстанавливает стратегию из options results.jsonl.
// Хранимые строки могут быть токенами одного параметра: для --pre-config
// каждая строка — отдельный токен (-d1, -a1), и такое должно пережить
// --resume без изменений. Поэтому Go-модель сохраняет каждый токен как
// Option; слитные записи Python (например ["--fake","-1","--ttl","8"])
// разбираются ParseTokens на отдельные Option (ADR-1). Clean здесь не
// применяется (в отличие от примечания к плану 7.3): он превратил бы -a в
// --udp-fake и разделил слитные формы, из-за чего ключ стратегии перестал
// бы совпадать с сохранённым; Python from_json тоже ничего не чистит.
func strategyFromJSONOptions(options [][]string) (strategy.Strategy, error) {
	if len(options) == 0 {
		return strategy.Strategy{}, nil
	}
	out := make([]strategy.Option, 0, len(options))
	for _, row := range options {
		if len(row) == 0 {
			continue
		}
		if len(row) == 1 {
			out = append(out, strategy.Option{Name: row[0]})
			continue
		}
		parsed, err := strategy.ParseTokens(row)
		if err != nil {
			// Неизвестный параметр в старой записи: сохраняем как есть,
			// чтобы ключ стратегии не потерялся.
			out = append(out, strategy.Option{Name: row[0], Args: append([]string(nil), row[1:]...)})
			continue
		}
		out = append(out, parsed.Options...)
	}
	return strategy.Strategy{Options: out}, nil
}

func decodeByGroup(raw json.RawMessage) (ByGroup, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, errors.New("eval: by_group не объект")
	}
	out := ByGroup{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("eval: ключ by_group не строка")
		}
		var pair []int
		if err := dec.Decode(&pair); err != nil {
			return nil, err
		}
		if len(pair) < 2 {
			return nil, fmt.Errorf("eval: by_group[%q] не пара [ok,total]", key)
		}
		out = append(out, GroupResult{Group: key, OK: pair[0], Total: pair[1]})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeReasons(raw json.RawMessage) ([]ReasonCount, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, errors.New("eval: reasons не объект")
	}
	out := []ReasonCount{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("eval: ключ reasons не строка")
		}
		var count int
		if err := dec.Decode(&count); err != nil {
			return nil, err
		}
		out = append(out, ReasonCount{Reason: key, Count: count})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return out, nil
}

// ParseScore разбирает один JSON-объект Score (строка results.jsonl).
func ParseScore(data []byte) (Score, error) {
	var sc Score
	if err := json.Unmarshal(data, &sc); err != nil {
		return Score{}, err
	}
	return sc, nil
}

// LoadJSONL читает results.jsonl в порядке файла, заменяя повторы одного
// ключа Strategy.Key() на месте первого появления (как dict Python).
// Отсутствующий файл — пустой результат без ошибки.
func LoadJSONL(path string) ([]Score, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Score{}, nil
		}
		return nil, err
	}
	defer f.Close()

	out := []Score{}
	index := map[string]int{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		sc, err := ParseScore([]byte(line))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		key := sc.Strategy.Key()
		if i, ok := index[key]; ok {
			out[i] = sc
		} else {
			index[key] = len(out)
			out = append(out, sc)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func appendScoreJSONL(path string, sc Score) error {
	data, err := sc.MarshalJSON()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(data, '\n'))
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}
