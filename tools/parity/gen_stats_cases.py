"""Generate the statistical methods' parity cases from the Python app's own
code, for internal/stats/methods_test.go.

    <python-repo>/.venv/bin/python -I tools/parity/gen_stats_cases.py <python-repo> internal/stats/testdata/methods.json

Each case names a function, its arguments and Python's answer. Floats are
written with repr, which round-trips, so the Go test can compare them to the
last bit where the computation is arithmetic only, and closely where it goes
through the C maths library (exp, log, lgamma, erfc, pow), whose last bit may
differ between platforms.
"""

import json
import os
import random
import statistics
import sys

PY_REPO, OUT = sys.argv[1], os.path.abspath(sys.argv[2])
sys.path.insert(0, PY_REPO)
os.environ.setdefault("DEBUG", "true")

from app import stats  # noqa: E402

rng = random.Random(20261202)
cases = []


def add(fn, args, result):
    cases.append({"fn": fn, "args": args, "result": result})


# Python's random: the raw draws, shuffles and randrange, from several seeds.
for seed in (0, 1, 2, 7, 10_000, 10_999, 2**32 + 5, 2**40 - 1):
    r = random.Random(seed)
    add("getrandbits32", [seed], [r.getrandbits(32) for _ in range(5)])
    r = random.Random(seed)
    xs = list(range(45))
    r.shuffle(xs)
    add("shuffle", [seed, 45], xs)
    r = random.Random(seed)
    add("randrange", [seed, 7], [r.randrange(7) for _ in range(50)])

# Python's arithmetic.
for _ in range(40):
    n = rng.randint(2, 40)
    xs = [rng.choice([rng.random() * rng.choice([1, 3, 1e6, 1e-3]), rng.randint(0, 9), rng.random() - 0.5])
          for _ in range(n)]
    xs = [float(x) for x in xs]
    add("fsum", [xs], __import__("math").fsum(xs))
    add("sum", [xs], sum(xs))
    add("fmean", [xs], statistics.fmean(xs))
    add("variance", [xs], statistics.variance(xs))
    add("stdev", [xs], statistics.stdev(xs))
    add("pstdev", [xs], statistics.pstdev(xs))
    add("median", [xs], float(statistics.median(xs)))
    add("quantiles_inclusive", [xs], statistics.quantiles(xs, n=4, method="inclusive"))
    add("quantiles_exclusive", [xs], statistics.quantiles(xs, n=4))
for xs in ([1.0, 1.0, 1.0], [3.0, 3.0], [0.1, 0.2, 0.3], [2.0, 9.0, 4.0, 4.0, 7.0]):
    add("stdev", [xs], statistics.stdev(xs))
    add("pstdev", [xs], statistics.pstdev(xs))
    add("variance", [xs], statistics.variance(xs))

# The distributions.
for x, df in ((3.841459, 1), (9.487729, 4), (2.0, 10), (0.0, 3), (0.5, 1), (12.3, 2), (40.0, 6), (1e-4, 2),
              (7.7, 3), (150.0, 12), (0.9, 5)):
    add("chi2_sf", [x, df], stats.chi2_sf(x, df))
for t, df in ((2.228139, 10), (0.0, 5), (-1.3, 7.5), (3.2, 2.1), (1.0, 40.0), (-4.0, 3.3)):
    add("t_sf", [t, df], stats.t_sf(t, df))
for q, df in ((0.975, 10), (0.975, 6.452), (0.975, 60.3), (0.5, 4)):
    add("t_quantile", [q, df], stats.t_quantile(q, df))
for k, n in ((5, 20), (0, 7), (7, 7), (3, 41), (0, 0)):
    add("wilson", [k, n], list(stats.wilson(k, n)))

# The tests.
for _ in range(25):
    n = rng.randint(12, 45)
    rows = rng.sample(["Dairy", "Plant", "No milk", "Weak or decaf"], rng.randint(2, 3))
    cols = rng.sample(["Small", "Regular", "Large", "Milk coffee"], rng.randint(2, 3))
    pairs = sorted((rng.choice(rows), rng.choice(cols)) for _ in range(n))
    t = stats.chi_square(pairs)
    if t is None:
        continue
    add("chi_square", [pairs], {
        "rows": list(t.rows), "cols": list(t.cols), "observed": [list(r) for r in t.observed],
        "expected": [list(r) for r in t.expected], "chi2": t.chi2, "df": t.df, "p_textbook": t.p_textbook,
        "p_permutation": t.p_permutation, "null": list(t.null), "cramers_v": t.cramers_v,
        "as_extreme": t.as_extreme, "sparse_cells": t.sparse_cells,
    })
for seed in (1, 2, 3, 99, 10_000):
    for n in (12, 13, 44):
        add("allocate", [n, seed], stats.allocate(n, seed))
