package cli

const rootUsage = "dpi-tuner [-h] [--version] {diagnose,search,eval} ..."

const diagnoseUsage = "dpi-tuner diagnose [-h] [--groups GROUPS] [--sites NAME=PATH] [--urls DIR] [--timeout TIMEOUT]"

const searchUsage = "dpi-tuner search [-h] [--groups GROUPS] [--sites NAME=PATH] [--urls DIR] [--timeout TIMEOUT]\n" +
	"                       [--ciadpi CIADPI] [--port-base PORT_BASE] [--workers WORKERS]\n" +
	"                       [--site-concurrency SITE_CONCURRENCY] [--repeats REPEATS]\n" +
	"                       [--max-candidates MAX_CANDIDATES] [--top TOP] [--out OUT]\n" +
	"                       [--resume RESUME] [--no-verify] [--pre-config PATH]\n" +
	"                       [--corpus PATH] [--corpus-budget CORPUS_BUDGET] [--seed SEED]"

const evalUsage = "dpi-tuner eval [-h] [--groups GROUPS] [--sites NAME=PATH] [--urls DIR] [--timeout TIMEOUT]\n" +
	"                     [--ciadpi CIADPI] [--port-base PORT_BASE] [--repeats REPEATS]\n" +
	"                     [--] [аргументы ciadpi ...]"

const rootHelp = `usage: ` + rootUsage + `

Подбор параметров ByeDPI (ciadpi) для обхода DPI.

Подкоманды:
  diagnose    проверка целей без обхода
  search      подбор стратегий
  eval        проверка одной стратегии: eval [опции] -- <аргументы ciadpi>

Опции:
  -h, --help  показать эту справку
  --version   показать версию и коммит

У ` + "`eval`" + ` известные флаги читаются до первого неизвестного токена или ` + "`--`" + `;
  дальше начинаются аргументы ciadpi (например: eval -- --tlsrec 1+s).
  ` + "`--` " + ` перед хвостом можно не писать.
`

const diagnoseHelp = `usage: ` + diagnoseUsage + `

Проверка целей без обхода: что доступно напрямую, что блокируется и на каком этапе.

Опции:
  -h, --help            показать эту справку
  --groups GROUPS       группы через запятую (по умолчанию все)
  --sites NAME=PATH     добавить/заменить группу из файла .sites (повторяемый)
  --urls DIR            группы из каталога: <группа>.txt, один URL на строку;
                        встроенные списки youtube/discord/... тогда не используются
  --timeout TIMEOUT     таймаут одной проверки, секунд (по умолчанию 6.0)
`

const searchHelp = `usage: ` + searchUsage + `

Подбор стратегий ByeDPI. Результаты складываются в каталог результатов.

Опции:
  -h, --help                показать эту справку
  --groups GROUPS           группы через запятую (по умолчанию все)
  --sites NAME=PATH         добавить/заменить группу из файла .sites (повторяемый)
  --urls DIR                группы из каталога: <группа>.txt, один URL на строку;
                            встроенные списки youtube/discord/... тогда не используются
  --timeout TIMEOUT         таймаут одной проверки, секунд (по умолчанию 6.0)
  --ciadpi CIADPI           путь к бинарнику ciadpi (по умолчанию ./ciadpi)
  --port-base PORT_BASE     первый порт ciadpi (по умолчанию 21080)
  --workers WORKERS         параллельных экземпляров ciadpi (по умолчанию 3)
  --site-concurrency N      соединений на один ciadpi (по умолчанию 5)
  --repeats REPEATS         сколько раз проверять каждую цель (по умолчанию 2)
  --max-candidates N        бюджет кандидатов (по умолчанию 400)
  --top N                   сколько строк писать в strategies.txt (по умолчанию 15)
  --out DIR                 куда складывать результаты (по умолчанию results)
  --resume DIR              каталог прошлого запуска для продолжения
  --no-verify               не перепроверять лучшие варианты по всем URL сервисов
  --pre-config PATH         файл с готовыми стратегиями: проверить их до поиска
  --corpus PATH             файл с чужими стратегиями (по одной на строку)
  --corpus-budget N         бюджет кандидатов на корпусные этапы (по умолчанию 300)
  --seed N                  сид генератора случайных чисел (по умолчанию 0)
`

const evalHelp = `usage: ` + evalUsage + `

Проверка одной стратегии через SOCKS-прокси ciadpi.

Опции:
  -h, --help                показать эту справку
  --groups GROUPS           группы через запятую (по умолчанию все)
  --sites NAME=PATH         добавить/заменить группу из файла .sites (повторяемый)
  --urls DIR                группы из каталога: <группа>.txt, один URL на строку;
                            встроенные списки youtube/discord/... тогда не используются
  --timeout TIMEOUT         таймаут одной проверки, секунд (по умолчанию 6.0)
  --ciadpi CIADPI           путь к бинарнику ciadpi (по умолчанию ./ciadpi)
  --port-base PORT_BASE     первый порт ciadpi (по умолчанию 21080)
  --repeats REPEATS         сколько раз проверять каждую цель (по умолчанию 2)

Аргументы ciadpi можно передать после ` + "`--`" + ` или сразу после известных опций:
  dpi-tuner eval --ciadpi ./ciadpi -- --tlsrec 1+s
  dpi-tuner eval --ciadpi ./ciadpi --tlsrec 1+s
`
