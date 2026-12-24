from dataclasses import dataclass
from typing import Any

import numpy as np
from numpy.typing import NDArray

from ceap_jobs.trust.curves import build_curves

BINS = 10_000
BUDGET = 0.005
DRAWS = 1000
CALIBRATION_BINS = 20
RARE_RATE = 0.05


@dataclass(frozen=True)
class Cells:
    """Counts of the test rows by (model bin, rule bin), split by label, with the chance sums of the
    model.
    """

    model: NDArray[Any]
    rule: NDArray[Any]
    positives: NDArray[Any]
    negatives: NDArray[Any]
    chance: NDArray[Any]
    chance_sq: NDArray[Any]
    chance_bin: NDArray[Any]


def average_precision(pos: NDArray[Any], neg: NDArray[Any]) -> float:
    """PR-AUC of bins ordered from the highest score down, each bin a block of tied scores."""
    total = pos.sum()
    if total == 0:
        return 0.0
    seen = np.cumsum(pos + neg)
    hits = np.cumsum(pos)
    keep = seen > 0
    return float(np.sum((pos[keep] / total) * (hits[keep] / seen[keep])))


def recall_at(pos: NDArray[Any], neg: NDArray[Any], budget: float = BUDGET) -> float:
    """Recall in the top budget share of rows, taking a part of the bin that crosses the cut."""
    total = pos.sum()
    n = pos + neg
    if total == 0 or n.sum() == 0:
        return 0.0
    cut = n.sum() * budget
    before = np.r_[0, np.cumsum(n)[:-1]]
    take = np.clip(cut - before, 0, n)
    share = np.divide(take, n, out=np.zeros_like(take, dtype=float), where=n > 0)
    return float(np.sum(pos * share) / total)


def area_under(pos: NDArray[Any], neg: NDArray[Any]) -> float:
    """ROC AUC of bins ordered from the highest score down, ties counted as half."""
    p, q = pos.sum(), neg.sum()
    if p == 0 or q == 0:
        return 0.5
    above = np.r_[0, np.cumsum(neg)[:-1]]
    return float(1 - np.sum(pos * (above + neg / 2)) / (p * q))


def by_bin(index: NDArray[Any], weights: NDArray[Any], size: int) -> NDArray[Any]:
    """Sums the weights of each bin and orders them from the highest bin down."""
    return np.bincount(index, weights=weights, minlength=size)[::-1]


def measure(
    c: Cells, pos: NDArray[Any], neg: NDArray[Any], size: int, budget: float
) -> dict[str, float]:
    mp, mn = by_bin(c.model, pos, size), by_bin(c.model, neg, size)
    rp, rn = by_bin(c.rule, pos, size), by_bin(c.rule, neg, size)
    rows = pos.sum() + neg.sum()
    rate = pos.sum() / rows if rows else 0.0
    brier = (
        float(np.sum(pos * (c.chance_sq - 2 * c.chance) + pos + neg * c.chance_sq) / rows)
        if rows
        else 0.0
    )
    reference = rate * (1 - rate)
    return {
        "pr_auc": average_precision(mp, mn),
        "rule_pr_auc": average_precision(rp, rn),
        "recall_at_budget": recall_at(mp, mn, budget),
        "rule_recall_at_budget": recall_at(rp, rn, budget),
        "auc": area_under(mp, mn),
        "rule_auc": area_under(rp, rn),
        "gain_at_top": gain_at(mp, mn, rp, rn),
        "brier_skill": 1 - brier / reference if reference > 0 else 0.0,
        "base_rate": rate,
    }


def gain_at(
    mp: NDArray[Any], mn: NDArray[Any], rp: NDArray[Any], rn: NDArray[Any], share: float = 0.1
) -> float:
    model, rule = recall_at(mp, mn, share), recall_at(rp, rn, share)
    return (model - rule) / rule if rule > 0 else 0.0


