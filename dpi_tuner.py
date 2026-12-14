#!/usr/bin/env python3
"""dpi_tuner: подбор параметров ByeDPI (ciadpi) на ПК.

Команды:
  diagnose  проверить цели напрямую (без обхода) и показать, как они блокируются
  search    найти рабочие стратегии и сохранить их в файлы для телефона
  eval      проверить одну конкретную стратегию (например, найденную на телефоне)

Только стандартная библиотека, Python >= 3.9. Нужен собранный бинарник ciadpi.
Подробности и ограничения: AGENTS.md.
"""
from __future__ import annotations

import argparse
import csv
import itertools
import json
import math
import os
import queue
import re
import shlex
import socket
import ssl
import statistics
import struct
import subprocess
import sys
import tempfile
import threading
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from pathlib import Path
from typing import Callable, Optional, Protocol

# --------------------------------------------------------------------------
# Модель стратегии
# Option   - один параметр с аргументами, например ("--disorder", "1")
# Strategy - упорядоченный набор параметров
# --------------------------------------------------------------------------
Option = tuple
Strategy = tuple

SPLIT_KINDS = ("--split", "--disorder", "--oob", "--disoob")
# Формат позиции: offset[:repeats:skip][+flag1[flag2]]. Флаги: +s SNI, +h HTTP host, +n null,
# дополнительные +e конец, +m середина. Встречаются связки: -r-5+se, -s1+sm.
POS_RE = re.compile(r"^(-?\d+)((?::\d+){0,2}(?:\+[shnem]+)*)$")
# Рабочие конфигурации владельца занимают 9–14 параметров, поэтому потолок выше шести.
MAX_OPTS = 16
# --auto делит стратегию на группы: при событии (таймаут/редирект/ошибка TLS) применяется
# следующая группа. Так строятся двухслойные конфигурации «дешёвый приём + тяжёлый фолбэк».
AUTO_TRIGGERS = ("t,r,s", "torst")
# Без -T триггер таймаута не срабатывает и фолбэк через --auto не применяется никогда:
# проверено на сети владельца (без -T: discord и googlevideo висят, с -T 1 проходят все).
AUTO_TIMEOUT = ("-T", "1")

# Значения для генератора. Сверять с актуальным `ciadpi --help` (см. AGENTS.md).
SPLIT_POS = ("1", "2", "3", "5", "1+s", "2+s", "3+s", "5+s", "1+se", "1+sm")
FAKE_POS = ("-1", "1", "1+s", "2+s")
FAKE_TTL = (3, 5, 8, 10)
TLSREC_POS = ("1+s", "2+s", "3+s", "5+s", "-5+se", "1+se")
# Модификаторы fake: отдельные параметры, имеют смысл только вместе с --fake.
FAKE_MODS = (("--fake-sni", "google.com"), ("--fake-sni", "www.google.com"),
             ("--fake-tls-mod", "rand"), ("--fake-tls-mod", "orig"))

# Примеры из документации ByeDPI. Порядок параметров в них важен, поэтому
# пресеты не перестраиваются и не проходят is_valid().
PRESETS: list = [
    (("--disorder", "1"),),
    (("--split", "1"), ("--disorder", "3+s"), ("--mod-http=h,d",),
     ("--auto=torst",), ("--tlsrec", "1+s")),
    (("--disorder", "1"), ("--auto=torst",), ("--tlsrec", "1+s")),
    (("--fake", "-1", "--ttl", "8"),),
    (("--split", "1+s"), ("--disorder", "3+s")),
    (("--disorder", "1"), ("--fake", "-1")),
    (("--fake", "-1", "--md5sig"),),  # md5sig: только Linux
]

# Параметры, которые не проверяются поодиночке (они лишь уточняют уже найденный приём),
# а добавляются к рабочим стратегиям на этапе наращивания.
EXTRA_OPTIONS: list = list(FAKE_MODS)

# Если одиночные приёмы ничего не дали, комбинации строятся из этого набора.
FALLBACK_POOL: list = [
    ("--disorder", "1"), ("--split", "1+s"), ("--disorder", "3+s"),
    ("--tlsrec", "1+s"), ("--fake", "-1", "--ttl", "8"), ("--oob", "1"),
]


def md5sig_supported() -> bool:
    """--md5sig есть только в Linux-сборках ciadpi (в Windows-сборке unknown option)."""
    return sys.platform.startswith("linux")


# Позиции для цепочек: несколько split-приёмов подряд режут разные смещения пакета.
# Ряд взят из конфигураций владельца с телефона (1,3,6,9,12,15,20,25,30,35).
CHAIN_POS = (1, 3, 6, 9, 12, 15, 20, 25, 30, 35)


def chains() -> list:
    """Шаблоны длинных стратегий: N позиций одного семейства или чередование split/disorder.

    Одиночный --split/--disorder на сети владельца не работает, а цепочка из нескольких позиций
    (как в его конфигурациях с телефона) проходит. Пары и доводка такое не строят: там максимум
    два-три параметра. Длины 10–12 добавлены после проверки телефонных конфигураций: они длиннее
    всего, что строил генератор (максимум 8), и дают лучший youtube.
    """
    out = []
    for fam in ("--disorder", "--split"):
        for suf in ("", "+s"):
            for k in (2, 3, 4, 6, 8, 10, 12):
                n = min(k, len(CHAIN_POS))
                out.append(tuple((fam, f"{p}{suf}") for p in CHAIN_POS[:n]))
    for k in (3, 5, 7, 9):
        chain = [("--disorder", "1"), ("--split", "1+s")]
        for i, p in enumerate(CHAIN_POS[1:k]):
            chain.append(("--disorder" if i % 2 == 0 else "--split", f"{p}+s"))
        out.append(tuple(chain))
    # Смешанная цепочка как в конфигурации с телефона: disorder 1, дальше split по ряду позиций.
    out.append((("--disorder", "1"),) + tuple(("--split", f"{p}+s") for p in CHAIN_POS[1:]))
    uniq = []
    for s in out:
        if s not in uniq and is_valid(s):
            uniq.append(s)
    return uniq


def presets() -> list:
    """Пресеты, применимые на текущей платформе.

    Пресетам с --auto добавляется -T: без него триггер таймаута не срабатывает, и вторая группа
    параметров не применяется никогда (см. AUTO_TIMEOUT).
    """
    out = []
    for p in PRESETS:
        if not md5sig_supported() and any("--md5sig" in o for o in p):
            continue
        if any(is_auto(o) for o in p) and not any(o[0] in ("-T", "--timeout") for o in p):
            p = p + (AUTO_TIMEOUT,)
        out.append(p)
    return out


