# Журнал миграции на Go

Формат записей — по `AGENTS_MIGRATION.md`, раздел 7.

### 2026-12-15 — этап 0 — расположение Go-проекта

- Что обнаружено: в репозитории уже есть пустой каталог `search-dpi-go/`; план
  описывает структуру в корне репозитория с `legacy/` для Python.
- Где в Python: не относится к коду.
- Что сделано в Go: владелец выбрал отдельный Go-проект в `search-dpi-go/`.
  Туда помещены `go.mod`, `testdata/`, `legacy/dump_golden.py`, `docs/`;
  Python-исходники остаются в корне. CI вынесен в корневой
  `.github/workflows/go.yml` (GitHub читает workflows только из корня).
- Отличие от Python: нет.
- Нужно проверить владельцу: при желании можно позже перенести Python в
  `search-dpi-go/legacy/`, но сейчас ссылка на эталон идёт из корня.

### 2026-12-15 — этап 0.1 — go.mod и версия Go

- Что обнаружено: Go на машине не был установлен; установлен официальный Go
  1.27.5 (winget). В `go.mod` зафиксировано `go 1.24` — консервативная
  минимальная версия с запасом для `gomobile`/NDK; локально проверено на 1.27.5.
- Где в Python: не относится к коду.
- Что сделано в Go: `search-dpi-go/go.mod`, module path
  `github.com/Bogdoing/search-dpi/search-dpi-go`. На пустом проекте
  `go vet ./...` и `go test ./...` завершаются успешно (предупреждение «matched
  no packages»).
- Отличие от Python: нет.
- Нужно проверить владельцу: подтвердить `go 1.24` и module path; при сборке
  AAR проверить совместимость с установленной версией `gomobile`.

### 2026-12-15 — этап 0.2 — эталон Python

- Что обнаружено: Python-файлы в рабочем дереве не изменены относительно
  `7491095`.
- Где в Python: `dpi_tuner.py`, `strategy_lang.py`, тесты.
- Что сделано в Go: создан тег `python-final-reference` на коммите `7491095`;
  Python оставлен в корне до этапа 13.4 (ADR-9). `legacy/` пока содержит только
  генератор golden.
- Отличие от Python: нет.
- Нужно проверить владельцу: тег локален, при необходимости запушить его в
  origin.

### 2026-12-15 — этап 0.3 — golden-генератор

- Что обнаружено: детерминированные функции Python дают JSON-снимки; RNG и
  `neighbors`/`mutate` не совместимы с Go по последовательности (ADR-6).
- Где в Python: `dpi_tuner.py`, `strategy_lang.py`, тестовые `LINES` из
  `test_strategy_lang.py`.
- Что сделано в Go: `search-dpi-go/legacy/dump_golden.py` пишет четыре файла в
  `search-dpi-go/testdata/golden/`: `strategy.json` (разбор, fmt, clean, repair,
  why_invalid, add_timeout, группы, Pos, pre-config, load_corpus на замороженных
  входах), `gen.json` (base_options/chains/presets с md5sig и без, normalize,
  mutate_option, mutations, константы), `eval.json` (aggregate, Score.key,
  to_json, majority/group_cov), `operators.json` (simplify_candidates, ladders,
  neighbors как отсортированное множество без RNG). Для `base_options`/`presets`
  сохранены и сырые слитные формы Python, и нормализованные через `clean`
  (из-за ADR-1).
- Отличие от Python: golden для `neighbors` фиксирует отсортированное множество
  кандидатов, а не случайный порядок; для случайных операторов golden пока нет
  (будут property-тесты на этапе 2).
- Нужно проверить владельцу: при изменении Python-эталона перегенерировать
  golden и явно описать расхождение в журнале.

### 2026-12-15 — этап 0.4 — заморозка входных данных

- Что обнаружено: корневой `urls/z.txt` игнорируется git (личный список);
  отслеживаются `discord.txt`, `googlevideo.txt`, `youtube.txt`.
- Где в Python: входные данные CLI/тестов.
- Что сделано в Go: заморожены копии в
  `search-dpi-go/testdata/inputs/`: `byebyedpi-config.txt`, `pre-config.txt`,
  `urls/{discord,googlevideo,youtube}.txt`. `urls/z.txt` намеренно не копировался.
- Отличие от Python: нет.
- Нужно проверить владельцу: если личные списки нужны для тестов, добавить их
  отдельно, не коммитя в публичный репозиторий.

### 2026-12-15 — этап 0.5 — CI

- Что обнаружено: GitHub Actions должен запускать Go-проверки на Linux и Windows
  из подкаталога `search-dpi-go/`.
- Где в Python: не относится к коду.
- Что сделано в Go: `.github/workflows/go.yml` (checkout, setup-go по go.mod,
  проверка gofmt, go vet, go test; ubuntu-latest и windows-latest).
- Отличие от Python: нет.
- Нужно проверить владельцу: выполнить push, чтобы убедиться, что workflow
  зелёный на GitHub; локально на Windows проверены gofmt/vet/test (Go 1.27.5) и
  Python-тесты `python -m unittest -v` (95 тестов, 5 skipped).

### 2026-12-15 — этап 0.6 — ADR

- Что обнаружено: решения ADR-1…9 из плана требуют подтверждения владельца.
- Где в Python: перекрёстные места (`clean`, `read_strategies`, `is_valid`,
  `why_invalid`, порядок словарей, `random`, CLI).
- Что сделано в Go: владелец принял весь набор ADR-1…9; созданы
  `search-dpi-go/docs/adr/ADR-001` … `ADR-009`.
- Отличие от Python: согласно ADR-1 метрика простоты в Go считается по
  раздельной модели; согласно ADR-6 последовательности RNG не совпадают с Python.
- Нужно проверить владельцу: нет, решения зафиксированы.
