import json
import time
from collections.abc import Callable, Iterable
from dataclasses import dataclass, field
from typing import Any, Protocol

import numpy as np
import pandas as pd
from numpy.typing import NDArray
from pyspark.ml.feature import Bucketizer
from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.blocks.contract import TRAIN_GATES
from ceap_jobs.brain.generic import (
    Spec,
    apply_codes,
    feature_table,
    fit_codes,
    list_features,
    rank_features,
    safe_name,
)
from ceap_jobs.trust.bins import BINS, CALIBRATION_BINS, Cells, judge_cells
from ceap_jobs.trust.stats import score_auc_fast

TRAIN, CALIBRATION, TEST = "train", "calibration", "test"
CUTS = tuple(float(c) for c in TRAIN_GATES["windowCuts"])
MIN_TRAIN = int(TRAIN_GATES["minTrainPositives"])
MIN_TRAIN_NEGATIVES = int(TRAIN_GATES["minTrainNegatives"])
MIN_TEST_POSITIVES = int(TRAIN_GATES["minTestPositives"])
MAX_POSITIVES = 1_000_000
MAX_SAMPLE = 5_000_000
NEGATIVE_RATIO = {"full": 20, "first": 5}
LEAK_AUC = 0.98
TOO_GOOD_AUC = 0.99
TOO_GOOD = (
    "too good to be true: an AUC of 0.99 or more means a feature likely gives the label away,"
    " check for leaks"
)
TOP_DRIVERS = 8
DRIFT_FEATURES = 20
CALIBRATION_BLOCKS = 1000
SEARCH = (
    {"max_depth": 6, "eta": 0.1, "num_round": 400},
    {"max_depth": 4, "eta": 0.1, "num_round": 400},
    {"max_depth": 8, "eta": 0.1, "num_round": 400},
    {"max_depth": 6, "eta": 0.05, "num_round": 600},
    {"max_depth": 6, "eta": 0.2, "num_round": 200},
    {"max_depth": 4, "eta": 0.05, "num_round": 600},
    {"max_depth": 8, "eta": 0.05, "num_round": 600},
    {"max_depth": 5, "eta": 0.15, "num_round": 300},
)
BASE = {"objective": "binary:logistic", "tree_method": "hist", "eval_metric": "aucpr", "seed": 7}
Predictor = Callable[[NDArray[Any]], NDArray[Any]]
Trainer = Callable[
    [NDArray[Any], NDArray[Any], NDArray[Any], dict[str, Any], list[str]],
    tuple[bytes, dict[str, float]],
]
Loader = Callable[[bytes], Predictor]