def kind(opt: Option) -> str:
    f = opt[0]
    if f in SPLIT_KINDS:
        return "split"
    if f == "--fake":
        return "fake"
    if f in ("--fake-sni", "--fake-tls-mod", "--fake-offset", "--fake-data"):
        return "fakemod"
    if f == "--tlsrec":
        return "tlsrec"
    return "other"


def parse_pos(tok: str):
    m = POS_RE.match(tok)
    return (int(m.group(1)), m.group(2) or "") if m else None


_KIND_ORDER = {"split": 0, "fake": 1, "fakemod": 2, "tlsrec": 3, "other": 4}


def canon(opts) -> Strategy:
    """Каноничный порядок: split-семейство по возрастанию позиции, затем fake, tlsrec."""
    def key(o):
        p = parse_pos(o[1]) if len(o) > 1 else None
        if kind(o) == "split" and p:
            return (0, p[1], p[0], o)
        return (_KIND_ORDER[kind(o)], "", 0, o)
    return tuple(sorted(set(opts), key=key))


def is_auto(opt: Option) -> bool:
    """--auto, включая короткую запись -At,r,s из конфигураций с телефона."""
    t = opt[0]
    return t in ("--auto", "-A") or t.startswith("--auto=") or (t.startswith("-A") and len(t) > 2)


def auto_groups(s: Strategy) -> list:
    """Группы параметров между --auto: у каждой свой счёт позиций и свои ограничения."""
    groups, cur = [], []
    for o in s:
        if is_auto(o):
            groups.append(cur)
            cur = []
        else:
            cur.append(o)
    groups.append(cur)
    return groups


def is_valid(s: Strategy) -> bool:
    if not s or len(s) > MAX_OPTS:
        return False
    groups = auto_groups(s)
    if any(not g for g in groups):
        return False  # --auto без группы после него ничего не даёт
    for grp in groups:
        if len(set(grp)) != len(grp):
            return False
        if sum(kind(o) == "fake" for o in grp) > 1:
            return False
        if sum(kind(o) == "tlsrec" for o in grp) > 1:
            return False
        if any(kind(o) == "fakemod" for o in grp) and not any(kind(o) == "fake" for o in grp):
            return False  # --fake-sni/--fake-tls-mod без --fake ничего не делают
        last: dict = {}
        for o in grp:
            if kind(o) != "split":
                continue
            p = parse_pos(o[1]) if len(o) > 1 else None
            if p is None or p[0] < 1:
                return False
            n, suf = p
            if suf in last and n <= last[suf]:
                return False  # позиции должны идти по возрастанию
            last[suf] = n
    return True


def flatten(s: Strategy) -> list:
    return [tok for opt in s for tok in opt]


def fmt(s: Strategy) -> str:
    return " ".join(flatten(s))


def read_strategies(path) -> list:
    """Готовые конфигурации: одна строка = аргументы ciadpi (можно короткий синтаксис -d1 -s1+s)."""
    out, seen = [], set()
    for line in Path(path).read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        toks = shlex.split(line, posix=True)
        if not toks:
            continue
        s = tuple((t,) for t in toks)
        if s not in seen:
            seen.add(s)
            out.append(s)
    return out


def base_options() -> list:
    opts = [(m, p) for m in SPLIT_KINDS for p in SPLIT_POS]
    for p in FAKE_POS:
        opts += [("--fake", p, "--ttl", str(t)) for t in FAKE_TTL]
        if md5sig_supported():
            opts.append(("--fake", p, "--md5sig"))
    opts += [("--tlsrec", p) for p in TLSREC_POS]
    return opts


def mutate_option(opt: Option) -> list:
    """Соседние значения позиции и TTL (для локальной доводки)."""
    out = []
    toks = list(opt)
    for i, t in enumerate(toks):
        if i == 1 and kind(opt) != "other":
            p = parse_pos(t)
            if p:
                for d in (-2, -1, 1, 2):
                    m = p[0] + d
                    if m != 0:
                        new = toks.copy()
                        new[i] = f"{m}{p[1]}"
                        out.append(tuple(new))
        if i > 0 and toks[i - 1] == "--ttl" and t.isdigit():
            for d in (-2, -1, 1, 2):
                m = int(t) + d
                if 1 <= m <= 64:
                    new = toks.copy()
                    new[i] = str(m)
                    out.append(tuple(new))
    return out


def mutations(s: Strategy, pool: list):
    has_other = any(kind(o) == "other" for o in s)
    for i, opt in enumerate(s):
        for new in mutate_option(opt):
            yield s[:i] + (new,) + s[i + 1:]
    if not has_other:  # у стратегий с --auto порядок менять нельзя
        for opt in pool:
            if opt not in s:
                yield canon(s + (opt,))


# --------------------------------------------------------------------------
# Цели
# --------------------------------------------------------------------------
@dataclass(frozen=True)
class Target:
    group: str
    host: str
    port: int = 443


# Имена групп совпадают с id встроенных списков ByeByeDPI (proxytest_<id>.sites),
# чтобы плейсхолдеры {list:<id>} на телефоне указывали на те же группы.
DEFAULT_GROUPS = {
    "control": ["example.com", "www.iana.org"],
    "youtube": ["www.youtube.com", "i.ytimg.com", "yt3.ggpht.com", "m.youtube.com"],
    "discord": ["discord.com", "gateway.discord.gg", "cdn.discordapp.com",
                "media.discordapp.net"],
    "telegram": ["telegram.org", "web.telegram.org", "t.me"],
    "general": ["www.instagram.com", "x.com", "www.facebook.com"],
}


def read_sites_file(path) -> list:
    out = []
    for line in Path(path).read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        out.append(line.split("://", 1)[-1].split("/", 1)[0])
    return out


def build_targets(groups: Optional[list], sites: list, replace: bool = False) -> list:
    """replace=True (--urls) выбрасывает встроенные группы: остаются только файлы и control."""
    if replace:
        data = {"control": list(DEFAULT_GROUPS["control"])}
    else:
        data = {k: list(v) for k, v in DEFAULT_GROUPS.items()}
    for spec in sites:
        name, _, path = spec.partition("=")
        if not path:
            raise SystemExit(f"--sites ожидает NAME=PATH, получено: {spec!r}")
        data[name] = read_sites_file(path)
    names = [g for g in data if g == "control" or groups is None or g in groups]
    return [Target(g, h) for g in names for h in dict.fromkeys(data[g])]


