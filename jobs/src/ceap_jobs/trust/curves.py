from collections.abc import Sequence
from typing import Any

import numpy as np
from numpy.typing import NDArray

SHARES = (0.01, 0.02, 0.05, 0.1, 0.15, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0)


def take_top(pos: NDArray[Any], neg: NDArray[Any], share: float) -> tuple[float, float]:
    """Positives and negatives in the top share of rows of bins ordered from the highest score down,
    taking a part of the bin that crosses the cut."""
    n = pos + neg
    cut = n.sum() * share
    before = np.r_[0, np.cumsum(n)[:-1]]
    take = np.clip(cut - before, 0, n)
    part = np.divide(take, n, out=np.zeros_like(take, dtype=float), where=n > 0)
    return float(np.sum(pos * part)), float(np.sum(neg * part))


def point_of(pos: NDArray[Any], neg: NDArray[Any], share: float) -> tuple[float, float, float]:
    tp, fp = take_top(pos, neg, share)
    p, q = float(pos.sum()), float(neg.sum())
    recall = tp / p if p else 0.0
    fpr = fp / q if q else 0.0
    precision = tp / (tp + fp) if tp + fp else 0.0
    return recall, fpr, precision


def build_curves(
    mp: NDArray[Any], mn: NDArray[Any], rp: NDArray[Any], rn: NDArray[Any]
) -> list[dict[str, float]]:
    """Gains, ROC and precision points of the model and its rule at fixed shares of the test rows,
    from counts per score bin ordered from the highest score down; one list draws all three."""
    if float(mp.sum() + mn.sum()) == 0:
        return []
    out = []
    for share in SHARES:
        recall, fpr, precision = point_of(mp, mn, share)
        rule_recall, rule_fpr, rule_precision = point_of(rp, rn, share)
        out.append(
            {
                "share": share,
                "recall": round(recall, 4),
                "fpr": round(fpr, 4),
                "precision": round(precision, 4),
                "ruleRecall": round(rule_recall, 4),
                "ruleFpr": round(rule_fpr, 4),
                "rulePrecision": round(rule_precision, 4),
            }
        )
    return out


def bins_of(scores: Sequence[float], labels: Sequence[int]) -> tuple[NDArray[Any], NDArray[Any]]:
    """Counts of positives and negatives per distinct score, from the highest score down."""
    s, y = np.asarray(scores, float), np.asarray(labels, float)
    values, inverse = np.unique(-s, return_inverse=True)
    pos = np.bincount(inverse, weights=y, minlength=len(values))
    neg = np.bincount(inverse, weights=1 - y, minlength=len(values))
    return pos, neg


def curves_of_scores(
    model: Sequence[float], rule: Sequence[float], labels: Sequence[int]
) -> list[dict[str, float]]:
    mp, mn = bins_of(model, labels)
    rp, rn = bins_of(rule, labels)
    return build_curves(mp, mn, rp, rn)