class Objects(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...

    def get_object(self, **kwargs: Any) -> Any: ...


def train_xgboost(
    x: NDArray[Any], y: NDArray[Any], w: NDArray[Any], params: dict[str, Any], names: list[str]
) -> tuple[bytes, dict[str, float]]:
    from ceap_jobs import learn

    booster, gains = learn.train_xgboost(x, y, params, names, weights=w)
    return booster.save(), gains


def load_xgboost(raw: bytes) -> Predictor:
    from ceap_jobs import learn

    return learn.load_predictor(raw)


def find_cuts(df: DataFrame) -> list[float]:
    return [float(v) for v in df.approxQuantile("label_time", list(CUTS), 0.0001)]


def window_of(cuts: list[float]) -> Column:
    t = sf.col("label_time")
    return sf.when(t < cuts[0], TRAIN).when(t < cuts[1], CALIBRATION).otherwise(TEST)


def count_windows(df: DataFrame) -> dict[str, dict[str, int]]:
    out = {w: {"positives": 0, "negatives": 0} for w in (TRAIN, CALIBRATION, TEST)}
    for r in df.groupBy("window", "label").count().collect():
        out[r["window"]]["positives" if r["label"] == 1 else "negatives"] = int(r["count"])
    return out


def check_counts(counts: dict[str, dict[str, int]]) -> str:
    train, test = counts[TRAIN], counts[TEST]
    if train["positives"] < MIN_TRAIN or train["negatives"] < MIN_TRAIN_NEGATIVES:
        pos, neg = f"{train['positives']:,}", f"{train['negatives']:,}"
        need = f"it needs {MIN_TRAIN} of each"
        return f"the train window has {pos} positives and {neg} negatives; {need}"
    if test["positives"] < MIN_TEST_POSITIVES:
        return f"the test window has {test['positives']:,} positives; it needs {MIN_TEST_POSITIVES}"
    return ""


def sample_rates(counts: dict[str, dict[str, int]], mode: str) -> dict[str, float]:
    """Keeps every positive of train and calibration, up to 1,000,000, and caps the negatives.

    The test window is never sampled.
    """
    rates = {}
    for w in (TRAIN, CALIBRATION):
        pos, neg = counts[w]["positives"], counts[w]["negatives"]
        kept = min(pos, MAX_POSITIVES)
        room = min(NEGATIVE_RATIO[mode] * kept, MAX_SAMPLE - kept)
        rates[f"{w}1"] = kept / pos if pos else 0.0
        rates[f"{w}0"] = min(1.0, room / neg) if neg else 0.0
    return rates


def draw_sample(df: DataFrame, counts: dict[str, dict[str, int]], mode: str) -> DataFrame:
    rates = sample_rates(counts, mode)
    stratum = sf.concat(sf.col("window"), sf.col("label").cast("string"))
    fitting = df.where(sf.col("window") != TEST).withColumn("stratum", stratum)
    return fitting.sampleBy("stratum", rates, seed=7)


def add_weights(pdf: pd.DataFrame, counts: dict[str, dict[str, int]]) -> pd.DataFrame:
    sizes = pdf.groupby(["window", "label"]).size()
    keys: list[tuple[Any, Any]] = sizes.index.tolist()
    kept = {(str(k[0]), int(k[1])): int(n) for k, n in zip(keys, sizes.tolist(), strict=True)}
    weight = {
        (w, y): counts[w]["positives" if y == 1 else "negatives"] / n for (w, y), n in kept.items()
    }
    pdf["weight"] = [weight[(w, y)] for w, y in zip(pdf["window"], pdf["label"], strict=True)]
    return pdf


def weighted_auc(x: NDArray[Any], y: NDArray[Any], w: NDArray[Any]) -> float:
    keep = ~np.isnan(x)
    if keep.sum() < 2 or len(set(y[keep])) < 2:
        return 0.5
    order = np.argsort(x[keep], kind="stable")
    xs, ys, ws = x[keep][order], y[keep][order], w[keep][order]
    pos, neg = ws * ys, ws * (1 - ys)
    _, start = np.unique(xs, return_index=True)
    p, n = np.add.reduceat(pos, start), np.add.reduceat(neg, start)
    below = np.r_[0, np.cumsum(n)[:-1]]
    auc = float(np.sum(p * (below + n / 2)) / (p.sum() * n.sum()))
    return max(auc, 1 - auc)


def find_leaks(train: pd.DataFrame, names: list[str]) -> list[dict[str, Any]]:
    y, w = train["label"].to_numpy(dtype=float), train["weight"].to_numpy(dtype=float)
    out = []
    for n in names:
        auc = weighted_auc(train[n].to_numpy(dtype=float), y, w)
        if auc > LEAK_AUC:
            out.append({"feature": n, "auc": round(auc, 4)})
    return out


def weighted_ap(score: NDArray[Any], y: NDArray[Any], w: NDArray[Any]) -> float:
    order = np.argsort(-score, kind="stable")
    ys, ws = y[order], w[order]
    hits, seen = np.cumsum(ws * ys), np.cumsum(ws)
    total = hits[-1] if len(hits) else 0.0
    return float(np.sum(ws * ys * hits / seen) / total) if total else 0.0


def fit_isotonic(score: NDArray[Any], y: NDArray[Any], w: NDArray[Any]) -> dict[str, Any]:
    """Weighted isotonic fit on up to 1,000 score blocks of the calibration window."""
    edges = np.unique(np.quantile(score, np.linspace(0, 1, CALIBRATION_BLOCKS + 1)[1:-1]))
    block = np.searchsorted(edges, score, side="right")
    size = len(edges) + 1
    blocks = [
        [float(a), float(b), float(c)]
        for a, b, c in zip(
            np.bincount(block, weights=w * score, minlength=size),
            np.bincount(block, weights=w * y, minlength=size),
            np.bincount(block, weights=w, minlength=size),
            strict=True,
        )
        if c > 0
    ]
    merged: list[list[float]] = []
    for b in blocks:
        merged.append(b)
        while len(merged) > 1 and merged[-2][1] / merged[-2][2] >= merged[-1][1] / merged[-1][2]:
            x2, y2, n2 = merged.pop()
            merged[-1] = [merged[-1][0] + x2, merged[-1][1] + y2, merged[-1][2] + n2]
    return {
        "method": "isotonic",
        "x": [m[0] / m[2] for m in merged],
        "y": [m[1] / m[2] for m in merged],
    }


def calibrate(calibrator: dict[str, Any], raw: NDArray[Any]) -> NDArray[Any]:
    return np.interp(raw, calibrator["x"], calibrator["y"])


def to_matrix(pdf: pd.DataFrame, names: list[str]) -> NDArray[Any]:
    return pdf[names].to_numpy(dtype=np.float32, na_value=np.nan)


def search(
    fit: pd.DataFrame,
    check: pd.DataFrame,
    names: list[str],
    mode: str,
    train: Trainer,
    load: Loader,
) -> tuple[bytes, dict[str, float], dict[str, Any], list[dict[str, Any]]]:
    xf, yf, wf = to_matrix(fit, names), fit["label"].to_numpy(), fit["weight"].to_numpy()
    xc, yc, wc = to_matrix(check, names), check["label"].to_numpy(), check["weight"].to_numpy()
    tried, best = [], None
    for setting in SEARCH[: 1 if mode == "first" else len(SEARCH)]:
        params = BASE | setting
        started = time.time()
        raw, gains = train(xf, yf, wf, params, names)
        ap = weighted_ap(load(raw)(xc), yc, wc)
        tried.append(
            {
                "params": setting,
                "calibrationPrAuc": round(ap, 5),
                "seconds": round(time.time() - started, 1),
            }
        )
        if best is None or ap > best[0]:
            best = (ap, raw, gains, params)
    assert best is not None
    return best[1], best[2], best[3], tried


def rank_drivers(gains: dict[str, float], fit: pd.DataFrame) -> list[dict[str, Any]]:
    total = sum(gains.values()) or 1.0
    y = fit["label"].to_numpy(dtype=float)
    out = []
    for name, gain in sorted(gains.items(), key=lambda kv: -kv[1])[:TOP_DRIVERS]:
        x = fit[name].to_numpy(dtype=float)
        keep = ~np.isnan(x)
        rho = np.corrcoef(x[keep], y[keep])[0, 1] if keep.sum() > 2 and x[keep].std() > 0 else 0.0
        direction = "mixed" if abs(rho) < 0.01 else ("up" if rho > 0 else "down")
        out.append(
            {
                "feature": name,
                "label": describe_feature(name),
                "weight": round(gain / total, 4),
                "direction": direction,
            }
        )
    return out


def describe_feature(name: str) -> str:
    parts = name.split("_")
    if name.startswith("h_n_"):
        return f"Rows of the same key in the last {parts[2]}"
    if name.startswith("h_days_since_prev"):
        return "Days since the key's previous row"
    if name.startswith("h_distinct_"):
        return f"Distinct {'_'.join(parts[2:-1])} of the key in the last {parts[-1]}"
    if name.startswith("h_"):
        word = {"sum": "Sum", "avg": "Mean", "max": "Largest"}[parts[1]]
        return f"{word} of {'_'.join(parts[2:-1])} of the key in the last {parts[-1]}"
    if name.startswith("c_"):
        return f"How common the {name[2:]} value is"
    if name.startswith("t_"):
        return {"t_hour": "Hour of the day", "t_weekday": "Day of the week"}[name]
    return name[2:]


@dataclass(frozen=True)
class Rule:
    words: str
    parts: list[Column]
    rates: list[DataFrame] = field(default_factory=list)


def build_rule(spec: Spec, train_rows: DataFrame) -> Rule:
    rule = spec.get("rule") or {}
    if rule.get("kind") == "flag":
        flag = rule["columns"][0]
        return Rule(
            f"the source's own rule flag {flag}", [sf.col(f"k_{safe_name(flag)}").cast("double")]
        )
    if rule.get("kind") == "card":
        return card_rule(rule, train_rows)
    if rule.get("kind") == "given":
        return Rule(str(rule["words"]), [sf.col("rule_given").cast("double")])
    return category_rule(train_rows)


def rate_by(train_rows: DataFrame, column: str) -> DataFrame:
    return train_rows.groupBy(column).agg(sf.avg("label").alias(f"rate_{column}"))


def card_rule(rule: dict[str, Any], train_rows: DataFrame) -> Rule:
    amount, code, merchant = rule["amount"], rule["code"], rule["merchant"]
    a, k = safe_name(amount), f"k_{safe_name(code)}"
    mean = sf.col(f"h_avg_{a}_90d")
    parts = [
        sf.coalesce(sf.col(f"r_{a}") / sf.when(mean > 0, mean), sf.lit(1.0)),
        sf.coalesce(sf.col(f"rate_{k}"), sf.lit(0.0)),
        sf.coalesce(sf.col(f"h_distinct_{safe_name(merchant)}_1d"), sf.lit(0.0)),
    ]
    words = (
        f"rank average of {amount} against the card's 90-day mean, the {code} fraud rate "
        f"in the train window and distinct {merchant} in the last day"
    )
    return Rule(words, parts, [rate_by(train_rows, k)])


def category_rule(train_rows: DataFrame) -> Rule:
    best, best_auc = "", 0.0
    total = max(1, train_rows.count())
    for c in [c for c in train_rows.columns if c.startswith("k_")]:
        rated = train_rows.join(sf.broadcast(rate_by(train_rows, c)), c, "left")
        picked = (
            rated.select(f"rate_{c}", "label")
            .sample(min(1.0, 2_000_000 / total), seed=7)
            .toPandas()
        )
        auc = score_auc_fast(
            picked[f"rate_{c}"].fillna(0).to_numpy(float), picked["label"].to_numpy(int)
        )
        if auc > best_auc:
            best, best_auc = c, auc
    if not best:
        return Rule("no rule: the outcome has no category to rate", [sf.lit(0.0)])
    return Rule(
        f"the label rate by {best[2:]} in the train window",
        [sf.coalesce(sf.col(f"rate_{best}"), sf.lit(0.0))],
        [rate_by(train_rows, best)],
    )


def apply_rule(rule: Rule, df: DataFrame) -> DataFrame:
    for rates in rule.rates:
        df = df.join(
            sf.broadcast(rates), next(c for c in rates.columns if c.startswith("k_")), "left"
        )
    if len(rule.parts) == 1:
        return df.withColumn("rule", rule.parts[0])
    named = [f"_part{i}" for i in range(len(rule.parts))]
    df = df.select("*", *[p.alias(n) for p, n in zip(rule.parts, named, strict=True)])
    edges = df.approxQuantile(named, [i / 1000 for i in range(1, 1000)], 0.001)
    for n, e in zip(named, edges, strict=True):
        df = bucket(df, n, sorted(set(e)), f"{n}_rank")
    total = sum((sf.col(f"{n}_rank") for n in named), sf.lit(0.0))
    return df.withColumn("rule", total / len(named))


def bucket(df: DataFrame, column: str, edges: list[float], out: str) -> DataFrame:
    edges = [e for e in edges if e is not None and np.isfinite(e)]
    if not edges:
        return df.withColumn(out, sf.lit(0.0))
    splits = [-float("inf"), *edges, float("inf")]
    filled = df.withColumn(column, sf.coalesce(sf.col(column).cast("double"), sf.lit(-1e300)))
    return Bucketizer(splits=splits, inputCol=column, outputCol=out).transform(filled)


def score_rows(
    df: DataFrame, names: list[str], raw: bytes, calibrator: dict[str, Any], load: Loader
) -> DataFrame:
    """Predicts on every row with a pandas UDF; the model file goes to the workers once."""
    model = df.sparkSession.sparkContext.broadcast(raw)
    keep = df.columns
    fields = ", ".join(f"`{c}` {t}" for c, t in df.dtypes)

    def predict(batches: Iterable[pd.DataFrame]) -> Iterable[pd.DataFrame]:
        run = load(model.value)
        for pdf in batches:
            raw_score = run(to_matrix(pdf, names))
            out = pdf[keep].copy()
            out["score"] = raw_score
            out["chance"] = calibrate(calibrator, raw_score)
            yield out

    return df.mapInPandas(predict, f"{fields}, score double, chance double")


def mixed_edges(df: DataFrame, column: str) -> list[float]:
    """Puts half the bin edges at row quantiles and half at the positives' quantiles.

    So PR-AUC holds near the top, where a rare outcome lives.
    """
    rows = df.approxQuantile(column, [i / (BINS // 2) for i in range(1, BINS // 2)], 0.0001)
    pos = df.where("label = 1").approxQuantile(
        column, [i / (BINS // 2) for i in range(1, BINS // 2)], 0.0001
    )
    return sorted(set(rows) | set(pos))


def build_cells(test: DataFrame) -> Cells:
    model_edges, rule_edges = mixed_edges(test, "score"), mixed_edges(test, "rule")
    chance_edges = sorted(
        set(
            test.approxQuantile(
                "chance", [i / CALIBRATION_BINS for i in range(1, CALIBRATION_BINS)], 0.0001
            )
        )
    )
    binned = bucket(
        bucket(bucket(test, "score", model_edges, "mb"), "rule", rule_edges, "rb"),
        "chance",
        chance_edges,
        "cb",
    )
    pdf = (
        binned.groupBy("mb", "rb", "cb")
        .agg(
            sf.sum("label").alias("p"),
            sf.count(sf.lit(1)).alias("n"),
            sf.avg("chance").alias("c"),
            sf.avg(sf.col("chance") ** 2).alias("c2"),
        )
        .toPandas()
    )
    return Cells(
        model=pdf["mb"].to_numpy(int),
        rule=pdf["rb"].to_numpy(int),
        positives=pdf["p"].to_numpy(float),
        negatives=(pdf["n"] - pdf["p"]).to_numpy(float),
        chance=pdf["c"].to_numpy(float),
        chance_sq=pdf["c2"].to_numpy(float),
        chance_bin=pdf["cb"].to_numpy(int),
    )


def reference_of(test: DataFrame, names: list[str]) -> dict[str, Any]:
    columns = ["chance", *names]
    edges = test.approxQuantile(columns, [i / 10 for i in range(1, 10)], 0.001)
    return {c: sorted(set(e)) for c, e in zip(columns, edges, strict=True)}


def shares_of(df: DataFrame, reference: dict[str, Any]) -> dict[str, list[float]]:
    out = {}
    for column, edges in reference.items():
        counts = bucket(df, column, edges, "_b").groupBy("_b").count().collect()
        size = len(edges) + 1
        got = np.zeros(size)
        for r in counts:
            got[int(r["_b"])] = r["count"]
        out[column] = [float(v) for v in got / max(got.sum(), 1)]
    return out


def learn(
    spark: SparkSession,
    catalog: str,
    spec: Spec,
    mode: str,
    train: Trainer,
    load: Loader,
    draws: int,
    table: str = "",
    cuts: list[float] | None = None,
) -> dict[str, Any]:
    """Learns one outcome from its feature table; a slot run passes its own table and the cuts."""
    started = time.time()
    feat = spark.table(table or feature_table(catalog, spec)).where("in_population")
    cuts = cuts or find_cuts(feat)
    rows = feat.withColumn("window", window_of(cuts)).cache()
    counts = count_windows(rows)
    out: dict[str, Any] = {
        "mode": mode,
        "counts": counts,
        "cuts": cuts,
        "leakage": spec.get("leakage", []),
    }
    reason = check_counts(counts)
    if reason:
        return out | {"state": "refused", "reason": reason}
    out["codes"] = fit_codes(rows.where(sf.col("window") == TRAIN), spec)
    rows = apply_codes(rows, out["codes"])
    names = list_features(rows)
    pdf = add_weights(
        draw_sample(rows, counts, mode).select(*names, "label", "window").toPandas(), counts
    )
    fit, check = pdf[pdf["window"] == TRAIN], pdf[pdf["window"] == CALIBRATION]
    leaks = find_leaks(fit, names)
    names = rank_features(fit, [n for n in names if n not in {x["feature"] for x in leaks}])
    raw, gains, params, tried = search(fit, check, names, mode, train, load)
    calibrator = fit_isotonic(
        load(raw)(to_matrix(check, names)),
        check["label"].to_numpy(float),
        check["weight"].to_numpy(float),
    )
    rule = build_rule(spec, rows.where(sf.col("window") == TRAIN))
    test = apply_rule(rule, rows.where(sf.col("window") == TEST))
    scored = score_rows(
        test.select("entity_key", "label_time", "label", "rule", *names),
        names,
        raw,
        calibrator,
        load,
    ).cache()
    judged = flag_too_good(judge_cells(build_cells(scored), draws=draws))
    out |= {
        "features": names,
        "suspected": leaks,
        "search": tried,
        "params": params,
        "calibrator": calibrator,
    }
    out |= {"rule": rule.words, "judge": judged, "drivers": rank_drivers(gains, fit)}
    out |= {
        "sample": {w: int((pdf["window"] == w).sum()) for w in (TRAIN, CALIBRATION)},
        "testRows": int(scored.count()),
    }
    out["reference"] = reference_of(scored, names[:DRIFT_FEATURES])
    out["referenceShares"] = shares_of(scored, out["reference"])
    out["state"] = "passed" if judged["passed"] else "failed"
    out["reason"] = describe_result(judged)
    out["seconds"] = round(time.time() - started, 1)
    out["_model"] = raw
    out["_scored"] = scored
    return out


def flag_too_good(j: dict[str, Any]) -> dict[str, Any]:
    """Fails a model whose test AUC is 0.99 or more: so perfect a score is a leak until shown."""
    if j.get("auc", 0) < TOO_GOOD_AUC:
        return j
    return j | {"passed": False, "failed": [*j.get("failed", []), TOO_GOOD]}


def describe_result(j: dict[str, Any]) -> str:
    if j["rare"]:
        gap = f"gap {j['pr_auc_low']:+.3f} to {j['pr_auc_high']:+.3f}"
        recall = f"recall at 0.5% {j['recall_at_budget']:.1%} vs {j['rule_recall_at_budget']:.1%}"
        head = f"PR-AUC {j['pr_auc']:.3f} vs rule {j['rule_pr_auc']:.3f} ({gap}); {recall}"
    else:
        gap = f"gap {j['auc_low']:+.3f} to {j['auc_high']:+.3f}"
        gain = f"top-10% gain {j['gain_at_top']:.0%}"
        head = f"AUC {j['auc']:.3f} vs rule {j['rule_auc']:.3f} ({gap}); {gain}"
    return head + ("" if j["passed"] else ": " + "; ".join(j["failed"]))


def run_prefix(spec: Spec, run: str, mode: str) -> str:
    """A first model lives under first-<version>; a full run under its run id."""
    folder = f"first-{int(spec['label']['version'])}" if mode == "first" else run
    return f"models/{spec['name']}/{folder}"


def save_run(
    s3: Objects, bucket: str, spec: Spec, run: str, result: dict[str, Any]
) -> dict[str, Any]:
    result.pop("_scored", None)
    raw, prefix = result.pop("_model", None), run_prefix(spec, run, result["mode"])
    if raw is not None:
        s3.put_object(Bucket=bucket, Key=f"{prefix}/trees.json", Body=raw)
        result["modelUri"] = f"s3://{bucket}/{prefix}/trees.json"
    s3.put_object(
        Bucket=bucket, Key=f"{prefix}/result.json", Body=json.dumps(result, default=float).encode()
    )
    return result


class Items(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...

    def get_item(self, **kwargs: Any) -> Any: ...

    def query(self, **kwargs: Any) -> Any: ...


def read_blob(db: Items, table: str, pk: str, sk: str) -> dict[str, Any]:
    got = db.get_item(
        TableName=table, Key={"pk": {"S": pk}, "sk": {"S": sk}}, ConsistentRead=True
    ).get("Item")
    return json.loads(got["body"]["S"]) if got else {}


def put_blob(db: Items, table: str, pk: str, sk: str, body: dict[str, Any], stamp: str) -> None:
    """Sets the body and keeps the item's other attributes, such as the costs the gate wrote."""
    key = {"pk": {"S": pk}, "sk": {"S": sk}}
    item = db.get_item(TableName=table, Key=key, ConsistentRead=True).get("Item") or dict(key)
    item |= {"body": {"S": json.dumps(body, sort_keys=True, default=float)}, "at": {"S": stamp}}
    db.put_item(TableName=table, Item=item)


def outcome_sk(spec: Spec) -> str:
    return f"OUTCOME#{spec['name']}"


def first_sk(spec: Spec) -> str:
    return f"FIRST#{spec['name']}#{int(spec['label']['version'])}"


def card_of(result: dict[str, Any], run: str, stamp: str, spec: Spec) -> dict[str, Any]:
    keep = {
        k: v for k, v in result.items() if k not in ("reference", "referenceShares", "calibrator")
    }
    return keep | {
        "run": run,
        "trainedAt": stamp,
        "dataVersion": int(spec["label"]["version"]),
        "spec": spec,
    }


def record(
    db: Items, table: str, spec: Spec, result: dict[str, Any], run: str, stamp: str
) -> dict[str, Any]:
    """A first model writes only its FIRST# item; a full run keeps the latest card and moves the
    champion on a pass.
    """
    pk, card = f"BRAIN#{spec['dataset']}", card_of(result, run, stamp, spec)
    if result["mode"] in ("first", "count"):
        put_blob(
            db,
            table,
            pk,
            first_sk(spec),
            card | {"model": champion_of(result, run, stamp, spec)},
            stamp,
        )
        return card
    body = read_blob(db, table, pk, outcome_sk(spec))
    body |= {"spec": spec, "latest": card}
    if result.get("state") == "passed":
        body["champion"] = champion_of(result, run, stamp, spec)
    elif body.get("champion") and not champion_holds(body["champion"], spec):
        body.pop("champion")
    put_blob(db, table, pk, outcome_sk(spec), body, stamp)
    return card


def champion_holds(champion: dict[str, Any], spec: Spec) -> bool:
    """A kept champion stays only while it reads no leakage column and its AUC is below too good."""
    leaks = {f"r_{c}" for c in spec.get("leakage", [])} | set(spec.get("leakage", []))
    if leaks & set(champion.get("features") or []):
        return False
    return float((champion.get("judge") or {}).get("auc", 0)) < TOO_GOOD_AUC


def champion_of(result: dict[str, Any], run: str, stamp: str, spec: Spec) -> dict[str, Any]:
    if "modelUri" not in result:
        return {}
    keep = (
        "codes",
        "modelUri",
        "features",
        "calibrator",
        "reference",
        "referenceShares",
        "judge",
        "drivers",
        "rule",
        "counts",
        "cuts",
    )
    return {k: result.get(k) for k in keep} | {
        "run": run,
        "promotedAt": stamp,
        "dataVersion": int(spec["label"]["version"]),
    }


def count_only(spark: SparkSession, catalog: str, spec: Spec) -> dict[str, Any]:
    """Counts the windows from the label and time alone, for the card when auto-train is off."""
    from ceap_jobs.brain.generic import epoch, label_column, population_column, read_rows

    df = read_rows(spark, catalog, spec)
    t = epoch(df, spec["entity"]["time"])
    rows = df.select(t.alias("label_time"), label_column(spec), population_column(spec)).where(
        "in_population"
    )
    cuts = find_cuts(rows)
    counts = count_windows(rows.withColumn("window", window_of(cuts)))
    refused = check_counts(counts)
    reason = refused or "counted only: auto-train is off, so nothing learns until a person accepts"
    state = "refused" if refused else "not_run"
    out = {"mode": "count", "counts": counts, "cuts": cuts, "leakage": spec.get("leakage", [])}
    return out | {"state": state, "reason": reason}


def run_learn(
    argv_args: dict[str, Any],
    db: Items,
    s3: Objects,
    spark: SparkSession,
    train: Trainer = train_xgboost,
    load: Loader = load_xgboost,
    draws: int = 1000,
) -> dict[str, Any]:
    from ceap_jobs.brain.generic import check_spec, write_features

    spec = check_spec(json.loads(argv_args["spec"]))
    step, mode, catalog = argv_args["step"], argv_args.get("mode") or "full", argv_args["catalog"]
    stamp = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    run = argv_args.get("run") or stamp.replace(":", "")
    out: dict[str, Any] = {}
    if mode == "count":
        counted = count_only(spark, catalog, spec)
        out["learn"] = record(db, argv_args["state_table"], spec, counted, run, stamp)
        return out
    if step in ("features", "all"):
        started = time.time()
        table, rows = write_features(spark, catalog, spec)
        out["features"] = {"table": table, "rows": rows, "seconds": round(time.time() - started, 1)}
    if step in ("learn", "all"):
        result = learn(spark, catalog, spec, mode, train, load, draws)
        result["featureStep"] = out.get("features")
        result = save_run(s3, argv_args["bucket"], spec, run, result)
        out["learn"] = record(db, argv_args["state_table"], spec, result, run, stamp)
    if step in ("slot-input", "slot-judge"):
        out["slot"] = run_slot(argv_args, db, s3, spark, spec, run, (train, load, draws))
    if step == "score":
        from ceap_jobs.score.outcome import score_outcome

        out["score"] = score_outcome(
            spark, catalog, db, argv_args["state_table"], spec, load, stamp, s3
        )
    return out


def run_slot(
    argv_args: dict[str, Any],
    db: Items,
    s3: Objects,
    spark: SparkSession,
    spec: Spec,
    run: str,
    learner: tuple[Trainer, Loader, int],
) -> dict[str, Any]:
    """Writes a slot run's input, or judges its output; the card keeps the cuts between them."""
    from ceap_jobs.slot.inputs import write_inputs
    from ceap_jobs.slot.judge import judge_slot, score_slot
    from ceap_jobs.slot.names import SCORE, read_slot, slot_sk

    slot, catalog, table = (
        read_slot(argv_args["slot"]),
        argv_args["catalog"],
        argv_args["state_table"],
    )
    mode = argv_args.get("mode") or ""
    if mode == SCORE and argv_args["step"] == "slot-judge":
        return score_slot(spark, catalog, db, table, s3, spec, slot, run, learner[1])
    if argv_args["step"] == "slot-judge":
        return judge_slot(
            spark, catalog, db, table, s3, argv_args["bucket"], spec, slot, run, learner
        )
    written = write_inputs(spark, catalog, spec, run, slot["stage"], mode)
    if mode == SCORE:
        return written
    stamp = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    pk, sk = f"BRAIN#{spec['dataset']}", slot_sk(spec, slot["app"])
    put_blob(db, table, pk, sk, read_blob(db, table, pk, sk) | written | {"inputAt": stamp}, stamp)
    return written


def parse_args(argv: list[str]) -> dict[str, Any]:
    import argparse

    parser = argparse.ArgumentParser(prog="ceap-outcome")
    for name in ("--step", "--spec", "--state_table"):
        parser.add_argument(name, required=True)
    for name in (
        "--mode",
        "--run",
        "--catalog_id",
        "--warehouse",
        "--artifacts_bucket",
        "--slot",
        "--slot_catalog_id",
    ):
        parser.add_argument(name, default="")
    parser.add_argument("--catalog", default="s3tablescatalog")
    args, _ = parser.parse_known_args(argv)
    if args.step not in ("features", "learn", "all", "score", "slot-input", "slot-judge"):
        raise ValueError(f"unknown step {args.step!r}")
    return vars(args) | {"bucket": args.artifacts_bucket}


def main(argv: list[str], db: Items, s3: Objects) -> dict[str, Any]:
    from ceap_jobs.session import Catalog, build_session
    from ceap_jobs.slot.names import SLOT_CATALOG

    args = parse_args(argv)
    warehouse = args["warehouse"] or None
    spark = build_session(
        "ceap-outcome",
        Catalog(args["catalog"], args["catalog_id"] or None, warehouse),
        Catalog(SLOT_CATALOG, args["slot_catalog_id"] or None, warehouse),
    )
    spark.conf.set("spark.sql.execution.arrow.pyspark.enabled", "true")
    return run_learn(args, db, s3, spark)
