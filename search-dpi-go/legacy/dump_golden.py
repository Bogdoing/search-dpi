#!/usr/bin/env python3
"""Генератор golden-файлов из Python-эталона (этап 0.3).

Запуск из любого каталога:

    python search-dpi-go/legacy/dump_golden.py

Пишет JSON в search-dpi-go/testdata/golden/. Входные файлы берёт из
search-dpi-go/testdata/inputs/ (замороженная копия корневых urls/, pre-config.txt,
byebyedpi-config.txt), а Python-модули — из корня репозитория.

Важно: golden фиксирует поведение Python. Если Go-код расходится с golden,
расхождение нужно либо исправить, либо описать в docs/migration-log.md/ADR.
"""
from __future__ import annotations

import io
import json
import random
import sys
import tempfile
from contextlib import redirect_stdout
from pathlib import Path

HERE = Path(__file__).resolve().parent
GO_ROOT = HERE.parent
REPO_ROOT = GO_ROOT.parent
INPUT_DIR = GO_ROOT / "testdata" / "inputs"
GOLDEN_DIR = GO_ROOT / "testdata" / "golden"

sys.path.insert(0, str(REPO_ROOT))

import dpi_tuner as d  # noqa: E402
import strategy_lang as sl  # noqa: E402


def opt_json(opt) -> list:
    return [str(t) for t in opt]


def strat_json(s) -> list:
    return [opt_json(o) for o in s]


def groups_json(groups) -> list:
    return [{"trigger": g.trigger, "opts": strat_json(g.opts)} for g in groups]


def write_json(name: str, data) -> None:
    GOLDEN_DIR.mkdir(parents=True, exist_ok=True)
    path = GOLDEN_DIR / name
    path.write_text(json.dumps(data, ensure_ascii=False, indent=1) + "\n", encoding="utf-8")
    print(f"wrote {path.relative_to(REPO_ROOT)}")


def read_input_lines(name: str) -> list:
    path = INPUT_DIR / name
    return path.read_text(encoding="utf-8").splitlines()


