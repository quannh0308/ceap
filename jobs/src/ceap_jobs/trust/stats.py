from typing import Any

import numpy as np
from numpy.typing import NDArray

TOP_SHARE = 0.1


def rank_average(values: NDArray[Any]) -> NDArray[np.float64]:
    _, inverse, counts = np.unique(values, return_inverse=True, return_counts=True)
    ends = np.cumsum(counts)
    ranks: NDArray[np.float64] = ((ends - counts + 1 + ends) / 2)[inverse]
    return ranks


def score_auc_fast(scores: NDArray[Any], labels: NDArray[Any]) -> float:
    pos = int(labels.sum())
    neg = len(labels) - pos
    if not pos or not neg:
        return 0.5
    ranks = rank_average(scores)
    return float((ranks[labels == 1].sum() - pos * (pos + 1) / 2) / (pos * neg))


def count_top_fast(scores: NDArray[Any], labels: NDArray[Any], share: float = TOP_SHARE) -> int:
    k = max(1, int(len(scores) * share))
    order = np.lexsort((np.arange(len(scores)), -scores))
    return int(labels[order[:k]].sum())


def measure_gain(mine: int, theirs: int) -> float:
    if not theirs:
        return 1.0 if mine else 0.0
    return mine / theirs - 1