# --------------------------------------------------------------------------
# Проверка одного сайта через SOCKS5 (или напрямую, если proxy=None)
# --------------------------------------------------------------------------
class SocksError(Exception):
    pass


class PeerClosed(Exception):
    pass


class BadResponse(Exception):
    pass


@dataclass
class CheckResult:
    ok: bool
    reason: str          # ok | timeout | reset | eof | tls_cert | tls_error | dns | ...
    stage: str           # connect | socks | tls | http | body
    ms: float
    status: Optional[int] = None


def _recvn(sock, n: int) -> bytes:
    buf = b""
    while len(buf) < n:
        chunk = sock.recv(n - len(buf))
        if not chunk:
            raise PeerClosed()
        buf += chunk
    return buf


def socks5_connect(sock, host: str, port: int) -> None:
    """SOCKS5 CONNECT с именем хоста: DNS разрешает прокси (как на телефоне)."""
    sock.sendall(b"\x05\x01\x00")
    if _recvn(sock, 2) != b"\x05\x00":
        raise SocksError("auth")
    h = host.encode("idna")
    sock.sendall(b"\x05\x01\x00\x03" + bytes([len(h)]) + h + struct.pack(">H", port))
    rep = _recvn(sock, 4)
    if rep[1] != 0:
        raise SocksError(f"reply {rep[1]}")
    atyp = rep[3]
    if atyp == 1:
        _recvn(sock, 6)
    elif atyp == 4:
        _recvn(sock, 18)
    elif atyp == 3:
        _recvn(sock, _recvn(sock, 1)[0] + 2)
    else:
        raise SocksError(f"atyp {atyp}")


def _read_head(sock, limit: int = 16384):
    buf = b""
    while b"\r\n\r\n" not in buf:
        chunk = sock.recv(4096)
        if not chunk:
            if not buf:
                raise PeerClosed()
            raise BadResponse("truncated head")
        buf += chunk
        if len(buf) > limit:
            raise BadResponse("head too large")
    head, _, rest = buf.partition(b"\r\n\r\n")
    return head, rest


def _parse_head(head: bytes):
    lines = head.decode("latin-1").split("\r\n")
    parts = lines[0].split(" ", 2)
    if len(parts) < 2 or not parts[0].startswith("HTTP/") or not parts[1].isdigit():
        raise BadResponse("status line")
    status = int(parts[1])
    if not 100 <= status <= 599:
        raise BadResponse("status code")
    headers = {}
    for ln in lines[1:]:
        k, sep, v = ln.partition(":")
        if sep:
            headers[k.strip().lower()] = v.strip()
    return status, headers


def _read_body(sock, got: bytes, status: int, headers: dict, limit: int):
    """Успех: прочитано min(Content-Length, limit) байт. Обрыв раньше = short_read."""
    if status in (204, 304) or 100 <= status < 200:
        return True, "ok"
    cl = headers.get("content-length", "")
    chunked = "chunked" in headers.get("transfer-encoding", "").lower()
    need = min(int(cl), limit) if cl.isdigit() and not chunked else None
    have = len(got)
    try:
        while True:
            if need is not None and have >= need:
                return True, "ok"
            if need is None and have >= limit:
                return True, "ok"
            chunk = sock.recv(8192)
            if not chunk:
                break
            have += len(chunk)
    except (socket.timeout, TimeoutError):
        if need is None and have > 0:
            return True, "ok"
        return False, "timeout"
    if need is None:
        return True, "ok"
    return (True, "ok") if have >= need else (False, "short_read")


def check_site(host: str, port: int = 443, *, proxy=None, timeout: float = 6.0,
               body_limit: int = 32768, tls: bool = True, ctx=None,
               path: str = "/") -> CheckResult:
    """Успех = TLS-рукопожатие с проверкой сертификата + корректный HTTP-ответ
    + дочитанное тело (до body_limit). Заглушка провайдера обычно не пройдёт TLS."""
    t0 = time.monotonic()
    stage = "connect"
    sock = None

    def res(ok, reason, status=None):
        return CheckResult(ok, reason, stage, (time.monotonic() - t0) * 1000, status)

    try:
        sock = socket.create_connection(proxy or (host, port), timeout=timeout)
        sock.settimeout(timeout)
        if proxy:
            stage = "socks"
            socks5_connect(sock, host, port)
        if tls:
            stage = "tls"
            sock = (ctx or ssl.create_default_context()).wrap_socket(
                sock, server_hostname=host)
        stage = "http"
        sock.sendall(
            f"GET {path} HTTP/1.1\r\nHost: {host}\r\nUser-Agent: dpi-tuner/1\r\n"
            f"Accept: */*\r\nAccept-Encoding: identity\r\nConnection: close\r\n\r\n"
            .encode())
        head, rest = _read_head(sock)
        status, headers = _parse_head(head)
        stage = "body"
        ok, reason = _read_body(sock, rest, status, headers, body_limit)
        return res(ok, reason, status)
    except (socket.timeout, TimeoutError):
        return res(False, "timeout")
    except SocksError:
        return res(False, "socks")
    except PeerClosed:
        return res(False, "eof")
    except (ConnectionResetError, BrokenPipeError, ConnectionAbortedError):
        return res(False, "reset")
    except ssl.SSLCertVerificationError:
        return res(False, "tls_cert")
    except ssl.SSLError:
        return res(False, "tls_error")
    except socket.gaierror:
        return res(False, "dns")
    except ConnectionRefusedError:
        return res(False, "refused")
    except BadResponse:
        return res(False, "bad_http")
    except OSError:
        return res(False, "oserror")
    finally:
        if sock is not None:
            try:
                sock.close()
            except OSError:
                pass


# --------------------------------------------------------------------------
# Запуск ciadpi
# --------------------------------------------------------------------------
class EngineError(Exception):
    pass