def dump_strategy() -> None:
    # LINES из test_strategy_lang.py — тестовые образцы корпуса.
    test_lines = [
        '-f-200 -Qr -s3:5+sm -a1 -As -d1 -s4+sm -s8+sh -f-300 -d6+sh -a1 -At,r,s -o2 -f-30 '
        '-As -r5 -Mh -r6+sh -f-250 -s2:7+s -s3:6+sm -a1 -At,r,s -s3:5+sm -s6+s -s7:9+s -q30+sm -a1',
        '-n "google.com" -Qr -f-204 -s1:5+sm -a1 -As -d1 -s3+s -s5+s -q7 -a1',
        '-n "google.com" -Qr -f-205 -a1 -As -d3 -q7 -o2 -f-43 -f-85 -f-165 -r5 -Mh -a1',
        '-o1 -a1 -At,r,s -f-1 -a1 -Ar,s -o1 -a1 -At -r1+s -f-1 -t6 -a1',
        '-f1+nme -t6 -a1',
        '--fake -1 --ttl 8 --split 1+s --disorder 3+s -a1',
        '-d1 -s1+s -d3+s -s6+s -a1',
    ]
    extra_lines = [
        '-n "google.com" -Qr -f-204 -s1:5+sm -At,r,s -T 1',
        '--auto=torst --mod-http=h,d',
        '--fake -1 --ttl 8',
        '--timeout 3',
        '-SY',
        '-At,r,s -d1',
        '-d1 -At,r,s -f-1',
        '-d1 -As -f-1',
    ]
    # Строки с ошибкой разбора: Go должен давать те же причины.
    bad_lines = [
        '-Z1',
        '--nope 1',
        '-s',
        'stray',
        '-n "unclosed',
        '--split',
        '--md5sig=1',
    ]

    seen, parse_cases = set(), []
    sources = [
        ("byebyedpi-config.txt", read_input_lines("byebyedpi-config.txt")),
        ("pre-config.txt", read_input_lines("pre-config.txt")),
        ("test-LINES", test_lines),
        ("extra", extra_lines),
    ]
    for source, lines in sources:
        for line in lines:
            line = line.strip()
            if not line or line.startswith("#") or line in seen:
                continue
            seen.add(line)
            item = {"source": source, "line": line}
            try:
                s = sl.parse(line)
            except sl.ParseError as e:
                item["error"] = str(e)
                parse_cases.append(item)
                continue
            item["parsed"] = strat_json(s)
            item["short"] = sl.fmt_short(s)
            item["long"] = sl.fmt_long(s)
            item["roundtrip_short"] = sl.parse(sl.fmt_short(s)) == s
            item["roundtrip_long"] = sl.parse(sl.fmt_long(s)) == s
            item["why_invalid_raw"] = sl.why_invalid(s)
            cleaned = sl.clean(s)
            item["clean"] = strat_json(cleaned) if cleaned is not None else None
            if cleaned is not None:
                item["clean_short"] = sl.fmt_short(cleaned)
                item["clean_long"] = sl.fmt_long(cleaned)
                item["clean_why_invalid"] = sl.why_invalid(cleaned)
                item["groups"] = groups_json(sl.split_groups(cleaned))
                item["joined"] = strat_json(sl.join_groups(sl.split_groups(cleaned)))
                item["stripped_udp"] = strat_json(sl.strip_udp(cleaned))
                item["with_udp_fake"] = strat_json(sl.with_udp_fake(cleaned, 1))
                item["with_udp_fake_short"] = sl.fmt_short(sl.with_udp_fake(cleaned, 1))
                item["add_timeout"] = strat_json(sl.add_timeout(cleaned))
                repaired = sl.repair(cleaned)
                item["repair"] = strat_json(repaired) if repaired is not None else None
                item["describe"] = sl.describe(cleaned)
            parse_cases.append(item)

    bad_cases = []
    for line in bad_lines:
        item = {"line": line}
        try:
            sl.parse(line)
            item["error"] = None
        except sl.ParseError as e:
            item["error"] = str(e)
        bad_cases.append(item)

    pos_tokens = [
        "1", "-200", "3:5+sm", "1:3:5+sm", "1+nme", "+s", "0", "abc", "1:", "1:2:3:4",
        "-5+se", "7+sh", "5+unknown",
    ]
    pos_cases = []
    for tok in pos_tokens:
        p = sl.Pos.parse(tok)
        dp = d.parse_pos(tok)
        pos_cases.append({
            "token": tok,
            "sl_pos": None if p is None else {
                "offset": p.offset, "repeats": p.repeats, "skip": p.skip,
                "flags": p.flags, "string": str(p),
            },
            "dpi_pos": None if dp is None else {"offset": dp[0], "suffix": dp[1]},
        })

    # --pre-config читается как токены без нормализации (ADR-2).
    pre_config_strategies = []
    for s in d.read_strategies(INPUT_DIR / "pre-config.txt"):
        pre_config_strategies.append({
            "raw": strat_json(s),
            "fmt": d.fmt(s),
            "line": " ".join(d.flatten(s)),
        })

    # load_corpus на замороженных файлах.
    corpus_reports = {}
    for name in ("byebyedpi-config.txt", "pre-config.txt"):
        good, bad = sl.load_corpus(INPUT_DIR / name)
        corpus_reports[name] = {
            "good": [strat_json(s) for s in good],
            "good_short": [sl.fmt_short(s) for s in good],
            "bad": [[no, why] for no, why in bad],
        }

    # canon / is_valid / auto_groups (строгий валидатор генератора).
    validity_inputs = [
        [["--tlsrec", "1+s"], ["--fake", "-1"], ["--ttl", "8"], ["--split", "3+s"],
         ["--disorder", "1"], ["--fake-sni", "google.com"]],
        [["--split", "1"], ["--disorder", "1"], ["--split", "1+s"], ["--disorder", "1+s"]],
        [["--split", "3+s"], ["--split", "1+s"], ["--disorder", "2+s"]],
        [["--disorder", "3+s"], ["--split", "1+s"]],
        [["--split", "1+s"], ["--split", "1+s"]],
        [["--fake-sni", "google.com"]],
        [["--fake", "-1"], ["--fake-sni", "google.com"]],
        [["--auto", "t,r,s"], ["--disorder", "1"]],
        [["--disorder", "1"], ["--auto", "t,r,s"]],
        [["--disorder", "1"], ["--auto", "t,r,s"], ["--disorder", "1"]],
        [["--disorder", "1"], ["--auto", "t,r,s"], ["--fake", "-1"], ["--fake", "-3"]],
        [["--disorder", "1"], ["--disorder", "2"]],
        [["--disorder", "-1"]],
        [["--disorder", "1:2:3"]],
        [["--split", "1"] for _ in range(d.MAX_OPTS + 1)],
        [["--split", str(i + 1)] for i in range(d.MAX_OPTS)],
        [["--split", "1"], ["--tlsrec", "1+s"], ["--tlsrec", "2+s"]],
    ]
    validity = []
    for raw_s in validity_inputs:
        s = tuple(tuple(o) for o in raw_s)
        groups = d.auto_groups(s)
        validity.append({
            "input": raw_s,
            "auto_groups": [[opt_json(o) for o in g] for g in groups],
            "is_valid": d.is_valid(s),
            "canon": strat_json(d.canon(s)),
            "canon_fmt": d.fmt(d.canon(s)),
        })

    import shlex
    quote_inputs = [
        "", "abc", "1+s", "-5+se", "google.com", "a b", "it's", "Привет",
        "a=b,c:d/e-f_g@h%i+j", 'a"b', "a\\b", "$HOME", "a*b",
    ]
    quote_cases = [{"input": x, "quoted": shlex.quote(x)} for x in quote_inputs]

    write_json("strategy.json", {
        "parse": parse_cases,
        "parse_errors": bad_cases,
        "pos": pos_cases,
        "pre_config": pre_config_strategies,
        "corpus": corpus_reports,
        "validity": validity,
        "shlex_quote": quote_cases,
        "constants": {
            "MAX_OPTS_strict": d.MAX_OPTS,
            "MAX_OPTS_why": sl.MAX_OPTS,
            "MAX_GROUPS": sl.MAX_GROUPS,
        },
    })


