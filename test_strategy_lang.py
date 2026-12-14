import random
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace

import strategy_lang as sl

# Строки из реального корпуса (byebyedpi-config.txt) — по одной на каждую особенность синтаксиса.
LINES = {
    "ladder5": '-f-200 -Qr -s3:5+sm -a1 -As -d1 -s4+sm -s8+sh -f-300 -d6+sh -a1 -At,r,s -o2 -f-30 '
               '-As -r5 -Mh -r6+sh -f-250 -s2:7+s -s3:6+sm -a1 -At,r,s -s3:5+sm -s6+s -s7:9+s -q30+sm -a1',
    "sni": '-n "google.com" -Qr -f-204 -s1:5+sm -a1 -As -d1 -s3+s -s5+s -q7 -a1',
    "multifake": '-n "google.com" -Qr -f-205 -a1 -As -d3 -q7 -o2 -f-43 -f-85 -f-165 -r5 -Mh -a1',
    "ladder4": '-o1 -a1 -At,r,s -f-1 -a1 -Ar,s -o1 -a1 -At -r1+s -f-1 -t6 -a1',
    "nme": '-f1+nme -t6 -a1',
    "long": '--fake -1 --ttl 8 --split 1+s --disorder 3+s -a1',
    "plain": '-d1 -s1+s -d3+s -s6+s -a1',
}


class ParseTests(unittest.TestCase):
    def test_short_forms(self):
        s = sl.parse('-n "google.com" -Qr -f-204 -s1:5+sm -At,r,s -T 1')
        self.assertEqual(s, (("--fake-sni", "google.com"), ("--fake-tls-mod", "r"),
                             ("--fake", "-204"), ("--split", "1:5+sm"),
                             ("--auto", "t,r,s"), ("-T", "1")))

    def test_long_and_eq_forms(self):
        self.assertEqual(sl.parse("--auto=torst --mod-http=h,d"),
                         (("--auto", "torst"), ("--mod-http", "h,d")))
        self.assertEqual(sl.parse("--fake -1 --ttl 8"), (("--fake", "-1"), ("--ttl", "8")))
        self.assertEqual(sl.parse("--timeout 3"), (("-T", "3"),))

    def test_flag_cluster_without_arg(self):
        self.assertEqual(sl.parse("-SY"), (("--md5sig",), ("--drop-sack",)))

    def test_errors(self):
        for bad in ("-Z1", "--nope 1", "-s", "stray", '-n "unclosed'):
            with self.assertRaises(sl.ParseError, msg=bad):
                sl.parse(bad)

    def test_round_trip_all_samples(self):
        for name, line in LINES.items():
            s = sl.parse(line)
            self.assertEqual(sl.parse(sl.fmt_short(s)), s, name)
            self.assertEqual(sl.parse(sl.fmt_long(s)), s, name)

    def test_pos(self):
        p = sl.Pos.parse("3:5+sm")
        self.assertEqual((p.offset, p.repeats, p.skip, p.flags), (3, 5, None, "+sm"))
        self.assertEqual(str(sl.Pos.parse("-200")), "-200")
        self.assertEqual(str(sl.Pos.parse("1:3:5+sm")), "1:3:5+sm")
        self.assertEqual(sl.Pos.parse("1+nme").flags, "+nme")
        self.assertIsNone(sl.Pos.parse("abc"))
        self.assertIsNone(sl.Pos.parse("1:"))


class GroupTests(unittest.TestCase):
    def test_groups_round_trip(self):
        for name, line in LINES.items():
            s = sl.clean(sl.parse(line))
            self.assertEqual(sl.join_groups(sl.split_groups(s)), s, name)

    def test_ladder_structure(self):
        g = sl.split_groups(sl.clean(sl.parse(LINES["ladder5"])))
        self.assertEqual([x.trigger for x in g], [None, "s", "t,r,s", "s", "t,r,s"])
        self.assertEqual(g[2].opts, (("--oob", "2"), ("--fake", "-30")))

    def test_leading_auto(self):
        s = sl.parse("-At,r,s -d1")
        g = sl.split_groups(s)
        self.assertEqual(len(g), 1)
        self.assertEqual(g[0].trigger, "t,r,s")
        self.assertEqual(sl.join_groups(g), s)

    def test_udp_is_stripped_and_restorable(self):
        s = sl.clean(sl.parse(LINES["ladder4"]))
        self.assertFalse(any(o[0] == "--udp-fake" for o in s))
        back = sl.with_udp_fake(s, 1)
        self.assertEqual(sum(o[0] == "--udp-fake" for o in back), len(sl.split_groups(s)))
        self.assertEqual(sl.strip_udp(back), s)

    def test_clean_splits_legacy_merged_options(self):
        legacy = (("--fake", "-1", "--ttl", "8"),)
        self.assertEqual(sl.clean(legacy), (("--fake", "-1"), ("--ttl", "8")))
        self.assertEqual(sl.clean((("--fake", "-1", "--md5sig"),)),
                         (("--fake", "-1"), ("--md5sig",)))

    def test_add_timeout(self):
        s = sl.parse("-d1 -At,r,s -f-1")
        self.assertEqual(sl.add_timeout(s)[-1], ("-T", "1"))
        self.assertEqual(sl.add_timeout(sl.add_timeout(s)), sl.add_timeout(s))
        only_s = sl.parse("-d1 -As -f-1")
        self.assertEqual(sl.add_timeout(only_s), only_s)      # триггер s таймаут не использует