class Engine:
    def __init__(self, binary: str, port: int, args: list, ip: str = "127.0.0.1",
                 ready_timeout: float = 3.0):
        self.binary, self.port, self.args, self.ip = binary, port, args, ip
        self.ready_timeout = ready_timeout
        self.proc: Optional[subprocess.Popen] = None
        self._err = None

    def _stderr(self) -> str:
        try:
            self._err.seek(0)
            return self._err.read().decode("utf-8", "replace").strip()[-300:]
        except Exception:
            return ""

    def __enter__(self):
        try:  # порт должен быть свободен, иначе проверка готовности обманет
            socket.create_connection((self.ip, self.port), timeout=0.2).close()
            raise EngineError(f"порт {self.port} занят")
        except OSError:
            pass
        self._err = tempfile.TemporaryFile()
        cmd = [self.binary, "--ip", self.ip, "--port", str(self.port), *self.args]
        try:
            self.proc = subprocess.Popen(cmd, stdout=subprocess.DEVNULL, stderr=self._err)
        except OSError as e:
            self._close_err()
            raise EngineError(f"не удалось запустить {self.binary}: {e}")
        deadline = time.monotonic() + self.ready_timeout
        while time.monotonic() < deadline:
            rc = self.proc.poll()
            if rc is not None:
                msg = f"завершился с кодом {rc}: {self._stderr()}"
                self._close_err()
                raise EngineError(msg)
            try:
                socket.create_connection((self.ip, self.port), timeout=0.2).close()
                return self
            except OSError:
                time.sleep(0.05)
        self._stop()
        self._close_err()
        raise EngineError("не стал слушать порт вовремя")

    def _close_err(self):
        if self._err:
            self._err.close()
            self._err = None

    def _stop(self):
        if self.proc and self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(2)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait()

    def __exit__(self, *exc):
        self._stop()
        self._close_err()


# --------------------------------------------------------------------------
# Оценка
# --------------------------------------------------------------------------
@dataclass
class Score:
    strategy: Strategy
    stage: str                      # screen | full | invalid
    ok: int = 0
    total: int = 0
    by_group: dict = field(default_factory=dict)   # группа -> [ok, total]
    median_ms: Optional[float] = None
    stability: float = 0.0
    reasons: dict = field(default_factory=dict)
    error: Optional[str] = None

    @property
    def coverage(self) -> float:
        return self.ok / self.total if self.total else 0.0

    @property
    def majority_services(self) -> int:
        """Сколько групп проходят большинством своих URL (ok*2 > total)."""
        return sum(1 for ok, tot in self.by_group.values() if tot and ok * 2 > tot)

    def is_majority(self, g: str) -> bool:
        ok, tot = self.by_group.get(g, (0, 0))
        return tot > 0 and ok * 2 > tot

    @property
    def key(self):
        """Меньше = лучше: рабочие сервисы, покрытие, стабильность, простота, задержка."""
        m = self.median_ms if self.median_ms is not None else math.inf
        return (-self.majority_services, -round(self.coverage, 6),
                -round(self.stability, 6), len(self.strategy), m)

    def group_cov(self, g: str) -> float:
        ok, tot = self.by_group.get(g, (0, 0))
        return ok / tot if tot else 0.0

    def to_json(self) -> dict:
        return {"args": fmt(self.strategy), "options": [list(o) for o in self.strategy],
                "stage": self.stage, "ok": self.ok, "total": self.total,
                "coverage": round(self.coverage, 4), "by_group": self.by_group,
                "majority_services": self.majority_services,
                "median_ms": self.median_ms, "stability": round(self.stability, 4),
                "reasons": self.reasons, "error": self.error}

    @staticmethod
    def from_json(d: dict) -> "Score":
        return Score(tuple(tuple(o) for o in d["options"]), d["stage"], d["ok"], d["total"],
                     d.get("by_group", {}), d.get("median_ms"), d.get("stability", 0.0),
                     d.get("reasons", {}), d.get("error"))


def aggregate(strategy: Strategy, stage: str, results: list) -> Score:
    by_group: dict = {}
    per_target: dict = {}
    lat, reasons = [], Counter()
    for t, r in results:
        g = by_group.setdefault(t.group, [0, 0])
        g[1] += 1
        per_target.setdefault(t, []).append(r.ok)
        if r.ok:
            g[0] += 1
            lat.append(r.ms)
        else:
            reasons[f"{r.reason}@{r.stage}"] += 1
    ok = sum(g[0] for g in by_group.values())
    total = sum(g[1] for g in by_group.values())
    working = [v for v in per_target.values() if any(v)]
    stability = (sum(all(v) for v in working) / len(working)) if working else 0.0
    return Score(strategy, stage, ok, total, by_group,
                 statistics.median(lat) if lat else None, stability, dict(reasons))


@dataclass
class Config:
    ciadpi: str = "./ciadpi"
    workers: int = 3
    site_concurrency: int = 5
    repeats: int = 2
    timeout: float = 6.0
    body_limit: int = 32768
    screen_n: int = 6
    screen_min: int = 1
    top_k: int = 6
    refine_top: int = 2
    rounds: int = 3
    max_candidates: int = 400
    port_base: int = 21080
    top: int = 15


class Evaluator(Protocol):
    def evaluate_batch(self, strategies: list) -> list: ...


