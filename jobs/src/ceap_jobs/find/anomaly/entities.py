import math
from dataclasses import dataclass

import pandas as pd
from sklearn.ensemble import IsolationForest  # type: ignore[import-untyped]

TREES = 100
TOP_SHARE = 0.001
MIN_FLAGS, MAX_FLAGS = 1, 20
MIN_ENTITIES = 30
SEED = 7


@dataclass(frozen=True)
class Scored:
    kind: str
    flagged: pd.DataFrame
    keys: list[str]

    @property
    def eligible(self) -> int:
        return len(self.keys)


def widen(profiles: pd.DataFrame) -> pd.DataFrame:
    wide = profiles.pivot_table(
        index="entity_key", columns="measure", values="value", aggfunc="mean"
    )
    wide = wide.astype("float64")
    return wide.fillna(wide.median()).fillna(0.0).sort_index()


def flag_count(entities: int) -> int:
    return min(MAX_FLAGS, max(MIN_FLAGS, math.ceil(entities * TOP_SHARE)))


def score_kind(kind: str, profiles: pd.DataFrame) -> Scored | None:
    wide = widen(profiles)
    if len(wide) < MIN_ENTITIES or wide.shape[1] == 0:
        return None
    forest = IsolationForest(n_estimators=TREES, random_state=SEED).fit(wide.to_numpy())
    scores = pd.DataFrame(
        {"entity_key": wide.index, "score": -forest.score_samples(wide.to_numpy())}
    )
    ranked = scores.sort_values(["score", "entity_key"], ascending=[False, True], kind="stable")
    top = ranked.head(flag_count(len(wide))).reset_index(drop=True)
    return Scored(kind, top, [str(k) for k in wide.index])


def score_entities(profiles: pd.DataFrame) -> list[Scored]:
    out = []
    for kind, group in profiles.groupby("entity_kind", sort=True):
        scored = score_kind(str(kind), group)
        if scored is not None:
            out.append(scored)
    return out


def label_shares(scored: Scored, labels: pd.DataFrame) -> tuple[float, float] | None:
    keys = set(scored.keys)
    known = labels[labels["entity_key"].astype(str).isin(keys)]
    if known.empty or scored.flagged.empty:
        return None
    marked = set(known.loc[known["label"].astype(bool), "entity_key"].astype(str))
    hits = sum(str(k) in marked for k in scored.flagged["entity_key"])
    return hits / len(scored.flagged), len(marked) / len(keys)
