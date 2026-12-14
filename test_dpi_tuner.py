"""Офлайн-тесты: сеть и настоящий ciadpi не нужны.  Запуск: python -m unittest -v"""
import functools
import io
import os
import socket
import stat
import struct
import sys
import tempfile
import threading
import types
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest import mock

import dpi_tuner as dt
import strategy_lang as sl


# ---------- генератор и валидация ----------
class StrategyTests(unittest.TestCase):
    def test_position_repeats(self):
        self.assertEqual(dt.parse_pos("3:5+sm"), (3, ":5+sm"))
        self.assertEqual(dt.parse_pos("1:3:5+sm"), (1, ":3:5+sm"))
        self.assertIsNone(dt.POS_RE.fullmatch("1:"))
        self.assertIsNone(dt.POS_RE.fullmatch("abc"))

    def test_descending_positions_rejected(self):
        bad = (("--disorder", "3"), ("--split", "1"))
        self.assertFalse(dt.is_valid(bad))
        self.assertTrue(dt.is_valid(dt.canon((("--disorder", "3"), ("--split", "1")))))

    def test_same_position_rejected(self):
        self.assertFalse(dt.is_valid((("--split", "1"), ("--disorder", "1"))))

    def test_mixed_suffix_allowed(self):
        self.assertTrue(dt.is_valid((("--split", "1"), ("--disorder", "3+s"))))

    def test_only_one_fake_and_tlsrec(self):
        f1, f2 = ("--fake", "-1", "--ttl", "5"), ("--fake", "1", "--ttl", "8")
        self.assertFalse(dt.is_valid((f1, f2)))
        self.assertFalse(dt.is_valid((("--tlsrec", "1+s"), ("--tlsrec", "3+s"))))

    def test_base_options_unique_and_valid_alone(self):
        opts = dt.base_options()
        self.assertEqual(len(opts), len(set(opts)))
        self.assertTrue(all(dt.is_valid((o,)) for o in opts))

    def test_mutate_position_and_ttl(self):
        out = dt.mutate_option(("--fake", "-1", "--ttl", "8"))
        self.assertIn(("--fake", "-1", "--ttl", "9"), out)
        self.assertIn(("--fake", "-1", "--ttl", "6"), out)
        self.assertIn(("--fake", "-2", "--ttl", "8"), out)
        self.assertNotIn(("--fake", "0", "--ttl", "8"), out)

    def test_presets_keep_order_and_fmt(self):
        s = dt.PRESETS[1]
        self.assertEqual(dt.fmt(s),
                         "--split 1 --disorder 3+s --mod-http=h,d --auto=torst --tlsrec 1+s")

    def test_stacked_position_flags_parsed(self):
        self.assertEqual(dt.parse_pos("1+se"), (1, "+se"))
        self.assertEqual(dt.parse_pos("-5+se"), (-5, "+se"))
        self.assertEqual(dt.parse_pos("3+sm"), (3, "+sm"))
        self.assertIsNone(dt.parse_pos("1+x"))
        self.assertIsNone(dt.parse_pos("abc"))

    def test_fake_modifier_requires_fake(self):
        sni = ("--fake-sni", "google.com")
        self.assertFalse(dt.is_valid((sni,)))
        self.assertTrue(dt.is_valid((("--fake", "-1", "--ttl", "8"), sni)))

    def test_canon_puts_fake_modifier_right_after_fake(self):
        s = dt.canon((("--tlsrec", "-5+se"), ("--fake-sni", "google.com"),
                      ("--fake", "-1", "--ttl", "8")))
        self.assertEqual(s, (("--fake", "-1", "--ttl", "8"), ("--fake-sni", "google.com"),
                             ("--tlsrec", "-5+se")))

    def test_long_chain_is_valid(self):
        long = (("--oob", "1"), ("--tlsrec", "-5+se"), ("--disorder", "3"),
                ("--fake", "-1", "--ttl", "8"), ("--fake-sni", "google.com"),
                ("--fake-tls-mod", "rand"), ("--split", "1+s"), ("--split", "6+s"),
                ("--split", "12+s"), ("--split", "20+s"))
        self.assertEqual(len(long), 10)
        self.assertTrue(dt.is_valid(long))

    def test_chains_are_valid_and_long(self):
        ch = dt.chains()
        self.assertTrue(ch)
        self.assertTrue(all(dt.is_valid(s) for s in ch))
        self.assertEqual(len(ch), len(set(ch)))
        self.assertTrue(any(len([o for o in s if dt.kind(o) == "split"]) >= 6 for s in ch))

    def test_max_options_boundary(self):
        sixteen = tuple(("--oob", str(i)) for i in range(1, 17))
        self.assertTrue(dt.is_valid(sixteen))
        self.assertFalse(dt.is_valid(sixteen + (("--split", "99"),)))

    def test_chains_cover_phone_length(self):
        # конфигурации с телефона длиннее восьми параметров, генератор должен уметь столько же
        ch = dt.chains()
        self.assertTrue(any(len(s) >= 10 for s in ch))


