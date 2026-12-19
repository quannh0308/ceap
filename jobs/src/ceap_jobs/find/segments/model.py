from dataclasses import dataclass

import numpy as np
import numpy.typing as npt
import pandas as pd
from sklearn.cluster import KMeans  # type: ignore[import-untyped]
from sklearn.metrics import adjusted_rand_score, silhouette_score  # type: ignore[import-untyped]

MIN_ENTITIES = 30
MIN_GROUP = 20
K_RANGE = range(3, 9)
RERUNS = 5
SUBSAMPLE = 0.8
ARI_BAR = 0.8
SILHOUETTE_SAMPLE = 5000
SEED = 0
INITS = 10

Matrix = npt.NDArray[np.float64]
Labels = npt.NDArray[np.int64]


@dataclass(frozen=True)
class Profiles:
    keys: list[str]
    measures: list[str]
    raw: Matrix
    scaled: Matrix


@dataclass(frozen=True)
class Split:
    k: int
    labels: Labels
    silhouette: float


def pivot_profiles(long: pd.DataFrame) -> Profiles:
    wide = long.pivot_table(index="entity_key", columns="measure", values="value", aggfunc="mean")
    wide = wide.dropna(axis=1, how="all")
    wide = wide.fillna(wide.median())
    spread = wide.std(ddof=0)
    wide = wide.loc[:, spread > 0].sort_index().sort_index(axis=1)
    raw = wide.to_numpy(dtype=float)
    scaled = (raw - raw.mean(axis=0)) / raw.std(axis=0) if raw.size else raw
    return Profiles([str(k) for k in wide.index], [str(m) for m in wide.columns], raw, scaled)


def fit_labels(x: Matrix, k: int, seed: int) -> Labels:
    model = KMeans(n_clusters=k, n_init=INITS, random_state=seed)
    return np.asarray(model.fit_predict(x), dtype=np.int64)


def score_split(x: Matrix, labels: Labels) -> float:
    size = min(len(x), SILHOUETTE_SAMPLE)
    return float(silhouette_score(x, labels, sample_size=size, random_state=SEED))


def choose_split(x: Matrix) -> Split | None:
    best: Split | None = None
    for k in K_RANGE:
        if k * MIN_GROUP > len(x):
            break
        labels = fit_labels(x, k, SEED)
        if np.bincount(labels, minlength=k).min() < MIN_GROUP:
            continue
        split = Split(k, labels, score_split(x, labels))
        if best is None or split.silhouette > best.silhouette:
            best = split
    return best


def stability(x: Matrix, split: Split) -> float:
    scores = []
    for seed in range(1, RERUNS + 1):
        rng = np.random.default_rng(seed)
        picked = rng.choice(len(x), size=int(len(x) * SUBSAMPLE), replace=False)
        labels = fit_labels(x[picked], split.k, seed)
        scores.append(adjusted_rand_score(split.labels[picked], labels))
    return float(min(scores))


def ranked_groups(labels: Labels) -> Labels:
    sizes = np.bincount(labels)
    order = sorted(range(len(sizes)), key=lambda g: (-sizes[g], g))
    rank = {g: i for i, g in enumerate(order)}
    return np.array([rank[int(g)] for g in labels], dtype=np.int64)
