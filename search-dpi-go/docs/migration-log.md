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

### 2026-12-15 — этап 1.1 — типы модели стратегии

- Что обнаружено: в Python две модели `Option` (слитная в `dpi_tuner` и раздельная в `strategy_lang`); по ADR-1 в Go одна раздельная модель.
- Где в Python: `dpi_tuner.py` (комментарии `Option`/`Strategy`), `strategy_lang.py` (`Option`, `Pos`, `Group`).
- Что сделано в Go: `core/strategy/option.go` — `Option{Name, Args}`, `Strategy{Options, Raw}`, `Pos` (`parse.go`), `Group`; методы `Tokens`, `Equal`, `Key`, `Kind`, `Clone`, `Flatten`, `New`, `FromOptions`.
- Отличие от Python: нет по смыслу; `Raw` добавлен согласно ADR-2.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.2 — таблица ключей ciadpi

- Что обнаружено: `_SPECS` в `strategy_lang` хранит короткое/каноническое имя, наличие аргумента и роль; `--timeout` — алиас `-T`.
- Где в Python: `strategy_lang.py:_SPECS`, `SHORT`, `LONG`, `_BY_CANON`.
- Что сделано в Go: `parse.go` — `Specs` срезом, `shortSpecs`/`longSpecs`/`byCanon` и `--timeout`; роли `pos`/`mod`/`udp`/`auto`/`scope`.
- Отличие от Python: нет.
- Нужно проверить владельцу: набор ключей сверять с актуальным `ciadpi --help` при изменениях (сейчас перенос как есть).

### 2026-12-15 — этап 1.3 — разбор стратегий и shlex