class AutoLayerTests(unittest.TestCase):
    def test_is_valid_allows_auto_groups(self):
        s = (("--oob", "1"), ("--tlsrec", "-5+se"), ("--auto", "t,r,s"),
             ("--disorder", "1"), ("--fake", "-1"), ("--fake-sni", "google.com"),
             ("--fake-tls-mod", "rand"))
        self.assertTrue(dt.is_valid(s))

    def test_auto_needs_group_after_it(self):
        self.assertFalse(dt.is_valid((("--tlsrec", "1+s"), ("--auto", "t,r,s"))))
        self.assertFalse(dt.is_valid((("--auto", "t,r,s"), ("--tlsrec", "1+s"),
                                      ("--auto", "torst"))))

    def test_auto_groups_are_checked_separately(self):
        # одинаковые позиции в разных группах допустимы, в одной — нет
        self.assertTrue(dt.is_valid((("--disorder", "1"), ("--auto", "t,r,s"),
                                     ("--disorder", "1"))))
        self.assertFalse(dt.is_valid((("--disorder", "1"), ("--disorder", "1"))))

    def test_presets_with_auto_get_timeout(self):
        # без -T триггер таймаута не срабатывает, и вторая группа параметров не применяется
        with_auto = [p for p in dt.presets() if any(dt.is_auto(o) for o in p)]
        self.assertTrue(with_auto)
        self.assertTrue(all(dt.AUTO_TIMEOUT in p for p in with_auto))

    def test_short_auto_token_is_recognized(self):
        self.assertTrue(dt.is_auto(("-At,r,s",)))
        self.assertTrue(dt.is_auto(("--auto", "t,r,s")))
        self.assertFalse(dt.is_auto(("--tlsrec", "1")))

    def test_auto_layers_compose_main_and_backup(self):
        a = (("--tlsrec", "1+s"),)
        b = (("--fake", "-1", "--ttl", "8"),)
        s = dt.Searcher(FakeProvider(), dt.Config(max_candidates=10), log=lambda m: None)
        s.scores = {a: dt.Score(a, "full", 10, 10, {"youtube": [10, 10]}, 100.0, 1.0),
                    b: dt.Score(b, "full", 8, 10, {"youtube": [8, 10]}, 100.0, 1.0)}
        layers = s.auto_layers(3)
        self.assertTrue(layers)
        self.assertTrue(all(dt.is_valid(x) for x in layers))
        # без -T триггер таймаута не срабатывает, поэтому он добавляется всегда
        self.assertTrue(all(dt.AUTO_TIMEOUT in x for x in layers))
        self.assertIn(a + (("--auto", "t,r,s"),) + b + (dt.AUTO_TIMEOUT,), layers)

    def test_auto_layers_need_two_strategies(self):
        a = (("--tlsrec", "1+s"),)
        s = dt.Searcher(FakeProvider(), dt.Config(max_candidates=10), log=lambda m: None)
        s.scores = {a: dt.Score(a, "full", 10, 10, {"youtube": [10, 10]}, 100.0, 1.0)}
        self.assertEqual(s.auto_layers(3), [])

    def test_run_tries_two_layer_strategies(self):
        s = dt.Searcher(FakeProvider(), dt.Config(max_candidates=300), log=lambda m: None)
        s.run()
        self.assertTrue([st for st in s.scores if any(dt.is_auto(o) for o in st)])


class EvaluateFullTests(unittest.TestCase):
    def test_full_check_uses_all_targets_and_no_screen(self):
        calls = []

        def checker(host, port, **kw):
            calls.append(host)
            return dt.CheckResult(True, "ok", "body", 1.0, 200)

        class FakeEngine:
            def __init__(self, *a, **k):
                pass

            def __enter__(self):
                return self

            def __exit__(self, *exc):
                return False

        targets = [dt.Target("youtube", "a.test"), dt.Target("discord", "b.test")]
        ev = dt.RealEvaluator(dt.Config(repeats=2), targets, None,
                              log=lambda m: None, checker=checker)
        with mock.patch.object(dt, "Engine", FakeEngine):
            sc = ev.evaluate_full((("--tlsrec", "1+s"),))
        self.assertEqual(sc.stage, "verify")
        self.assertEqual((sc.ok, sc.total), (4, 4))
        self.assertEqual(sorted(calls), ["a.test", "a.test", "b.test", "b.test"])


# ---------- платформа: --md5sig есть только в Linux-сборке ciadpi ----------
class PlatformTests(unittest.TestCase):
    def test_md5sig_filtered_when_unsupported(self):
        with mock.patch.object(dt, "md5sig_supported", lambda: False):
            self.assertFalse(any("--md5sig" in o for o in dt.base_options()))
            self.assertFalse(any("--md5sig" in o for p in dt.presets() for o in p))

    def test_md5sig_generated_when_supported(self):
        with mock.patch.object(dt, "md5sig_supported", lambda: True):
            self.assertTrue(any("--md5sig" in o for o in dt.base_options()))
            self.assertTrue(any("--md5sig" in o for p in dt.presets() for o in p))

    def test_searcher_does_not_spend_budget_on_md5sig(self):
        ev = FakeProvider()
        with mock.patch.object(dt, "md5sig_supported", lambda: False):
            s = dt.Searcher(ev, dt.Config(max_candidates=60), log=lambda m: None)
            s.run()
        self.assertFalse([o for st in s.scores for o in st if "--md5sig" in o])


