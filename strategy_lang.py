#!/usr/bin/env python3
"""strategy_lang: полный синтаксис ciadpi и генерация «чужих» многогрупповых стратегий.

Зачем. Конфигурации из ByeByeDPI и чатов устроены иначе, чем то, что строит dpi_tuner:
несколько групп через --auto с разными триггерами, диапазоны позиций (3:5+sm), по нескольку
--fake/--tlsrec в одной группе, короткие ключи (-s3:5+sm, -n "google.com"), -a1 для UDP.
dpi_tuner.py такое не разбирал (каждый токен был отдельным «other»-параметром), не мутировал
и отбрасывал по длине. Этот модуль:

  1. parse()/load_corpus(): любая строка ciadpi -> Strategy (тот же tuple[Option], что в dpi_tuner);
  2. split_groups()/join_groups(): стратегия = лестница групп (по умолчанию + фолбэки по триггерам);
  3. mutate()/crossover()/simplify_candidates()/ladders(): операторы поиска, обученные на корпусе;
  4. corpus_search(): этапы поиска поверх Searcher из dpi_tuner (утиная типизация, без импорта).

Только стандартная библиотека. Источник синтаксиса: README ByeDPI (hufrea/byedpi).
"""
from __future__ import annotations

import argparse
import itertools
import random
import re
import shlex
import sys
from collections import Counter
from dataclasses import dataclass, replace
from pathlib import Path
from typing import Optional

Option = tuple
Strategy = tuple

# Потолки шире, чем в dpi_tuner (MAX_OPTS=16): рабочие чужие конфигурации — 20–40 параметров.
MAX_OPTS = 48
MAX_GROUPS = 6


class ParseError(ValueError):
    pass


# --------------------------------------------------------------------------
# Таблица ключей. Каноничное написание в Option — длинное, как в dpi_tuner
# (исключение -T: в dpi_tuner AUTO_TIMEOUT = ("-T", "1")).
# --------------------------------------------------------------------------
@dataclass(frozen=True)
class Spec:
    short: str
    canon: str
    arg: bool
    role: str     # pos — позиционный приём; mod — групповой модификатор;
                  # udp — -a; auto — граница группы; scope — ограничители группы


_SPECS = [
    Spec("-s", "--split", True, "pos"), Spec("-d", "--disorder", True, "pos"),
    Spec("-o", "--oob", True, "pos"), Spec("-q", "--disoob", True, "pos"),
    Spec("-f", "--fake", True, "pos"), Spec("-r", "--tlsrec", True, "pos"),
    Spec("-t", "--ttl", True, "mod"), Spec("-S", "--md5sig", False, "mod"),
    Spec("-O", "--fake-offset", True, "mod"), Spec("-l", "--fake-data", True, "mod"),
    Spec("-e", "--oob-data", True, "mod"), Spec("-n", "--fake-sni", True, "mod"),
    Spec("-Q", "--fake-tls-mod", True, "mod"), Spec("-M", "--mod-http", True, "mod"),
    Spec("-m", "--tlsminor", True, "mod"), Spec("-Y", "--drop-sack", False, "mod"),
    Spec("-a", "--udp-fake", True, "udp"),
    Spec("-A", "--auto", True, "auto"),
    Spec("-T", "-T", True, "scope"), Spec("-K", "--proto", True, "scope"),
    Spec("-H", "--hosts", True, "scope"), Spec("-j", "--ipset", True, "scope"),
    Spec("-V", "--pf", True, "scope"), Spec("-R", "--round", True, "scope"),
    Spec("-L", "--auto-mode", True, "scope"),
]
SHORT = {s.short: s for s in _SPECS}
LONG = {s.canon: s for s in _SPECS}
LONG["--timeout"] = SHORT["-T"]
_BY_CANON = {s.canon: s for s in _SPECS}

POS_OPS = tuple(s.canon for s in _SPECS if s.role == "pos")
SPLITS = ("--split", "--disorder", "--oob", "--disoob")
# Модификаторы fake: без --fake в той же группе они ничего не делают.
FAKE_MODS = ("--ttl", "--md5sig", "--fake-offset", "--fake-data", "--fake-sni", "--fake-tls-mod")


