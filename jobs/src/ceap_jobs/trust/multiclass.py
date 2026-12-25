from collections import Counter
from collections.abc import Mapping, Sequence
from typing import Any

import numpy as np
from numpy.typing import NDArray

from ceap_jobs.blocks.contract import TRAIN_GATES
from ceap_jobs.trust.bins import CALIBRATION_BINS, DRAWS

MIN_TRAIN = int(TRAIN_GATES["minTrainPositives"])
MIN_TEST = int(TRAIN_GATES["minTestPositives"])
MIN_VALUES = 3
MAX_VALUES = 50
OTHER = "other"
CALIBRATION_BAR = 0.05
EPS = 1e-15


def fold_classes(train: Mapping[str, int], test: Mapping[str, int]) -> dict[str, Any]:
    """Keeps each class with 500 train and 100 test rows, folds the rest into one other class kept
    only if it meets the same minimums, and refuses with the counts when fewer than 2 remain."""
    values = sorted(set(train) | set(test))
    if not MIN_VALUES <= len(values) <= MAX_VALUES:
        return {
            "refused": f"a multi-class label needs 3 to 50 values, and this one has {len(values)}"
        }
    kept = [v for v in values if train.get(v, 0) >= MIN_TRAIN and test.get(v, 0) >= MIN_TEST]
    small = [v for v in values if v not in kept]
    folded_train = sum(train.get(v, 0) for v in small)
    folded_test = sum(test.get(v, 0) for v in small)
    other = bool(small) and folded_train >= MIN_TRAIN and folded_test >= MIN_TEST
    classes = kept + ([OTHER] if other else [])
    out: dict[str, Any] = {
        "classes": classes,
        "folded": small if other else [],
        "dropped": [] if other else small,
        "fold": {v: (v if v in kept else OTHER) for v in values if v in kept or other},
    }
    if len(classes) < 2:
        counts = ", ".join(
            f"{v} {train.get(v, 0):,} train / {test.get(v, 0):,} test" for v in values
        )
        out["refused"] = (
            f"only {len(classes)} class meets 500 train and 100 test rows after folding small "
            f"classes into {OTHER}; at least 2 are needed ({counts})"
        )
    return out


def class_shares(labels: Sequence[str], classes: Sequence[str]) -> NDArray[Any]:
    found = Counter(labels)
    counts = np.asarray([found.get(c, 0) for c in classes], dtype=float)
    out: NDArray[Any] = counts / max(counts.sum(), 1.0)
    return out


def normalize(probs: NDArray[Any]) -> NDArray[Any]:
    p = np.clip(np.asarray(probs, dtype=float), 0.0, None)
    total = p.sum(axis=1, keepdims=True)
    k = p.shape[1]
    out: NDArray[Any] = np.where(total > 0, p / np.where(total > 0, total, 1.0), 1.0 / k)
    return out


class Ranked:
    """One class's scores sorted once into tie groups, so every resample is a bincount."""

    def __init__(self, score: NDArray[Any], positive: NDArray[Any]) -> None:
        order = np.argsort(-score, kind="stable")
        sorted_score = score[order]
        starts = np.r_[True, sorted_score[1:] != sorted_score[:-1]]
        group = np.cumsum(starts) - 1
        self.group = np.empty(len(score), dtype=int)
        self.group[order] = group
        self.size = int(group[-1]) + 1 if len(group) else 0
        self.positive = positive.astype(float)

    def auc(self, w: NDArray[Any]) -> float:
        pos = np.bincount(self.group, weights=w * self.positive, minlength=self.size)
        neg = np.bincount(self.group, weights=w * (1 - self.positive), minlength=self.size)
        p, q = pos.sum(), neg.sum()
        if p == 0 or q == 0:
            return 0.5
        above = np.r_[0, np.cumsum(neg)[:-1]]
        return float(1 - np.sum(pos * (above + neg / 2)) / (p * q))


def macro_auc(ranked: Sequence[Ranked], w: NDArray[Any]) -> float:
    return float(np.mean([r.auc(w) for r in ranked]))


def log_loss(probs: NDArray[Any], y: NDArray[Any], w: NDArray[Any]) -> float:
    picked = np.clip(probs[np.arange(len(y)), y], EPS, 1.0)
    return float(-np.sum(w * np.log(picked)) / max(w.sum(), EPS))