class RealEvaluator:
    def __init__(self, cfg: Config, targets: list, jsonl: Optional[Path],
                 log: Callable[[str], None] = print, checker: Callable = check_site):
        self.cfg, self.targets, self.jsonl, self.log = cfg, targets, jsonl, log
        self.checker = checker
        self.ports: queue.Queue = queue.Queue()
        for i in range(cfg.workers):
            self.ports.put(cfg.port_base + i)
        self.stop = threading.Event()
        self._lock = threading.Lock()
        self._done = 0
        self._total = 0
        self.screen_targets = self._pick_screen(targets, cfg.screen_n)

    @staticmethod
    def _pick_screen(targets: list, n: int) -> list:
        by: dict = {}
        for t in targets:
            by.setdefault(t.group, []).append(t)
        out = []
        for i in itertools.count():
            added = False
            for ts in by.values():
                if i < len(ts) and len(out) < n:
                    out.append(ts[i])
                    added = True
            if not added or len(out) >= n:
                return out

    def _run(self, strat: Strategy, port: int, targets: list, repeats: int, stage: str) -> Score:
        jobs = [t for t in targets for _ in range(repeats)]

        def one(t):
            if self.stop.is_set():
                return t, CheckResult(False, "aborted", "connect", 0.0)
            return t, self.checker(t.host, t.port, proxy=("127.0.0.1", port),
                                   timeout=self.cfg.timeout, body_limit=self.cfg.body_limit)

        with ThreadPoolExecutor(max_workers=self.cfg.site_concurrency) as pool:
            return aggregate(strat, stage, list(pool.map(one, jobs)))

    def evaluate_full(self, strat: Strategy, stage: str = "verify") -> Score:
        """Полная проверка одной стратегии на всех целях, без скрининга."""
        with self._lock:
            self._total += 1
        port = self.ports.get()
        try:
            with Engine(self.cfg.ciadpi, port, flatten(strat)):
                sc = self._run(strat, port, self.targets, self.cfg.repeats, stage)
        except EngineError as e:
            sc = Score(strat, "invalid", error=str(e))
        finally:
            self.ports.put(port)
        self._record(sc)
        return sc

    def _eval_one(self, strat: Strategy) -> Optional[Score]:
        if self.stop.is_set():
            return None
        port = self.ports.get()
        try:
            for attempt in (1, 2):
                try:
                    with Engine(self.cfg.ciadpi, port, flatten(strat)):
                        sc = self._run(strat, port, self.screen_targets, 1, "screen")
                        if sc.ok >= self.cfg.screen_min:
                            sc = self._run(strat, port, self.targets, self.cfg.repeats, "full")
                    break
                except EngineError as e:
                    sc = Score(strat, "invalid", error=str(e))
                    time.sleep(0.3)
        finally:
            self.ports.put(port)
        self._record(sc)
        return sc

    def _record(self, sc: Score) -> None:
        with self._lock:
            self._done += 1
            if sc.stage == "invalid":
                note = f"invalid: {sc.error}"
            elif sc.stage == "screen":
                note = "отсев"
            else:
                med = f"{sc.median_ms:.0f}ms" if sc.median_ms is not None else "-"
                note = f"{sc.ok}/{sc.total} ({sc.coverage:.0%}) {med}"
            self.log(f"[{self._done}/{self._total}] {note:<28} {fmt(sc.strategy)}")
            if self.jsonl:
                with self.jsonl.open("a", encoding="utf-8") as f:
                    f.write(json.dumps(sc.to_json(), ensure_ascii=False) + "\n")

    def evaluate_batch(self, strategies: list) -> list:
        with self._lock:
            self._total += len(strategies)
        with ThreadPoolExecutor(max_workers=self.cfg.workers) as pool:
            try:
                results = list(pool.map(self._eval_one, strategies))
            except KeyboardInterrupt:
                self.stop.set()
                raise
        return [r for r in results if r is not None]


# --------------------------------------------------------------------------
# Поиск
# --------------------------------------------------------------------------
class Searcher:
    def __init__(self, ev: Evaluator, cfg: Config, log: Callable[[str], None] = print,
                 seed: Optional[dict] = None):
        self.ev, self.cfg, self.log = ev, cfg, log
        self.scores: dict = dict(seed or {})
        self.used = 0

    def _eval(self, cands, validate: bool = True) -> list:
        seen, new = set(), []
        for c in cands:
            if c in self.scores or c in seen or (validate and not is_valid(c)):
                continue
            seen.add(c)
            new.append(c)
        new = new[:max(0, self.cfg.max_candidates - self.used)]
        if not new:
            return []
        self.used += len(new)
        res = self.ev.evaluate_batch(new)
        for s in res:
            self.scores[s.strategy] = s
        return res

    def eval_known(self, cands: list) -> list:
        """Проверить заранее известные конфигурации полностью, до поиска (без скрининга)."""
        out = []
        for c in cands:
            if c in self.scores or self.used >= self.cfg.max_candidates:
                continue
            self.used += 1
            sc = self._eval_full(c)
            self.scores[c] = sc
            out.append(sc)
        return out

    def _eval_full(self, cand) -> Score:
        fn = getattr(self.ev, "evaluate_full", None)
        if fn is None:  # «фальшивый провайдер» в тестах умеет только batch
            res = self.ev.evaluate_batch([cand])
            return res[0] if res else Score(cand, "screen", 0, 0)
        return fn(cand, "full")

    def ranked(self) -> list:
        return sorted((s for s in self.scores.values() if s.stage == "full" and s.ok > 0),
                      key=lambda s: s.key)

    def pool(self) -> list:
        singles = [s for s in self.ranked() if len(s.strategy) == 1]
        pool = [s.strategy[0] for s in singles[:self.cfg.top_k]]
        for o in FALLBACK_POOL:
            if len(pool) >= self.cfg.top_k:
                break
            if o not in pool:
                pool.append(o)
        return pool

    def frontier(self, n: int) -> list:
        """Лучшая стратегия для каждой длины: наращивать надо самые результативные, а не самые короткие.

        Ранжирование ставит простоту выше задержки, поэтому при равном покрытии короткий вариант
        всегда выше длинного, и связку «fake + fake-sni + tlsrec» иначе никогда не построить.
        """
        best: dict = {}
        for sc in self.ranked():
            q = (sc.majority_services, round(sc.coverage, 6), round(sc.stability, 6))
            cur = best.get(len(sc.strategy))
            if cur is None or (q, -len(sc.strategy)) > (cur[0], -len(cur[1].strategy)):
                best[len(sc.strategy)] = (q, sc)
        order = sorted(best.values(), key=lambda t: (t[0][0], t[0][1], t[0][2],
                                                     len(t[1].strategy)), reverse=True)
        return [sc for _, sc in order[:n]]

    def kind_best(self, n: int = 1) -> list:
        """Лучший одиночный параметр каждого вида, даже если сам по себе он ничего не даёт.

        Так в связку попадает tlsrec/oob, которые без fake бесполезны, но вместе с ним решают.
        """
        by: dict = {}
        for sc in self.scores.values():
            if len(sc.strategy) == 1 and sc.stage in ("full", "screen"):
                by.setdefault(kind(sc.strategy[0]), []).append(sc)
        out = []
        for kind_name in ("split", "fake", "tlsrec", "other"):
            cand = sorted(by.get(kind_name, []), key=lambda s: s.key)
            for sc in cand[:n]:
                if sc.strategy[0] not in out:
                    out.append(sc.strategy[0])
        return out

    def extend_pool(self) -> list:
        """Чем наращивать рабочие стратегии: их же параметры + модификаторы fake + запасной набор."""
        out = list(EXTRA_OPTIONS)
        for sc in self.frontier(self.cfg.refine_top):
            for o in sc.strategy:
                if o not in out:
                    out.append(o)
        for o in self.pool() + self.kind_best():
            if o not in out:
                out.append(o)
        return out

    def auto_layers(self, n: int = 2, limit: int = 16) -> list:
        """Двухслойные стратегии: основной набор + фолбэк через --auto.

        Так устроены конфигурации владельца с телефона: по умолчанию дешёвый приём
        (`--oob`/`--tlsrec`), а при таймауте/редиректе/ошибке TLS включается тяжёлый
        (`--disorder` + `--fake` с подменой SNI). Генератор без этого строит только
        однослойные связки и такие варианты не находит в принципе.
        """
        best = self.ranked()[:n]
        if not best:
            return []
        backups = list(best)
        # Фолбэк должен быть другим видом приёма, поэтому берём лучший вариант каждого вида,
        # даже если сам по себе он даёт ноль (fake на сети владельца без пары не работает).
        for kname in ("fake", "split", "tlsrec"):
            cands = [sc for sc in self.scores.values()
                     if sc.stage in ("full", "screen")
                     and any(kind(o) == kname for o in sc.strategy)]
            if cands:
                backups.append(min(cands, key=lambda s: s.key))
        out = []
        for a in best:
            for b in backups:
                if a.strategy == b.strategy:
                    continue
                for trig in AUTO_TRIGGERS:
                    s = a.strategy + (("--auto", trig),) + b.strategy + (AUTO_TIMEOUT,)
                    if is_valid(s) and s not in out:
                        out.append(s)
                    if len(out) >= limit:
                        return out
        return out

    def _grow(self, sc: Score, ext: list) -> list:
        """Кандидаты с ещё одним параметром. Стратегии с --auto не переупорядочиваем."""
        has_other = any(kind(o) == "other" for o in sc.strategy)
        out = []
        for o in ext:
            if o in sc.strategy:
                continue
            s = sc.strategy + (o,)
            out.append(s if has_other else canon(s))
        return out

    def run(self) -> list:
        self.log("Этап 1: пресеты и одиночные приёмы")
        self._eval(presets(), validate=False)
        self._eval([(o,) for o in base_options()])
        self.log(f"Этап 1.5: цепочки split-приёмов ({len(chains())} шаблонов)")
        self._eval(chains())
        pool = self.pool()
        self.log(f"Этап 2: комбинации из {len(pool)} лучших приёмов")
        self._eval(canon(p) for p in itertools.combinations(pool, 2))
        # Двухслойные конфигурации: дешёвый набор по умолчанию и тяжёлый фолбэк через --auto.
        # Идут до доводки: она съедает почти весь бюджет (десятки соседних позиций у длинных
        # цепочек), и раньше двухслойные варианты до оценки просто не доживали.
        layers = self.auto_layers(self.cfg.refine_top)
        if layers:
            self.log(f"Этап 2.5: двухслойные стратегии (--auto, {len(layers)} вариантов)")
            self._eval(layers)
        for rnd in range(1, self.cfg.rounds + 1):
            top = self.ranked()[:self.cfg.refine_top]
            if not top:
                break
            self.log(f"Этап 3.{rnd}: доводка лучших")
            prev = top[0].key
            cands = [m for sc in top for m in mutations(sc.strategy, pool)]
            if not self._eval(cands):
                break
            new = self.ranked()
            if not new or not new[0].key < prev:
                break
        # Длинные связки: доводка умеет только менять числа, а рабочий вариант часто получается
        # из нескольких добавленных параметров (fake + SNI + tlsrec + oob). Останавливаемся только
        # по бюджету: промежуточный шаг может не улучшать ключ, а следующий — улучшить.
        for rnd in range(1, self.cfg.rounds + 1):
            top = self.frontier(self.cfg.refine_top)
            if not top:
                break
            self.log(f"Этап 3.2.{rnd}: наращивание связок")
            ext = self.extend_pool()
            cands = [m for sc in top for m in self._grow(sc, ext)]
            if not self._eval(cands):
                break
        return self.ranked()