# ---------- какие цели идут в поиск ----------
class TargetSelectionTests(unittest.TestCase):
    def test_connect_failures_are_not_searched(self):
        ok = dt.CheckResult(True, "ok", "body", 10.0, 200)
        dns = dt.CheckResult(False, "dns", "connect", 0.0)
        tcp = dt.CheckResult(False, "timeout", "connect", 4000.0)
        tls = dt.CheckResult(False, "timeout", "tls", 4000.0)
        rows = [(dt.Target("control", "c.test"), ok),
                (dt.Target("youtube", "available.test"), ok),
                (dt.Target("youtube", "nodns.test"), dns),
                (dt.Target("telegram", "noip.test"), tcp),
                (dt.Target("discord", "blocked.test"), tls)]
        blocked, hopeless = dt.pick_search_targets(rows)
        self.assertEqual([t.host for t, _ in blocked], ["blocked.test"])
        self.assertEqual([t.host for t, _ in hopeless], ["nodns.test", "noip.test"])


# ---------- поиск на фальшивом «провайдере» ----------
class FakeProvider:
    """Работает только fake с TTL 6 или 7; TTL 5 и 8 дают частичный результат."""
    def __init__(self):
        self.calls = 0

    @staticmethod
    def cov(strategy):
        for o in strategy:
            if o[0] == "--fake" and "--ttl" in o:
                ttl = int(o[o.index("--ttl") + 1])
                return {6: 1.0, 7: 1.0, 5: 0.3, 8: 0.3}.get(ttl, 0.0)
        return 0.0

    def evaluate_batch(self, strategies):
        out = []
        for s in strategies:
            self.calls += 1
            c = self.cov(s)
            if c == 0:
                out.append(dt.Score(s, "screen", 0, 6))
            else:
                out.append(dt.Score(s, "full", round(c * 10), 10, {"youtube": [round(c * 10), 10]},
                                    100.0, 1.0))
        return out