def parse_tokens(toks) -> Strategy:
    """Список токенов ciadpi -> Strategy. Понимает -s3:5+sm, -f-200, -At,r,s, --auto=torst, -n x."""
    toks = list(toks)
    out, i = [], 0
    while i < len(toks):
        t = toks[i]
        i += 1
        if t.startswith("--"):
            name, eq, val = t.partition("=")
            spec = LONG.get(name)
            if spec is None:
                raise ParseError(f"неизвестный ключ {name}")
            if spec.arg:
                if not eq:
                    if i >= len(toks):
                        raise ParseError(f"у {name} нет аргумента")
                    val = toks[i]
                    i += 1
                out.append((spec.canon, val))
            elif eq:
                raise ParseError(f"{name} не принимает аргумент")
            else:
                out.append((spec.canon,))
        elif t.startswith("-") and len(t) > 1:
            spec = SHORT.get(t[:2])
            if spec is None:
                raise ParseError(f"неизвестный ключ {t[:2]}")
            rest = t[2:]
            if spec.arg:
                if not rest:
                    if i >= len(toks):
                        raise ParseError(f"у {t} нет аргумента")
                    rest = toks[i]
                    i += 1
                out.append((spec.canon, rest))
            else:
                out.append((spec.canon,))
                if rest:                       # кластер флагов без аргумента: -SY
                    toks.insert(i, "-" + rest)
        else:
            raise ParseError(f"лишний токен {t!r}")
    return tuple(out)


def parse(line: str) -> Strategy:
    try:
        return parse_tokens(shlex.split(line, posix=True))
    except ValueError as e:                    # незакрытая кавычка
        raise ParseError(str(e))


def flatten(s: Strategy) -> list:
    return [tok for o in s for tok in o]


def fmt_long(s: Strategy) -> str:
    return " ".join(shlex.quote(t) for t in flatten(s))


def fmt_short(s: Strategy) -> str:
    """Как в строках ByeByeDPI: -s3:5+sm -f-200 -At,r,s; -n/-l/-e с пробелом."""
    parts = []
    for o in s:
        sp = _BY_CANON[o[0]]
        if not sp.arg:
            parts.append(sp.short)
        elif sp.short in ("-n", "-l", "-e"):
            parts.append(f"{sp.short} {shlex.quote(o[1])}")
        else:
            parts.append(sp.short + shlex.quote(o[1]))
    return " ".join(parts)


# --------------------------------------------------------------------------
# Позиция: offset[:repeats[:skip]][+flags]
# --------------------------------------------------------------------------
_POS = re.compile(r"^(-?\d+)(?::(\d+)(?::(\d+))?)?((?:\+[shnem]+)*)$")
FLAGSETS = ("", "+s", "+sm", "+sh", "+se", "+nme")


@dataclass(frozen=True)
class Pos:
    offset: int
    repeats: Optional[int] = None
    skip: Optional[int] = None
    flags: str = ""

    @staticmethod
    def parse(tok: str) -> Optional["Pos"]:
        m = _POS.match(tok)
        if not m:
            return None
        return Pos(int(m[1]), None if m[2] is None else int(m[2]),
                   None if m[3] is None else int(m[3]), m[4])

    def __str__(self) -> str:
        s = str(self.offset)
        if self.repeats is not None:
            s += f":{self.repeats}"
            if self.skip is not None:
                s += f":{self.skip}"
        return s + self.flags


# --------------------------------------------------------------------------
# Группы (--auto делит стратегию на группы: первая — по умолчанию, остальные — по триггеру)
# --------------------------------------------------------------------------
@dataclass(frozen=True)
class Group:
    trigger: Optional[str]     # None — группа по умолчанию; иначе значение --auto
    opts: tuple


def split_groups(s: Strategy) -> list:
    groups, trig, cur = [], None, []
    for o in s:
        if o[0] == "--auto":
            if cur or trig is not None or groups:
                groups.append(Group(trig, tuple(cur)))
            trig, cur = o[1], []
        else:
            cur.append(o)
    groups.append(Group(trig, tuple(cur)))
    return groups


def join_groups(groups) -> Strategy:
    out = []
    for g in groups:
        if g.trigger is not None:
            out.append(("--auto", g.trigger))
        out.extend(g.opts)
    return tuple(out)