class ValidityTests(unittest.TestCase):
    def test_corpus_lines_are_valid(self):
        for name, line in LINES.items():
            s = sl.clean(sl.parse(line))
            self.assertIsNone(sl.why_invalid(s), name)

    def test_relaxed_rules_allow_what_dpi_tuner_rejects(self):
        # несколько fake, несколько tlsrec, позиции не по возрастанию, повторы :N
        s = sl.clean(sl.parse("-f-43 -f-85 -r5 -r6+sh -s8+sh -d6+sh -s3:5+sm"))
        self.assertTrue(sl.syntax_ok(s))

    def test_rejects_garbage(self):
        self.assertIsNotNone(sl.why_invalid((("--split", "x"),)))
        self.assertIsNotNone(sl.why_invalid((("--ttl", "-3"),)))
        self.assertIsNotNone(sl.why_invalid((("--auto", "t,r,s"),)))          # пустая группа
        too_long = tuple(("--split", str(i + 1)) for i in range(sl.MAX_OPTS + 1))
        self.assertIsNotNone(sl.why_invalid(too_long))

    def test_repair_drops_orphan_fake_mods(self):
        s = sl.parse("-d1 -Qr -t6 -As -f-1 -Qr")
        self.assertEqual(sl.repair(s), sl.parse("-d1 -As -f-1 -Qr"))


