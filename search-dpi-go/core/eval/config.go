// Package eval оценивает стратегии ByeDPI: агрегирует результаты проверок,
// ранжирует их по ключу Score и запускает настоящие экземпляры ciadpi.
package eval

import (
	"strconv"
	"time"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/gen"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/strategy"
	"github.com/Bogdoing/search-dpi/search-dpi-go/core/targets"
)

// Значения по умолчанию из dpi_tuner.Config (Python-эталон).
const (
	DefaultCiadpi          = "./ciadpi"
	DefaultWorkers         = 3
	DefaultSiteConcurrency = 5
	DefaultRepeats         = 2
	DefaultTimeout         = 6.0 // секунд
	DefaultBodyLimit       = 32768
	DefaultScreenN         = 6
	DefaultScreenMin       = 1
	DefaultTopK            = 6
	DefaultRefineTop       = 2
	DefaultRounds          = 3
	DefaultMaxCandidates   = 400
	DefaultPortBase        = 21080
	DefaultTop             = 15
)

// Config — параметры оценки и поиска (dpi_tuner.Config).
type Config struct {
	Ciadpi          string
	Workers         int
	SiteConcurrency int
	Repeats         int
	Timeout         float64 // секунд, как в Python
	BodyLimit       int
	ScreenN         int
	ScreenMin       int
	TopK            int
	RefineTop       int
	Rounds          int
	MaxCandidates   int
	PortBase        int
	Top             int

	// DynamicPorts включает выбор свободных эфемерных портов (Android).
	// На ПК false: фиксированный диапазон PortBase..PortBase+Workers-1.
	DynamicPorts bool
	// Caps — что умеет конкретный бинарник ciadpi. Генератор не предлагает
	// недоступные ключи, чтобы они не тратили бюджет (этап 5.7).
	Caps gen.Caps
	// TimeBudget ограничивает поиск по времени (ADR-8); 0 — без ограничения.
	TimeBudget time.Duration
	// Explicit означает, что все поля уже заполнены вызывающим (CLI), и
	// Normalized не должен подменять нулевые/отрицательные значения
	// умолчаниями. Нужно, чтобы сохранять осознанные значения флагов, как
	// Python Config (например, max_candidates=0).
	Explicit bool
}

// DefaultConfig возвращает конфигурацию со значениями по умолчанию из Python.
func DefaultConfig() Config {
	return Config{
		Ciadpi:          DefaultCiadpi,
		Workers:         DefaultWorkers,
		SiteConcurrency: DefaultSiteConcurrency,
		Repeats:         DefaultRepeats,
		Timeout:         DefaultTimeout,
		BodyLimit:       DefaultBodyLimit,
		ScreenN:         DefaultScreenN,
		ScreenMin:       DefaultScreenMin,
		TopK:            DefaultTopK,
		RefineTop:       DefaultRefineTop,
		Rounds:          DefaultRounds,
		MaxCandidates:   DefaultMaxCandidates,
		PortBase:        DefaultPortBase,
		Top:             DefaultTop,
	}
}

// Normalized подставляет значения по умолчанию в нулевые/отрицательные поля.
// Нужна, чтобы Config{Ciadpi: "..."} в тестах и вызовах вёл себя как Python
// Config с умолчаниями dataclass.
func (c Config) Normalized() Config {
	if c.Explicit {
		return c
	}
	if c.Ciadpi == "" {
		c.Ciadpi = DefaultCiadpi
	}
	if c.Workers <= 0 {
		c.Workers = DefaultWorkers
	}
	if c.SiteConcurrency <= 0 {
		c.SiteConcurrency = DefaultSiteConcurrency
	}
	if c.Repeats <= 0 {
		c.Repeats = DefaultRepeats
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultTimeout
	}
	if c.BodyLimit <= 0 {
		c.BodyLimit = DefaultBodyLimit
	}
	if c.ScreenN <= 0 {
		c.ScreenN = DefaultScreenN
	}
	if c.ScreenMin <= 0 {
		c.ScreenMin = DefaultScreenMin
	}
	if c.TopK <= 0 {
		c.TopK = DefaultTopK
	}
	if c.RefineTop <= 0 {
		c.RefineTop = DefaultRefineTop
	}
	if c.Rounds <= 0 {
		c.Rounds = DefaultRounds
	}
	if c.MaxCandidates <= 0 {
		c.MaxCandidates = DefaultMaxCandidates
	}
	if c.PortBase <= 0 {
		c.PortBase = DefaultPortBase
	}
	if c.Top <= 0 {
		c.Top = DefaultTop
	}
	if c.TimeBudget < 0 {
		c.TimeBudget = 0
	}
	return c
}

// Target — псевдоним targets.Target: цель проверки и оценки. Определение
// живёт в core/targets, чтобы пакет целей не зависел от eval.
type Target = targets.Target

func normalizeTarget(t Target) Target {
	if t.Port <= 0 {
		t.Port = 443
	}
	return t
}

func timeoutDuration(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

func localAddr(port int) string {
	return "127.0.0.1:" + strconv.Itoa(port)
}

// EventKind — вид структурного события прогресса.
type EventKind string

const (
	// EventStage — начало этапа поиска (Stage/Line — текст этапа).
	EventStage EventKind = "stage"
	// EventProgress — записанная оценка кандидата ([done/total] ...).
	EventProgress EventKind = "progress"
	// EventBest — изменилась лучшая найденная стратегия (Best).
	EventBest EventKind = "best"
)

// ProgressEvent — структурное событие для CLI и мобильного UI вместо print.
// Line — готовая строка в старом формате вывода; остальные поля даны
// отдельно, чтобы телефон мог показать прогресс без разбора текста.
type ProgressEvent struct {
	Kind   EventKind
	Stage  string
	Done   int
	Total  int
	Note   string
	Line   string
	Score  *Score
	Best   *Score
	Result strategy.Strategy
}

// ProgressSink принимает события прогресса. Реализации должны быть
// потокобезопасны, если вызываются из нескольких горутин; RealEvaluator
// вызывает Emit под своим мьютексом.
type ProgressSink interface {
	Emit(event ProgressEvent)
}

// ProgressFunc адаптирует функцию к ProgressSink. nil допустим.
type ProgressFunc func(ProgressEvent)

// Emit вызывает f, если она задана.
func (f ProgressFunc) Emit(event ProgressEvent) {
	if f != nil {
		f(event)
	}
}

func emit(sink ProgressSink, event ProgressEvent) {
	if sink != nil {
		sink.Emit(event)
	}
}