def _with_md5sig(flag: bool, fn):
    old = d.md5sig_supported
    d.md5sig_supported = lambda: flag
    try:
        return fn()
    finally:
        d.md5sig_supported = old


def go_mutations(s, pool) -> list:
    """Повторяет Go Mutations на раздельной модели (ADR-1).

    Python хранит fake+ttl одной опцией, а Go — двумя. Поэтому готовый вывод
    d.mutations нельзя сравнивать с Go напрямую: слитные опции нужно раскрыть
    (sl.clean), а добавленные из pool — привести к d.canon, как это делает Go.
    Выводы локальной доводки (mutate_option) остаются в исходном порядке.
    """
    has_other = any(d.kind(o) == "other" for o in s)
    out = []
    for i, opt in enumerate(s):
        for new in d.mutate_option(opt):
            cleaned = sl.clean(s[:i] + (new,) + s[i + 1:])
            if cleaned is not None:
                out.append(cleaned)
    if not has_other:
        for opt in pool:
            if opt in s:
                continue
            cleaned = sl.clean(s + (opt,))
            if cleaned is not None:
                out.append(d.canon(cleaned))
    return out


def dump_gen() -> None:
    def collect_sets(flag: bool) -> dict:
        base = _with_md5sig(flag, d.base_options)
        presets = _with_md5sig(flag, d.presets)
        return {
            "base_options_raw": [opt_json(o) for o in base],
            "base_options_fmt": [d.fmt((o,)) for o in base],
            "base_options_normalized": [
                strat_json(sl.clean((o,))) if sl.clean((o,)) is not None else None for o in base
            ],
            "presets_raw": [strat_json(p) for p in presets],
            "presets_fmt": [d.fmt(p) for p in presets],
            "presets_normalized": [
                strat_json(sl.clean(p)) if sl.clean(p) is not None else None for p in presets
            ],
        }

    chains = d.chains()
    mutate_inputs = []
    seen = set()
    for o in _with_md5sig(False, d.base_options) + list(d.PRESETS[0]) + [
        ("--fake-sni", "google.com"), ("--fake-tls-mod", "rand"),
        ("--disorder", "-1+se"), ("--tlsrec", "1:2+sm"), ("--md5sig",),
    ]:
        if o in seen:
            continue
        seen.add(o)
        mutate_inputs.append({
            "input": opt_json(o),
            "outputs": [opt_json(x) for x in d.mutate_option(o)],
        })

    mutations_cases = []
    for raw_s in [
        [["--disorder", "1"]],
        [["--split", "1+s"], ["--disorder", "3+s"]],
        [["--tlsrec", "1+s"]],
        [["--auto", "torst"], ["--tlsrec", "1+s"]],
    ]:
        s = tuple(tuple(o) for o in raw_s)
        pool = list(d.FALLBACK_POOL)
        mutations_cases.append({
            "strategy": raw_s,
            "pool": [opt_json(o) for o in pool],
            "outputs": [strat_json(x) for x in d.mutations(s, pool)],
            "outputs_normalized": [strat_json(x) for x in go_mutations(s, pool)],
        })

    write_json("gen.json", {
        "caps_false": collect_sets(False),
        "caps_true": collect_sets(True),
        "chains": [strat_json(c) for c in chains],
        "chains_fmt": [d.fmt(c) for c in chains],
        "constants": {
            "SPLIT_KINDS": list(d.SPLIT_KINDS),
            "SPLIT_POS": list(d.SPLIT_POS),
            "FAKE_POS": list(d.FAKE_POS),
            "FAKE_TTL": list(d.FAKE_TTL),
            "TLSREC_POS": list(d.TLSREC_POS),
            "FAKE_MODS": [list(x) for x in d.FAKE_MODS],
            "CHAIN_POS": list(d.CHAIN_POS),
            "AUTO_TRIGGERS": list(d.AUTO_TRIGGERS),
            "AUTO_TIMEOUT": list(d.AUTO_TIMEOUT),
            "EXTRA_OPTIONS": [opt_json(o) for o in d.EXTRA_OPTIONS],
            "FALLBACK_POOL": [opt_json(o) for o in d.FALLBACK_POOL],
        },
        "mutate_option": mutate_inputs,
        "mutations": mutations_cases,
    })


