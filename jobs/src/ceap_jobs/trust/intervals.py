from collections.abc import Sequence

import numpy as np

from ceap_jobs.trust.stats import count_top_fast, measure_gain, score_auc_fast

DRAWS = 1000
SEED = 7
Interval = dict[str, float]


def bootstrap_intervals(
    model: Sequence[float],
    rule: Sequence[float],
    labels: Sequence[int],
    draws: int = DRAWS,
    seed: int = SEED,
) -> dict[str, Interval]:
    rng = np.random.default_rng(seed)
    m, r, y = np.asarray(model, float), np.asarray(rule, float), np.asarray(labels, int)
    found: dict[str, list[float]] = {"auc": [], "aucGap": [], "liftAtTop": []}
    for _ in range(draws):
        idx = rng.integers(0, len(y), len(y))
        auc = score_auc_fast(m[idx], y[idx])
        found["auc"].append(auc)
        found["aucGap"].append(auc - score_auc_fast(r[idx], y[idx]))
        mine, theirs = count_top_fast(m[idx], y[idx]), count_top_fast(r[idx], y[idx])
        found["liftAtTop"].append(measure_gain(mine, theirs))
    return {
        name: {
            "low": round(float(np.quantile(v, 0.025)), 4),
            "high": round(float(np.quantile(v, 0.975)), 4),
        }
        for name, v in found.items()
    }