class SearchTests(unittest.TestCase):
    def test_corpus_search_with_real_searcher(self):
        class CorpusProvider(FakeProvider):
            @staticmethod
            def cov(strategy):
                # Корпус хранит fake и TTL отдельно, а FakeProvider ждёт их в одном Option.
                for group in sl.split_groups(strategy):
                    fake = tuple(dt.flatten(o for o in group.opts if o[0] in ("--fake", "--ttl")))
                    if fake and fake[0] == "--fake" and "--ttl" in fake:
                        return FakeProvider.cov((fake,))
                return 0.0

        ev = CorpusProvider()
        cfg = dt.Config(max_candidates=90)
        logs = []
        searcher = dt.Searcher(ev, cfg, log=logs.append)
        searcher._eval([sl.parse("-d1")])
        used_before = searcher.used
        candidate = sl.parse("-f-1 -t6 -r5 -r6+sh -At,r,s -s3:5+sm")
        self.assertFalse(dt.is_valid(candidate))
        ranked = sl.corpus_search(searcher, [candidate], seed=7, budget=70)

        self.assertEqual(searcher.scores[candidate].stage, "full")
        self.assertEqual(ranked, searcher.ranked())
        self.assertEqual(ranked[0].coverage, 1.0)
        self.assertEqual(ranked[0].majority_services, 1)
        self.assertLess(len(ranked[0].strategy), len(candidate))
        self.assertEqual(searcher.used, ev.calls)
        self.assertEqual(searcher.used, len(searcher.scores))
        self.assertLessEqual(searcher.used - used_before, 70)
        self.assertLessEqual(searcher.used, cfg.max_candidates)
        self.assertTrue(any(msg.startswith("Упрощение") for msg in logs))

    def test_refinement_finds_hidden_ttl(self):
        ev = FakeProvider()
        cfg = dt.Config(max_candidates=300)
        s = dt.Searcher(ev, cfg, log=lambda m: None)
        ranked = s.run()
        self.assertTrue(ranked)
        best = ranked[0]
        self.assertEqual(best.coverage, 1.0)
        ttl = int(best.strategy[0][best.strategy[0].index("--ttl") + 1])
        self.assertIn(ttl, (6, 7))
        self.assertLessEqual(ev.calls, cfg.max_candidates)

    def test_budget_is_respected(self):
        ev = FakeProvider()
        s = dt.Searcher(ev, dt.Config(max_candidates=10), log=lambda m: None)
        s.run()
        self.assertLessEqual(ev.calls, 10)

    def test_no_repeat_evaluations_with_seed(self):
        ev = FakeProvider()
        s1 = dt.Searcher(ev, dt.Config(max_candidates=40), log=lambda m: None)
        s1.run()
        first = ev.calls
        ev2 = FakeProvider()
        s2 = dt.Searcher(ev2, dt.Config(max_candidates=40), log=lambda m: None, seed=s1.scores)
        s2.run()
        self.assertLessEqual(ev2.calls, first)  # уже оценённое не повторяется

    def test_growth_builds_long_chains(self):
        """fake даёт 4/10, полностью — только связка fake + fake-sni + tlsrec. Её должно найти наращивание."""
        class Ev:
            def evaluate_batch(self, strategies):
                out = []
                for s in strategies:
                    has_fake = any(o[0] == "--fake" for o in s)
                    has_sni = ("--fake-sni", "google.com") in s
                    has_tls = any(o[0] == "--tlsrec" for o in s)
                    ok = 10 if (has_fake and has_sni and has_tls) else (4 if has_fake else 0)
                    stage = "full" if ok else "screen"
                    out.append(dt.Score(s, stage, ok, 10, {"youtube": [ok, 10]}, 100.0, 1.0))
                return out

        s = dt.Searcher(Ev(), dt.Config(max_candidates=400), log=lambda m: None)
        ranked = s.run()
        self.assertTrue(ranked)
        best = ranked[0]
        self.assertEqual(best.coverage, 1.0)
        self.assertIn(("--fake-sni", "google.com"), best.strategy)
        self.assertGreater(len(best.strategy), 2)
        self.assertTrue(dt.is_valid(best.strategy))
        # ключ по-прежнему предпочитает простоту при равном покрытии
        for other in ranked[1:]:
            if (other.coverage, other.stability) == (best.coverage, best.stability):
                self.assertLessEqual(len(best.strategy), len(other.strategy))

    def test_search_finds_split_chain(self):
        """Одиночный split ничего не даёт, цепочка из 6 позиций работает — шаблоны должны её проверить."""
        class Ev:
            def evaluate_batch(self, strategies):
                out = []
                for s in strategies:
                    n = sum(1 for o in s if dt.kind(o) == "split")
                    ok = 10 if n >= 6 else (2 if n else 0)
                    out.append(dt.Score(s, "full" if ok else "screen", ok, 10,
                                        {"youtube": [ok, 10]}, 100.0, 1.0))
                return out

        s = dt.Searcher(Ev(), dt.Config(max_candidates=400), log=lambda m: None)
        best = s.run()[0]
        self.assertEqual(best.coverage, 1.0)
        self.assertGreaterEqual(len([o for o in best.strategy if dt.kind(o) == "split"]), 6)

    def test_ranking_prefers_simpler_on_tie(self):
        a = dt.Score((("--disorder", "1"),), "full", 10, 10, {}, 200.0, 1.0)
        b = dt.Score((("--disorder", "1"), ("--tlsrec", "1+s")), "full", 10, 10, {}, 100.0, 1.0)
        self.assertLess(a.key, b.key)

    def test_majority_services_counts_services_not_urls(self):
        # 2 сервиса проходят большинством, третий — нет
        s = dt.Score((("--tlsrec", "2+s"),), "full", 19, 34,
                     {"youtube": [8, 13], "discord": [11, 21], "googlevideo": [0, 19]},
                     200.0, 1.0)
        self.assertEqual(s.majority_services, 2)
        self.assertTrue(s.is_majority("youtube"))
        self.assertTrue(s.is_majority("discord"))
        self.assertFalse(s.is_majority("googlevideo"))

    def test_half_is_not_majority(self):
        s = dt.Score((), "full", 2, 4, {"discord": [2, 4]}, 100.0, 1.0)
        self.assertFalse(s.is_majority("discord"))
        self.assertEqual(s.majority_services, 0)

    def test_ranking_prefers_more_working_services(self):
        # меньше URL всего, но работают 2 сервиса из 3 — важнее, чем 1 сервис целиком
        two = dt.Score((), "full", 19, 34,
                       {"youtube": [8, 13], "discord": [11, 21], "googlevideo": [0, 19]},
                       200.0, 1.0)
        one = dt.Score((), "full", 13, 34,
                       {"youtube": [13, 13], "discord": [0, 21], "googlevideo": [0, 19]},
                       100.0, 1.0)
        self.assertLess(two.key, one.key)


# ---------- check_site на mock SOCKS5 (без TLS) ----------
def mock_socks(behavior):
    srv = socket.socket()
    srv.bind(("127.0.0.1", 0))
    srv.listen(5)

    def loop():
        while True:
            try:
                conn, _ = srv.accept()
            except OSError:
                return
            threading.Thread(target=handle, args=(conn,), daemon=True).start()

    def handle(conn):
        try:
            conn.recv(3)
            conn.sendall(b"\x05\x00")
            head = conn.recv(4)
            n = conn.recv(1)[0]
            conn.recv(n + 2)
            conn.sendall(b"\x05\x00\x00\x01" + b"\x00" * 6)
            behavior(conn)
        finally:
            conn.close()

    threading.Thread(target=loop, daemon=True).start()
    return srv