def strip_udp(s: Strategy) -> Strategy:
    """-a1 — это --udp-fake: на TCP/443 не влияет, а наш тест только TCP. При оценке вырезаем."""
    return tuple(o for o in s if o[0] != "--udp-fake")


def with_udp_fake(s: Strategy, n: int = 1) -> Strategy:
    """Вернуть -aN в конец каждой группы (формат строк ByeByeDPI). Не проверяется нашим тестом."""
    s = strip_udp(s)
    if n <= 0:
        return s
    return join_groups([Group(g.trigger, g.opts + (("--udp-fake", str(n)),))
                        for g in split_groups(s)])


def clean(s) -> Optional[Strategy]:
    """Нормализация: слить слитные параметры dpi_tuner (--fake -1 --ttl 8), убрать -a, пустые группы."""
    try:
        s = strip_udp(parse_tokens(flatten(s)))
    except ParseError:
        return None
    groups = [g for g in split_groups(s) if g.opts]
    return join_groups(groups) if groups else None


def why_invalid(s: Strategy) -> Optional[str]:
    """Только синтаксис. Порядок позиций, число fake/tlsrec в группе и т.п. НЕ проверяются:
    рабочие чужие конфигурации это нарушают, а решает всё равно сам ciadpi (invalid дёшев)."""
    if not s:
        return "пусто"
    if len(s) > MAX_OPTS:
        return f"больше {MAX_OPTS} параметров"
    groups = split_groups(s)
    if len(groups) > MAX_GROUPS:
        return f"больше {MAX_GROUPS} групп"
    if any(not g.opts for g in groups):
        return "пустая группа"
    for o in s:
        sp = _BY_CANON.get(o[0])
        if sp is None:
            return f"неизвестный ключ {o[0]}"
        if len(o) != (2 if sp.arg else 1):
            return f"неверное число аргументов у {o[0]}"
        if sp.role == "pos" and Pos.parse(o[1]) is None:
            return f"не позиция: {o[1]!r}"
        if o[0] in ("--ttl", "--udp-fake") and not o[1].isdigit():
            return f"не число: {o[1]!r}"
        if o[0] == "-T" and not re.fullmatch(r"\d+(\.\d+)?", o[1]):
            return f"не таймаут: {o[1]!r}"
        if sp.role == "auto" and not re.fullmatch(r"[a-z_,]+", o[1]):
            return f"не триггер: {o[1]!r}"
    return None


def syntax_ok(s: Strategy) -> bool:
    return why_invalid(s) is None


def repair(s: Strategy) -> Optional[Strategy]:
    """Убрать модификаторы fake в группах без --fake и пустые группы."""
    groups = []
    for g in split_groups(s):
        has_fake = any(o[0] == "--fake" for o in g.opts)
        groups.append(Group(g.trigger, tuple(o for o in g.opts if has_fake or o[0] not in FAKE_MODS)))
    groups = [g for g in groups if g.opts]
    return join_groups(groups) if groups else None


def _has_t(trig: Optional[str]) -> bool:
    return trig is not None and (trig.startswith("t") or ",t" in trig)


def add_timeout(s: Strategy, value: str = "1") -> Strategy:
    """Без -T триггер таймаута не срабатывает (проверено на сети владельца, см. AGENTS.md)."""
    if any(o[0] == "-T" for o in s):
        return s
    if not any(_has_t(g.trigger) for g in split_groups(s)):
        return s
    return s + (("-T", value),)


def describe(s: Strategy) -> str:
    out = []
    for k, g in enumerate(split_groups(s)):
        when = "по умолчанию" if g.trigger is None else f"после события {g.trigger}"
        out.append(f"  {k}. {when}: {fmt_short(g.opts)}")
    return "\n".join(out)


def load_corpus(path) -> tuple:
    """Файл со строками ciadpi -> (стратегии без дублей, [(номер строки, причина)])."""
    good, bad, seen = [], [], set()
    for no, line in enumerate(Path(path).read_text(encoding="utf-8").splitlines(), 1):
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        try:
            s = clean(parse(line))
        except ParseError as e:
            bad.append((no, str(e)))
            continue
        why = "пусто" if s is None else why_invalid(s)
        if why:
            bad.append((no, why))
            continue
        key = fmt_long(s)
        if key not in seen:
            seen.add(key)
            good.append(s)
    return good, bad


