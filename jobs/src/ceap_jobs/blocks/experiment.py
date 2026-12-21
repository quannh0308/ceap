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
    if proposed.get("forecast") and live.get("forecast"):
        return forecast_trials(ctx, setup, proposed["forecast"], live["forecast"])
    if not proposed.get("brain") or not live.get("brain"):
        raise BlockError(
            "an experiment runs on column-label and forecast recipes; this one is neither"
        )
    return classify_trials(ctx, setup, proposed["brain"], live["brain"])


def fold_gain_low(trial: dict[str, Any], live: dict[str, Any]) -> float:
    """2.5th percentile of the trial's mean band gain minus the live one's, over fold resamples."""
    from ceap_jobs.find.forecast.model import Folds, gain

    rng = np.random.default_rng(SEED)
    n = min(len(f.actual) for f in [*trial.values(), *live.values()])
    if n == 0:
        return float("-inf")

    def mean_gain(folds: dict[str, Any], picks: Any) -> float:
        out = []
        for f in folds.values():
            out.append(gain(Folds([f.actual[i] for i in picks], [f.model[i] for i in picks],
                                  [f.base[i] for i in picks])))  # fmt: skip
        return float(np.mean(out))

    gaps = []
    for _ in range(DRAWS):
        picks = rng.integers(0, n, n)
        gaps.append(mean_gain(trial, picks) - mean_gain(live, picks))
    return float(np.percentile(gaps, 2.5))


def forecast_trials(
    ctx: Context, setup: dict[str, Any], proposed: dict[str, Any], live: dict[str, Any]
) -> Result:
    """One trial: the proposed forecast settings against the live ones on one panel and the same
    folds, judged by the main measure's WAPE gain over last week's pattern."""
    from ceap_jobs.blocks.forecast import bands_of, measures_of, read_panel
    from ceap_jobs.find.forecast.model import backtest, gain, train_xgboost

    main = (proposed.get("measures") or ["rides"])[0]
    if main != (live.get("measures") or ["rides"])[0] or proposed["table"] != live["table"]:
        raise BlockError(
            "a forecast experiment keeps the table and the main measure of the live version"
        )
    share = max(float(proposed.get("zoneShare") or 0.95), float(live.get("zoneShare") or 0.95))
    data = ctx.output_of("setup")["data"]
    panel = read_panel(ctx, str(live["table"]), int(data.get("dataVersion") or 0), share, None)
    measures_of(panel, {"measures": [main]})
    started = time.time()
    theirs = {b.name: backtest(panel, main, b, train_xgboost) for b in bands_of(live)}
    step = ctx.glue_cost()
    cap, spent = float(setup["capUsd"]), float(setup["costSoFar"])
    live_value = float(np.mean([gain(f) for f in theirs.values()]))
    trials: list[dict[str, Any]] = []
    refused = ""
    if spent + step * 2 > cap:
        refused = (
            f"trial 1 refused: {spent + step:.3f} USD spent and the next costs about "
            f"{step:.4f} USD; the cap is {cap:.3f} USD"
        )
    else:
        t0 = time.time()
        ours = {b.name: backtest(panel, main, b, train_xgboost) for b in bands_of(proposed)}
        value = float(np.mean([gain(f) for f in ours.values()]))
        trials.append({
            "trial": 1, "settings": {k: proposed.get(k) for k in ("lags", "calendar", "holidays")},
            "metric": f"{main} WAPE gain", "value": round(value, 5), "live": round(live_value, 5),
            "gapLow": round(fold_gain_low(ours, theirs), 5),
            "costUsd": ctx.glue_cost_of(time.time() - t0),
        })  # fmt: skip
    cost = ctx.glue_cost()
    body = {
        "trials": trials,
        "costSoFar": round(spent + cost, 4),
        "capUsd": cap,
        "refused": refused,
        "liveSetting": {
            "settings": {k: live.get(k) for k in ("lags", "calendar", "holidays")},
            "value": round(live_value, 5),
        },  # fmt: skip
        "sampleRows": {"zones": len(panel.series), "weeks": round(panel.weeks, 1)},
        "seconds": round(time.time() - started, 1),
    }
    words = f"Ran {len(trials)} forecast trial on {len(panel.series)} zones for {cost:.3f} USD."
    if refused:
        words += " " + refused[0].upper() + refused[1:] + "."
    return Result(words, body, (len(panel.series), len(trials), 0), cost)


def sample_rows(
    ctx: Context, spec: dict[str, Any], app: dict[str, Any] | None = None
) -> tuple[Any, Any, list[str], dict[str, Any] | None]:
    from pyspark.sql import functions as sf

    from ceap_jobs.blocks import app_features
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
    about = app_features.rewrite_with_app(ctx, table, app) if app else None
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
    return pdf[pdf["window"] == TRAIN], pdf[pdf["window"] == CALIBRATION], names, about


def app_columns(fit: Any, names: list[str], about: dict[str, Any]) -> list[str]:
    """The app's columns a trial trains on: those the leak check does not suspect, as in learn."""
    from ceap_jobs.brain.outcome import find_leaks

    mine = [n for n in names if n in set(about["columns"])]
    leaks = find_leaks(fit, mine)
    about["suspected"] = leaks
    about["trialColumns"] = [n for n in mine if n not in {x["feature"] for x in leaks}]
    return list(about["trialColumns"])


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
    app = setup.get("app") if (setup.get("app") or {}).get("block") == "features" else None
    fit, check, names, about = sample_rows(ctx, union_spec(proposed, live), app)
    ours, theirs = columns_of(names, proposed), columns_of(names, live)
    if about:
        ours += app_columns(fit, names, about)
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
    settings = [live_setting] if about else SEARCH[: int(setup["maxTrials"])]
    for i, setting in enumerate(settings):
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
        shown = (
            {"app": about["app"], "sha256": about["sha256"], "params": setting}
            if about
            else setting
        )
        trials.append({
            "trial": i + 1, "settings": shown, "metric": "calibration PR-AUC",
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
    if about:
        cost += about["costUsd"]
        data["app"], data["costSoFar"] = about, round(spent + cost, 4)
        words = (
            f"The app {about['app']} passed the features contract check and added "
            f"{len(about['trialColumns'])} of its {len(about['columns'])} columns after the leak "
            f"check; with the live XGBoost setting, {words[0].lower()}{words[1:]}"
        )
    if refused:
        words += " " + refused[0].upper() + refused[1:] + "."
    return Result(words, data, (len(fit) + len(check), len(trials), 0), cost)