def drain_request(conn):
    conn.settimeout(2)
    data = b""
    while b"\r\n\r\n" not in data:
        data += conn.recv(1024)


class CheckSiteTests(unittest.TestCase):
    def run_check(self, behavior, timeout=1.0):
        srv = mock_socks(behavior)
        try:
            return dt.check_site("example.test", 80, proxy=srv.getsockname(), timeout=timeout,
                                 tls=False)
        finally:
            srv.close()

    def test_ok(self):
        def b(c):
            drain_request(c)
            c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello")
        r = self.run_check(b)
        self.assertTrue(r.ok, r)
        self.assertEqual(r.status, 200)

    def test_short_read(self):
        def b(c):
            drain_request(c)
            c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nabc")
        r = self.run_check(b)
        self.assertFalse(r.ok)
        self.assertEqual(r.reason, "short_read")

    def test_bad_http(self):
        def b(c):
            drain_request(c)
            c.sendall(b"garbage garbage\r\n\r\n")
        self.assertEqual(self.run_check(b).reason, "bad_http")

    def test_reset(self):
        def b(c):
            drain_request(c)
            c.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
            c.close()
        self.assertEqual(self.run_check(b).reason, "reset")

    def test_timeout(self):
        def b(c):
            drain_request(c)
            threading.Event().wait(2)
        r = self.run_check(b, timeout=0.5)
        self.assertEqual((r.reason, r.stage), ("timeout", "http"))

    def test_eof_before_response(self):
        def b(c):
            drain_request(c)
        self.assertEqual(self.run_check(b).reason, "eof")

    def test_204_needs_no_body(self):
        def b(c):
            drain_request(c)
            c.sendall(b"HTTP/1.1 204 No Content\r\n\r\n")
        self.assertTrue(self.run_check(b).ok)


# ---------- Engine на фальшивом бинарнике ----------
FAKE_BIN = """#!{py}
import socket, sys, time
a = sys.argv[1:]
if "--bad" in a:
    sys.stderr.write("unknown option\\n"); sys.exit(2)
port = int(a[a.index("--port") + 1])
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", port)); s.listen(5)
time.sleep(30)
"""


@unittest.skipIf(os.name == "nt", "фальшивый бинарник использует shebang")
class EngineTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.bin = Path(self.tmp.name) / "fake_ciadpi"
        self.bin.write_text(FAKE_BIN.format(py=sys.executable))
        self.bin.chmod(self.bin.stat().st_mode | stat.S_IEXEC)

    def tearDown(self):
        self.tmp.cleanup()

    def free_port(self):
        s = socket.socket()
        s.bind(("127.0.0.1", 0))
        p = s.getsockname()[1]
        s.close()
        return p

    def test_starts_and_stops(self):
        port = self.free_port()
        with dt.Engine(str(self.bin), port, ["--disorder", "1"]) as e:
            socket.create_connection(("127.0.0.1", port), timeout=1).close()
            proc = e.proc
        self.assertIsNotNone(proc.poll())

    def test_invalid_args_raise(self):
        with self.assertRaises(dt.EngineError) as cm:
            with dt.Engine(str(self.bin), self.free_port(), ["--bad"]):
                pass
        self.assertIn("unknown option", str(cm.exception))

    def test_busy_port_detected(self):
        srv = socket.socket()
        srv.bind(("127.0.0.1", 0))
        srv.listen(1)
        with self.assertRaises(dt.EngineError):
            with dt.Engine(str(self.bin), srv.getsockname()[1], []):
                pass
        srv.close()

    def test_missing_binary(self):
        with self.assertRaises(dt.EngineError):
            with dt.Engine("/nonexistent/ciadpi", self.free_port(), []):
                pass


# ---------- сквозной тест: RealEvaluator + Searcher + фальшивый ciadpi-прокси ----------
FAKE_PROXY = """#!{py}
import os, socket, sys, threading
a = sys.argv[1:]
port = int(a[a.index("--port") + 1])
works = "--disorder" in a          # «обход» работает только с --disorder
http_port = int(os.environ["DPI_FAKE_HTTP_PORT"])

def rd(c, n):
    b = b""
    while len(b) < n:
        x = c.recv(n - len(b))
        if not x: raise EOFError
        b += x
    return b

def pipe(src, dst):
    try:
        while True:
            d = src.recv(4096)
            if not d: break
            dst.sendall(d)
    except OSError: pass
    for s in (src, dst):
        try: s.shutdown(socket.SHUT_RDWR)
        except OSError: pass

def handle(c):
    try:
        rd(c, 3); c.sendall(b"\\x05\\x00")
        rd(c, 4); n = rd(c, 1)[0]; rd(c, n + 2)
        if not works:
            c.close(); return
        up = socket.create_connection(("127.0.0.1", http_port))
        c.sendall(b"\\x05\\x00\\x00\\x01" + b"\\x00" * 6)
        threading.Thread(target=pipe, args=(up, c), daemon=True).start()
        pipe(c, up)
    except Exception:
        pass
    finally:
        c.close()

s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", port)); s.listen(50)
while True:
    c, _ = s.accept()
    threading.Thread(target=handle, args=(c,), daemon=True).start()
"""