def _score_key_json(sc) -> list:
    return [
        -sc.majority_services,
        -round(sc.coverage, 6),
        -round(sc.stability, 6),
        len(sc.strategy),
        sc.median_ms if sc.median_ms is not None else "inf",
    ]


def _score_json(sc) -> dict:
    return {
        "strategy": strat_json(sc.strategy),
        "stage": sc.stage,
        "ok": sc.ok,
        "total": sc.total,
        "coverage": sc.coverage,
        "majority_services": sc.majority_services,
        "by_group": [[g, list(v)] for g, v in sc.by_group.items()],
        "median_ms": sc.median_ms,
        "stability": sc.stability,
        "reasons": [[k, v] for k, v in sc.reasons.items()],
        "error": sc.error,
        "key": _score_key_json(sc),
        "json": sc.to_json(),
    }


def dump_eval() -> None:
    cases = [
        {
            "name": "mixed",
            "stage": "full",
            "strategy": [["--tlsrec", "1+s"]],
            "rows": [
                {"group": "youtube", "host": "a.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 100.0, "status": 200},
                {"group": "youtube", "host": "b.test", "port": 443, "ok": False,
                 "reason": "timeout", "stage": "tls", "ms": 6000.0, "status": None},
                {"group": "discord", "host": "c.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 300.0, "status": 200},
                {"group": "discord", "host": "d.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 200.0, "status": 200},
                {"group": "youtube", "host": "a.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 120.0, "status": 200},
            ],
        },
        {
            "name": "half_not_majority",
            "stage": "screen",
            "strategy": [["--disorder", "1"]],
            "rows": [
                {"group": "googlevideo", "host": "g1.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 50.0, "status": 200},
                {"group": "googlevideo", "host": "g2.test", "port": 443, "ok": False,
                 "reason": "eof", "stage": "tls", "ms": 80.0, "status": None},
            ],
        },
        {
            "name": "all_failed",
            "stage": "screen",
            "strategy": [["--fake", "-1"], ["--ttl", "8"]],
            "rows": [
                {"group": "youtube", "host": "a.test", "port": 443, "ok": False,
                 "reason": "reset", "stage": "tls", "ms": 20.0, "status": None},
                {"group": "discord", "host": "c.test", "port": 443, "ok": False,
                 "reason": "tls_cert", "stage": "tls", "ms": 30.0, "status": None},
            ],
        },
        {
            "name": "empty",
            "stage": "full",
            "strategy": [["--split", "1"]],
            "rows": [],
        },
        {
            "name": "even_median_and_repeats",
            "stage": "full",
            "strategy": [["--tlsrec", "1+s"], ["--fake", "-1"], ["--fake-sni", "google.com"]],
            "rows": [
                {"group": "youtube", "host": "a.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 100.0, "status": 200},
                {"group": "youtube", "host": "a.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 140.0, "status": 200},
                {"group": "youtube", "host": "b.test", "port": 443, "ok": False,
                 "reason": "short_read", "stage": "body", "ms": 90.0, "status": 200},
                {"group": "youtube", "host": "b.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 500.0, "status": 200},
                {"group": "discord", "host": "c.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 120.0, "status": 200},
                {"group": "discord", "host": "c.test", "port": 443, "ok": True,
                 "reason": "ok", "stage": "http", "ms": 160.0, "status": 200},
            ],
        },
    ]
    out = []
    for case in cases:
        strategy = tuple(tuple(o) for o in case["strategy"])
        results = []
        for row in case["rows"]:
            t = d.Target(row["group"], row["host"], row["port"])
            r = d.CheckResult(row["ok"], row["reason"], row["stage"], row["ms"], row["status"])
            results.append((t, r))
        sc = d.aggregate(strategy, case["stage"], results)
        out.append({
            "name": case["name"],
            "stage": case["stage"],
            "strategy": case["strategy"],
            "rows": case["rows"],
            "expected": _score_json(sc),
            "is_majority": {
                g: sc.is_majority(g) for g in ("youtube", "discord", "googlevideo", "missing")
            },
            "group_cov": {
                g: sc.group_cov(g) for g in ("youtube", "discord", "googlevideo", "missing")
            },
        })
    write_json("eval.json", {"aggregate": out})


def dump_operators() -> None:
    from test_strategy_lang import LINES  # noqa: E402

    corpus = [sl.clean(sl.parse(x)) for x in LINES.values()]
    v = sl.Vocab(corpus)

    simplify_inputs = []
    for line in [
        "-d1 -s3 -As -f-1 -Qr",
        LINES["plain"],
        LINES["nme"],
        "-d1 -s1+s -As -f-1",
    ]:
        s = sl.parse(line)
        simplify_inputs.append({
            "input": strat_json(s),
            "input_short": sl.fmt_short(s),
            "outputs": [strat_json(c) for c in sl.simplify_candidates(s)],
        })

    bricks = [g for s in corpus for g in sl.split_groups(s) if g.opts][:12]
    ladders_out = sl.ladders(bricks, v, limit=24)
    ladder_cases = {
        "bricks": groups_json(bricks),
        "outputs": [strat_json(s) for s in ladders_out],
        "outputs_short": [sl.fmt_short(s) for s in ladders_out],
    }

    neighbor_input = sl.parse("-d1 -s3 -t6")
    # neighbors перемешивает результат через rng; фиксируем множество всех кандидатов,
    # отсортированное по fmt_long, чтобы golden не зависел от RNG (ADR-6).
    neigh = sl.neighbors(neighbor_input, random.Random(0), limit=10000)
    neighbor_cases = {
        "input": strat_json(neighbor_input),
        "input_short": sl.fmt_short(neighbor_input),
        "count": len(neigh),
        "sorted_outputs": [strat_json(x) for x in sorted(neigh, key=sl.fmt_long)],
        "sorted_outputs_short": sorted(sl.fmt_short(x) for x in neigh),
    }

    write_json("operators.json", {
        "simplify_candidates": simplify_inputs,
        "ladders": ladder_cases,
        "neighbors": neighbor_cases,
    })


def _targets_json(targets) -> list:
    return [[t.group, t.host, t.port] for t in targets]


def dump_targets() -> None:
    """Цели, чтение списков, каталог urls и отбор для поиска (этап 7.1)."""
    site_text = "# комментарий\nhttps://youtu.be/\ni.ytimg.com\nhttps://youtu.be/\n"
    override_text = "override.test\n"
    build_cases = []
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        extra = root / "extra.txt"
        extra.write_text(site_text, encoding="utf-8")
        override = root / "override.txt"
        override.write_text(override_text, encoding="utf-8")
        site_hosts = {
            "extra.txt": d.read_sites_file(extra),
            "override.txt": d.read_sites_file(override),
        }
        site_cases = [
            ("sites_extra", None, [("extra", extra)], False),
            ("sites_override", ["youtube", "discord"], [("youtube", override)], False),
            ("sites_only_control_plus_extra", ["discord"], [("extra", extra)], False),
            ("replace_builtin", None, [], True),
        ]
        for name, groups, specs, replace in site_cases:
            build_cases.append({
                "name": name,
                "groups": groups,
                "sites": [[group, path.name] for group, path in specs],
                "replace": replace,
                "targets": _targets_json(
                    d.build_targets(groups, [f"{g}={p}" for g, p in specs], replace)),
            })

    rows_spec = [
        ("control", "c.test", True, "ok", "http"),
        ("youtube", "available.test", True, "ok", "http"),
        ("youtube", "nodns.test", False, "dns", "connect"),
        ("telegram", "noip.test", False, "timeout", "connect"),
        ("discord", "blocked.test", False, "timeout", "tls"),
        ("youtube", "reset.test", False, "reset", "tls"),
    ]
    rows = [(d.Target(g, h), d.CheckResult(ok, reason, stage, 1.0))
            for g, h, ok, reason, stage in rows_spec]
    blocked, hopeless = d.pick_search_targets(rows)

    urls_targets = d._targets_from(
        type("Args", (), {"groups": None, "sites": None, "urls": INPUT_DIR / "urls"})())
    filtered_targets = d._targets_from(
        type("Args", (), {"groups": "youtube,general", "sites": None, "urls": None})())

    write_json("targets.json", {
        "default_groups": [{"name": g, "hosts": list(v)} for g, v in d.DEFAULT_GROUPS.items()],
        "builtin": _targets_json(d.build_targets(None, [])),
        "filtered": _targets_json(filtered_targets),
        "replace": _targets_json(d.build_targets(None, [], replace=True)),
        "site_files": {"extra.txt": site_text, "override.txt": override_text},
        "site_hosts": site_hosts,
        "sites_cases": build_cases,
        "urls_dir": _targets_json(urls_targets),
        "pick": {
            "blocked": [t.host for t, _ in blocked],
            "hopeless": [t.host for t, _ in hopeless],
        },
    })


def _score_input(sc) -> dict:
    return {
        "strategy": strat_json(sc.strategy),
        "stage": sc.stage,
        "ok": sc.ok,
        "total": sc.total,
        "by_group": [[g, list(v)] for g, v in sc.by_group.items()],
        "median_ms": sc.median_ms,
        "stability": sc.stability,
        "reasons": [[k, v] for k, v in sc.reasons.items()],
        "error": sc.error,
    }


def _export_case(name, scores, groups, top) -> dict:
    with tempfile.TemporaryDirectory() as td:
        out = Path(td)
        buf = io.StringIO()
        with redirect_stdout(buf):
            d.export(out, {s.strategy: s for s in scores}, groups, top)
        files = {}
        for p in sorted(out.iterdir()):
            # read_text с newline=None приводит переводы строк к \n на всех ОС.
            files[p.name] = p.read_text(encoding="utf-8")
    return {
        "name": name,
        "scores": [_score_input(s) for s in scores],
        "groups": list(groups),
        "top": top,
        "files": files,
        "logged": buf.getvalue().splitlines(),
    }


def dump_export() -> None:
    """Файлы экспорта, verify и совместимость results.jsonl (этапы 7.3–7.5)."""
    s1 = d.Score((("--disorder", "1"),), "full", 9, 10,
                 {"youtube": [5, 5], "discord": [4, 5]}, 120.0, 1.0,
                 {"timeout@tls": 2, "eof@tls": 1, "reset@tls": 1, "short_read@body": 1})
    s2 = d.Score((("--fake", "-1"), ("--ttl", "8")), "full", 5, 10,
                 {"youtube": [0, 5], "discord": [5, 5]}, 150.0, 1.0,
                 {"tls_cert@tls": 3, "reset@tls": 2}, 'ошибка "x"')
    s3 = d.Score((("--split", "2"),), "screen", 0, 6)
    files_case = _export_case("files", [s1, s2, s3], ["youtube", "discord"], 15)

    legacy = (("-d1",), ("-a2",), ("--auto",), ("s",), ("--tlsrec",), ("1+s",))
    merged = (("--fake", "-1", "--ttl", "8"),)
    lower = (("--split", "3"),)
    phone_scores = [d.Score(st, "full", ok, 10)
                    for st, ok in [(lower, 2), (merged, 6), (legacy, 9)]]
    phone_case = _export_case("phone_legacy", phone_scores, [], 2)

    skip_strategy = (("--no-udp",), ("-d1",))
    skip_case = _export_case("phone_skip", [d.Score(skip_strategy, "full", 1, 1)], [], 1)

    half = d.Score((("--split", "1"),), "full", 1, 2, {"discord": [1, 2]}, 100.0, 1.0)
    majority_case = _export_case("combined_minority", [half], ["discord"], 5)

    quoted = d.Score((("--fake-sni", 'a,"б"'), ("--split", "2")), "full", 4, 4,
                     {"youtube": [4, 4]}, 99.5, 0.5,
                     {"timeout@tls": 1})
    quoted_case = _export_case("csv_quoting_cjk", [quoted], ["youtube"], 5)

    top_zero_case = _export_case("top_zero", [s1], ["youtube"], 0)

    empty_case = _export_case("empty", [], ["youtube"], 15)

    verify_rows = [
        {"strategy": [["--disorder", "1"]],
         "group": "youtube", "ok": 5, "total": 5},
        {"strategy": [["--disorder", "1"]],
         "group": "discord", "ok": 2, "total": 5},
    ]
    verify_lines = []
    for row in verify_rows:
        ok, tot = row["ok"], row["total"]
        verdict = "работает" if (tot > 0 and ok * 2 > tot) else "меньшинство"
        verify_lines.append(f"{d.fmt(tuple(tuple(o) for o in row['strategy']))}\t"
                            f"{row['group']}\t{ok}/{tot}\t{verdict}")
    verify_text = "\n".join(verify_lines) + ("\n" if verify_lines else "")

    clean = d.Score((("--disorder", "1"), ("--tlsrec", "1+s")), "full", 3, 4,
                    {"g": [3, 4]}, 10.0, 0.5, {"timeout@tls": 1})
    legacy_jsonl = d.Score((("--fake", "-1", "--ttl", "8"),), "full", 2, 3,
                           {"youtube": [2, 3]}, 200.0, 1.0)
    clean_line = json.dumps(clean.to_json(), ensure_ascii=False)
    legacy_line = json.dumps(legacy_jsonl.to_json(), ensure_ascii=False)
    legacy_parsed = sl.parse_tokens(d.flatten(legacy_jsonl.strategy))
    legacy_separated = d.Score(legacy_parsed, "full", 2, 3,
                               {"youtube": [2, 3]}, 200.0, 1.0)
    legacy_separated_line = json.dumps(legacy_separated.to_json(), ensure_ascii=False)

    write_json("export.json", {
        "cases": [files_case, phone_case, skip_case, majority_case,
                  quoted_case, top_zero_case, empty_case],
        "verify": {"rows": verify_rows, "text": verify_text},
        "jsonl": {
            "clean_line": clean_line,
            "legacy_line": legacy_line,
            "legacy_separated_line": legacy_separated_line,
            "clean_score": _score_input(clean),
            "legacy_score": _score_input(legacy_jsonl),
        },
    })


def main() -> int:
    if not INPUT_DIR.is_dir():
        print(f"нет каталога входных данных: {INPUT_DIR}", file=sys.stderr)
        return 1
    dump_strategy()
    dump_gen()
    dump_eval()
    dump_operators()
    dump_targets()
    dump_export()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
