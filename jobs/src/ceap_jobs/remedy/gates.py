from collections.abc import Sequence
from typing import Any

import numpy as np
from numpy.typing import NDArray

from ceap_jobs.monitor.concept import MAX_CALIBRATION, bound, calibration_fast, enough
from ceap_jobs.trust.calibrate import apply_calibration, fit_isotonic
from ceap_jobs.trust.stats import TOP_SHARE, count_top_fast

SEED = 7
DRAWS = 1000
FIT_SHARE = 0.7
Floats = NDArray[np.float64]
Ints = NDArray[np.int64]


def split_by_time(times: Sequence[Any]) -> tuple[Ints, Ints]:
    order = np.argsort(np.asarray([str(t) for t in times]), kind="stable")
    cut = int(len(order) * FIT_SHARE)
    return order[:cut], order[cut:]


def judge_rule(model: Floats, rule: Floats, y: Ints, draws: int = DRAWS) -> dict[str, Any]:
    rng = np.random.default_rng(SEED)
    gains = []
    for _ in range(draws):
        i = rng.integers(0, len(y), len(y))
        mine = count_top_fast(model[i], y[i])
        gains.append((count_top_fast(rule[i], y[i]) - mine) / max(mine, 1))
    mine = count_top_fast(model, y)
    gain = (count_top_fast(rule, y) - mine) / max(mine, 1)
    spread = bound(gains)
    return {"gain": round(gain, 4)} | spread | {"triggered": spread["low"] > 0}


def judge_recalibration(
    chances: Floats, y: Ints, times: Sequence[Any], draws: int = DRAWS
) -> dict[str, Any]:
    fit, judge = split_by_time(times)
    error = calibration_fast(chances, y)
    out: dict[str, Any] = {"error": round(error, 4), "triggered": error > MAX_CALIBRATION}
    if not enough(y[judge].tolist()) or len(set(y[fit].tolist())) < 2:
        return out | {"gate": "not_run", "why": "too few new labels in the newest 30%"}
    mapping = fit_isotonic(chances[fit].tolist(), y[fit].tolist())
    after = np.asarray(apply_calibration(mapping, chances[judge].tolist()), float)
    before, jy = chances[judge], y[judge]
    rng = np.random.default_rng(SEED)
    gaps = []
    for _ in range(draws):
        i = rng.integers(0, len(jy), len(jy))
        gaps.append(calibration_fast(before[i], jy[i]) - calibration_fast(after[i], jy[i]))
    new = calibration_fast(after, jy)
    spread = bound(gaps)
    passed = new <= MAX_CALIBRATION and spread["low"] > 0
    gate = {"current": round(calibration_fast(before, jy), 4), "new": round(new, 4)}
    return out | gate | spread | {"gate": "passed" if passed else "failed", "map": mapping}


def top_rate(chances: Floats, y: Ints, cut: float) -> float:
    above = chances >= cut
    return float(y[above].mean()) if above.any() else 0.0


def judge_retune(
    chances: Floats,
    y: Ints,
    times: Sequence[Any],
    test: tuple[Floats, Ints],
    draws: int = DRAWS,
) -> dict[str, Any]:
    old_cut = float(np.quantile(test[0], 1 - TOP_SHARE)) if len(test[0]) else 1.0
    then = top_rate(test[0], test[1], old_cut)
    now = top_rate(chances, y, float(np.quantile(chances, 1 - TOP_SHARE)))
    move = abs(now - then) / then if then else 0.0
    out: dict[str, Any] = {"testRate": round(then, 4), "newRate": round(now, 4)}
    out["move"] = round(move, 4)
    fit, judge = split_by_time(times)
    if not enough(y[judge].tolist()):
        return out | {"gate": "not_run", "why": "too few new labels in the newest 30%"}
    new_cut = float(np.quantile(chances[fit], 1 - TOP_SHARE))
    jc, jy = chances[judge], y[judge]
    rng = np.random.default_rng(SEED)
    gaps = []
    for _ in range(draws):
        i = rng.integers(0, len(jy), len(jy))
        gaps.append(top_rate(jc[i], jy[i], new_cut) - top_rate(jc[i], jy[i], old_cut))
    spread = bound(gaps)
    cuts = {"oldCut": round(old_cut, 6), "newCut": round(new_cut, 6)}
    return out | cuts | spread | {"gate": "passed" if spread["low"] >= 0 else "failed"}


def check_ladder(
    new: Sequence[dict[str, Any]],
    model: Sequence[float],
    test: tuple[Sequence[float], Sequence[int]],
    decider: str,
    draws: int = DRAWS,
) -> dict[str, Any]:
    y = np.asarray([int(r["label"]) for r in new], np.int64)
    if not enough(y.tolist()):
        return {"state": "not_measured", "newLabels": len(y)}
    p = np.asarray(model, float)
    times = [r["label_time"] for r in new]
    out: dict[str, Any] = {"state": "measured", "newLabels": len(y), "positives": int(y.sum())}
    tests = (np.asarray(test[0], float), np.asarray(test[1], np.int64))
    out["retune"] = judge_retune(p, y, times, tests, draws)
    if decider == "model":
        rule = np.asarray([float(r["rule"] or 0.0) for r in new], float)
        out["rule"] = judge_rule(p, rule, y, draws)
        out["recalibrate"] = judge_recalibration(p, y, times, draws)
    return out