# --------------------------------------------------------------------------
# Вывод результатов
# --------------------------------------------------------------------------
def best_for_group(scores: list, group: str) -> Optional[Score]:
    cands = [s for s in scores if s.group_cov(group) > 0]
    return min(cands, key=lambda s: (-s.group_cov(group), s.key)) if cands else None


def export(out: Path, scores: dict, groups: list, top: int) -> None:
    out.mkdir(parents=True, exist_ok=True)
    full = sorted((s for s in scores.values() if s.stage == "full"), key=lambda s: s.key)
    good = [s for s in full if s.ok > 0]

    # Один вариант на строку, только аргументы (без --ip/--port): для вставки в тест на телефоне.
    (out / "strategies.txt").write_text(
        "\n".join(fmt(s.strategy) for s in good[:top]) + ("\n" if good else ""), encoding="utf-8")

    import strategy_lang as sl

    phone_lines = []
    for s in good[:top]:
        # Старые пресеты и --pre-config хранят аргументы в другом разбиении на Option.
        try:
            strategy = sl.parse_tokens(flatten(s.strategy))
        except sl.ParseError as e:
            print(f"strategies_phone.txt: пропущено ({e}): {fmt(s.strategy)}")
            continue
        phone_lines.append(sl.fmt_short(sl.with_udp_fake(strategy, 1)))
    (out / "strategies_phone.txt").write_text(
        "\n".join(phone_lines) + ("\n" if phone_lines else ""), encoding="utf-8")

    lines, parts = [], []
    for g in groups:
        b = best_for_group(good, g)
        if b:
            verdict = "работает" if b.is_majority(g) else "меньшинство"
            lines.append(f"{g}\t{b.group_cov(g):.0%}\t{verdict}\t{fmt(b.strategy)}")
            if b.is_majority(g):
                parts.append(f'-H:"{{list:{g}}}" {fmt(b.strategy)}')
    (out / "by_group.txt").write_text("\n".join(lines) + ("\n" if lines else ""), encoding="utf-8")
    # ЭКСПЕРИМЕНТАЛЬНО: формат с {list:...} взят из заметок к релизам ByeByeDPI, проверить на телефоне.
    (out / "combined.txt").write_text(" -An ".join(parts) + ("\n" if parts else ""),
                                      encoding="utf-8")

    (out / "report.json").write_text(
        json.dumps([s.to_json() for s in full], ensure_ascii=False, indent=1), encoding="utf-8")
    with (out / "report.csv").open("w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(["args", "coverage", "ok", "total", "services", "stability", "median_ms",
                    *[f"cov_{g}" for g in groups], "top_failures"])
        for s in full:
            fails = "; ".join(f"{k}={v}" for k, v in sorted(s.reasons.items(),
                                                           key=lambda kv: -kv[1])[:3])
            w.writerow([fmt(s.strategy), f"{s.coverage:.3f}", s.ok, s.total,
                        s.majority_services,
                        f"{s.stability:.3f}", f"{s.median_ms:.0f}" if s.median_ms else "",
                        *[f"{s.group_cov(g):.3f}" for g in groups], fails])