# --------------------------------------------------------------------------
# Словарь: частоты позиций, семейств, модификаторов и триггеров из корпуса.
# Без корпуса работает на запасных значениях.
# --------------------------------------------------------------------------
DEFAULT_POS = {
    "--split": ("1", "1+s", "3+s", "6+s", "3:5+sm", "1:6+sm"),
    "--disorder": ("1", "3+s", "6+s", "9+s", "5+sm"),
    "--oob": ("1", "2", "1+s", "20+sm"),
    "--disoob": ("1", "7", "30+sm"),
    "--fake": ("-1", "-200", "1+s", "3+sm", "1+nme"),
    "--tlsrec": ("1+s", "-5+se", "5", "6+sh"),
}
DEFAULT_MODS = {"--ttl": ("4", "6", "8"), "--fake-sni": ("google.com",),
                "--fake-tls-mod": ("r", "rand", "orig"), "--mod-http": ("h", "h,d,r")}
DEFAULT_TRIGGERS = ("t,r,s", "s", "r,s", "t")


def _pick(c: Counter, rng: random.Random):
    keys = list(c)
    return rng.choices(keys, weights=[c[k] for k in keys])[0]


class Vocab:
    def __init__(self, corpus=()):
        self.pos = {f: Counter(d) for f, d in DEFAULT_POS.items()}
        self.mods = {k: Counter(v) for k, v in DEFAULT_MODS.items()}
        self.triggers = Counter(DEFAULT_TRIGGERS)
        self.fam = Counter({f: 1 for f in POS_OPS})
        self.ops_per_group = Counter({1: 1, 2: 1, 3: 1, 5: 1})
        self.ngroups = Counter({1: 1, 2: 2, 3: 1})
        self.groups: list = []
        for s in corpus:
            self._learn(s)

    def _learn(self, s: Strategy) -> None:
        groups = split_groups(s)
        self.ngroups[min(len(groups), MAX_GROUPS)] += 2
        for g in groups:
            if g.opts:
                self.groups.append(g)
            n = sum(1 for o in g.opts if o[0] in POS_OPS)
            if n:
                self.ops_per_group[min(n, 14)] += 2
            if g.trigger:
                self.triggers[g.trigger] += 2
            for o in g.opts:
                if o[0] in POS_OPS:
                    self.pos[o[0]][o[1]] += 2
                    self.fam[o[0]] += 1
                elif o[0] in self.mods:
                    self.mods[o[0]][o[1]] += 2


# --------------------------------------------------------------------------
# Операторы поиска. Внутри — изменяемый вид: список [trigger, [options]].
# --------------------------------------------------------------------------
def _thaw(s):
    return [[g.trigger, list(g.opts)] for g in split_groups(s)]


def _freeze(G):
    return join_groups([Group(t, tuple(o)) for t, o in G if o])


