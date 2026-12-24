import json
from dataclasses import replace
from datetime import date
from typing import Any

import numpy as np

from ceap_jobs.blocks.run import BlockError, Context, Result
from ceap_jobs.find.forecast.model import (
    BANDS,
    BAR,
    FOLDS,
    MIN_WEEKS,
    Band,
    Booster,
    Folds,
    Shown,
    Trainer,
    backtest,
    baseline,
    fit,
    gain,
    interval,
    load_booster,
    predict,
    targets,
    to_rows,
    train_xgboost,
    wape,
)
from ceap_jobs.find.forecast.panel import Panel, build_panel

META = "meta.json"
GRAIN = "place_hour_day"


def bands_of(settings: dict[str, Any]) -> list[Band]:
    """The recipe's lags per band, inside the horizon; each band reads exactly three lags."""
    lags = settings.get("lags") or {}
    horizon = int(settings.get("horizonDays") or 14)
    out = []
    for band in BANDS:
        if band.first > horizon:
            continue
        given = [int(d) for d in lags.get(band.name, band.lags)]
        if len(given) != len(band.lags):
            raise BlockError(f"band {band.name} reads 3 lags, the recipe names {given}")
        chosen = (given[0], given[1], given[2])
        if min(chosen) < band.last:
            raise BlockError(f"band {band.name} lags must reach back at least {band.last} days")
        out.append(
            replace(
                band,
                lags=chosen,
                calendar=bool(settings.get("calendar", True)),
                holidays=bool(settings.get("holidays", True)),
            )
        )
    return out


def measures_of(panel: Panel, settings: dict[str, Any]) -> list[str]:
    wanted = list(settings.get("measures") or ["rides"])
    missing = [m for m in wanted if m not in panel.values]
    if missing:
        raise BlockError(f"this data has no {', '.join(missing)} measure for a forecast")
    return wanted


def finder_run(ctx: Context, table: str, version: int, finder: str, run_id: str) -> Any:
    from ceap_jobs.find.common import Run

    return Run(
        dataset=table,
        version=version,
        finder=finder,
        run_id=run_id,
        code_version=ctx.args.code_version,
        catalog=ctx.args.catalog,
        personal_catalog="personal",
        state_table=ctx.args.state_table,
        personal=False,
    )


def read_panel(ctx: Context, table: str, version: int, share: float, origin: date | None) -> Panel:
    from ceap_jobs.find.forecast.job import grains_of, read_cells

    run = finder_run(ctx, table, version, "forecast_recipe", ctx.flow["runId"])
    if GRAIN not in grains_of(ctx.spark, run):
        raise BlockError("a forecast recipe needs the place, hour and day cube of a trip table")
    cells = read_cells(ctx.spark, run, GRAIN, origin, share)
    if isinstance(cells, str):
        raise BlockError(cells)
    return build_panel(cells, GRAIN)


def origin_of(flow: dict[str, Any]) -> date | None:
    text = flow.get("origin") or ""
    return date.fromisoformat(text) if text else None


def compiled_forecast(ctx: Context) -> dict[str, Any]:
    compiled = ctx.output_of("data")["data"]["compiled"]
    settings: dict[str, Any] = dict(compiled["forecast"])
    return settings


def train_panel(ctx: Context, settings: dict[str, Any]) -> Panel:
    data = ctx.output_of("data")["data"]
    share = float(settings.get("zoneShare") or 0.95)
    return read_panel(
        ctx, str(settings["table"]), int(data["dataVersion"]), share, origin_of(ctx.flow)
    )


def run_target(ctx: Context) -> Result:
    settings = compiled_forecast(ctx)
    panel = train_panel(ctx, settings)
    if panel.weeks < MIN_WEEKS:
        raise BlockError(f"a forecast needs {MIN_WEEKS} weeks of data, this has {panel.weeks:.1f}")
    names = measures_of(panel, settings)
    stats = {m: value_stats(panel.values[m]) for m in names}
    cells = len(panel.series) * panel.steps
    words = (
        f"Targets {', '.join(names)} for {len(panel.series)} zones over {panel.weeks:.1f} weeks, "
        f"{int(settings.get('horizonDays') or 14)} days ahead."
    )
    data = {
        "examples": {"table": f"ds_{settings['table']}__cube", "snapshot": None},
        "valueStats": stats,
        "horizonDays": int(settings.get("horizonDays") or 14),
        "series": len(panel.series),
        "weeks": round(panel.weeks, 1),
    }
    return Result(words, data, (cells, cells, 0), ctx.glue_cost())


def value_stats(values: np.ndarray[Any, Any]) -> dict[str, float]:
    finite = values[np.isfinite(values)]
    if not finite.size:
        return {"mean": 0.0, "max": 0.0, "cells": 0}
    return {"mean": float(finite.mean()), "max": float(finite.max()), "cells": int(finite.size)}