- Что обнаружено: `parse_tokens` понимает `-s3:5+sm`, `-f-200`, `-At,r,s`, `--auto=torst`, кластеры `-SY`; `parse` использует `shlex.split(posix=True)`. Своя реализация `shlex` нужна из-за кавычек и экранирования.
- Где в Python: `strategy_lang.py:parse_tokens`, `parse`.
- Что сделано в Go: `parse.go` — `ParseTokens`, `Parse`, `ShlexSplit`, `PyRepr`, обработка `--key=value`, кластеров, ошибок с теми же текстами; отдельно исправлены `No escaped character` для висящего `\` и сохранение `\`+символ в двойных кавычках.
- Отличие от Python: нет (таблица `ShlexSplit` сверена с Python на кавычках, переводах строки и экранировании); `Parse` возвращает `*ParseError` теми же сообщениями.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.4 — печать и описание

- Что обнаружено: `fmt_short` печатает короткими ключами (`-n`/`-l`/`-e` с пробелом), `fmt_long` экранирует как `shlex.quote`, `flatten` разворачивает токены, `describe` выводит группы по-русски.
- Где в Python: `strategy_lang.py:flatten`, `fmt_long`, `fmt_short`, `describe`.
- Что сделано в Go: `parse.go`/`strategy.go` — `FmtShort`, `FmtLong`, `Fmt`, `Flatten`, `ShlexQuote`, `Describe`; golden `strategy.json` сверяет `fmt`/`fmt_short`/`fmt_long`/`describe`.
- Отличие от Python: `FmtShort` возвращает ошибку на неизвестный параметр/число аргументов вместо исключения; для корректных стратегий вывод совпадает.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.5 — позиция `Pos`

- Что обнаружено: формы позиции в `dpi_tuner.POS_RE` и `strategy_lang._POS` различаются записью, но смысл один (offset, repeats/skip, flags).
- Где в Python: `dpi_tuner.py:POS_RE/parse_pos`, `strategy_lang.py:Pos`.
- Что сделано в Go: `ParsePos` (форма `dpi_tuner`), `ParseFullPos`, `Pos.String`; golden `pos` сверяет обе формы, `strategy.json` — валидность.
- Отличие от Python: нет.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.6 — группы `--auto`

- Что обнаружено: `split_groups`/`join_groups` должны сохранять ведущий `--auto` как группу с триггером, не создавая пустую; `Group.Trigger` — указатель, nil для группы по умолчанию.
- Где в Python: `strategy_lang.py:split_groups`, `join_groups`.
- Что сделано в Go: `strategy.go` — `SplitGroups`, `JoinGroups`; golden `groups`/`joined`, тесты `TestLeadingAuto`, `TestGroupsRoundTrip`.
- Отличие от Python: нет.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.7 — нормализация

- Что обнаружено: `clean` разбирает слитные параметры, убирает `--udp-fake` и пустые группы и возвращает `None`, если нечего оставить; `repair` удаляет модификаторы fake без `--fake`; `add_timeout` добавляет `-T` только при триггере `t` и отсутствии `-T`.
- Где в Python: `strategy_lang.py:clean`, `strip_udp`, `with_udp_fake`, `repair`, `add_timeout`, `_has_t`.
- Что сделано в Go: `strategy.go` — `Clean` (`*Strategy`, nil при пустом/ошибке), `StripUDP`, `WithUDPFake`, `Repair` (nil при пустом), `AddTimeout` (clone, сохраняет `Raw` без изменений).
- Отличие от Python: `Clean`/`Repair` возвращают `*Strategy` вместо `None`, поведение совпадает; `AddTimeout` при отсутствии изменений возвращает копию с сохранённым `Raw`.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.8 — валидаторы

- Что обнаружено: строгий `is_valid` проверяет группы `--auto`, дубли, число fake/tlsrec, зависимость fake-модификаторов, возрастание позиций по суффиксам и `MAX_OPTS=16`; мягкий `why_invalid` проверяет только синтаксис с `MAX_OPTS=48` и `MAX_GROUPS=6` и даёт тексты причин.
- Где в Python: `dpi_tuner.py:is_valid/auto_groups/kind/parse_pos`, `strategy_lang.py:why_invalid/syntax_ok`.
- Что сделано в Go: `ValidStrict`, `AutoGroups`, `IsAuto`, `WhyInvalid`, `SyntaxOK`, константы `MaxOptsStrict=16`, `MaxOptsWhy=48`, `MaxGroups=6`; golden `validity` и `parse_errors`/`why_invalid`; тесты перенесены.
- Отличие от Python: `IsAuto` принимает `Option` (в Go модель раздельная), смысл прежний; `WhyInvalid` возвращает `""` вместо `None`.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.9 — канонический порядок

- Что обнаружено: `canon` сортирует split по суффиксу и позиции, затем fake, fake-модификаторы, tlsrec, остальные; в Python сортировка по кортежу зависит от слитной модели, в Go — от раздельной (ADR-1).
- Где в Python: `dpi_tuner.py:canon`, `_KIND_ORDER`, `parse_pos`.
- Что сделано в Go: `Canon` со стабильной сортировкой и дедупликацией (`sort.SliceStable`), порядок групп `split/fake/fakemod/tlsrec/other`; golden `canon`/`canon_fmt`; тест `TestCanonPutsFakeModifierRightAfterFake`.
- Отличие от Python: да, по ADR-1 `--fake -1 --ttl 8` — два параметра, поэтому `--ttl` (other) идёт после `tlsrec`; golden по раздельным входам Python совпадает, слитный пример из старого `StrategyTests` адаптирован.
- Нужно проверить владельцу: нет (следствие принятого ADR-1).

### 2026-12-15 — этап 1.10 — ключ стратегии

- Что обнаружено: `Strategy.Key()` должен быть канонической длинной строкой с экранированием, пригодной для словарей и `--resume` (ADR-4).
- Где в Python: `strategy_lang.py:fmt_long` (ключи словарей по `Strategy`-кортежу).
- Что сделано в Go: `Strategy.Key()` = `FmtLong`; тесты `TestKeyUsesCanonicalLongForm` (слитные/раздельные формы, кавычки), `Clone` не разделяет аргументы.
- Отличие от Python: ключ — строка вместо кортежа, согласно ADR-4.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.11 — чтение pre-config и корпуса

- Что обнаружено: `read_strategies` читает `--pre-config` как токены каждой строки без переписывания; `load_corpus` парсит/чистит строки, пропускает комментарии/пустые/дубли, собирает `bad` с номерами строк.
- Где в Python: `dpi_tuner.py:read_strategies`, `strategy_lang.py:load_corpus`.
- Что сделано в Go: `ReadStrategies` (сохраняет `Raw` для запуска — ADR-2), `LoadCorpus` (`BadLine{Line, Why}`), `splitLines`; golden `pre_config`/`corpus` на замороженных входах; тесты `TestReadStrategiesParsesShortSyntax`, `TestLoadCorpusSkipsCommentsDupesAndReportsBad`.
- Отличие от Python: `LoadCorpus` возвращает `BadLine` структурой вместо пар; ключ дедупликации — `FmtLong`, как в Python.
- Нужно проверить владельцу: нет.

### 2026-12-15 — этап 1.12 — тесты и golden

- Что обнаружено: для этапа нужны перенос тестов `ParseTests`, `GroupTests`, `ValidityTests`, `CorpusFileTests`, валидационных частей `StrategyTests`/`AutoLayerTests`, круговой `parse→fmt_short→parse` и `parse→fmt_long→parse` для всех строк корпуса, таблица ошибок; часть `StrategyTests` (`base_options`, `mutate_option`, `presets`, `chains`) и `AutoLayerTests` (`auto_layers`, `run`) зависят от генератора/поиска и проверяется на этапах 2/5.
- Где в Python: `test_strategy_lang.py`, `test_dpi_tuner.py`.
- Что сделано в Go: `core/strategy/strategy_test.go`, `golden_test.go`; генератор golden дополнен `validity`/`shlex_quote` и исправлена запись `corpus.good` как списка параметров (ранее ошибочно плоский список), golden перегенерирован и воспроизводим побайтно; `go test ./core/strategy -run Golden` и все `go test ./...` зелёные, `go vet ./...`, `gofmt -l .` пусто, Python `python -m unittest -v` — 95 тестов, 5 skipped.
- Отличие от Python: golden `strategy.json` расширен; случайные операторы по-прежнему без golden (ADR-6); `corpus.good` хранит полный список параметров.
- Нужно проверить владельцу: при желании — прогнать CI на GitHub после push; следующий этап — 2 (`gen`), включая оставшиеся golden `gen.json`/`operators.json` и тесты генератора.

### 2026-12-16 — этап 2.1–2.2 — константы, `BaseOptions`, `Chains`, `Presets`

- Что обнаружено: генератор `dpi_tuner.py` строит базовые одиночные приёмы, длинные цепочки split/disorder и пресеты из документации; `md5sig_supported()` зависит от платформы, а пресетам с `--auto` нужен `-T 1`, иначе фолбэк не срабатывает.
- Где в Python: `dpi_tuner.py:SPLIT_POS`, `FAKE_POS`, `FAKE_TTL`, `TLSREC_POS`, `CHAIN_POS`, `PRESETS`, `FALLBACK_POOL`, `EXTRA_OPTIONS`, `AUTO_TRIGGERS`, `AUTO_TIMEOUT`, `base_options`, `chains`, `presets`.
- Что сделано в Go: `core/gen/gen.go` — `Caps{MD5Sig}`, экспортированные константы/наборы, `BaseOptions(caps)`, `Chains()`, `Presets(caps)`; `FallbackPool` и `FakeModOptions` хранятся в раздельной модели (ADR-1). Golden `gen.json` сверяет `caps_false`/`caps_true` и 29 цепочек.
- Отличие от Python: `Caps` передаётся снаружи, `runtime.GOOS` в `core/` нет; `--fake -1 --ttl 8` в `FallbackPool` — две `Option`, поэтому в normalized-golden это два параметра.
- Нужно проверить владельцу: нет.

### 2026-12-16 — этап 2.3 — `MutateOption` и `Mutations`

- Что обнаружено: локальная доводка меняет позицию на ±1/±2 и TTL на ±1/±2, не допускает позицию `0`; `mutations` дополнительно добавляет элементы `FALLBACK_POOL`, но у стратегий с `--auto` порядок групп не переставляется.
- Где в Python: `dpi_tuner.py:mutate_option`, `mutations`, `canon`.
- Что сделано в Go: `core/gen/gen.go` — `MutateOption`, `Mutations`, `optionFromTokens`; golden `mutate_option` (все входы) и `mutations` в двух видах: `outputs` — сырой Python, `outputs_normalized` — приведённый к раздельной модели Go.
- Отличие от Python: для слитных fake+ttl Python `canon` оставляет ttl внутри fake, Go после `Clean` ставит `--ttl` после `tlsrec` (ADR-1). Поэтому golden дополнен `outputs_normalized` (`sl.clean` + `d.canon`), Go сверяется с ним; это не молчаливое расхождение, а следствие ADR-1. Ещё одно следствие: `FallbackPool` в Go — это `[]Strategy`, и `Mutations` пропускает кандидата, если в стратегии уже есть **все** его параметры (`containsAllOptions`), тогда как Python проверял слитную опцию целиком; на входах без fake+ttl поведение совпадает, на уже содержащих fake и ttl Go не добавляет дубль.
- Нужно проверить владельцу: нет.

### 2026-12-16 — этап 2.4–2.6 — операторы корпуса, `Caps` и RNG

- Что обнаружено: операторы `strategy_lang` работают на изменяемых группах, учатся на корпусе и используют `random.Random`; глобального состояния нет, но Python-последовательности RNG в Go не воспроизводятся.
- Где в Python: `strategy_lang.py:Vocab`, `mutate`, `crossover`, `random_strategy`, `random_group`, `ladders`, `simplify_candidates`, `neighbors`, `jitter_pos`, `_insert_sorted`, все `_op_*`, `DEFAULT_POS/MODS/TRIGGERS`, `FLAGSETS`.
- Что сделано в Go: `core/gen/operators.go` — `Counter`, `Vocab`, `NewVocab`, `JitterPos`, `InsertSorted`, `Mutate`, `Crossover`, `RandomGroup`, `RandomStrategy`, `Ladders`, `SimplifyCandidates`, `Neighbors`; все случайные функции принимают `*rand.Rand`, порядок срезов/`sort.SliceStable` сохранён.
- Отличие от Python: последовательности `math/rand` не совпадают с `random.Random` (ADR-6), поэтому случайные операторы проверяются свойствами, а не golden; `Neighbors` принимает `limit` явно.
- Нужно проверить владельцу: нет.

### 2026-12-16 — этап 2.7 — тесты генератора

- Что обнаружено: детерминированные части генератора и операторов можно сверить с Python побайтно; случайные операторы нужно проверять на свойствах.
- Где в Python: `test_strategy_lang.py:OperatorTests`, `test_dpi_tuner.py:StrategyTests`, `dump_golden.py`.
- Что сделано в Go: `core/gen/golden_test.go` — golden `gen.json` (`BaseOptions`, `Chains`, `Presets`, `mutate_option`, `mutations_normalized`) и `operators.json` (`SimplifyCandidates`, `Ladders` на фиксированных кирпичах, `Neighbors` после стабильной сортировки); `core/gen/operators_test.go` — свойства `Mutate` (валидность, отличие, детерминизм, отсутствие осиротевших модификаторов), `JitterPos` (нет `0` без привязки), `Crossover` (валидность, триггеры), `RandomStrategy`, `Ladders` (уникальность, ≥2 групп, `-T 1`), `SimplifyCandidates`, `Neighbors`, `Chains` (≥10 параметров и `ValidStrict`), `Caps.MD5Sig=false` без `--md5sig`, пресеты с `--auto` всегда с `-T`.
- Отличие от Python: golden `gen.json` получил `mutations.outputs_normalized`; сырой `outputs` оставлен для истории.
- Нужно проверить владельцу: нет.

### 2026-12-21 — этап 3.1–3.2 — `CheckResult` и SOCKS5 с именем хоста

- Что обнаружено: причины отказа — короткие строки (`ok`, `timeout`, `reset`, `eof`, `tls_cert`, `tls_error`, `dns`, `refused`, `bad_http`, `socks`, `short_read`, `oserror`, `aborted`), к ним добавляется этап (`connect`/`socks`/`tls`/`http`/`body`); SOCKS5 CONNECT отправляет домен с `ATYP=3`, ответ разбирается для `ATYP` 1, 3, 4.
- Где в Python: `dpi_tuner.py:CheckResult`, `SocksError`, `PeerClosed`, `BadResponse`, `_recvn`, `socks5_connect`.
- Что сделано в Go: `core/check/check.go` — `CheckResult{OK, Reason, Stage, Ms, Status}`, константы `Reason*`/`Stage*`, `socks5Connect` с `ATYP=3` и разбором ответов 1/3/4; `Status == 0` означает «статус не получен» (в Python `None`).
- Отличие от Python: `host.encode("idna")` переводит Unicode-домен в punycode; в Go без внешних зависимостей хост уходит в SOCKS как есть (UTF-8). Списки целей ASCII, на них разницы нет; не-ASCII домены через SOCKS будут отличаться. Домен длиннее 255 байт в Python роняет `bytes([len(h)])` необработанным исключением, в Go даёт `socks`.
- Нужно проверить владельцу: есть ли смысл поддерживать не-ASCII домены (сейчас в целях таких нет); проверка на реальной сети — этап 12.

### 2026-12-21 — этап 3.3–3.7 — TLS, ручной HTTP/1.1, ошибки, отмена

- Что обнаружено: TLS проверяется с сертификатом и именем (`ServerName: host`); HTTP/1.1 отправляется вручную (`GET path`, `Connection: close`, `Accept-Encoding: identity`); заголовок ограничен 16384 байтами; тело читается до `min(Content-Length, body_limit)`, `204/304/1xx` — без тела, `chunked` — как неизвестная длина; в Python отмена идёт через событие evaluator'а, в Go — через `context.Context`.
- Где в Python: `dpi_tuner.py:_read_head`, `_parse_head`, `_read_body`, `check_site`.
- Что сделано в Go: `Check(ctx, host, port, Options)`; `Options{Proxy, Timeout, BodyLimit, Path, Plaintext, RootCAs, ServerName}`; `readHead`, `parseHead`, `readBody`; `classify` с порядком причин Python; `touch` ставит дедлайн на каждую операцию (как `socket.settimeout`), watcher закрывает соединение при отмене ctx → `aborted`.
- Отличие от Python: `ctx` в Python — это `ssl.SSLContext`, в Go — контекст отмены. `RootCAs`/`ServerName` добавлены для тестов (свой CA и проверка неверного имени); по умолчанию nil/пусто — системные корни и `ServerName = host`, проверка сертификата и имени не отключается. Коды ошибок сокетов: на Windows `syscall.ECONNRESET`/`ECONNREFUSED` — это APPLICATION_ERROR, а не WSA-коды, поэтому сопоставление вынесено в файлы со сборкой по ОС (`errno_windows.go`/`errno_other.go`, без `runtime.GOOS`); на Windows проверены `WSAECONNRESET` (10054) и `WSAECONNREFUSED` (10061), на Linux — POSIX-коды. Статус ответа: Go требует ASCII-цифры; Python `.isdigit()` принимает и не-ASCII цифры (например, «²»), после чего `int()` падает — в Go такой ответ даёт `bad_http`. Переполнение `Content-Length` при `Atoi` трактуется как `limit` (как `min(int(cl), limit)` в Python).
- Нужно проверить владельцу: реальную сеть (после этапов 4 и 8); хранилище корней сертификатов на Android (этап S).

### 2026-12-21 — этап 3.8 — тесты `check`

- Что обнаружено: сценарии `CheckSiteTests` переносятся на mock SOCKS5 без TLS; TLS-сценарии в Python не покрыты, для них нужны `httptest`/свой CA.
- Где в Python: `test_dpi_tuner.py:CheckSiteTests`, `mock_socks`, `drain_request`.
- Что сделано в Go: `core/check/check_test.go` — `ok`, `short_read`, `bad_http`, `bad_status`, `reset`, `timeout@http`, `eof`, `204`, `chunked`, усечённый `chunked`; проверка `ATYP=3` и точного текста запроса; ошибка SOCKS (`REP=5`) и ответ с `ATYP=3`; прямой plaintext и TLS (`ok`), неизвестный CA, неверное имя, просроченный сертификат, обрыв рукопожатия, отмена ctx (`aborted`), `refused@connect`, таблица `classify`, `parseHead`. `go test ./...` зелёный на Windows 11 (Go 1.24); Linux-бинарник тестов собран через `GOOS=linux` и прогнан в WSL Ubuntu — зелёный; `go vet ./...` зелёный на Windows и при `GOOS=linux`; `gofmt -l .` пусто в LF-копии дерева (в рабочем дереве Windows с `core.autocrlf=true` `gofmt` ругается на CRLF уже отслеживаемых файлов, не на новые).
- Отличие от Python: тесты TLS добавлены; Windows и Linux проверены локально, CI на GitHub — после push.
- Нужно проверить владельцу: реальная сеть (этап 12), системные корни на Android (этап S).

### 2026-12-21 — этап 4.1–4.2 — `ProcessLauncher` и `Engine`

- Что обнаружено: Python `Engine` — контекстный менеджер: проверяет порт подключением с таймаутом 0.2 с (успех = занят), пишет stderr во временный файл, ждёт готовность опросом порта до 3 с с паузой 0.05 с, при падении отдаёт последние 300 символов stderr, останавливает `terminate()`, ждёт 2 с, затем `kill()`. `Popen.terminate()` на Windows и так вызывает TerminateProcess.
- Где в Python: `dpi_tuner.py:Engine`, `EngineError`.
- Что сделано в Go: `core/engine/launcher.go`, `tail.go`, `terminate_unix.go`, `terminate_windows.go`, `engine.go`: `LaunchSpec`, `ProcessLauncher`, `Process`, `ExecLauncher{Env}`, `Engine{Launcher, Binary, Port, Args, IP, ReadyTimeout, StopTimeout}`, `Start(ctx)`, идемпотентный `Close()`, `EngineError`. Тексты ошибок как в Python. Отмена `ctx` во время старта останавливает процесс и возвращает `ctx.Err()`; после готовности watcher вызывает `Close()`.
- Отличие от Python: stderr хранится в памяти (хвост 64 КиБ, последние 300 символов, невалидный UTF-8 заменяется на U+FFFD) вместо временного файла; `Engine` одноразовый; на Windows `Terminate` = `Kill` (как `Popen.terminate`), на Unix — SIGTERM; различия ОС в файлах со сборкой, без `runtime.GOOS`. Отмена через `ctx` — новое поведение (в Python `KeyboardInterrupt` ловит evaluator).
- Нужно проверить владельцу: реальная сеть на этапах 8/12; Android-лаунчер на этапе S.

### 2026-12-21 — этап 4.3–4.4 — пул портов и зачистка процессов

- Что обнаружено: Python `RealEvaluator` раздаёт `port_base + i` через `queue.Queue` (FIFO); на телефоне фиксированный порт 21080 может конфликтовать с другими приложениями и самим ByeByeDPI.
- Где в Python: `dpi_tuner.py:RealEvaluator.__init__`, `_eval_one`, `evaluate_full`.
- Что сделано в Go: `core/engine/pool.go` — `PortPool`, `PoolOptions{Count, Base, Dynamic}`, `NewPortPool`, `Acquire(ctx)`, `Release`, `Close`, `FreePort`; `core/engine/group.go` — `Group.Start(ctx, *Engine)`, `CloseAll` (параллельно, идемпотентно, запрещает новые запуски). Фиксированный режим повторяет FIFO `Base..Base+Count-1`; динамический берёт `net.Listen("tcp", "127.0.0.1:0")`, закрывает слушатель и хранит выданные порты, чтобы два `Acquire` не получили один порт до привязки ciadpi.
- Отличие от Python: пул явный, режим выбирает вызывающий (ПК — фиксированный для совместимости с `port_base`, телефон — `Dynamic: true`); `Group` — новый тип. Зачистка при панике требует `defer group.CloseAll()` в том же goroutine; отмена `ctx` закрывает движки watcher'ом. Занятость конкретного порта по-прежнему проверяет `Engine.Start`; если порт заняли между `FreePort` и запуском, будет `EngineError` — повтор в evaluator на этапе 5.
- Нужно проверить владельцу: на Android (этапы S/11) выбрать `Dynamic: true` и проверить конфликты; сейчас проверено тестами на Windows и Linux.

### 2026-12-21 — этап 4.5–4.6 — фальшивый `ciadpi` и `Probe`

- Что обнаружено: Python-тесты `EngineTests`/`EndToEndTests` используют shebang-скрипты и пропускаются на Windows; `md5sig_supported()` — жёсткая проверка `sys.platform.startswith("linux")`. Настоящий `ciadpi` на `--md5sig --help` даёт код 0 на Linux-сборке и ошибку `unknown option -- md5sig` на Windows-сборке; `--disorder 1 --help` — код 0 на обеих.
- Где в Python: `test_dpi_tuner.py:FAKE_BIN`, `FAKE_PROXY`, `EngineTests`, `EndToEndTests`; `dpi_tuner.py:md5sig_supported`.
- Что сделано в Go: `internal/fakeciadpi` — проверка `DPI_FAKE_CIADPI` в `TestMain` (режимы `engine` и `proxy`, переменные `DPI_FAKE_HTTP_PORT`, `DPI_FAKE_REJECT`), без shebang; `core/engine/probe.go` — `Probe(ctx, launcher, binary, flags...)`: запускает `binary <flags...> --help`, ждёт завершения (таймаут 3 с, если у `ctx` нет дедлайна), возвращает `true` только при коде 0; при отмене/таймауте процесс останавливается. `Probe` не зависит от платформы; `Caps` заполняет вызывающий (этап 5/CLI).
- Отличие от Python: `Probe` — новая функция вместо `md5sig_supported()`; `internal/fakeciadpi` — тестовый пакет вне списка `core/` (в production не импортируется); фальшивый прокси в тестах перезапускает тестовый бинарник через `TestMain` и `os.Executable()`, поэтому работает на Windows.
- Нужно проверить владельцу: реальные сборки `ciadpi` на Android (этап S.5) для набора `Caps`; локально `Probe` сверен с настоящими `byedpi-win/ciadpi.exe` и `byedpi/ciadpi` (WSL) на `--disorder 1`/`--md5sig`/`--nope`.

### 2026-12-21 — этап 4.7 — тесты `engine` и перенос `EndToEndTests`

- Что обнаружено: `EngineTests` проверяют старт/остановку, неверные аргументы (`unknown option`), занятый порт, отсутствие бинарника; `EndToEndTests` требуют `RealEvaluator` и `Searcher` (этап 5), поэтому в этапе 4 их нет.
- Где в Python: `test_dpi_tuner.py:EngineTests`, `EndToEndTests`.
- Что сделано в Go: `core/engine/engine_test.go`, `pool_test.go`: 15 тестов + 2 подтеста — старт/стоп, неверные аргументы, занятый порт, отсутствующий бинарник, таймаут готовности, отмена `ctx` (в работе и во время старта), паника с `Group`, `Probe` (включая отказ `--md5sig` и таймаут), `tailBuffer`, фиксированный/динамический пул, `Engine + check` через фальшивый SOCKS5-прокси (с `--disorder` проходит, без него нет). `go test ./...` и `go vet ./...` зелёные на Windows 11 (Go 1.27.5); Linux-бинарник тестов `engine` собран через `GOOS=linux` и прогнан в WSL Ubuntu — зелёный; `go vet` для `GOOS=linux` зелёный; `gofmt -l` по новым файлам пусто, полная LF-копия дерева — пусто. Python `python -m unittest -v` — 95 тестов, `OK (skipped=5)`. Дополнительно настоящие `ciadpi` запускались локально (Windows и WSL) через `Engine` на loopback-порту и `Probe` (только `--help`), без сети.
- Отличие от Python: `EndToEndTests` перенесён в план 5.14 (зависит от `RealEvaluator`/`Searcher`), критерий этапа 4 уточнён; в этапе 4 проверен сквозной `Engine + check` через фальшивый прокси. Тесты работают на Windows, где Python-версия пропускала их.
- Нужно проверить владельцу: CI на GitHub после push; реальную сеть — этапы 8/12; полный `EndToEndTests` — этап 5.14.

### 2026-12-22 — этап 5.1–5.4 — `Score`, `Aggregate`, ключ и `Config`

- Что обнаружено: `Score.to_json` Python (`dpi_tuner.py:Score.to_json`) отдаёт поля в порядке `args, options, stage, ok, total, coverage, by_group, majority_services, median_ms, stability, reasons, error`, округляет `coverage`/`stability` до 4 знаков, печатает `coverage`/`stability`/`median_ms` как float (`140.0`) и пишет `null` для отсутствующих `median_ms`/`error`. `Score.key` — кортеж, а не число; `aggregate` сохраняет порядок групп и причин первого появления, медиана — по успешным проверкам, стабильность — доля полностью прошедших целей среди рабочих.
- Где в Python: `dpi_tuner.py:Score`, `Score.key`, `Score.to_json`, `aggregate`, `Config`.
- Что сделано в Go: `core/eval/score.go`, `config.go`: `Score`, `GroupResult`/`ByGroup` (упорядоченный срез), `ReasonCount`, `Aggregate`, `Key` с `Compare`/`Less`/`Values`, `Coverage`, `MajorityServices`, `IsMajority`, `GroupCov`, `MarshalJSON`/`UnmarshalJSON`, `ParseScore`, `LoadJSONL`, `Config`/`DefaultConfig`/`Normalized`, `Target`. Значения по умолчанию сверены тестом; golden `eval.json` (5 сценариев + отрицательный ноль/`+Inf`) зелёный.
- Отличие от Python: `Config` дополнен `DynamicPorts`, `Caps`, `TimeBudget`; `Normalized` заменяет нулевые/отрицательные значения на умолчания (в Python `Config(max_candidates=0)` сохраняет ноль — CLI этапа 8 должен передавать значения явно, чтобы не потерять осознанный ноль). `Key.Values()` нужен только для сверки/сериализации, сравнение идёт через `Compare`. `formatPyFloat` повторяет `repr(float)` для встречающихся в `Score` значений (фиксированная запись, целые с `.0`), но для экстремально малых/больших чисел не использует научную запись Python; в `Score` такие значения не ожидаются. `MarshalJSON` проверен побайтно против `json.dumps(..., ensure_ascii=False)` на трёх сценариях, включая кириллицу, порядок групп/причин и округление; `appendScoreJSONL` пишет ровно одну строку с `\n`.
- Нужно проверить владельцу: совместимость `results.jsonl` с Python-версией на реальных файлах (этап 7.3) и поведение CLI при явных нулевых лимитах (этап 8).

### 2026-12-22 — этап 5.5–5.8 — `RealEvaluator`, JSONL, отмена и `ProgressSink`

- Что обнаружено: Python `RealEvaluator` держит пул портов `queue.Queue` (FIFO), скрининг идёт по `screen_targets` (round-robin по группам, 1 повтор), затем полная проверка всех целей `repeats` раз; при `EngineError` — две попытки с паузой 0.3 с, после обеих ошибок `score` получает стадию `invalid`; запись прогресса и JSONL идёт под одним локом. `_eval_one` при отмене возвращает `None`, `evaluate_batch` его отфильтровывает. `evaluate_full` по умолчанию ставит стадию `verify`.
- Где в Python: `dpi_tuner.py:RealEvaluator.__init__`, `_pick_screen`, `_run`, `evaluate_full`, `_eval_one`, `_record`, `evaluate_batch`.
- Что сделано в Go: `core/eval/real.go`: `RealEvaluator` с пулом воркеров на каналах и `engine.PortPool` (фиксированный/динамический), `pickScreen`, `EvaluateBatch` (детерминированная раскладка результатов по индексам), `EvaluateFull`, `runChecks` с `site_concurrency` и `context.Context`, две попытки при `EngineError` с отменяемой паузой 300 мс, `record` под мьютексом (`[done/total]`, формат note как в Python) с `ProgressSink` и `results.jsonl`; `Err()` отдаёт первую ошибку записи/пула, `Close()` идемпотентен. События прогресса: `stage`, `progress`, `best`; `Line` совпадает со старым форматом строки. Отмена проверена тестами до старта, во время проверки (частичный `aborted@connect`) и после закрытия пула (`ErrPoolClosed`).
- Отличие от Python: `context.Context` — штатный способ отмены вместо `KeyboardInterrupt`; отменённый до старта кандидат отсутствует в ответе, при отмене внутри проверки возвращается частичный `score` с `aborted@connect` (аналог `stop.set()` в Python). JSONL пишется через `Score.MarshalJSON`, поэтому `options` в Go-модели раздельные (`[["--fake","-1"],["--ttl","8"]]`) там, где Python хранит слитную запись (`[["--fake","-1","--ttl","8"]]`); строка `args` совпадает. При чтении `LoadJSONL`/`ParseScore` Go разбирает слитные строки Python через `ParseTokens` и **не** вызывает `Canon`/`Clean`: однотокенные короткие флаги (`-d1`, `-a1`, ключи `--pre-config`) сохраняются как отдельные `Option`, иначе `-a1` превратился бы в `--udp-fake` и ключ перестал бы совпадать с сохранённым (Python `Score.from_json` тоже ничего не чистит).
- Нужно проверить владельцу: реальная сеть и настоящий `ciadpi` (этапы 8/12); совместимость JSONL с Python-файлами (этап 7.3); на Android — выбор `DynamicPorts=true` (этап 9/S).

### 2026-12-22 — этап 5.9–5.13 — `Searcher`, этапы, `TimeBudget` и seed

- Что обнаружено: Python `Searcher` хранит `scores` как dict (порядок вставки), `_eval` дедуплицирует по стратегии, валидирует и обрезает по `max_candidates`, `eval_known` проверяет готовые конфигурации полностью до поиска, `pool` добирает `FALLBACK_POOL`, `frontier` берёт лучшую стратегию каждой длины, `kind_best` — лучший одиночный параметр каждого вида, `auto_layers` строит пары «основной + фолбэк» через `--auto` с `-T 1` (не больше 16), `_grow` добавляет по одному параметру и не переупорядочивает стратегии с `other` (`--auto`). `run()` фиксирует порядок: пресеты/одиночные → цепочки → пары → двухслойные (до доводки) → доводка → наращивание.
- Где в Python: `dpi_tuner.py:Searcher`.
- Что сделано в Go: `core/search/search.go`: `Searcher` с упорядоченным срезом `scores` и индексом по `Strategy.Key()` (ADR-4/ADR-5), `Eval`, `EvalFull`, `EvalKnown`, `Ranked`, `Pool`, `Frontier`, `KindBest`, `ExtendPool`, `AutoLayers` (`AutoLayerLimit=16`, `--auto` + `-T 1`), `Grow`, `Run`, `WithSeed`, `WithLog`, `WithProgressSink`, `TimeBudget` (дедлайн проверяется между пачками; при исчерпании/отмене возвращается частичный `Ranked`). Добавлены `strategy.HasOrderOther` и использование в `gen.Mutations`/`Grow`. Сохранены строки логов этапов Python.
- Отличие от Python: из-за ADR-1 слитная Python-опция `("--fake","-1","--ttl","8")` в Go — две `Option`; чтобы поиск вёл себя как Python, `isSingleGroup` считает пару `--fake` + `--ttl`/`--md5sig` одной базовой группой (для `Pool`/`KindBest`), `Grow` принимает элементы-стратегии и добавляет все их параметры, а `Pool`/`KindBest`/`ExtendPool` возвращают `[]Strategy`. `EvalKnown` дополнительно прерывается при отменённом `ctx`/дедлайне (в Python цикла отмены там нет). В `Run` добавлены проверки `stopped(ctx)` после этапов и перед итерациями. Порядок результатов не зависит от порядка завершения горутин (тест с задержками чётных/нечётных индексов).
- Нужно проверить владельцу: реальная сеть (этап 12), CLI-флаги `--pre-config`, `--resume`, `--seed` (этап 8); интеграцию корпусного поиска (этап 6).

### 2026-12-22 — этап 5.14 — тесты `eval`/`search` и сквозной поиск

- Что обнаружено: Python `SearchTests`/`AutoLayerTests`/`PlatformTests`/`PreConfigTests` переносимы на фальшивом провайдере; Python `EndToEndTests` пропускаются на Windows из-за shebang-скриптов. Для Go-сквозного теста нужен режим `proxy` `internal/fakeciadpi` и передача `DPI_FAKE_HTTP_PORT` дочернему процессу через `engine.ExecLauncher.Env`; локальный HTTP-сервер отвечает `200` с `Content-Length: 2`.
- Где в Python: `test_dpi_tuner.py:AutoLayerTests`, `EvaluateFullTests`, `PlatformTests`, `PreConfigTests`, `FakeProvider`, `SearchTests`, `EndToEndTests`, `FAKE_PROXY`.
- Что сделано в Go: `core/eval/eval_test.go` (17 тестов: defaults, majority, key, round/aggregate, JSON/JSONL, pickScreen, screen→full, повторы EngineError, отмена, детерминизм агрегации, закрытый пул, golden, побайтный JSON) и `core/search/search_test.go` (27 тестов: дедупликация/валидация/бюджет, скрытый TTL, seed, growth, split-chain, ранжирование, большинство, `AutoLayers`/лимит/`-T 1`, `Caps.MD5Sig`, `EvalKnown`, `ReadStrategies`, `Grow`, `Frontier`, `Pool`, детерминизм, `TimeBudget`, отмена, события прогресса, `EndToEnd` с фальшивым прокси). В `EndToEnd` проверено: лучший вариант имеет покрытие 1.0 и `--disorder`, все `full`-оценки содержат `--disorder`, `LoadJSONL` даёт те же ключи, seed из JSONL не оценивается повторно; экспорт файлов не вызывается (этап 7).
- Отличие от Python: `EndToEnd` в Go проходит на Windows 11 и Linux (WSL), в Python на Windows пропускается; проверка «экспорт содержит `--disorder`» заменена на проверку `Ranked`/JSONL до этапа 7.
- Что проверено: `go test ./...` и `go vet ./...` зелёные на Windows 11 (Go 1.27.5); Linux-бинарники тестов `core/{check,engine,eval,gen,search,strategy}` собраны через `GOOS=linux` и прогнаны в WSL Ubuntu — все зелёные; `GOOS=linux go vet ./...` зелёный; `gofmt -l .` пусто в LF-копии репозитория; `go test ./core/... -run Golden` зелёный; Python `python -m unittest -v` — 95 тестов, `OK (skipped=5)`. Реальная сеть и настоящий `ciadpi` в этапе 5 не запускались.
- Нужно проверить владельцу: реальная сеть и настоящий `ciadpi` (этапы 8/12), CI на GitHub после push, Android (этапы S/9–11).

### 2026-12-22 — этап 6.1–6.3 — `CorpusSearch`, `SearcherLike` и бюджет

- Что обнаружено: Python `strategy_lang.corpus_search` работает поверх `Searcher` через `scores`/`used`/`cfg.max_candidates`/`log`/`ranked()`/`_eval`: этап A проверяет корпус целиком и варианты с `-T 1` для стратегий с триггером `t`; B — уникальные группы с позиционным приёмом (сначала корпус, затем топ-3 `ranked()`); C — лестницы из групп, отсортированных по `Score.key` (рабочие) или по частоте в корпусе (остальные); D0 — упрощение лучшего до эволюции; D — поколения по 10% случайных, 25% скрещивания, 65% мутаций с остановкой по `patience`; затем доводка `neighbors`, E — упрощение двух лучших. `ev` чистит кандидатов, отбрасывает уже известные, дубли и `why_invalid`, обрезает по `stop_at = min(max_candidates, used + budget)` и вызывает `_eval(validate=False)`. Группы в B/C дедуплицируются по `g.opts` (триггер не входит), частота тоже считается по `g.opts`.
- Где в Python: `strategy_lang.py:corpus_search`, `pool_groups`, `ranked_bricks`, `shrink` и операторы `gen`/`strategy` из этапов 1–2.
- Что сделано в Go: пакет `core/search/corpus` (по заголовку этапа `search/corpus`): `corpus.go` — `SearcherLike{MaxCandidates, Used, Score, Eval, Ranked, LogLine}`, `Options` + `DefaultOptions`, `CorpusSearch(ctx, sr, corpus, opts)` с этапами A–E, жёстким бюджетом и `validate=false`; `core/search/search.go` получил `MaxCandidates()` и `LogLine(msg)` (второй идёт через `stageLog`, то есть `Log` и `ProgressSink`). `poolGroups`/`rankedBricks`/`shrink`/эволюция/доводка повторяют порядок Python; `Ladders` вызывается с лимитом 24, `Neighbors` — с `PolishLimit`. Отмена `ctx` проверяется между этапами, раундами упрощения/доводки и поколениями; при отмене возвращается текущий `Ranked()`.
- Отличие от Python: RNG — `math/rand` с явным `rand.New(rand.NewSource(Seed))`, последовательности не совпадают с Python (ADR-6; см. этап 2.4–2.6). `Options` — обычная структура Go: нулевые поля означают ноль (это позволяет явно отключить этапы, например `Generations=0`), умолчания Python даёт `DefaultOptions()`. Добавлен `context.Context` и ранний выход при отмене/дедлайне (в Python отмены в `corpus_search` нет; согласуется с этапами 4–5 и ADR-8). Пакет вынесен в `core/search/corpus`, чтобы `SearcherLike` не создавал циклический импорт с `Searcher`; это не меняет поведение. При отрицательных `Pop`/`Budget`/лимитах Go трактует их как отсутствие работы/нулевой остаток; Python-срезы с отрицательными значениями не воспроизводятся (в CLI и тестах значения неотрицательные). Других расхождений с эталоном не выявлено.
- Нужно проверить владельцу: подключение `CorpusSearch` к CLI (`--corpus`, `--corpus-budget`, `--seed`) и реальную сеть — этапы 8/12; на Android — интеграцию в `Session` этапа 9.

### 2026-12-22 — этап 6.4 — тесты корпусного поиска

- Что обнаружено: `CorpusSearchTests` Python проверяют поиск на заглушке с гладкой функцией качества (`ok=10` при `>=2` группах и `--tlsrec` на позиции 7, градиент `6-|offset-7|`), жёсткий потолок капасити, отсутствие повторных оценок, детерминизм по сиду; отдельный интеграционный тест в `test_dpi_tuner.py` использует настоящий `Searcher` и `CorpusProvider`, склеивающий `--fake` и `--ttl` в группе (полное покрытие при TTL 6/7). Прогон Python-эталона на сидах 1..30 дал 30/30 нахождений оптимума; Go-версия — также 30/30.
- Где в Python: `test_strategy_lang.py:StubScore`, `StubSearcher`, `CorpusSearchTests`; `test_dpi_tuner.py:FakeProvider`, `SearchTests.test_corpus_search_with_real_searcher`.
- Что сделано в Go: `core/search/corpus/corpus_test.go` — перенос `StubSearcher`/`CorpusSearchTests` (оптимум, упрощение `<=5` параметров, наличие «Упрощение» в логе, `WhyInvalid` у всех оценок, жёсткий потолок для `max_candidates` и `used+budget`, без повторных оценок, один сид — один порядок оценок и логи, серия 30 сидов с порогом 30, отмена `ctx`, `Options.Log` и вариант `-T 1`, проверка `var _ corpus.SearcherLike = (*search.Searcher)(nil)`), а также интеграционный `TestCorpusSearchWithRealSearcher` с `search.NewSearcher`+`corpusProvider`: кандидат `-f-1 -t6 -r5 -r6+sh -At,r,s -s3:5+sm` не проходит строгий валидатор, но оценивается полностью через `validate=false`, результат совпадает с `Searcher.Ranked()`, покрытие 1.0 и `majority_services=1`, стратегия укорочена, `used == calls == len(scores)`, добавка бюджета `<=70`, `used <= max_candidates`, в логе есть строка, начинающаяся с «Упрощение».
- Отличие от Python: Go-тесты дополнительно проверяют отмену `ctx`, переопределение `Options.Log`, наличие `-T 1` в этапе A, оба слагаемых жёсткого бюджета и серию сидов (в Python серии сидов в unittest нет; вручную проверено 30/30, в Go тоже 30/30, порог теста 30). В заглушке Go `stubSearcher` дополнительно отдаёт `ByGroup` для расчёта `MajorityServices`/`Score.Key()`; значения совпадают с ручным `StubScore.key` Python. Интеграционный провайдер повторяет `CorpusProvider`: ищет `--fake` и `--ttl` в пределах одной группы и даёт 1.0 при TTL 6/7, 0.3 при 5/8.
- Что проверено: Windows 11, Go 1.27.5 — `go test ./...` и `go vet ./...` зелёные; `go test ./core/... -run Golden` зелёный; `core/search/corpus` — 8 тестов + 2 подтеста, все проходят (включая 30/30 сидов и интеграцию). Linux (WSL Ubuntu): `GOOS=linux go vet ./...` зелёный, кросс-собранные тестовые бинарники `core/{check,engine,eval,gen,search,search/corpus,strategy}` прошли (`-test.count=1`) — все зелёные. `gofmt -l .` пусто на полной LF-копии дерева (35 `.go`-файлов); новые файлы в рабочем дереве также с LF. Python-эталон: `python -m unittest -v` — 95 тестов, `OK (skipped=5)`. Реальная сеть и настоящий `ciadpi` в этапе 6 не запускались.
- Нужно проверить владельцу: реальную сеть и CLI после этапа 8 (команда из `COMMANDS.md` с `--corpus`/`--corpus-budget` и `--seed`), а также поведение на Android (этапы S/9–11); CI на GitHub — после push.

### 2026-12-22 — этап 7.1–7.2 — `targets`, baseline и встроенные ассеты

- Что обнаружено: `DEFAULT_GROUPS` в Python — упорядоченный словарь (`control`, `youtube`, `discord`, `telegram`, `general`); `build_targets` сохраняет порядок групп, при совпадении имени `--sites` заменяет группу на месте, при `replace=True` (`--urls`) оставляет из встроенных только `control`, фильтр `groups` всегда пропускает `control`, а внутри группы хосты дедуплицируются в порядке появления. `read_sites_file` отрезает всё до `://` и путь после `/`, но не трогает порт в строке; `_targets_from` при `--urls` сортирует `*.txt` и добавляет `--sites` после файлов. `baseline` делает до двух попыток на цель пулом из 8 потоков, `pick_search_targets` отбрасывает `control` и доступные цели, а умершие на `connect` кладёт в `hopeless`. В корне есть `urls/{discord,googlevideo,youtube}.txt` и `byebyedpi-config.txt`; в `testdata/inputs` лежат их замороженные LF-копии.
- Где в Python: `dpi_tuner.py:Target`, `DEFAULT_GROUPS`, `read_sites_file`, `build_targets`, `_targets_from`, `baseline`, `pick_search_targets`.
- Что сделано в Go: `core/targets/targets.go` — `Target`, `DefaultGroups`, `ParseSites`/`ReadSitesFile`, `ReadURLsDir`, `BuildTargetsFromLists`/`BuildTargets`/`TargetsFrom`, `Baseline`/`BaselineWithOptions`/`CheckFunc`/`BaselineOptions`, `PickSearchTargets`. `eval.Target` стал псевдонимом `targets.Target`, чтобы не было двух типов цели. `core/assets/assets.go` — `go:embed` для `urls/*.txt` и `byebyedpi-config.txt` (копии замороженных LF-файлов внутри пакета, так как `go:embed` не умеет `..`), `FS`, `URLs()` (имена по порядку), `ReadURL`, `Config`.
- Отличие от Python: `Target` теперь определён в `core/targets` (в `eval` только alias); `Baseline` принимает `context.Context`, а тесты могут подменять проверку через `CheckFunc` и задавать `Timeout`/`Attempts`/`Workers`; при отменённом `ctx` после первой попытки цикл повторов прекращается (в Python отмены в baseline нет). Ошибки `--sites`/`--urls` возвращаются как `error` с прежними текстами вместо `SystemExit`. Встроенные ассеты — копии с LF; тест `TestAssetsGolden` сверяет их с `testdata/inputs` (нормализуя CRLF рабочего дерева Windows). Поведение сборки целей и выбора целей на golden `targets.json` совпадает.
- Нужно проверить владельцу: реальную сеть и `diagnose`/`baseline` после этапа 8 (этап 12); при обновлении корневых `urls/` или `byebyedpi-config.txt` синхронизировать копии в `core/assets` и `testdata/inputs`.

