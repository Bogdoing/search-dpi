# Команды для запуска

Все команды выполняются из каталога `D:\CODE\search-dpi` (там лежат `dpi_tuner.py`,
`byedpi-win\ciadpi.exe`, `urls\`, `pre-config.txt`). Оболочка — Windows PowerShell, `python` — 3.15.

Перед прогоном: выключите VPN и другие средства обхода, закройте старые прогоны. Два `search`
одновременно запускать нельзя: они подерутся за порты 21080+.

## 1. Диагностика (без обхода)

Показывает, что доступно напрямую, что блокируется и на каком этапе. В поиск потом идут только
заблокированные цели; умершие на `connect` (DNS/TCP) — нет.

```powershell
python dpi_tuner.py diagnose --urls .\urls
```

Варианты:

```powershell
python dpi_tuner.py diagnose                       # встроенные списки
python dpi_tuner.py diagnose --groups control      # только контрольные сайты
python dpi_tuner.py diagnose --urls .\urls --timeout 4
```

В конце печатается «Заблокировано целей: N в группах: ...». Если целей 0 — обходить нечего.

## 2. Поиск

Полный прогон с вашими списками (долго: десятки минут):

```powershell
python dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls
```

Быстрая проверка, что всё работает (10–15 минут):

```powershell
python dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --max-candidates 40 --repeats 1 --timeout 4
```

Проверить сначала готовые конфигурации с телефона, потом искать новые:

```powershell
python dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --pre-config .\pre-config.txt
```

Посмотреть, как разбираются стратегии из файла, и запустить подбор с небольшим бюджетом на корпус:

```powershell
python strategy_lang.py describe .\byebyedpi-config.txt
python dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --corpus .\byebyedpi-config.txt --corpus-budget 40
```

При возобновлении поиска по корпусу с `--resume` задайте другое значение `--seed`, чтобы получить новых
потомков. Строки с `-S` в Windows-сборке будут `invalid`; для них используйте Linux-сборку в [WSL](#7-запуск-в-wsl-linux-сборка-ciadpi).

Только готовые конфигурации, без нового поиска:

```powershell
python dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --pre-config .\pre-config.txt --max-candidates 5 --no-verify
```

Одна группа (например, только googlevideo):

```powershell
python dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --groups googlevideo
```

Продолжить прошлый прогон (оценки берутся из `results.jsonl`, заново считаются только новые кандидаты):

```powershell
python dpi_tuner.py search --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --resume .\results\20261211-152101
```

Полезные ключи:

| ключ | смысл |
|---|---|
| `--max-candidates N` | бюджет кандидатов (по умолчанию 400) |
| `--corpus PATH` | файл со стратегиями для корпусных этапов |
| `--corpus-budget N` | дополнительный бюджет кандидатов для корпусных этапов (по умолчанию 300) |
| `--seed N` | сид случайного генератора корпусных этапов (по умолчанию 0) |
| `--repeats N` | сколько раз проверять каждую цель (по умолчанию 2) |
| `--timeout SEC` | таймаут одной проверки (по умолчанию 6) |
| `--workers N` | параллельных ciadpi (по умолчанию 3) |
| `--site-concurrency N` | соединений на один ciadpi (по умолчанию 5) |
| `--top N` | сколько строк писать в `strategies.txt` (по умолчанию 15) |
| `--no-verify` | не делать шаг 4 (сверка по всем URL сервиса) |
| `--out DIR` | куда складывать результаты (по умолчанию `results`) |
| `--port-base N` | первый порт ciadpi, если 21080 занят |

Ограничивать `--workers`/`--site-concurrency`/`--repeats` без нужды не стоит: массовый перебор
выглядит как аномальный трафик.

## 3. Проверка одной стратегии

В PowerShell аргументы ciadpi после `--` нужно **взять в кавычки**, иначе `-o1`, `-r-5+se` и `--tlsrec`
разбирает сам PowerShell:

```powershell
python dpi_tuner.py eval --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls '--tlsrec' '1+s'
python dpi_tuner.py eval --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls '--tlsrec' '1+s' '--auto' 't,r,s' '--disorder' '1' '--fake' '-1' '--ttl' '8'
```

Строку из `strategies.txt` или `pre-config.txt` копируйте и оборачивайте каждый токен в кавычки.
На Linux кавычки не нужны: `python dpi_tuner.py eval -- --tlsrec 1+s`.

Отдельная группа и один повтор:

```powershell
python dpi_tuner.py eval --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls --groups youtube --repeats 1 '--tlsrec' '1+s'
```

Если пробуете двухслойную стратегию с `--auto` вручную, не забывайте `-T 1`: без него триггер таймаута
не срабатывает и фолбэк после `--auto` не применяется вообще. Генератор добавляет его сам:

```powershell
python dpi_tuner.py eval --ciadpi .\byedpi-win\ciadpi.exe --urls .\urls '--tlsrec' '1+s' '--auto' 't,r,s' '--disorder' '1' '--split' '3+s' '-T' '1'
```

## 4. Тесты

```powershell
python -m unittest -v
```

Ожидается 95 тестов, «OK (skipped=5)». Код возврата PowerShell может показать 1 — это не ошибка,
а перехват вывода в stderr; смотрите итоговую строку.

## 5. Где смотреть результаты

`results\<дата-время>\`:

| файл | что внутри |
|---|---|
| `strategies.txt` | лучшие варианты, одна строка = аргументы для теста ByeByeDPI |
| `strategies_phone.txt` | лучшие варианты, которые удалось перевести в короткие ключи, с `-a1` в каждой группе |
| `by_group.txt` | лучший вариант по каждому сервису и вердикт `работает`/`меньшинство` |
| `verify.txt` | лучший вариант каждого сервиса, перепроверенный по **всем** URL группы |
| `combined.txt` | одна строка с `-H:"{list:сервис}"` (экспериментально) |
| `report.csv`, `report.json` | все оценки: покрытие, сервисы, стабильность, причины отказов |
| `results.jsonl` | журнал по ходу работы, нужен для `--resume` |

Быстро посмотреть итоги прогона:

```powershell
Get-Content .\results\20261211-152101\verify.txt -Encoding UTF8
```

## 6. Типичные сообщения

- `порт 21080 занят` — остался прошлый процесс или запущен второй прогон. Закройте его или задайте
  `--port-base 21100`.
- `invalid: ... unknown option -- S` — флаг есть не в вашей сборке ciadpi (например, `-S` только Linux).
  Кандидат просто пропускается.
- `Заблокировано целей: 0` — нечего обходить: либо VPN всё ещё включён, либо сети не блокируются.

## 7. Запуск в WSL (Linux-сборка ciadpi)

Android — это Linux, поэтому Linux-сборка ciadpi ближе к телефону, чем Windows-сборка: часть приёмов там
реализована иначе, а `-S`/`--md5sig` есть только в Linux. Сборка один раз (нужны `gcc` и `make`):

```bash
sudo apt install -y build-essential
cd /mnt/d/CODE/search-dpi/byedpi
make
./ciadpi --version          # 17.3
```

Дальше — те же команды, но в оболочке WSL, без кавычек и с `./byedpi/ciadpi`:

```bash
wsl -d Ubuntu-26.04         # из PowerShell, дальше всё уже в bash
cd /mnt/d/CODE/search-dpi
python3 dpi_tuner.py diagnose --urls ./urls
python3 dpi_tuner.py search --ciadpi ./byedpi/ciadpi --urls ./urls --pre-config ./pre-config.txt
python3 dpi_tuner.py eval --ciadpi ./byedpi/ciadpi --urls ./urls -- --tlsrec 1+s
python3 -m unittest -v      # ожидается 95 тестов: EndToEnd/Engine здесь не пропускаются
```

Результаты пишутся в тот же `results\` и видны из проводника. Долгий `search` не переживёт закрытия
окна WSL: держите консоль открытой либо запускайте
`nohup python3 dpi_tuner.py search ... > search.log 2>&1 &` и смотрите `tail -f search.log`.

WSL по умолчанию работает в режиме NAT: наружу выходит через Windows, TTL/fake-пакеты проходят лишний
хоп. Если хочется совсем «как на телефоне», в `%UserProfile%\.wslconfig` включается
`[wsl2]` `networkingMode=mirrored` (Windows 11 22H2+), но для сравнения стратегий достаточно NAT.