PATH_POINTS = 240


def total_of(values: np.ndarray[Any, Any]) -> list[float]:
    return [round(float(v), 3) for v in np.nansum(values, axis=0)]


def backtest_path(folds: Folds) -> dict[str, list[float]]:
    """The backtest's actual, forecast and baseline totals over every series per step, the newest
    PATH_POINTS steps, with the forecast's range from each series' 10th to 90th error added up."""
    a, m, b = (np.hstack(x) for x in (folds.actual, folds.model, folds.base))
    low, high = interval(folds, "xgboost")
    keep = slice(-PATH_POINTS, None)
    model = np.nansum(m, axis=0)
    return {
        "actual": total_of(a)[keep],
        "forecast": total_of(m)[keep],
        "baseline": total_of(b)[keep],
        "low": [round(float(v + low.sum()), 3) for v in model][keep],
        "high": [round(float(v + high.sum()), 3) for v in model][keep],
    }


def band_score(folds: Folds) -> dict[str, Any]:
    a, m, b = (np.hstack(x) for x in (folds.actual, folds.model, folds.base))
    mask = np.isfinite(a) & np.isfinite(m) & np.isfinite(b)
    score: dict[str, Any] = {"gain": gain(folds), "wape": wape(a, m, mask)}
    return score | {"baselineWape": wape(a, b, mask), "path": backtest_path(folds)}


def judge_measure(
    panel: Panel, measure: str, bands: list[Band], train: Trainer
) -> tuple[dict[str, Any], dict[str, list[list[float]]]]:
    folds = {b.name: backtest(panel, measure, b, train) for b in bands}
    scores = {name: band_score(f) for name, f in folds.items()}
    method = "xgboost" if all(s["gain"] >= BAR for s in scores.values()) else "baseline"
    spread = {}
    for name, f in folds.items():
        low, high = interval(f, method)
        spread[name] = [low.tolist(), high.tolist()]
    return {"bands": scores, "method": method}, spread


def run_train(ctx: Context, train: Trainer = train_xgboost) -> Result:
    settings = compiled_forecast(ctx)
    data = ctx.output_of("data")["data"]
    panel = train_panel(ctx, settings)
    bands, names = bands_of(settings), measures_of(panel, settings)
    prefix = str(data["modelPath"]).rstrip("/")
    measured: dict[str, Any] = {}
    spread: dict[str, Any] = {}
    keys: list[str] = []
    models: dict[str, Booster] = {}
    for name in names:
        measured[name], bands_spread = judge_measure(panel, name, bands, train)
        spread |= {f"{name}-{b}": v for b, v in bands_spread.items()}
        if measured[name]["method"] != "xgboost":
            continue
        for band in bands:
            model = fit(panel, name, panel.values[name], band, train)
            if isinstance(model, Booster):
                keys.append(ctx.put(f"{prefix}/{name}-{band.name}.json", model.save()))
                models[f"{name}-{band.name}"] = model
    meta = save_meta(panel, settings, bands, names, measured) | {"spread": spread}
    keys.append(ctx.put(f"{prefix}/{META}", json.dumps(meta).encode()))
    practice = write_practice_forecast(ctx, settings, panel, meta, models)
    folds = [{"band": b.name, "folds": FOLDS} for b in bands]
    main = names[0]
    out = {"kind": "forecast", "main": main, "folds": FOLDS, "measures": measured}
    first = measured[main]["bands"][bands[0].name]
    words = (
        f"Trained {len(names) * len(bands)} band models on {len(panel.series)} zones; "
        f"{main} days {bands[0].name} gain {first['gain']:.1%} over last week's pattern."
    )
    cells = len(panel.series) * panel.steps
    params = {"lags": {b.name: list(b.lags) for b in bands}, "zoneShare": settings.get("zoneShare")}
    body = {"model": keys, "params": params, "folds": folds, "measured": out}
    if practice:
        body["practiceForecast"] = practice
        words += f" It forecast {practice['rows']} rows for the practice day {practice['origin']}."
    return Result(words, body, (cells, len(keys), 0), ctx.glue_cost())


def practice_run_id(recipe_id: str, model_version: int) -> str:
    return f"{recipe_id}-m{model_version}"