### 2026-12-22 — этап 7.3–7.6 — экспорт, `verify.txt`, JSONL и golden

- Что обнаружено: `dpi_tuner.export` пишет `strategies.txt`, `strategies_phone.txt`, `by_group.txt`, `combined.txt`, `report.json`, `report.csv`; `verify.txt` пишет не `export`, а шаг 4 `cmd_search` (строки `аргументы\tгруппа\tok/total\tвердикт`, только если дошли до проверки). `report.json` — `json.dumps(..., ensure_ascii=False, indent=1)` без перевода строки в конце; `report.csv` — `csv.writer` с заголовком `args,coverage,ok,total,services,stability,median_ms,cov_*...,top_failures`, медианой `:.0f` или пусто при 0/None, причинами `k=v; ` по убыванию счёта (стабильно) и top-3. В Python `csv.writer` всегда пишет `\r\n`, а `Path.write_text` на Windows переводит `\n` в `\r\n`; на Linux текстовые файлы имеют `\n`. План 7.5 требует `\n` на всех платформах. `results.jsonl` Python хранит `options` как срезы исходных опций; старые строки могут содержать слитную `["--fake","-1","--ttl","8"]`, а `load_jsonl` заменяет повтор стратегии на месте первого появления.
- Где в Python: `dpi_tuner.py:best_for_group`, `export`, `load_jsonl`, `cmd_search` (шаг 4, `verify.txt`), `Score.to_json`/`from_json`; `test_dpi_tuner.py:ExportTests`, `UrlsDirTests`, `PreConfigTests`.
- Что сделано в Go: `core/export/export.go` — `LoadJSONL`, `BestForGroup`, `Export` (все шесть файлов, стабильная сортировка `full` по `Score.Key`, `good` = `ok>0`, срез `good[:top]` включая 0/отрицательный, пропуск неразобранных строк `strategies_phone.txt` с сообщением через callback), `MarshalReportJSON`, `WriteVerify` (отдельный helper для шага 4), `ResultsDir(base, now)` для `results/<YYYYMMDD-HHMMSS>`. `legacy/dump_golden.py` дополнен `targets.json` и `export.json`; golden фиксирует 7 случаев экспорта (`files`, `phone_legacy`, `phone_skip`, `combined_minority`, `csv_quoting_cjk`, `top_zero`, `empty`), `verify`, JSONL-строки `clean`/`legacy`/`legacy_separated` и ожидаемые поля.
- Отличие от Python: по требованию плана 7.5 все файлы Go пишутся в UTF-8 без BOM с `\n` на всех платформах; поэтому `report.csv` Go с `\n` отличается от сырого Python `csv.writer` (`\r\n`), а текстовые файлы на Windows — от `Path.write_text` (`\r\n`). Golden-генератор читает файлы Python с `newline=None` (нормализация к `\n`), и Go-файлы сверяются с golden побайтно; других отличий в содержимом нет. Это прямое требование плана 7.5, а не новое архитектурное решение, поэтому отдельный ADR не заводился. `WriteVerify` — отдельная функция, как и в Python; вызывающий код этапа 8 должен вызывать её только при наличии winners/alive, иначе Python не создаёт `verify.txt` (пустой список helper записывает как пустой файл). `Export` не пишет `verify.txt` (как и Python `export`). `LoadJSONL` возвращает упорядоченный срез (повтор заменяется на месте первого появления), ключ дедупликации — `Strategy.Key()` (ADR-4); слитные опции Python при чтении разбираются через `ParseTokens` без `Clean` (как в этапе 5), поэтому Go записывает раздельные `options`; аргументы, метрики и порядок совпадают, а JSONL Go совпадает с `clean_line` Python, а для legacy — с `legacy_separated_line`, который Python также читает. `ResultsDir` принимает `time.Time` снаружи, без глобальных часов.
- Что проверено: Windows 11, Go 1.27.5 — `go test ./...`, `go vet ./...`, `go test ./core/... -run Golden` зелёные; новые тесты `core/{targets,assets,export}` — 11 тестов + 7 подтестов (`TargetsGolden`, `TargetsErrorsAndURLsDir`, `BaselineRetriesOrderAndPool`, `AssetsGolden`, `ExportGolden` 7 случаев, `ExportVerifyGolden`, `JSONLCompatibilityWithPython`, `LoadJSONLKeepsPreConfigTokens`, `BestForGroup`, `ResultsDir`, `ExportTopAndNilLog`), golden `targets.json`/`export.json` совпадают побайтно с Go-выводом (UTF-8, LF, без BOM). Linux (WSL Ubuntu): `GOOS=linux go vet ./...` зелёный, кросс-собранные тестовые бинарники `core/{assets,targets,export,eval,strategy}` прошли `-test.count=1` — все зелёные. Полная LF-копия дерева: `gofmt -l .` пусто, `go test ./...` и `go vet ./...` зелёные (Windows-хост). Python-эталон: `python -m unittest -v` — 95 тестов, `OK (skipped=5)`. Реальная сеть, настоящий `ciadpi`, телефон и Android в этапе 7 не проверялись.
- Нужно проверить владельцу: реальную сеть и CLI после этапа 8 (экспорт реального прогона, `verify.txt`, `combined.txt` и формат `strategies_phone.txt` на телефоне — этапы 8/12); при необходимости — raw `report.csv` Python на Linux/Windows и решение, устраивает ли LF-расхождение (оно следует плану 7.5).