def top_label_error(probs: NDArray[Any], y: NDArray[Any]) -> float:
    """Gap between the top label's chance and how often it is right, over 20 chance bins weighted by
    their rows."""
    top = probs.max(axis=1)
    right = (probs.argmax(axis=1) == y).astype(float)
    edges = np.unique(np.quantile(top, np.linspace(0, 1, CALIBRATION_BINS + 1)[1:-1]))
    b = np.searchsorted(edges, top, side="right")
    size = len(edges) + 1
    rows = np.bincount(b, minlength=size)
    gap = np.bincount(b, weights=top, minlength=size) - np.bincount(
        b, weights=right, minlength=size
    )
    return float(np.abs(gap).sum() / max(rows.sum(), 1))


def judge(
    probs: NDArray[Any],
    baseline: NDArray[Any],
    y: NDArray[Any],
    classes: Sequence[str],
    draws: int = DRAWS,
    seed: int = 7,
) -> dict[str, Any]:
    """The multi-class gate on one test window: macro one-vs-rest AUC gap and log-loss skill over
    the baseline with 95% bounds from paired resamples, and the top-label calibration error."""
    p, q = normalize(probs), normalize(baseline)
    y = np.asarray(y, dtype=int)
    model = [Ranked(p[:, k], y == k) for k in range(len(classes))]
    rule = [Ranked(q[:, k], y == k) for k in range(len(classes))]
    ones = np.ones(len(y))
    out: dict[str, Any] = {
        "classes": list(classes),
        "rows": len(y),
        "macro_auc": macro_auc(model, ones),
        "rule_macro_auc": macro_auc(rule, ones),
        "log_loss": log_loss(p, y, ones),
        "rule_log_loss": log_loss(q, y, ones),
        "calibration": top_label_error(p, y),
        "per_class_auc": {c: r.auc(ones) for c, r in zip(classes, model, strict=True)},
    }
    out["auc"] = out["macro_auc"]
    out["log_loss_skill"] = 1 - out["log_loss"] / max(out["rule_log_loss"], EPS)
    rng = np.random.default_rng(seed)
    gaps, skills = [], []
    for _ in range(draws):
        w = rng.poisson(1.0, len(y)).astype(float)
        gaps.append(macro_auc(model, w) - macro_auc(rule, w))
        skills.append(1 - log_loss(p, y, w) / max(log_loss(q, y, w), EPS))
    out["auc_low"], out["auc_high"] = (float(v) for v in np.percentile(gaps, [2.5, 97.5]))
    out["skill_low"], out["skill_high"] = (float(v) for v in np.percentile(skills, [2.5, 97.5]))
    return out | decide(out)


def decide(m: Mapping[str, Any]) -> dict[str, Any]:
    checks = [
        (m["auc_low"] > 0, "the macro one-vs-rest AUC gap's lower bound is not above 0"),
        (m["skill_low"] > 0, "the log-loss skill's lower bound is not above 0"),
        (m["calibration"] <= CALIBRATION_BAR, "top-label calibration error > 0.05"),
    ]
    failed = [why for ok, why in checks if not bool(ok)]
    return {"passed": not failed, "failed": failed}


def paired_gap(
    a: NDArray[Any], b: NDArray[Any], y: NDArray[Any], draws: int = DRAWS, seed: int = 7
) -> dict[str, float]:
    """Macro AUC gap of candidate a over candidate b on the same rows and resamples."""
    y = np.asarray(y, dtype=int)
    k = a.shape[1]
    ra = [Ranked(normalize(a)[:, c], y == c) for c in range(k)]
    rb = [Ranked(normalize(b)[:, c], y == c) for c in range(k)]
    rng = np.random.default_rng(seed)
    gaps = []
    for _ in range(draws):
        w = rng.poisson(1.0, len(y)).astype(float)
        gaps.append(macro_auc(ra, w) - macro_auc(rb, w))
    low, high = np.percentile(gaps, [2.5, 97.5])
    ones = np.ones(len(y))
    return {
        "gap": macro_auc(ra, ones) - macro_auc(rb, ones),
        "low": float(low),
        "high": float(high),
    }


def confusion(probs: NDArray[Any], y: NDArray[Any]) -> list[list[int]]:
    """Test rows by true class (rows) and top predicted class (columns)."""
    k = probs.shape[1]
    picked = probs.argmax(axis=1)
    m = np.zeros((k, k), dtype=int)
    np.add.at(m, (np.asarray(y, dtype=int), picked), 1)
    return [[int(v) for v in row] for row in m]