def jitter_pos(tok: str, rng: random.Random) -> str:
    p = Pos.parse(tok)
    if p is None:
        return tok
    r = rng.random()
    if r < 0.5:                                          # сдвиг; у больших |offset| шаг крупнее
        step = rng.choice((-3, -2, -1, 1, 2, 3)) * max(1, abs(p.offset) // 10)
        p = replace(p, offset=p.offset + step)
    elif r < 0.75:                                       # повторы :N
        if p.repeats is None:
            p = replace(p, repeats=rng.randint(2, 8))
        elif rng.random() < 0.2:
            p = replace(p, repeats=None, skip=None)
        else:
            p = replace(p, repeats=max(1, p.repeats + rng.choice((-2, -1, 1, 2))))
    else:                                                # флаги привязки
        p = replace(p, flags=rng.choice(FLAGSETS))
    if p.offset == 0 and not p.flags:                    # «0» без привязки ничего не режет
        p = replace(p, offset=1)
    return str(p)


def _insert_sorted(opts: list, new: Option) -> None:
    """split-семейство README советует задавать по возрастанию позиции (в рамках одних флагов)."""
    p = Pos.parse(new[1]) if new[0] in SPLITS else None
    if p is not None and p.offset > 0:
        same = []
        for i, o in enumerate(opts):
            q = Pos.parse(o[1]) if o[0] in SPLITS else None
            if q is not None and q.flags == p.flags:
                same.append((i, q.offset))
        if same:
            for i, off in same:
                if off > p.offset:
                    opts.insert(i, new)
                    return
            opts.insert(same[-1][0] + 1, new)
            return
    opts.append(new)


def _op_jitter(G, rng, v):
    g = rng.choice(G)
    ix = [i for i, o in enumerate(g[1]) if o[0] in POS_OPS]
    if ix:
        i = rng.choice(ix)
        g[1][i] = (g[1][i][0], jitter_pos(g[1][i][1], rng))


def _op_family(G, rng, v):
    g = rng.choice(G)
    ix = [i for i, o in enumerate(g[1]) if o[0] in SPLITS or o[0] == "--fake"]
    if ix:
        i = rng.choice(ix)
        new = rng.choice([f for f in SPLITS + ("--fake",) if f != g[1][i][0]])
        g[1][i] = (new, g[1][i][1])


def _op_add(G, rng, v):
    g = rng.choice(G)
    if len([o for o in g[1] if o[0] in POS_OPS]) >= 14:
        return
    fam = _pick(v.fam, rng)
    new = (fam, _pick(v.pos[fam], rng))
    if new not in g[1]:
        _insert_sorted(g[1], new)


def _op_del(G, rng, v):
    g = rng.choice(G)
    if len(g[1]) > 1:
        g[1].pop(rng.randrange(len(g[1])))


def _op_mod(G, rng, v):
    g = rng.choice(G)
    name = rng.choice(list(v.mods))
    cur = [i for i, o in enumerate(g[1]) if o[0] == name]
    if cur and rng.random() < 0.35:
        g[1].pop(cur[0])
        return
    val = _pick(v.mods[name], rng)
    if name == "--ttl" and cur and rng.random() < 0.7:
        val = str(max(1, int(g[1][cur[0]][1]) + rng.choice((-2, -1, 1, 2))))
    if cur:
        g[1][cur[0]] = (name, val)
    else:
        g[1].append((name, val))
    if name in FAKE_MODS and not any(o[0] == "--fake" for o in g[1]):
        g[1].append(("--fake", _pick(v.pos["--fake"], rng)))


def _op_trigger(G, rng, v):
    cand = [g for g in G if g[0] is not None]
    if cand:
        rng.choice(cand)[0] = _pick(v.triggers, rng)


def random_group(v: Vocab, rng: random.Random) -> Group:
    n = min(_pick(v.ops_per_group, rng), 12)
    opts: list = []
    for _ in range(n):
        fam = _pick(v.fam, rng)
        new = (fam, _pick(v.pos[fam], rng))
        if new not in opts:
            _insert_sorted(opts, new)
    if any(o[0] == "--fake" for o in opts):
        for name in ("--fake-tls-mod", "--fake-sni", "--ttl"):
            if rng.random() < 0.4:
                opts.append((name, _pick(v.mods[name], rng)))
    return Group(None, tuple(opts))


def _op_group_add(G, rng, v):
    if len(G) >= MAX_GROUPS:
        return
    src = rng.choice(v.groups) if v.groups and rng.random() < 0.7 else random_group(v, rng)
    G.append([_pick(v.triggers, rng), list(src.opts)])


def _op_group_del(G, rng, v):
    if len(G) > 1:
        G.pop(rng.randrange(len(G)))


def _op_group_swap(G, rng, v):
    if len(G) > 1:
        i, j = rng.sample(range(len(G)), 2)
        G[i][1], G[j][1] = G[j][1], G[i][1]


def _op_group_replace(G, rng, v):
    """Пересадить тело группы из корпуса: так чужие находки попадают в наши лестницы."""
    if v.groups:
        rng.choice(G)[1] = list(rng.choice(v.groups).opts)


def _op_timeout(G, rng, v):
    last = G[-1][1]
    cur = [i for i, o in enumerate(last) if o[0] == "-T"]
    if cur:
        last.pop(cur[0])
    else:
        last.append(("-T", rng.choice(("1", "2", "3"))))


_OPS = [(_op_jitter, 6), (_op_family, 2), (_op_add, 3), (_op_del, 3), (_op_mod, 3),
        (_op_trigger, 1), (_op_group_add, 1), (_op_group_del, 1), (_op_group_swap, 1),
        (_op_group_replace, 2), (_op_timeout, 1)]


def mutate(s: Strategy, rng: random.Random, v: Vocab, steps: Optional[int] = None) -> Strategy:
    base = clean(s) or s
    for _ in range(8):
        G = _thaw(base)
        n = steps or rng.choices((1, 2, 3), weights=(6, 3, 1))[0]
        for _ in range(n):
            rng.choices([f for f, _ in _OPS], weights=[w for _, w in _OPS])[0](G, rng, v)
        out = repair(_freeze(G))
        if out and out != base and syntax_ok(out):
            return out
    return base


def crossover(a: Strategy, b: Strategy, rng: random.Random, v: Optional[Vocab] = None) -> Strategy:
    ga, gb = split_groups(a), split_groups(b)
    if rng.random() < 0.5:                      # префикс групп из a + хвост из b
        groups = ga[:rng.randint(1, len(ga))] + gb[rng.randrange(len(gb)):]
    else:                                       # тело одной группы a заменить телом группы из b
        groups = list(ga)
        i = rng.randrange(len(groups))
        groups[i] = Group(groups[i].trigger, rng.choice(gb).opts)
    groups = groups[:MAX_GROUPS]
    # Не первая группа без триггера склеилась бы с предыдущей, поэтому триггер обязателен.
    groups = [g if (k == 0 or g.trigger) else Group(rng.choice(DEFAULT_TRIGGERS), g.opts)
              for k, g in enumerate(groups)]
    out = repair(join_groups(groups))
    return out if out and syntax_ok(out) else a


def random_strategy(v: Vocab, rng: random.Random) -> Strategy:
    for _ in range(20):
        groups = []
        for k in range(_pick(v.ngroups, rng)):
            g = random_group(v, rng)
            groups.append(Group(None if k == 0 else _pick(v.triggers, rng), g.opts))
        out = repair(join_groups(groups))
        if out and syntax_ok(out):
            return add_timeout(out)
    return (("--disorder", "1"),)


def _sig(g: Group) -> frozenset:
    return frozenset(o[0] for o in g.opts if o[0] in POS_OPS)


def ladders(bricks: list, v: Vocab, limit: int = 24) -> list:
    """Лестницы из готовых групп: лучшая — по умолчанию, группы другого вида приёмов — фолбэки.

    bricks — Group-и, лучшие первыми. Фолбэк берём другого «вида» (набор семейств отличается):
    два одинаковых приёма подряд ничего не добавляют.
    """
    trig = [t for t, _ in v.triggers.most_common(4)] or list(DEFAULT_TRIGGERS)
    two, three, seen = [], [], set()

    def add(dst, groups):
        s = repair(join_groups(groups))
        s = add_timeout(s) if s else None
        if s and s not in seen and syntax_ok(s):
            seen.add(s)
            dst.append(s)

    for d in bricks[:3]:
        others = [b for b in bricks if b.opts != d.opts and _sig(b) != _sig(d)][:4]
        for b in others:
            for t in trig:
                add(two, [Group(None, d.opts), Group(t, b.opts)])
        for b1, b2 in itertools.permutations(others[:3], 2):
            add(three, [Group(None, d.opts), Group(trig[0], b1.opts),
                        Group(trig[1 % len(trig)], b2.opts)])
    k = max(limit * 2 // 3, 1)
    return (two[:k] + three)[:limit]


def simplify_candidates(s: Strategy) -> list:
    """По одному убираем параметр или группу целиком: чужие длинные строки полны холостого хода."""
    groups, out, seen = split_groups(s), [], {s}
    for gi, g in enumerate(groups):
        variants = []
        if gi > 0:
            variants.append(groups[:gi] + groups[gi + 1:])
        if len(g.opts) > 1:
            for oi in range(len(g.opts)):
                ng = Group(g.trigger, g.opts[:oi] + g.opts[oi + 1:])
                variants.append(groups[:gi] + [ng] + groups[gi + 1:])
        for vg in variants:
            c = repair(join_groups(vg))
            c = clean(c) if c else None
            if c and c not in seen and syntax_ok(c):
                seen.add(c)
                out.append(c)
    return out


def neighbors(s: Strategy, rng: random.Random, limit: int = 60) -> list:
    """Соседи по одному числу: позиция ±1/±2, повторы ±1, флаги, TTL ±1/±2. Это систематическая
    доводка (как mutate_option в dpi_tuner, но для позиций с :N, флагов и нескольких групп)."""
    out, seen = [], {s}
    groups = split_groups(s)
    for gi, g in enumerate(groups):
        for oi, o in enumerate(g.opts):
            vals = []
            if o[0] in POS_OPS:
                p = Pos.parse(o[1])
                if p is not None:
                    vals += [replace(p, offset=p.offset + d) for d in (-2, -1, 1, 2)]
                    if p.repeats is not None:
                        vals += [replace(p, repeats=max(1, p.repeats + d)) for d in (-1, 1)]
                    vals += [replace(p, flags=f) for f in FLAGSETS if f != p.flags]
                    vals = [str(x) for x in vals if not (x.offset == 0 and not x.flags)]
            elif o[0] == "--ttl" and o[1].isdigit():
                vals = [str(int(o[1]) + d) for d in (-2, -1, 1, 2) if int(o[1]) + d >= 1]
            for val in vals:
                ng = Group(g.trigger, g.opts[:oi] + ((o[0], val),) + g.opts[oi + 1:])
                c = join_groups(groups[:gi] + [ng] + groups[gi + 1:])
                if c not in seen and syntax_ok(c):
                    seen.add(c)
                    out.append(c)
    rng.shuffle(out)
    return out[:limit]


# --------------------------------------------------------------------------
# Этапы поиска поверх Searcher из dpi_tuner. Нужны: sr.scores, sr.used, sr.cfg.max_candidates,
# sr.log, sr.ranked(), sr._eval(cands, validate=False). Бюджет общий с остальным поиском.
# --------------------------------------------------------------------------
def corpus_search(sr, corpus: list, *, seed: int = 0, budget: int = 300, generations: int = 10,
                  pop: int = 6, children: int = 24, patience: int = 3, simplify_rounds: int = 4,
                  pre_simplify_rounds: int = 2, polish_rounds: int = 3, polish_limit: int = 60,
                  tol: float = 0.0, log=None) -> list:
    log = log or sr.log
    rng = random.Random(seed)
    v = Vocab(corpus)
    stop_at = min(sr.cfg.max_candidates, sr.used + budget)

    def ev(cands):
        new, seen = [], set()
        for c in cands:
            c = clean(c) if c else None
            if c is None or c in sr.scores or c in seen or why_invalid(c):
                continue
            seen.add(c)
            new.append(c)
        new = new[:max(0, stop_at - sr.used)]
        return sr._eval(new, validate=False) if new else []

    # A. Корпус целиком. Вариант с -T 1: без него триггер t не срабатывает, а в приложении
    # таймаут обычно задан отдельно, так что на ПК такая строка выглядела бы хуже, чем на телефоне.
    full = []
    for s in corpus:
        full.append(s)
        t = add_timeout(s)
        if t != s:
            full.append(t)
    log(f"Корпус A: {len(full)} готовых стратегий целиком (с вариантами -T 1)")
    ev(full)

    # B. Кирпичики: каждая группа корпуса (и групп лучших найденных) как отдельная стратегия.
    freq = Counter(g.opts for s in corpus for g in split_groups(s))

    def pool_groups():
        out, seen = [], set()
        for s in list(corpus) + [x.strategy for x in sr.ranked()[:3]]:
            for g in split_groups(s):
                if any(o[0] in POS_OPS for o in g.opts) and g.opts not in seen:
                    seen.add(g.opts)
                    out.append(g)
        return out

    bricks = pool_groups()
    log(f"Корпус B: {len(bricks)} уникальных групп по отдельности")
    ev([g.opts for g in bricks])

    def ranked_bricks():
        def k(g):
            sc = sr.scores.get(g.opts)
            if sc is not None and sc.stage == "full" and sc.ok > 0:
                return (0, *sc.key)
            return (1, -freq[g.opts])           # нерабочие по одиночке: фолбэку это не мешает
        return sorted(pool_groups(), key=k)

    # C. Лестницы из лучших кирпичей.
    lad = ladders(ranked_bricks(), v)
    log(f"Корпус C: {len(lad)} лестниц из лучших групп")
    ev(lad)

    def shrink(rank: int, rounds: int) -> None:
        """Убираем по одному параметру/группе, пока качество не падает (с допуском tol)."""
        top = sr.ranked()
        if len(top) <= rank or rounds <= 0:
            return
        start = cur = top[rank]
        for _ in range(rounds):
            cands = simplify_candidates(cur.strategy)
            ev(cands)
            ok = [sr.scores[c] for c in cands if c in sr.scores
                  and sr.scores[c].stage == "full"
                  and sr.scores[c].majority_services >= cur.majority_services
                  and round(sr.scores[c].coverage, 6) >= round(cur.coverage - tol, 6)]
            if not ok:
                break
            cur = min(ok, key=lambda x: (len(x.strategy), x.key))
        log(f"Упрощение #{rank + 1}: {len(start.strategy)} -> {len(cur.strategy)} параметров")

    # D. Сначала сжимаем лучшего (затем эволюция и доводка): у короткого родителя мутация попадает в нужный параметр
    # чаще (в группе из 12 приёмов шанс тронуть нужный — 1/12), а холостой ход не тянется дальше.
    shrink(0, pre_simplify_rounds)

    # Эволюция: мутации и скрещивание лучших; корпус остаётся источником групп.
    stale = 0
    for gen in range(1, generations + 1):
        top = sr.ranked()
        parents = [x.strategy for x in top[:pop]] or list(corpus[:pop])
        if not parents or stop_at - sr.used <= 0:
            break
        kids = []
        for _ in range(children * 3):
            if len(kids) >= children:
                break
            p = rng.choice(parents)
            r = rng.random()
            if r < 0.1:
                kids.append(random_strategy(v, rng))
            elif r < 0.35 and len(parents) > 1:
                kids.append(crossover(p, rng.choice(parents), rng, v))
            else:
                kids.append(mutate(p, rng, v))
        before = top[0].key if top else None
        log(f"Корпус D.{gen}: {len(kids)} потомков")
        if not ev(kids):
            break
        top = sr.ranked()
        improved = bool(top) and (before is None or top[0].key < before)
        stale = 0 if improved else stale + 1
        if stale >= patience:
            break

    # Доводка чисел у лучшего: систематический перебор соседей, пока ключ улучшается.
    for rnd in range(1, polish_rounds + 1):
        top = sr.ranked()
        if not top or stop_at - sr.used <= 0:
            break
        cands = neighbors(top[0].strategy, rng, polish_limit)
        log(f"Доводка {rnd}: {len(cands)} соседей лучшего")
        if not ev(cands):
            break
        new = sr.ranked()
        if not new or not new[0].key < top[0].key:
            break

    # E. Финальное упрощение двух лучших.
    for rank in range(2):
        shrink(rank, simplify_rounds)
    return sr.ranked()


# --------------------------------------------------------------------------
# CLI: python strategy_lang.py describe FILE — как корпус выглядит для генератора
# --------------------------------------------------------------------------
def _cmd_describe(args) -> int:
    corpus, bad = load_corpus(args.file)
    print(f"Разобрано {len(corpus)} стратегий, отброшено {len(bad)}")
    for no, why in bad:
        print(f"  строка {no}: {why}")
    for k, s in enumerate(corpus, 1):
        gs = split_groups(s)
        print(f"\n#{k}: {len(s)} параметров, {len(gs)} групп(ы)")
        print(describe(s))
    v = Vocab(corpus)
    print("\nСемейства:", dict(v.fam))
    print("Триггеры:", dict(v.triggers))
    return 0


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawTextHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    d = sub.add_parser("describe", help="разобрать файл со строками ciadpi и показать структуру")
    d.add_argument("file")
    d.set_defaults(fn=_cmd_describe)
    args = ap.parse_args(argv)
    return args.fn(args)


if __name__ == "__main__":
    if hasattr(sys.stdout, "reconfigure"):
        try:
            sys.stdout.reconfigure(encoding="utf-8")
        except (ValueError, OSError):
            pass
    sys.exit(main())