def load_jsonl(path: Path) -> dict:
    out = {}
    if path.exists():
        for line in path.read_text(encoding="utf-8").splitlines():
            if line.strip():
                s = Score.from_json(json.loads(line))
                out[s.strategy] = s
    return out


# --------------------------------------------------------------------------
# CLI
# --------------------------------------------------------------------------
def baseline(targets: list, timeout: float, attempts: int = 2) -> list:
    def one(t):
        r = None
        for _ in range(attempts):
            r = check_site(t.host, t.port, proxy=None, timeout=timeout)
            if r.ok:
                break
        return t, r
    with ThreadPoolExecutor(max_workers=8) as pool:
        return list(pool.map(one, targets))


def print_baseline(rows: list) -> None:
    print(f"{'группа':<12}{'хост':<28}{'результат':<20}{'мс':>6}")
    for t, r in rows:
        verdict = "доступен" if r.ok else f"{r.reason}@{r.stage}"
        print(f"{t.group:<12}{t.host:<28}{verdict:<20}{r.ms:>6.0f}")


def _targets_from(args) -> list:
    groups = [g.strip() for g in args.groups.split(",")] if args.groups else None
    sites = list(args.sites or [])
    if getattr(args, "urls", None):
        root = Path(args.urls)
        if not root.is_dir():
            raise SystemExit(f"--urls: нет каталога {root}")
        files = sorted(root.glob("*.txt"))
        if not files:
            raise SystemExit(f"--urls: в {root} нет *.txt со списками")
        sites = [f"{p.stem}={p}" for p in files] + sites
        return build_targets(groups, sites, replace=True)
    return build_targets(groups, sites)


def pick_search_targets(rows: list) -> tuple:
    """Делит недоступные цели: те, что умерли на connect (DNS/IP), десинхронизацией не лечатся."""
    blocked, hopeless = [], []
    for t, r in rows:
        if t.group == "control" or r.ok:
            continue
        (hopeless if r.stage == "connect" else blocked).append((t, r))
    return blocked, hopeless


def cmd_diagnose(args) -> int:
    rows = baseline(_targets_from(args), args.timeout)
    print_baseline(rows)
    ctrl = [r for t, r in rows if t.group == "control"]
    if ctrl and not any(r.ok for r in ctrl):
        print("\nКонтрольные сайты недоступны: нет интернета или включён чужой VPN/прокси.")
        return 2
    dns = sum(1 for t, r in rows if not r.ok and r.reason == "dns")
    if dns:
        print(f"\nУ {dns} целей не разрешается DNS. Это не лечится параметрами ByeDPI; "
              "проверьте DNS (DoH/DoT).")
    picked, hopeless = pick_search_targets(rows)
    dead = [r for _, r in hopeless if r.reason != "dns"]
    if dead:
        print(f"\nУ {len(dead)} целей не устанавливается TCP-соединение (блокировка по IP). "
              "Параметры ByeDPI это не исправляют, такие цели в поиск не идут.")
    print("\nДоступно без обхода: "
          f"{sum(1 for t, r in rows if r.ok)}/{len(rows)}; "
          f"лечится десинхронизацией: {len(picked)}.")
    return 0


def cmd_search(args) -> int:
    cfg = Config(ciadpi=args.ciadpi, workers=args.workers, repeats=args.repeats,
                 timeout=args.timeout, max_candidates=args.max_candidates, top=args.top,
                 port_base=args.port_base, site_concurrency=args.site_concurrency)
    targets = _targets_from(args)
    print("Шаг 1: проверка без обхода")
    rows = baseline(targets, cfg.timeout)
    print_baseline(rows)
    control = [t for t, r in rows if t.group == "control" and r.ok]
    if not control:
        print("\nКонтрольные сайты недоступны напрямую: нет интернета или включён VPN/прокси. Стоп.")
        return 2
    picked, hopeless = pick_search_targets(rows)
    blocked = [t for t, _ in picked]
    if hopeless:
        why = ", ".join(sorted({r.reason for _, r in hopeless}))
        print(f"\nНе берём в поиск {len(hopeless)} целей, умерших на connect ({why}): "
              "блокировка по DNS/IP, десинхронизация тут не помогает.")
    if not blocked:
        print("\nВсе цели либо доступны без обхода, либо блокируются до TLS: подбирать нечего.")
        return 0
    groups = list(dict.fromkeys(t.group for t in blocked))
    print(f"\nЗаблокировано целей: {len(blocked)} в группах: {', '.join(groups)}")

    print("Шаг 2: проверка самого ciadpi (без параметров, контрольные сайты)")
    try:
        with Engine(cfg.ciadpi, cfg.port_base, []):
            r = check_site(control[0].host, 443, proxy=("127.0.0.1", cfg.port_base),
                           timeout=cfg.timeout)
    except EngineError as e:
        print(f"ciadpi не запустился: {e}")
        return 3
    if not r.ok:
        print(f"Через ciadpi контрольный сайт не открылся ({r.reason}@{r.stage}). "
              "Проверьте бинарник и порт.")
        return 3

    out = Path(args.out) / time.strftime("%Y%m%d-%H%M%S")
    seed = {}
    if args.resume:
        out = Path(args.resume)
        seed = load_jsonl(out / "results.jsonl")
        print(f"Продолжаем {out}: уже оценено {len(seed)}")
    out.mkdir(parents=True, exist_ok=True)
    ev = RealEvaluator(cfg, blocked, out / "results.jsonl")
    searcher = Searcher(ev, cfg, seed=seed)
    known = read_strategies(args.pre_config) if args.pre_config else []
    if known:
        print(f"\nШаг 3.0: проверка {len(known)} готовых конфигураций из {args.pre_config} "
              "(полностью, без скрининга)")
        searcher.eval_known(known)
    print(f"Шаг 3: поиск (до {cfg.max_candidates} кандидатов, результаты в {out})")
    try:
        if args.corpus:
            import strategy_lang as sl

            corpus, bad = sl.load_corpus(args.corpus)
            for no, why in bad:
                print(f"{args.corpus}:{no}: пропущено ({why})")
            print(f"\nШаг 3.1: корпус {len(corpus)} стратегий из {args.corpus}, бюджет {args.corpus_budget}")
            cfg.max_candidates += args.corpus_budget
            sl.corpus_search(searcher, corpus, seed=args.seed, budget=args.corpus_budget)
        searcher.run()
    except KeyboardInterrupt:
        print("\nПрервано, сохраняем найденное")
    export(out, searcher.scores, groups, cfg.top)
    best = searcher.ranked()
    print(f"\nГотово. Рабочих стратегий: {len(best)}. Файлы: {out}")
    for s in best[:5]:
        print(f"  {s.coverage:.0%} ({s.majority_services} сервисов)  {fmt(s.strategy)}")
    good = best
    print("\nПо сервисам (большинство URL = сервис работает):")
    for g in groups:
        b = best_for_group(good, g)
        if not b:
            print(f"  {g:<10} не работает ни один вариант")
            continue
        ok, tot = b.by_group.get(g, (0, 0))
        print(f"  {g:<10} {ok}/{tot} URL\t{'работает' if b.is_majority(g) else 'меньшинство'}"
              f"\t{fmt(b.strategy)}")
    if not best:
        print("Ничего не найдено: см. report.csv (колонка top_failures) и AGENTS.md.")
    if not best or args.no_verify:
        return 0

    alive = [t for t, r in rows if t.group != "control" and not (not r.ok and r.stage == "connect")]
    winners, seen = [], set()
    for g in groups:
        b = best_for_group(good, g)
        if b and b.strategy not in seen:
            seen.add(b.strategy)
            winners.append(b)
    if not winners or not alive:
        return 0
    print(f"\nШаг 4: эти же варианты через прокси на всех {len(alive)} URL, "
          "включая доступные напрямую (проверка регрессий)")
    verifier = RealEvaluator(cfg, alive, None, log=lambda m: None)
    lines = []
    for b in winners:
        sc = verifier.evaluate_full(b.strategy)
        for g in groups:
            if g not in sc.by_group:
                continue
            ok, tot = sc.by_group[g]
            verdict = "работает" if sc.is_majority(g) else "меньшинство"
            lines.append(f"{fmt(b.strategy)}\t{g}\t{ok}/{tot}\t{verdict}")
            print(f"  {g:<10} {ok}/{tot} URL\t{verdict}\t{fmt(b.strategy)}")
    (out / "verify.txt").write_text("\n".join(lines) + ("\n" if lines else ""), encoding="utf-8")
    return 0


