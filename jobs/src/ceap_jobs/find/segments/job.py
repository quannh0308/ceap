import json
from dataclasses import dataclass, field
from typing import Any

import pandas as pd
from pyspark.sql import SparkSession

from ceap_jobs.find.common import (
    BODIES,
    Judge,
    Run,
    StateTable,
    open_session,
    parse_run,
    profiles_table,
    read_profiles,
    record_run,
    spark_schema,
    write_finder,
)
from ceap_jobs.find.segments.model import (
    ARI_BAR,
    K_RANGE,
    MIN_ENTITIES,
    MIN_GROUP,
    Labels,
    Profiles,
    choose_split,
    pivot_profiles,
    ranked_groups,
    stability,
)
from ceap_jobs.find.segments.names import check_name, name_group

FINDER = "segments"
JUDGE = "ari"
NO_PROFILES = "No groups: this data has no entity profiles."


@dataclass
class Outcome:
    kind: str
    rows: list[dict[str, Any]] = field(default_factory=list)
    ari: float = 0.0
    skip: str = ""


def group_rows(kind: str, p: Profiles, groups: Labels, k: int) -> list[dict[str, Any]]:
    overall = dict(zip(p.measures, p.raw.mean(axis=0), strict=True))
    spread = dict(zip(p.measures, p.raw.std(axis=0), strict=True))
    rows = []
    for g in range(k):
        mean = p.raw[groups == g].mean(axis=0)
        centre = {m: round(float(v), 4) for m, v in zip(p.measures, mean, strict=True)}
        name = name_group(centre, overall, spread)
        rows.append(
            {
                "row_kind": "group",
                "entity_kind": kind,
                "group_id": g,
                "k": k,
                "size": int((groups == g).sum()),
                "centre": json.dumps(centre, sort_keys=True),
                "name": name if check_name(name, centre, overall, spread) else None,
            }
        )
    return rows


def member_rows(kind: str, p: Profiles, groups: Labels, k: int) -> list[dict[str, Any]]:
    return [
        {
            "row_kind": "member",
            "entity_kind": kind,
            "group_id": int(g),
            "k": k,
            "size": 1,
            "entity_key": key,
        }
        for key, g in zip(p.keys, groups, strict=True)
    ]


def segment_kind(kind: str, long: pd.DataFrame, personal: bool) -> Outcome:
    p = pivot_profiles(long)
    n = len(p.keys)
    if n < MIN_ENTITIES:
        return Outcome(kind, skip=f"No groups: {n} {kind}s, groups need at least {MIN_ENTITIES}.")
    if not p.measures:
        return Outcome(kind, skip=f"No groups: no {kind} measure varies.")
    split = choose_split(p.scaled)
    if split is None:
        low, high = K_RANGE.start, K_RANGE.stop - 1
        return Outcome(
            kind,
            skip=f"No groups: no split of {n} {kind}s into {low} to {high} groups"
            f" keeps {MIN_GROUP} in each.",
        )
    groups = ranked_groups(split.labels)
    rows = group_rows(kind, p, groups, split.k)
    if not personal:
        rows += member_rows(kind, p, groups, split.k)
    return Outcome(kind, rows, stability(p.scaled, split))


def segment(spark: SparkSession, run: Run, db: StateTable) -> int:
    if not spark.catalog.tableExists(profiles_table(run)):
        record_run(db, run, None, 0, NO_PROFILES)
        return 0
    long = read_profiles(spark, run).select("entity_kind", "entity_key", "measure", "value")
    frame = long.toPandas()
    outcomes = [
        segment_kind(str(kind), part, run.personal)
        for kind, part in frame.groupby("entity_kind", sort=True)
    ]
    built = [o for o in outcomes if not o.skip]
    if not built:
        skips = [o.skip for o in outcomes] or [NO_PROFILES]
        record_run(db, run, None, 0, skips[0])
        return 0
    judge = Judge.at_least(JUDGE, round(min(o.ari for o in built), 4), ARI_BAR)
    body = [n for n, _ in BODIES[FINDER]]
    data = [tuple(r.get(c) for c in body) for o in built for r in o.rows]
    rows = write_finder(
        spark, spark.createDataFrame(data, spark_schema(BODIES[FINDER])), run, judge
    )
    record_run(db, run, judge, rows)
    return rows


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> int:
    job_run, args = parse_run(argv, FINDER)
    return segment(spark or open_session(job_run, args), job_run, db)
