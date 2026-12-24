import json
from typing import Any

import numpy as np
import pandas as pd

from ceap_jobs.blocks.run import BlockError, Context, Result

MODEL = "segments.json"


def read_long(ctx: Context, settings: dict[str, Any]) -> tuple[str, pd.DataFrame]:
    """The profile rows of the recipe's table at the data block's version, for the entity kind
    with the most entities."""
    from ceap_jobs.find.common import Run, profiles_table, read_profiles

    data = ctx.output_of("data")["data"]
    run = Run(
        dataset=str(settings["table"]),
        version=int(data["dataVersion"]),
        finder="segments_recipe",
        run_id=ctx.flow["runId"],
        code_version=ctx.args.code_version,
        catalog=ctx.args.catalog,
        personal_catalog="personal",
        state_table=ctx.args.state_table,
        personal=False,
    )
    if not ctx.spark.catalog.tableExists(profiles_table(run)):
        raise BlockError("this data has no entity profiles to group")
    cols = ("entity_kind", "entity_key", "measure", "value")
    frame = read_profiles(ctx.spark, run).select(*cols).toPandas()
    if frame.empty:
        raise BlockError("this data has no entity profiles to group")
    sizes = frame.groupby("entity_kind")["entity_key"].nunique()
    kind = str(sizes.sort_values(ascending=False).index[0])
    return kind, frame[frame["entity_kind"] == kind]


PROFILE_MEASURES = 2


def describe_groups(model: dict[str, Any]) -> list[dict[str, Any]]:
    """Each group's size and the measures its centre sits furthest above and below the average on,
    in standard deviations."""
    out = []
    for size, centre in zip(model["sizes"], model["centres"], strict=True):
        ranked = sorted(range(len(centre)), key=lambda i: -abs(centre[i]))[:PROFILE_MEASURES]
        out.append(
            {
                "rows": int(size),
                "high": [model["measures"][i] for i in ranked if centre[i] > 0],
                "low": [model["measures"][i] for i in ranked if centre[i] < 0],
            }
        )
    return out


def run_target(ctx: Context, settings: dict[str, Any]) -> Result:
    from ceap_jobs.find.segments.model import MIN_ENTITIES, pivot_profiles

    kind, long = read_long(ctx, settings)
    p = pivot_profiles(long)
    if len(p.keys) < MIN_ENTITIES or not p.measures:
        raise BlockError(f"{len(p.keys)} {kind}s with {len(p.measures)} varying measures: too few")
    words = f"Profiles of {len(p.keys):,} {kind}s over {len(p.measures)} measures."
    data = {
        "examples": {"table": f"ds_{settings['table']}__profiles", "snapshot": None},
        "valueStats": {"entities": len(p.keys), "measures": len(p.measures)},
        "entityKind": kind,
    }
    return Result(words, data, (len(long), len(p.keys), 0), ctx.glue_cost())


def run_train(ctx: Context, settings: dict[str, Any]) -> Result:
    from ceap_jobs.find.segments.model import (
        Split,
        choose_split,
        fit_labels,
        pivot_profiles,
        ranked_groups,
        stability,
    )

    kind, long = read_long(ctx, settings)
    p = pivot_profiles(long)
    k = int(settings.get("segments") or 0)
    split = choose_split(p.scaled) if not k else Split(k, fit_labels(p.scaled, k, 0), 0.0)
    if split is None:
        raise BlockError(f"no split of {len(p.keys)} {kind}s keeps 20 in each group")
    ari = stability(p.scaled, split)
    groups = ranked_groups(split.labels)
    centres = [p.scaled[groups == g].mean(axis=0).tolist() for g in range(split.k)]
    model = {
        "entityKind": kind,
        "measures": p.measures,
        "mean": p.raw.mean(axis=0).tolist(),
        "std": p.raw.std(axis=0).tolist(),
        "centres": centres,
        "sizes": np.bincount(groups, minlength=split.k).tolist(),
    }
    prefix = str(ctx.output_of("data")["data"]["modelPath"]).rstrip("/")
    keys = [ctx.put(f"{prefix}/{MODEL}", json.dumps(model).encode())]
    measured = {"kind": "segment", "ari": round(ari, 4), "segments": split.k}
    measured["groups"] = describe_groups(model)
    words = f"Made {split.k} groups of {len(p.keys):,} {kind}s; halves agree on {ari:.0%}."
    body = {"model": keys, "params": {"k": split.k}, "measured": measured}
    return Result(words, body, (len(p.keys), split.k, 0), ctx.glue_cost())