def write_practice_forecast(
    ctx: Context,
    settings: dict[str, Any],
    panel: Panel,
    meta: dict[str, Any],
    models: dict[str, Booster],
) -> dict[str, Any] | None:
    """A practice train run on a past origin writes the forecast its saved models make at that
    origin to the replay table, so the score block can pick from it; the shown forecast stays."""
    from datetime import UTC, datetime

    from pyspark.sql import functions as sf

    from ceap_jobs.find.common import VERSION, Judge, conform, finder_columns, finder_table, stamp
    from ceap_jobs.find.forecast.job import REPLAY

    origin = origin_of(ctx.flow)
    if origin is None or ctx.flow.get("mode") != "practice":
        return None
    rows = to_rows(panel, forecast_saved(panel, meta, models))
    table, data = str(settings["table"]), ctx.output_of("data")["data"]
    run_id = practice_run_id(ctx.flow["recipeId"], int(data["newModel"]))
    run = finder_run(ctx, table, int(data["dataVersion"]), REPLAY, run_id)
    judge = Judge("recipe_practice_forecast", 0.0, 0.0, True)
    stamped = stamp(ctx.spark.createDataFrame(rows), run, judge, datetime.now(UTC))
    out = conform(stamped, finder_columns(REPLAY)).cache()
    target = finder_table(run.catalog, table, REPLAY)
    if not ctx.spark.catalog.tableExists(target):
        try:
            out.limit(0).writeTo(target).using("iceberg").partitionedBy(sf.col(VERSION)).create()
        except Exception:  # noqa: BLE001 another run created it first
            if not ctx.spark.catalog.tableExists(target):
                raise
    ctx.spark.sql(f"DELETE FROM {target} WHERE run_id = '{run_id}'")
    out.writeTo(target).append()
    written = out.count()
    return {
        "table": target.rsplit(".", 1)[-1],
        "runId": run.run_id,
        "origin": panel.time(panel.steps - 1).isoformat(),
        "rows": written,
    }


def save_meta(
    panel: Panel,
    settings: dict[str, Any],
    bands: list[Band],
    names: list[str],
    measured: dict[str, Any],
) -> dict[str, Any]:
    return {
        "grain": panel.grain,
        "series": list(panel.series),
        "zoneShare": settings.get("zoneShare"),
        "measures": names,
        "methods": {m: measured[m]["method"] for m in names},
        "bands": [
            {
                "name": b.name,
                "lags": list(b.lags),
                "calendar": b.calendar,
                "holidays": b.holidays,
            }
            for b in bands
        ],
        "trainedTo": panel.time(panel.steps - 1).isoformat(),
    }


def forecast_saved(panel: Panel, meta: dict[str, Any], models: dict[str, Booster]) -> list[Shown]:
    """Forecasts at the panel's last step with the band models a train run saved; a measure that
    fell back reads the baseline, as the finder does."""
    if list(panel.series) != list(meta["series"]):
        panel = keep_series(panel, meta["series"])
    bands = {b.name: b for b in BANDS}
    shown = []
    for name in meta["measures"]:
        values = panel.values[name]
        for spec in meta["bands"]:
            lags = [int(d) for d in spec["lags"]]
            band = replace(
                bands[spec["name"]],
                lags=(lags[0], lags[1], lags[2]),
                calendar=spec["calendar"],
                holidays=spec["holidays"],
            )
            steps = targets(panel.steps - 1, band, panel.per_day)
            base = baseline(panel, values, band, steps)
            key = f"{name}-{band.name}"
            method = meta["methods"][name]
            value = base
            if method == "xgboost" and key in models:
                value = predict(panel, name, values, band, models[key], steps)
            low, high = (np.asarray(v, dtype=float) for v in meta["spread"][key])
            shown.append(
                Shown(
                    name,
                    band,
                    method,
                    steps,
                    value,
                    base,
                    np.maximum(value + low[:, None], 0.0),
                    np.maximum(value + high[:, None], 0.0),
                    0.0,
                )
            )
    return shown


def keep_series(panel: Panel, series: list[str]) -> Panel:
    index = {s: i for i, s in enumerate(panel.series)}
    rows = [index.get(s) for s in series]
    values = {}
    for m, v in panel.values.items():
        out = np.full((len(series), v.shape[1]), np.nan)
        for i, r in enumerate(rows):
            if r is not None:
                out[i] = v[r]
        values[m] = out
    return replace(panel, series=tuple(series), values=values)


def score_rows(ctx: Context, prefix: str, table: str, version: int) -> Any:
    """Reads the saved band models of a model version and forecasts at the flow's origin; the rows
    carry the peak marks the select block reads."""
    meta = ctx.read_json(f"{prefix}/{META}")
    models = {}
    for name in meta["measures"]:
        for spec in meta["bands"]:
            key = f"{prefix}/{name}-{spec['name']}.json"
            try:
                raw: bytes = ctx.s3.get_object(Bucket=ctx.bucket, Key=key)["Body"].read()
            except Exception:  # noqa: BLE001 a baseline measure saved no model
                continue
            models[f"{name}-{spec['name']}"] = load_booster(raw)
    share = float(meta["zoneShare"] or 0.95)
    panel = read_panel(ctx, table, version, share, origin_of(ctx.flow))
    return to_rows(panel, forecast_saved(panel, meta, models))