@unittest.skipIf(os.name == "nt", "фальшивый бинарник использует shebang")
class EndToEndTests(unittest.TestCase):
    def test_search_finds_disorder_with_real_pipeline(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        binp = Path(tmp.name) / "fake_ciadpi"
        binp.write_text(FAKE_PROXY.format(py=sys.executable))
        binp.chmod(binp.stat().st_mode | stat.S_IEXEC)

        http = socket.socket()
        http.bind(("127.0.0.1", 0))
        http.listen(50)
        self.addCleanup(http.close)

        def serve():
            while True:
                try:
                    c, _ = http.accept()
                except OSError:
                    return
                def h(c=c):
                    c.recv(4096)
                    c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
                    c.close()
                threading.Thread(target=h, daemon=True).start()
        threading.Thread(target=serve, daemon=True).start()
        os.environ["DPI_FAKE_HTTP_PORT"] = str(http.getsockname()[1])
        self.addCleanup(os.environ.pop, "DPI_FAKE_HTTP_PORT", None)

        s = socket.socket()
        s.bind(("127.0.0.1", 0))
        base = s.getsockname()[1]
        s.close()
        cfg = dt.Config(ciadpi=str(binp), workers=2, site_concurrency=3, repeats=1,
                        timeout=1.0, max_candidates=80, port_base=base)
        targets = [dt.Target("youtube", "a.test"), dt.Target("youtube", "b.test"),
                   dt.Target("discord", "c.test")]
        out = Path(tmp.name) / "out"
        out.mkdir()
        ev = dt.RealEvaluator(cfg, targets, out / "results.jsonl", log=lambda m: None,
                              checker=functools.partial(dt.check_site, tls=False))
        searcher = dt.Searcher(ev, cfg, log=lambda m: None)
        ranked = searcher.run()
        self.assertTrue(ranked)
        self.assertEqual(ranked[0].coverage, 1.0)
        self.assertTrue(any(o[0] == "--disorder" for o in ranked[0].strategy))
        # без --disorder ничего не работает, такие стратегии отсеяны на скрининге
        bad = [s for s in searcher.scores.values()
               if not any(o[0] == "--disorder" for o in s.strategy) and s.stage == "full"]
        self.assertEqual(bad, [])
        dt.export(out, searcher.scores, ["youtube", "discord"], top=5)
        first = (out / "strategies.txt").read_text().splitlines()[0]
        self.assertIn("--disorder", first)
        # resume: прошлые результаты читаются и повторно не оцениваются
        seed = dt.load_jsonl(out / "results.jsonl")
        self.assertEqual(set(seed), set(searcher.scores))


# ---------- экспорт ----------
class ExportTests(unittest.TestCase):
    def test_phone_file_formats_top_strategies_with_udp_per_group(self):
        legacy = (("-d1",), ("-a2",), ("--auto",), ("s",), ("--tlsrec",), ("1+s",))
        merged = (("--fake", "-1", "--ttl", "8"),)
        lower_ranked = (("--split", "3"),)
        scores = {strategy: dt.Score(strategy, "full", ok, 10)
                  for strategy, ok in [(lower_ranked, 2), (merged, 6), (legacy, 9)]}
        with tempfile.TemporaryDirectory() as d:
            out = Path(d)
            dt.export(out, scores, [], top=2)
            self.assertEqual((out / "strategies_phone.txt").read_text(encoding="utf-8"),
                             "-d1 -a1 -As -r1+s -a1\n-f-1 -t8 -a1\n")
            self.assertEqual((out / "strategies.txt").read_text(encoding="utf-8"),
                             "-d1 -a2 --auto s --tlsrec 1+s\n--fake -1 --ttl 8\n")

    def test_phone_file_skips_unrecognized_options_without_breaking_export(self):
        strategy = (("--no-udp",), ("-d1",))
        scores = {strategy: dt.Score(strategy, "full", 1, 1)}
        with tempfile.TemporaryDirectory() as d, redirect_stdout(io.StringIO()) as stdout:
            out = Path(d)
            dt.export(out, scores, [], top=1)
            self.assertEqual((out / "strategies_phone.txt").read_text(encoding="utf-8"), "")
            self.assertEqual((out / "strategies.txt").read_text(encoding="utf-8"), "--no-udp -d1\n")
            self.assertIn("неизвестный ключ --no-udp", stdout.getvalue())

    def test_files(self):
        s1 = dt.Score((("--disorder", "1"),), "full", 9, 10,
                      {"youtube": [5, 5], "discord": [4, 5]}, 120.0, 1.0)
        s2 = dt.Score((("--fake", "-1", "--ttl", "8"),), "full", 5, 10,
                      {"youtube": [0, 5], "discord": [5, 5]}, 150.0, 1.0)
        s3 = dt.Score((("--split", "2"),), "screen", 0, 6)
        scores = {s.strategy: s for s in (s1, s2, s3)}
        with tempfile.TemporaryDirectory() as d:
            out = Path(d)
            dt.export(out, scores, ["youtube", "discord"], top=15)
            lines = (out / "strategies.txt").read_text().splitlines()
            self.assertEqual(lines, ["--disorder 1", "--fake -1 --ttl 8"])
            by_group = (out / "by_group.txt").read_text()
            self.assertIn("youtube\t100%\tработает\t--disorder 1", by_group)
            self.assertIn("discord\t100%\tработает\t--fake -1 --ttl 8", by_group)
            comb = (out / "combined.txt").read_text().strip()
            self.assertEqual(comb, '-H:"{list:youtube}" --disorder 1 -An '
                                   '-H:"{list:discord}" --fake -1 --ttl 8')
            self.assertTrue((out / "report.csv").exists())

    def test_jsonl_roundtrip(self):
        s = dt.Score((("--disorder", "1"), ("--tlsrec", "1+s")), "full", 3, 4,
                     {"g": [3, 4]}, 10.0, 0.5, {"timeout@tls": 1})
        self.assertEqual(dt.Score.from_json(s.to_json()), s)

    def test_combined_requires_strict_majority(self):
        half = dt.Score((("--split", "1"),), "full", 1, 2, {"discord": [1, 2]}, 100.0, 1.0)
        with tempfile.TemporaryDirectory() as d:
            out = Path(d)
            dt.export(out, {half.strategy: half}, ["discord"], top=5)
            self.assertEqual((out / "combined.txt").read_text().strip(), "")
            self.assertIn("меньшинство", (out / "by_group.txt").read_text())


# ---------- готовые конфигурации из файла ----------
class PreConfigTests(unittest.TestCase):
    def test_read_strategies_parses_short_syntax(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "pre.txt"
            p.write_text('# комментарий\n\n-d1 -s1+s -n "google.com" -a1\n\n-o1 -f-1\n',
                         encoding="utf-8")
            cfgs = dt.read_strategies(p)
        self.assertEqual(len(cfgs), 2)
        self.assertEqual(cfgs[0], (("-d1",), ("-s1+s",), ("-n",), ("google.com",), ("-a1",)))
        self.assertEqual(dt.fmt(cfgs[0]), "-d1 -s1+s -n google.com -a1")
        self.assertEqual(dt.flatten(cfgs[1]), ["-o1", "-f-1"])

    def test_known_configs_checked_fully_before_search(self):
        seen = []

        class Ev:
            def evaluate_batch(self, xs):
                seen.append(("batch", list(xs)))
                return [dt.Score(x, "screen", 0, 0) for x in xs]

            def evaluate_full(self, x, stage="verify"):
                seen.append(("full", x, stage))
                return dt.Score(x, "full", 5, 5, {"youtube": [5, 5]}, 100.0, 1.0)

        known = [(("-d1",), ("-s1+s",))]
        s = dt.Searcher(Ev(), dt.Config(max_candidates=10), log=lambda m: None)
        s.eval_known(known)
        self.assertEqual(seen, [("full", known[0], "full")])
        s.run()
        batches = [xs for kind, xs in ((k, r[0]) for k, *r in seen if k == "batch")]
        self.assertTrue(all(known[0] not in xs for xs in batches))

    def test_known_respects_budget(self):
        class Ev:
            def evaluate_batch(self, xs):
                return [dt.Score(x, "full", 1, 1) for x in xs]

            def evaluate_full(self, x, stage="verify"):
                return dt.Score(x, "full", 1, 1)

        s = dt.Searcher(Ev(), dt.Config(max_candidates=2), log=lambda m: None)
        done = s.eval_known([(("-d1",),), (("-o1",),), (("-f-1",),)])
        self.assertEqual(len(done), 2)
        self.assertEqual(s.used, 2)

    def test_known_falls_back_to_batch_without_full(self):
        ev = FakeProvider()
        s = dt.Searcher(ev, dt.Config(max_candidates=10), log=lambda m: None)
        known = [(("--fake", "-1", "--ttl", "8"),)]
        s.eval_known(known)
        self.assertIn(known[0], s.scores)
        self.assertEqual(s.scores[known[0]].stage, "full")

    def test_short_config_counts_as_many_options(self):
        # «простота» = число параметров, иначе длинный конфиг выглядел бы простейшим
        long_cfg = dt.Score(tuple(("-d1",) for _ in range(10)), "full", 10, 10,
                            {"youtube": [10, 10]}, 300.0, 1.0)
        simple = dt.Score((("--tlsrec", "1+s"),), "full", 10, 10,
                          {"youtube": [10, 10]}, 300.0, 1.0)
        self.assertGreater(len(long_cfg.strategy), len(simple.strategy))
        self.assertLess(simple.key, long_cfg.key)


class CorpusCliTests(unittest.TestCase):
    def test_search_parser_corpus_options_and_defaults(self):
        parser = dt.build_parser()
        defaults = parser.parse_args(["search"])
        self.assertEqual((defaults.corpus, defaults.corpus_budget, defaults.seed), (None, 300, 0))
        explicit = parser.parse_args(["search", "--corpus", "c.txt", "--corpus-budget", "40",
                                      "--seed", "12"])
        self.assertEqual((explicit.corpus, explicit.corpus_budget, explicit.seed), ("c.txt", 40, 12))

    def run_search(self, root, extra_args, corpus_search=None):
        ok = dt.CheckResult(True, "ok", "http", 1)
        blocked = dt.CheckResult(False, "timeout", "tls", 1)
        rows = [(dt.Target("control", "control.test"), ok), (dt.Target("youtube", "blocked.test"), blocked)]
        args = ["search", "--out", str(root), "--max-candidates", "20", "--no-verify", *extra_args]
        parsed = dt.build_parser().parse_args(args)
        with mock.patch.object(dt, "baseline", return_value=rows), \
                mock.patch.object(dt, "Engine"), \
                mock.patch.object(dt, "check_site", return_value=ok), \
                mock.patch.object(dt, "RealEvaluator") as evaluator, \
                mock.patch.object(dt.Searcher, "run", autospec=True) as run, \
                mock.patch.object(sl, "corpus_search", side_effect=corpus_search) as run_corpus, \
                redirect_stdout(io.StringIO()) as stdout:
            self.assertEqual(parsed.fn(parsed), 0)
        return evaluator.call_args.args[0], run, run_corpus, stdout.getvalue()

    def test_search_runs_corpus_before_regular_search_and_adds_budget_once(self):
        def check_budget(searcher, corpus, *, seed, budget):
            self.assertEqual(searcher.cfg.max_candidates, 60)

        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            path = root / "corpus.txt"
            path.write_text("-d1 -a1\n-Z9\n", encoding="utf-8")
            cfg, run, run_corpus, output = self.run_search(
                root, ["--corpus", str(path), "--corpus-budget", "40", "--seed", "12"], check_budget)

        run.assert_called_once()
        searcher = run.call_args.args[0]
        self.assertIs(searcher.cfg, cfg)
        self.assertEqual(cfg.max_candidates, 60)
        run_corpus.assert_called_once_with(searcher, [sl.parse("-d1")], seed=12, budget=40)
        self.assertIn(f"{path}:2: пропущено (неизвестный ключ -Z)", output)
        self.assertIn("корпус 1 стратегий", output)

    def test_search_without_corpus_keeps_regular_budget(self):
        with tempfile.TemporaryDirectory() as d:
            cfg, run, run_corpus, _ = self.run_search(Path(d), ["--corpus-budget", "40", "--seed", "12"])
        run_corpus.assert_not_called()
        run.assert_called_once()
        self.assertEqual(cfg.max_candidates, 20)

    def test_corpus_interrupt_still_exports_scores(self):
        def interrupt(searcher, corpus, **kwargs):
            strategy = corpus[0]
            searcher.scores[strategy] = dt.Score(strategy, "full", 1, 1)
            raise KeyboardInterrupt

        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            path = root / "corpus.txt"
            path.write_text("-d1\n", encoding="utf-8")
            _, run, _, output = self.run_search(root, ["--corpus", str(path)], interrupt)
            run.assert_not_called()
            self.assertIn("Прервано, сохраняем найденное", output)
            (phone_file,) = root.glob("*/strategies_phone.txt")
            self.assertEqual(phone_file.read_text(encoding="utf-8"), "-d1 -a1\n")


# ---------- группы из каталога urls/ ----------
class UrlsDirTests(unittest.TestCase):
    def test_urls_dir_replaces_builtin_groups(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d)
            (p / "youtube.txt").write_text("# комментарий\nhttps://youtu.be/\ni.ytimg.com\n",
                                           encoding="utf-8")
            (p / "discord.txt").write_text("discord.com\n", encoding="utf-8")
            args = types.SimpleNamespace(groups=None, sites=None, urls=d)
            targets = dt._targets_from(args)
        self.assertEqual({t.group for t in targets}, {"control", "youtube", "discord"})
        self.assertIn(dt.Target("youtube", "youtu.be"), targets)
        self.assertIn(dt.Target("discord", "discord.com"), targets)

    def test_urls_dir_without_txt_fails(self):
        with tempfile.TemporaryDirectory() as d:
            args = types.SimpleNamespace(groups=None, sites=None, urls=d)
            with self.assertRaises(SystemExit):
                dt._targets_from(args)

    def test_sites_flag_keeps_builtin_groups(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "extra.txt"
            p.write_text("example.org\n", encoding="utf-8")
            args = types.SimpleNamespace(groups=None, sites=[f"extra={p}"], urls=None)
            groups = {t.group for t in dt._targets_from(args)}
        self.assertIn("extra", groups)
        self.assertIn("youtube", groups)


if __name__ == "__main__":
    unittest.main()