for _ in range(20):
    a = [rng.choice([1.0, 1.5, 2.0, 2.5, 3.0, rng.random() * 3]) for _ in range(rng.randint(1, 25))]
    b = [rng.choice([1.0, 1.5, 2.0, 2.5, 3.0, rng.random() * 3]) for _ in range(rng.randint(1, 25))]
    add("rank_sum_p", [a, b], stats.rank_sum_p(a, b))
for _ in range(20):
    n = rng.randint(12, 40)
    values = [rng.choice(["Dairy", "Plant", "No milk"]) for _ in range(n)]
    arms = stats.allocate(n, rng.randint(0, 100))
    add("chi2_textbook_p", [values, arms], stats.chi2_textbook_p(values, arms))
shots = [rng.choice([1.0, 2.0, 0.5, 3.0, 0.03, 0.330188679245283]) for _ in range(30)]
groups = [rng.choice(["Milk coffee", "Black coffee", "Chai, matcha or chocolate"]) for _ in range(30)]
add("randomised_baseline_ps", [shots, groups, 60, 10_000],
    [list(r) for r in stats.randomised_baseline_ps([(shots, "number"), (groups, "category")], 60, seed=10_000)])
add("holm_adjust", [[0.01, 0.04, 0.03, 0.005]], stats.holm_adjust([0.01, 0.04, 0.03, 0.005]))
add("holm_adjust", [[0.2, 0.002, 0.2, 0.9]], stats.holm_adjust([0.2, 0.002, 0.2, 0.9]))
for counts in ([5, 1, 4, 4, 4], [14, 1, 1, 1, 1], [3, 2, 0, 1, 0], [30, 22, 25, 19, 26], [1, 1], [2, 0, 1, 1, 0, 0, 1]):
    add("even_spread_p", [counts], stats.even_spread_p(counts))
for mins in ([570, 585, 600, 615, 600, 585, 840, 870], [1410, 1425, 0, 720, 900], [600], [0, 720]):
    add("half_window", [mins], list(stats.half_window(mins)))
for diff, sd in ((0.5, 1.0), (0.5, 0.71), (0.5, 0.1)):
    add("n_per_group_for_means", [diff, sd], stats.n_per_group_for_means(diff, sd))
for a, b in (([1, 2, 3, 4, 5], [2, 3, 4, 5, 9]), ([1.0, 1.0], [1.0, 1.0]), ([1.0, 2.0, 2.5, 3.0], [0.5, 1.0, 1.0])):
    w = stats.welch([float(x) for x in a], [float(x) for x in b])
    add("welch", [[float(x) for x in a], [float(x) for x in b]],
        [w.difference, w.se, w.df if w.df != float("inf") else 1e308, w.p, w.low, w.high])
for _ in range(6):
    items = [(f"p{rng.randint(0, 12)}", rng.randint(0, 1), rng.choice([1.0, 2.0, 0.5, 3.0, 1.33]))
             for _ in range(rng.randint(20, 60))]
    add("cluster_bootstrap_diff", [items], list(stats.cluster_bootstrap_diff(items) or []))
durations = [1, 2, 2, 3, 4, 5, 6, 7, 8, 9]
events = [1, 1, 0, 1, 1, 0, 1, 1, 1, 0]
for _ in range(4):
    steps = stats.kaplan_meier(durations, events)
    add("kaplan_meier", [[float(d) for d in durations], [bool(e) for e in events]],
        {"steps": [[s.t, s.survival, s.low, s.high, s.at_risk] for s in steps],
         "median": [x if x is not None else -1 for x in stats.km_median(steps)]})
    durations = [round(rng.random() * 20, 3) for _ in range(30)]
    events = [rng.random() < 0.8 for _ in range(30)]
for values in ([0, 0, 0, 4], [1, 2, 3, 4, 5, 9, 0, 0], [3, 3, 3]):
    pts, g = stats.lorenz(values)
    add("lorenz", [[float(v) for v in values]], {"points": [list(p) for p in pts], "gini": g})
    add("share_for_half", [[float(v) for v in values]], stats.share_for_half(values))
clusters = [[rng.choice("abcdefg") for _ in range(rng.randint(0, 6))] for _ in range(30)]
ids = list("abcdefgh")


def gini_of(pool):
    from collections import Counter

    c = Counter(pool)
    return stats.lorenz([c.get(i, 0) for i in ids])[1]


add("cluster_bootstrap_gini", [clusters, ids], list(stats.cluster_bootstrap(clusters, gini_of) or []))
add("poisson_binomial", [[0.5, 0.5]], stats.poisson_binomial([0.5, 0.5]))
add("poisson_binomial", [[0.1, 0.7, 0.33, 0.9]], stats.poisson_binomial([0.1, 0.7, 0.33, 0.9]))
for values, ev in (([3, 4, 5, 2, 6, 4, 4], 1.2), ([2, 2, 9, 1, 5], 3.0), ([1, 1], 0.5)):
    add("variance_test", [[float(v) for v in values], ev], stats.variance_test(values, ev))

with open(OUT, "w") as f:
    json.dump(cases, f, indent=0)
print(f"{len(cases)} cases written to {OUT}")
