import time
from typing import Any

import numpy as np

from ceap_jobs.blocks.run import BlockError, Context, Result

DRAWS = 200
SEED = 7


def union_spec(proposed: dict[str, Any], live: dict[str, Any]) -> dict[str, Any]:
    """One feature table for both sides, so the live setting and every trial read the same rows."""
    out = dict(proposed) | {"name": f"{proposed['name']}-trial"}
    for role in ("numbers", "categories", "amounts", "distinct"):
        out[role] = sorted(set(proposed.get(role) or []) | set(live.get(role) or []))
    out["leakage"] = sorted(set(proposed.get("leakage") or []) | set(live.get("leakage") or []))
    return out


def columns_of(names: list[str], spec: dict[str, Any]) -> list[str]:
    """The model columns a spec builds, out of the union table's columns: r_ numbers, c_ category
    codes, t_ clock parts, and h_ history only for the amounts and distinct columns it names."""
    from ceap_jobs.brain.generic import safe_name

    own = {f"r_{safe_name(c)}" for c in spec.get("numbers") or []}
    own |= {f"c_{safe_name(c)}" for c in spec.get("categories") or []}
    mine = [safe_name(c) for c in (spec.get("amounts") or []) + (spec.get("distinct") or [])]
    history = bool(spec.get("history"))

    def keeps(n: str) -> bool:
        if n in own or n.startswith("t_"):
            return True
        if not n.startswith("h_") or not history:
            return False
        return n.startswith(("h_n_", "h_days_since_prev")) or any(f"_{m}_" in n for m in mine)

    return [n for n in names if keeps(n)]


def gap_low(
    ours: np.ndarray[Any, Any], theirs: np.ndarray[Any, Any], y: np.ndarray[Any, Any],
    w: np.ndarray[Any, Any],
) -> float:  # fmt: skip
    from ceap_jobs.brain.outcome import weighted_ap

    rng = np.random.default_rng(SEED)
    gaps = []
    for _ in range(DRAWS):
        i = rng.integers(0, len(y), len(y))
        gaps.append(weighted_ap(ours[i], y[i], w[i]) - weighted_ap(theirs[i], y[i], w[i]))
    return float(np.percentile(gaps, 2.5))


def run_trial(ctx: Context) -> Result:
    setup = ctx.main_input()["data"]
    proposed, live = setup["compiledProposed"], setup["compiledLive"]
    if not proposed.get("brain") or not live.get("brain"):
        raise BlockError("an experiment runs on column-label recipes; this one has none")
    return classify_trials(ctx, setup, proposed["brain"], live["brain"])


def sample_rows(ctx: Context, spec: dict[str, Any]) -> tuple[Any, Any, list[str]]:
    from pyspark.sql import functions as sf

    from ceap_jobs.blocks.train import brain_spec
    from ceap_jobs.brain.generic import (
        apply_codes,
        fit_codes,
        list_features,
        write_features,
    )
    from ceap_jobs.brain.outcome import (
        CALIBRATION,
        TRAIN,
        add_weights,
        check_counts,
        count_windows,
        draw_sample,
        find_cuts,
        window_of,
    )

    spec = brain_spec(spec)
    table, _ = write_features(ctx.spark, ctx.args.catalog, spec)
    feat = ctx.spark.table(table).where("in_population")
    rows = feat.withColumn("window", window_of(find_cuts(feat))).cache()
    counts = count_windows(rows)
    refused = check_counts(counts)
    if refused:
        raise BlockError(refused)
    rows = apply_codes(rows, fit_codes(rows.where(sf.col("window") == TRAIN), spec))
    names = list_features(rows)
    pdf = draw_sample(rows, counts, "full").select(*names, "label", "window").toPandas()
    pdf = add_weights(pdf, counts)
    return pdf[pdf["window"] == TRAIN], pdf[pdf["window"] == CALIBRATION], names


def classify_trials(
    ctx: Context, setup: dict[str, Any], proposed: dict[str, Any], live: dict[str, Any]
) -> Result:
    from ceap_jobs.brain.outcome import (
        BASE,
        SEARCH,
        load_xgboost,
        to_matrix,
        train_xgboost,
        weighted_ap,
    )

    cap, spent = float(setup["capUsd"]), float(setup["costSoFar"])
    fit, check, names = sample_rows(ctx, union_spec(proposed, live))
    ours, theirs = columns_of(names, proposed), columns_of(names, live)
    y, w = check["label"].to_numpy(), check["weight"].to_numpy()

    def score(cols: list[str], setting: dict[str, Any]) -> np.ndarray[Any, Any]:
        raw, _ = train_xgboost(
            to_matrix(fit, cols), fit["label"].to_numpy(), fit["weight"].to_numpy(),
            BASE | setting, cols,
        )  # fmt: skip
        return np.asarray(load_xgboost(raw)(to_matrix(check, cols)))

    started = time.time()
    live_setting = dict(setup.get("liveParams") or SEARCH[0])
    t0 = time.time()
    base = score(theirs, live_setting)
    step = ctx.glue_cost_of(time.time() - t0)
    live_ap = weighted_ap(base, y, w)
    trials: list[dict[str, Any]] = []
    refused = ""
    for i, setting in enumerate(SEARCH[: int(setup["maxTrials"])]):
        so_far = spent + ctx.glue_cost()
        if so_far + step > cap:
            refused = (
                f"trial {i + 1} refused: {so_far:.3f} USD spent and the next costs about "
                f"{step:.4f} USD; the cap is {cap:.3f} USD"
            )
            break
        t0 = time.time()
        got = score(ours, setting)
        step = ctx.glue_cost_of(time.time() - t0)
        trials.append({
            "trial": i + 1, "settings": setting, "metric": "calibration PR-AUC",
            "value": round(weighted_ap(got, y, w), 5), "live": round(live_ap, 5),
            "gapLow": round(gap_low(got, base, y, w), 5), "costUsd": step,
        })  # fmt: skip
    cost = ctx.glue_cost()
    data = {
        "trials": trials,
        "costSoFar": round(spent + cost, 4),
        "capUsd": cap,
        "refused": refused,
        "liveSetting": {"settings": live_setting, "value": round(live_ap, 5), "columns": theirs},
        "trialColumns": ours,
        "sampleRows": {"fit": int(len(fit)), "check": int(len(check))},
        "seconds": round(time.time() - started, 1),
    }
    words = f"Ran {len(trials)} trials on {len(fit):,} sampled rows for {cost:.3f} USD."
    if refused:
        words += " " + refused[0].upper() + refused[1:] + "."
    return Result(words, data, (len(fit) + len(check), len(trials), 0), cost)