def calibration_error(c: Cells, pos: NDArray[Any], neg: NDArray[Any]) -> float:
    """Gap between the predicted and the observed rate over 20 chance bins, weighted by their rows.

    Tied chances merge quantile edges, so the bins are not equal; weighting by rows keeps a small
    top bin from counting as much as a twentieth of the test window.
    """
    n = pos + neg
    hits = np.bincount(c.chance_bin, weights=pos, minlength=CALIBRATION_BINS)
    sums = np.bincount(c.chance_bin, weights=c.chance * n, minlength=CALIBRATION_BINS)
    rows = n.sum()
    return float(np.abs(sums - hits).sum() / rows) if rows else 0.0


def chance_groups(c: Cells) -> list[dict[str, float]]:
    """The test rows by chance bin, lowest chance first: how many rows, the chance the model gave
    them and the share that had the outcome. Counts only, never which rows."""
    n = c.positives + c.negatives
    rows = np.bincount(c.chance_bin, weights=n, minlength=CALIBRATION_BINS)
    hits = np.bincount(c.chance_bin, weights=c.positives, minlength=CALIBRATION_BINS)
    sums = np.bincount(c.chance_bin, weights=c.chance * n, minlength=CALIBRATION_BINS)
    return [
        {
            "rows": int(rows[i]),
            "chance": round(float(sums[i] / rows[i]), 4),
            "observed": round(float(hits[i] / rows[i]), 4),
        }
        for i in range(CALIBRATION_BINS)
        if rows[i] > 0
    ]


def judge_cells(
    c: Cells, size: int = BINS, budget: float = BUDGET, draws: int = DRAWS, seed: int = 7
) -> dict[str, Any]:
    """Gate numbers on the full test window and their 95% bounds from multinomial resamples of the
    cells.
    """
    out: dict[str, Any] = dict(measure(c, c.positives, c.negatives, size, budget))
    out["curves"] = build_curves(
        by_bin(c.model, c.positives, size),
        by_bin(c.model, c.negatives, size),
        by_bin(c.rule, c.positives, size),
        by_bin(c.rule, c.negatives, size),
    )
    out["calibration"] = calibration_error(c, c.positives, c.negatives)
    out["groups"] = chance_groups(c)
    rng = np.random.default_rng(seed)
    p_total, n_total = int(c.positives.sum()), int(c.negatives.sum())
    p_share = c.positives / max(p_total, 1)
    n_share = c.negatives / max(n_total, 1)
    gaps: dict[str, list[float]] = {"pr_auc": [], "recall": [], "auc": [], "brier_skill": []}
    for _ in range(draws):
        pos = rng.multinomial(p_total, p_share).astype(float)
        neg = rng.multinomial(n_total, n_share).astype(float)
        m = measure(c, pos, neg, size, budget)
        gaps["pr_auc"].append(m["pr_auc"] - m["rule_pr_auc"])
        gaps["recall"].append(m["recall_at_budget"] - m["rule_recall_at_budget"])
        gaps["auc"].append(m["auc"] - m["rule_auc"])
        gaps["brier_skill"].append(m["brier_skill"])
    for name, values in gaps.items():
        low, high = np.percentile(values, [2.5, 97.5])
        out[f"{name}_low"], out[f"{name}_high"] = float(low), float(high)
    return out | decide(out)


def decide(m: dict[str, Any]) -> dict[str, Any]:
    rare = bool(m["base_rate"] < RARE_RATE)
    if rare:
        checks = [
            (m["pr_auc_low"] > 0, "the PR-AUC gap's lower bound is not above 0"),
            (m["recall_low"] > 0, "the recall gap's lower bound is not above 0"),
            (
                m["calibration"] <= m["base_rate"] / 5,
                "calibration error is over a fifth of the base rate",
            ),
            (m["brier_skill_low"] > 0, "the Brier skill score's lower bound is not above 0"),
        ]
    else:
        checks = [
            (m["auc_low"] > 0, "the AUC gap's lower bound is not above 0"),
            (m["gain_at_top"] >= 0.10, "top-10% gain < 10%"),
            (m["calibration"] <= 0.05, "calibration error > 0.05"),
        ]
    failed = [why for ok, why in checks if not bool(ok)]
    return {"rare": rare, "passed": not failed, "failed": failed}