def cmd_eval(args) -> int:
    toks = [t for t in args.strategy if t != "--"]
    targets = [t for t in _targets_from(args)]
    cfg = Config(ciadpi=args.ciadpi, repeats=args.repeats, timeout=args.timeout,
                 port_base=args.port_base)
    try:
        with Engine(cfg.ciadpi, cfg.port_base, toks):
            results = []
            for t in targets:
                for _ in range(cfg.repeats):
                    results.append((t, check_site(t.host, t.port, proxy=("127.0.0.1", cfg.port_base),
                                                  timeout=cfg.timeout)))
    except EngineError as e:
        print(f"ciadpi не запустился: {e}")
        return 3
    for t, r in results:
        print(f"{t.group:<10}{t.host:<28}{'ok' if r.ok else r.reason + '@' + r.stage:<18}{r.ms:>6.0f}ms")
    sc = aggregate((tuple(toks),), "full", results)
    print(f"\nИтого {sc.ok}/{sc.total} ({sc.coverage:.0%}), стабильность {sc.stability:.0%}")
    return 0


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawTextHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)

    def common(sp, engine: bool):
        sp.add_argument("--groups", help="группы через запятую (по умолчанию все)")
        sp.add_argument("--sites", action="append", metavar="NAME=PATH",
                        help="добавить/заменить группу из файла .sites (один домен на строку)")
        sp.add_argument("--urls", metavar="DIR",
                        help="группы из каталога: <группа>.txt, один URL на строку;\n"
                             "встроенные списки youtube/discord/... тогда не используются")
        sp.add_argument("--timeout", type=float, default=6.0)
        if engine:
            sp.add_argument("--ciadpi", default="./ciadpi", help="путь к бинарнику ciadpi")
            sp.add_argument("--port-base", type=int, default=21080)

    d = sub.add_parser("diagnose", help="проверка целей без обхода")
    common(d, False)
    d.set_defaults(fn=cmd_diagnose)

    s = sub.add_parser("search", help="подбор стратегий")
    common(s, True)
    s.add_argument("--workers", type=int, default=3, help="параллельных экземпляров ciadpi")
    s.add_argument("--site-concurrency", type=int, default=5)
    s.add_argument("--repeats", type=int, default=2)
    s.add_argument("--max-candidates", type=int, default=400)
    s.add_argument("--top", type=int, default=15, help="сколько строк в strategies.txt")
    s.add_argument("--out", default="results")
    s.add_argument("--resume", help="каталог прошлого запуска для продолжения")
    s.add_argument("--no-verify", action="store_true",
                   help="не перепроверять лучшие варианты по всем URL сервисов")
    s.add_argument("--pre-config", metavar="PATH",
                   help="файл с готовыми стратегиями (по одной на строку): проверить их до поиска")
    s.add_argument("--corpus", metavar="PATH", help="файл с чужими стратегиями (по одной на строку)")
    s.add_argument("--corpus-budget", type=int, default=300,
                   help="сколько кандидатов потратить на этапы по корпусу")
    s.add_argument("--seed", type=int, default=0, help="сид генератора случайных чисел")
    s.set_defaults(fn=cmd_search)

    e = sub.add_parser("eval", help="проверка одной стратегии: eval [опции] -- <аргументы ciadpi>")
    common(e, True)
    e.add_argument("--repeats", type=int, default=2)
    e.add_argument("strategy", nargs=argparse.REMAINDER)
    e.set_defaults(fn=cmd_eval)
    return p


def _utf8_stdio() -> None:
    """Перенаправленный вывод на Windows иначе уходит в cp1251 и ломает кириллицу."""
    if os.name != "nt":
        return
    for stream in (sys.stdout, sys.stderr):
        try:
            if not stream.isatty():
                stream.reconfigure(encoding="utf-8")
        except (AttributeError, ValueError, OSError):
            pass


def main(argv=None) -> int:
    _utf8_stdio()
    args = build_parser().parse_args(argv)
    return args.fn(args)


if __name__ == "__main__":
    sys.exit(main())