class CorpusFileTests(unittest.TestCase):
    def test_load_corpus_skips_comments_dupes_and_reports_bad(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "c.txt"
            p.write_text("# комментарий\n\n-d1 -s1+s -a1\n-d1 -s1+s\n-Z9\n-s abc\n", encoding="utf-8")
            good, bad = sl.load_corpus(p)
        self.assertEqual(good, [sl.parse("-d1 -s1+s")])
        self.assertEqual([no for no, _ in bad], [5, 6])


class OperatorTests(unittest.TestCase):
    def setUp(self):
        self.corpus = [sl.clean(sl.parse(x)) for x in LINES.values()]
        self.v = sl.Vocab(self.corpus)

    def test_mutate_is_valid_different_and_deterministic(self):
        base = self.corpus[0]
        self.assertEqual(sl.mutate(base, random.Random(7), self.v),
                         sl.mutate(base, random.Random(7), self.v))
        rng = random.Random(1)
        for _ in range(300):
            src = rng.choice(self.corpus)
            m = sl.mutate(src, rng, self.v)
            self.assertIsNone(sl.why_invalid(m), sl.fmt_short(m))
            self.assertEqual(sl.repair(m), m)                 # нет «осиротевших» модификаторов
            self.assertNotEqual(m, src)

    def test_mutate_reaches_multi_group_and_new_values(self):
        rng = random.Random(3)
        seen_groups, seen = set(), set()
        for _ in range(400):
            m = sl.mutate(rng.choice(self.corpus), rng, self.v)
            seen_groups.add(len(sl.split_groups(m)))
            seen.add(m)
        self.assertTrue(max(seen_groups) >= 3)
        self.assertGreater(len(seen), 200)

    def test_jitter_never_produces_bare_zero(self):
        rng = random.Random(0)
        for _ in range(500):
            out = sl.jitter_pos("1", rng)
            p = sl.Pos.parse(out)
            self.assertIsNotNone(p)
            self.assertFalse(p.offset == 0 and not p.flags, out)

    def test_crossover_valid_and_trigger_fixed(self):
        rng = random.Random(5)
        for _ in range(200):
            a, b = rng.sample(self.corpus, 2)
            c = sl.crossover(a, b, rng, self.v)
            self.assertIsNone(sl.why_invalid(c))
            groups = sl.split_groups(c)
            self.assertTrue(all(g.trigger for g in groups[1:]))
            self.assertEqual(len(sl.split_groups(sl.join_groups(groups))), len(groups))

    def test_random_strategy_valid(self):
        rng = random.Random(9)
        for _ in range(200):
            s = sl.random_strategy(self.v, rng)
            self.assertIsNone(sl.why_invalid(s), sl.fmt_short(s))

    def test_ladders(self):
        bricks = [g for s in self.corpus for g in sl.split_groups(s) if g.opts][:12]
        out = sl.ladders(bricks, self.v, limit=24)
        self.assertTrue(0 < len(out) <= 24)
        self.assertEqual(len(set(out)), len(out))
        for s in out:
            self.assertGreaterEqual(len(sl.split_groups(s)), 2)
            self.assertIsNone(sl.why_invalid(s))
            if any(sl._has_t(g.trigger) for g in sl.split_groups(s)):
                self.assertIn(("-T", "1"), s)

    def test_simplify_candidates(self):
        s = sl.parse("-d1 -s3 -As -f-1 -Qr")
        c = sl.simplify_candidates(s)
        self.assertIn(sl.parse("-d1 -s3"), c)                         # убрана группа целиком
        self.assertIn(sl.parse("-d1 -As -f-1 -Qr"), c)                # убран -s3
        self.assertIn(sl.parse("-d1 -s3 -As -f-1"), c)                # убран -Qr
        self.assertNotIn(s, c)
        self.assertEqual(len(c), len(set(c)))


# ---- заглушка Searcher: тот же интерфейс, что использует corpus_search ----
class StubScore:
    def __init__(self, strategy, ok, total=10, stage="full"):
        self.strategy, self.ok, self.total, self.stage = strategy, ok, total, stage
        self.coverage = ok / total
        self.majority_services = 1 if ok * 2 > total else 0
        self.key = (-self.majority_services, -round(self.coverage, 6), -1.0, len(strategy), 100.0)


class StubSearcher:
    """ok=10 у стратегии с >=2 группами и tlsrec ровно на позиции 7. Чем ближе позиция к 7,
    тем выше балл (градиент, как у реального покрытия). В корпусе позиции 7 нет, поэтому из его
    групп и лестниц оптимум не собрать: нужны мутации и доводка. Остальное — холостой ход,
    его должно выбросить упрощение."""

    def __init__(self, cap):
        self.scores, self.used, self.logs = {}, 0, []
        self.cfg = SimpleNamespace(max_candidates=cap)

    def log(self, m):
        self.logs.append(m)

    @staticmethod
    def quality(s):
        gs = sl.split_groups(s)
        offs = [sl.Pos.parse(o[1]).offset for g in gs for o in g.opts if o[0] == "--tlsrec"]
        rec = max((max(0, 6 - abs(o - 7)) for o in offs if o > 0), default=0)
        return rec + (4 if len(gs) > 1 else 0)

    def _eval(self, cands, validate=True):
        out, seen = [], set()
        for c in cands:
            if c in self.scores or c in seen or self.used >= self.cfg.max_candidates:
                continue
            seen.add(c)
            self.used += 1
            sc = StubScore(c, self.quality(c))
            self.scores[c] = sc
            out.append(sc)
        return out

    def ranked(self):
        return sorted((s for s in self.scores.values() if s.stage == "full" and s.ok > 0),
                      key=lambda s: s.key)


class CorpusSearchTests(unittest.TestCase):
    def setUp(self):
        self.corpus = [sl.clean(sl.parse(x)) for x in LINES.values()]

    def test_finds_optimum_simplifies_and_respects_budget(self):
        # Без мутаций оптимум недостижим: убеждаемся, что корпус и его лестницы его не дают.
        probe = StubSearcher(cap=400)
        from_corpus = [s for s in self.corpus] + sl.ladders(
            [g for s in self.corpus for g in sl.split_groups(s)], sl.Vocab(self.corpus))
        self.assertTrue(all(probe.quality(s) < 10 for s in from_corpus))

        sr = StubSearcher(cap=400)
        best = sl.corpus_search(sr, self.corpus, seed=1, budget=300)
        self.assertLessEqual(sr.used, 300)
        self.assertTrue(best)
        top = best[0]
        self.assertEqual(top.ok, 10)                       # нашли мутации и доводка
        self.assertLessEqual(len(top.strategy), 5)         # а упрощение выбросило холостой ход
        self.assertTrue(any("Упрощение" in m for m in sr.logs))
        for s in sr.scores:
            self.assertIsNone(sl.why_invalid(s), sl.fmt_short(s))

    def test_budget_is_hard_cap(self):
        sr = StubSearcher(cap=15)
        sl.corpus_search(sr, self.corpus, seed=2, budget=300)
        self.assertLessEqual(sr.used, 15)

    def test_never_reevaluates(self):
        sr = StubSearcher(cap=400)
        sl.corpus_search(sr, self.corpus, seed=4, budget=200)
        self.assertEqual(sr.used, len(sr.scores))

    def test_same_seed_same_result(self):
        r1, r2 = StubSearcher(400), StubSearcher(400)
        sl.corpus_search(r1, self.corpus, seed=11, budget=150)
        sl.corpus_search(r2, self.corpus, seed=11, budget=150)
        self.assertEqual(list(r1.scores), list(r2.scores))


if __name__ == "__main__":
    unittest.main()
