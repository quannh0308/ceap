"""The judge for an export too large for the driver. Every window and score file stays a Spark
frame; only summaries whose size does not grow with the rows reach the driver: calibration blocks,
the gate's cells, per-group sums from a sorted pass, and per-bucket sums for resampling."""

from collections.abc import Callable, Iterable, Mapping
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray
from pyspark.sql import DataFrame
from pyspark.sql import functions as sf

from ceap_jobs.blocks import candidates as cands

LABEL, ROW_ID, RAW = "label", cands.ROW_ID, cands.RAW
EXACT = "decimal(38,18)"
EDGE_ERROR = 1e-4
BUCKETS = 500
BINS = 200
TRAIN_ROWS = 1_000_000
EPS = 1e-15
SEED = 7


def ddl(df: DataFrame, *extra: str) -> str:
    return ", ".join([*(f"`{c}` {t}" for c, t in df.dtypes), *extra])


def check_scores(
    window: DataFrame, scores: DataFrame, classes: list[str], name: str = "test"
) -> DataFrame:
    """candidates.check_scores on Spark frames: the window's rows with the candidate's raw scores;
    any missing, extra, repeated or not finite score fails the candidate with the same counts."""
    if ROW_ID not in scores.columns:
        raise cands.CandidateError(f"the {name} scores have no {ROW_ID} column")
    columns = cands.score_columns(pd.DataFrame(columns=scores.columns), classes)
    ids = window.select(ROW_ID)
    total = ids.count()
    seen = scores.agg(
        sf.count(sf.lit(1)).alias("n"), sf.countDistinct(ROW_ID).alias("d")
    ).collect()[0]
    repeated = int(seen["n"] - seen["d"])
    extra = scores.join(ids, ROW_ID, "left_anti").count()
    picked = scores.dropDuplicates([ROW_ID]).select(
        ROW_ID, *[sf.col(f"`{c}`").cast("double").alias(f"_s{i}") for i, c in enumerate(columns)]
    )
    joined = ids.join(picked, ROW_ID, "left")
    values = [sf.col(f"_s{i}") for i in range(len(columns))]
    empty = [v.isNull() | sf.isnan(v) for v in values]
    finite = [v.isNotNull() & ~sf.isnan(v) & (sf.abs(v) != float("inf")) for v in values]
    counted = joined.agg(
        sf.sum(sf.when(all_of(empty), 1).otherwise(0)).alias("missing"),
        sf.sum(sf.when(~all_of(finite), 1).otherwise(0)).alias("unfinite"),
    ).collect()[0]
    missing = int(counted["missing"] or 0)
    bad = int(counted["unfinite"] or 0) - missing
    if missing or extra or repeated or bad:
        parts = [f"scored {total - missing:,} of {total:,} {name} rows"]
        if extra:
            parts.append(f"{extra:,} scores name no {name} row")
        if repeated:
            parts.append(f"{repeated:,} rows scored twice")
        if bad:
            parts.append(f"{bad:,} scores are not finite numbers")
        raise cands.CandidateError("; ".join(parts))
    names = list(classes) if len(classes) > 2 else [RAW]
    return joined.select(ROW_ID, *[sf.col(f"_s{i}").alias(n) for i, n in enumerate(names)])


def all_of(cols: list[Any]) -> Any:
    out = cols[0]
    for c in cols[1:]:
        out = out & c
    return out


def bucketed(df: DataFrame, column: str, edges: list[float], out: str) -> DataFrame:
    from ceap_jobs.brain.outcome import bucket

    return bucket(df, column, edges, out)


def pinned(df: DataFrame, *keys: str) -> DataFrame:
    """One partition in a fixed row order, so Spark's quantile sketch and partial sums meet the rows
    the same way every run, whatever order the files were read in."""
    return df.orderBy(*keys).coalesce(1)


def exact_sum(column: Any) -> Any:
    """A sum that does not depend on the order the rows arrive in."""
    return sf.sum(column.cast(EXACT)).cast("double")


def quantile_edges(df: DataFrame, column: str, blocks: int) -> list[float]:
    probs = [i / blocks for i in range(1, blocks)]
    ordered = pinned(df.select(column), column)
    return [float(v) for v in np.unique(ordered.approxQuantile(column, probs, EDGE_ERROR))]


def fit_isotonic(df: DataFrame, score: str, label: str) -> dict[str, Any]:
    """outcome.fit_isotonic with block edges from Spark quantiles (each within EDGE_ERROR of its
    rank) and exact block sums, then the same pool-adjacent merge."""
    from ceap_jobs.brain.outcome import CALIBRATION_BLOCKS

    edges = quantile_edges(df, score, CALIBRATION_BLOCKS)
    rows = (
        bucketed(df.select(score, label), score, edges, "_b")
        .groupBy("_b")
        .agg(
            exact_sum(sf.col(score)).alias("x"),
            exact_sum(sf.col(label)).alias("y"),
            sf.count(sf.lit(1)).alias("n"),
        )
        .orderBy("_b")
        .collect()
    )
    merged: list[list[float]] = []
    for r in rows:
        merged.append([float(r["x"]), float(r["y"]), float(r["n"])])
        while len(merged) > 1 and merged[-2][1] / merged[-2][2] >= merged[-1][1] / merged[-1][2]:
            x2, y2, n2 = merged.pop()
            merged[-1] = [merged[-1][0] + x2, merged[-1][1] + y2, merged[-1][2] + n2]
    return {
        "method": "isotonic",
        "x": [m[0] / m[2] for m in merged],
        "y": [m[1] / m[2] for m in merged],
    }


def with_chance(df: DataFrame, calibrator: Mapping[str, Any], raw: str, out: str) -> DataFrame:
    x, y = list(calibrator["x"]), list(calibrator["y"])

    def run(batches: Iterable[pd.DataFrame]) -> Iterable[pd.DataFrame]:
        for pdf in batches:
            pdf[out] = np.interp(pdf[raw].to_numpy(float), x, y)
            yield pdf

    return df.mapInPandas(run, ddl(df, f"`{out}` double"))


def sorted_pass(df: DataFrame, score: str, positive: Any, shares: tuple[float, ...] = ()) -> Any:
    """One pass over the distinct scores from the highest down: totals, the positives' negatives
    above them and tied with them, and the positives and negatives in each top share of rows
    (curves.take_top). Groups stay on the executors; the driver gets a few numbers per partition."""
    groups = (
        df.select(sf.col(score).alias("s"), positive.cast("double").alias("p"))
        .groupBy("s")
        .agg(sf.sum("p").alias("p"), sf.count(sf.lit(1)).alias("r"))
        .orderBy(sf.desc("s"))
        .select("p", "r")
        .rdd.cache()
    )

    def totals(i: int, it: Iterable[Any]) -> Iterable[tuple[int, float, float]]:
        pr = np.asarray([(float(a), float(b)) for a, b in it]).reshape(-1, 2)
        yield i, float(pr[:, 0].sum()), float(pr[:, 1].sum())

    parts = sorted(groups.mapPartitionsWithIndex(totals).collect())
    offsets, rows_before, neg_before = {}, 0.0, 0.0
    for i, p, r in parts:
        offsets[i] = (rows_before, neg_before)
        rows_before, neg_before = rows_before + r, neg_before + (r - p)
    total_p = sum(p for _, p, _ in parts)
    total = rows_before
    cuts = [total * s for s in shares]

    def sums(i: int, it: Iterable[Any]) -> Iterable[list[float]]:
        pr = np.asarray([(float(a), float(b)) for a, b in it]).reshape(-1, 2)
        p, r = pr[:, 0], pr[:, 1]
        q = r - p
        rows0, neg0 = offsets[i]
        above = neg0 + np.r_[0, np.cumsum(q)[:-1]]
        before = rows0 + np.r_[0, np.cumsum(r)[:-1]]
        out = [float(np.sum(p * above)), float(np.sum(p * q))]
        for cut in cuts:
            take = np.clip(cut - before, 0, r)
            part = np.divide(take, r, out=np.zeros_like(take), where=r > 0)
            out += [float(np.sum(p * part)), float(np.sum(q * part))]
        yield out

    got = np.asarray(groups.mapPartitionsWithIndex(sums).collect()).reshape(-1, 2 + 2 * len(cuts))
    groups.unpersist()
    added = got.sum(axis=0) if len(got) else np.zeros(2 + 2 * len(cuts))
    return {
        "P": total_p,
        "Q": total - total_p,
        "above": float(added[0]),
        "tied": float(added[1]),
        "top": [(float(added[2 + 2 * k]), float(added[3 + 2 * k])) for k in range(len(cuts))],
    }


def auc_of(stats: Mapping[str, Any], tie: float = 0.5) -> float:
    """Exact AUC from a sorted pass: ties count tie (0.5 is Mann-Whitney, as rank_average and
    Ranked.auc; 1.0 counts a tied positive as above, as train.job.score_auc)."""
    p, q = stats["P"], stats["Q"]
    if not p or not q:
        return 0.5
    return float(1 - (stats["above"] + (1 - tie) * stats["tied"]) / (p * q))


def exact_auc(df: DataFrame, score: str, positive: Any, tie: float = 0.5) -> float:
    return auc_of(sorted_pass(df, score, positive), tie)


def curves(df: DataFrame, model: str, rule: str, positive: Any) -> list[dict[str, float]]:
    """curves.curves_of_scores from two sorted passes: the same points, exactly."""
    from ceap_jobs.trust.curves import SHARES

    m, r = sorted_pass(df, model, positive, SHARES), sorted_pass(df, rule, positive, SHARES)
    if m["P"] + m["Q"] == 0:
        return []

    def point(s: Mapping[str, Any], k: int) -> tuple[float, float, float]:
        tp, fp = s["top"][k]
        recall = tp / s["P"] if s["P"] else 0.0
        fpr = fp / s["Q"] if s["Q"] else 0.0
        return recall, fpr, tp / (tp + fp) if tp + fp else 0.0

    out = []
    for k, share in enumerate(SHARES):
        (a, b, c), (d, e, f) = point(m, k), point(r, k)
        out.append(
            {
                "share": share,
                "recall": round(a, 4),
                "fpr": round(b, 4),
                "precision": round(c, 4),
                "ruleRecall": round(d, 4),
                "ruleFpr": round(e, 4),
                "rulePrecision": round(f, 4),
            }
        )
    return out


def top_mean(df: DataFrame, score: str, k: int) -> float:
    """train.job.value_at_budget: the label mean of the k highest scores; ties at the cut break by
    row id, as on the per-row path, whose windows are sorted by row id."""
    got = df.orderBy(sf.desc(score), ROW_ID).limit(k).agg(sf.avg(LABEL)).collect()[0][0]
    return float(got or 0.0)


def ece(df: DataFrame, chance: str, bins: int = 10) -> float:
    """train.job.measure_ece: equal-count bins of rows ordered by chance (ties by row id), each
    bin's mean chance and label rounded to 4 places, then the mean gap."""
    n = df.count()
    count = min(bins, n)
    if not count:
        return 0.0
    starts = [k * n // count for k in range(count + 1)]

    def bin_of(i: int) -> int:
        k = int(np.searchsorted(starts, i, side="right")) - 1
        return min(k, count - 1)

    ordered = df.select(chance, LABEL, ROW_ID).orderBy(chance, ROW_ID).rdd.zipWithIndex()
    binned = ordered.map(lambda t: (bin_of(t[1]), float(t[0][0]), int(t[0][1])))
    sums = (
        df.sparkSession.createDataFrame(binned, "b int, c double, y int")
        .groupBy("b")
        .agg(
            exact_sum(sf.col("c")).alias("c"),
            sf.sum("y").alias("y"),
            sf.count(sf.lit(1)).alias("m"),
        )
        .collect()
    )
    gaps = [abs(round(r["c"] / r["m"], 4) - round(r["y"] / r["m"], 4)) for r in sums]
    return float(sum(gaps) / len(gaps))


def bucket_of() -> Any:
    return sf.pmod(sf.xxhash64(sf.col(ROW_ID).cast("string"), sf.lit(SEED)), sf.lit(BUCKETS))


def poisson(draws: int) -> NDArray[Any]:
    return np.random.default_rng(SEED).poisson(1.0, (draws, BUCKETS)).astype(float)


def percentiles(values: NDArray[Any]) -> tuple[float, float]:
    low, high = np.percentile(values, [2.5, 97.5])
    return float(low), float(high)


def class_histograms(df: DataFrame, columns: list[str], classes: int) -> NDArray[Any]:
    """Rows per bootstrap bucket, class, score bin and positive (y is that class), for each score
    column of a class: shape (buckets, columns, BINS, 2). The size does not depend on the rows."""
    out = np.zeros((BUCKETS, len(columns), BINS, 2))
    for j, col in enumerate(columns):
        edges = quantile_edges(df, col, BINS)
        rows = (
            bucketed(df.select(col, "_y", "_b"), col, edges, "_g")
            .groupBy("_b", "_g", (sf.col("_y") == j % classes).cast("int").alias("_p"))
            .count()
            .collect()
        )
        for r in rows:
            out[int(r["_b"]), j, int(r["_g"]), int(r["_p"])] = r["count"]
    return out


def binned_aucs(hist: NDArray[Any]) -> NDArray[Any]:
    """Mann-Whitney AUC per draw and column from weighted bin counts (..., BINS, 2), bins ordered by
    score ascending; rows in one bin count as tied."""
    neg, pos = hist[..., 0], hist[..., 1]
    below = np.cumsum(neg, axis=-1) - neg
    p, q = pos.sum(axis=-1), neg.sum(axis=-1)
    hits = np.sum(pos * (below + neg / 2), axis=-1)
    out: NDArray[Any] = np.where((p > 0) & (q > 0), hits / np.where(p * q > 0, p * q, 1), 0.5)
    return out


def resampled_gaps(
    hist: NDArray[Any], classes: int, draws: int, exact_gap: float
) -> tuple[float, float]:
    """Macro AUC gap of the first `classes` columns over the next `classes` on the same Poisson
    resamples of buckets, shifted so the full-data binned gap sits on the exact gap."""
    flat = hist.reshape(BUCKETS, -1)
    w = poisson(draws)
    drawn = (w @ flat).reshape(draws, *hist.shape[1:])
    aucs = binned_aucs(drawn)
    gaps = aucs[:, :classes].mean(axis=1) - aucs[:, classes:].mean(axis=1)
    full = binned_aucs(hist.sum(axis=0))
    shift = exact_gap - float(full[:classes].mean() - full[classes:].mean())
    return percentiles(gaps + shift)


def bucket_sums(df: DataFrame, columns: list[Any]) -> NDArray[Any]:
    """Sums of each column expression per bootstrap bucket: shape (buckets, columns)."""
    rows = (
        df.groupBy("_b")
        .agg(*[exact_sum(c).alias(f"_c{i}") for i, c in enumerate(columns)])
        .collect()
    )
    out = np.zeros((BUCKETS, len(columns)))
    for r in rows:
        out[int(r["_b"])] = [float(r[f"_c{i}"] or 0.0) for i in range(len(columns))]
    return out


def sample_train(df: DataFrame, rows: int = TRAIN_ROWS) -> pd.DataFrame:
    """At most rows train rows, picked by a seeded hash of the row id, sorted by row id."""
    total = df.count()
    if total > rows:
        share = sf.pmod(sf.xxhash64(sf.col(ROW_ID).cast("string"), sf.lit(SEED)), sf.lit(total))
        df = df.where(share < rows)
    picked: pd.DataFrame = df.toPandas()
    return picked.sort_values(ROW_ID, kind="stable").reset_index(drop=True)


def key_columns(df: DataFrame, column: str) -> DataFrame:
    """judge_step.key_metadata on a Spark frame."""
    key = sf.col(column).cast("string")
    return (
        df.withColumn("_key_length", sf.length(key).cast("double"))
        .withColumn("_key_suffix", sf.lower(sf.substring_index(key, ".", -1)))
        .withColumn(
            "_key_folder",
            sf.when(sf.instr(key, "/") > 0, sf.regexp_extract(key, r"^(.*)/[^/]*$", 1)).otherwise(
                key
            ),
        )
        .withColumn(
            "_key_depth",
            (sf.length(key) - sf.length(sf.regexp_replace(key, "/", ""))).cast("double"),
        )
    )


Predictor = Callable[[NDArray[Any]], NDArray[Any]]


def metadata_auc(
    train: DataFrame,
    test: DataFrame,
    columns: list[str],
    fit: Callable[[pd.DataFrame, NDArray[Any]], tuple[Callable[[pd.DataFrame], NDArray[Any]], Any]],
    classes: list[int],
) -> float:
    """judge_step.metadata_auc with the model trained on at most TRAIN_ROWS train rows (a seeded
    sample, as training samples) and its AUC measured exactly on every test row."""
    picked = sample_train(train.select(ROW_ID, *columns, "_y"))
    aucs = []
    for k in classes:
        model, _ = fit(picked, (picked["_y"].to_numpy(int) == k).astype(float))

        def run(batches: Iterable[pd.DataFrame], model: Any = model) -> Iterable[pd.DataFrame]:
            for pdf in batches:
                yield pd.DataFrame({"_m": model(pdf), "_y": pdf["_y"].to_numpy(int)})

        scored = test.select(*columns, "_y").mapInPandas(run, "_m double, _y int")
        aucs.append(exact_auc(scored, "_m", sf.col("_y") == k))
    return float(np.mean(aucs))


def rule_columns(df: DataFrame, manifest: Mapping[str, Any]) -> DataFrame:
    """judge_step.rule_columns on a Spark frame."""
    rule = manifest.get("rule") or {}
    named = {f"k_{c}" for c in rule.get("columns") or []} | (
        {"rule_given"} if rule.get("kind") == "given" else set()
    )
    keep = [c for c in df.columns if str(c).startswith(("k_", "r_", "h_")) or c in named]
    picked = [
        sf.col(f"`{c}`").cast("string").alias(c) if str(c).startswith("k_") else sf.col(f"`{c}`")
        for c in keep
    ]
    return df.select(ROW_ID, sf.col(LABEL).cast("int").alias(LABEL), *picked)


def rule_frame(inputs: Any) -> tuple[DataFrame, str]:
    from ceap_jobs.brain.outcome import apply_rule, build_rule

    train = pinned(rule_columns(inputs.frame("train"), inputs.manifest), ROW_ID)
    test = pinned(rule_columns(inputs.frame("test"), inputs.manifest), ROW_ID)
    rule = build_rule({"rule": inputs.manifest.get("rule") or {}}, train)
    return apply_rule(rule, test).select(ROW_ID, sf.col("rule").cast("double")), rule.words


def labels_of(df: DataFrame) -> DataFrame:
    return df.select(ROW_ID, sf.col(LABEL).cast("int").alias(LABEL))


def binary_frame(inputs: Any, c: Mapping[str, Any]) -> DataFrame:
    """judge_step.binary_scored: the test rows' raw score and the chance from isotonic on the
    calibration window."""
    if c.get("backend") == "glue":
        return glue_frame(inputs, c)
    cal_w, test_w = inputs.frame("calibration"), inputs.frame("test")
    cal = check_scores(cal_w, inputs.scores_frame(c, "calibration"), [], "calibration")
    test = check_scores(test_w, inputs.scores_frame(c, "test"), [], "test")
    calibrator = fit_isotonic(cal.join(labels_of(cal_w), ROW_ID), RAW, LABEL)
    scored = test.join(labels_of(test_w), ROW_ID).withColumnRenamed(RAW, "score")
    return with_chance(scored.select(ROW_ID, LABEL, "score"), calibrator, "score", "chance")


def glue_frame(inputs: Any, c: Mapping[str, Any]) -> DataFrame:
    """judge_step.glue_rescored kept in Spark."""
    import json

    from ceap_jobs.brain.generic import apply_codes
    from ceap_jobs.brain.outcome import load_xgboost, score_rows

    raw = inputs.read_bytes(str(c.get("modelKey") or ""))
    body = inputs.read_bytes(str(c.get("resultKey") or "")) if raw else b""
    result = json.loads(body) if body else {}
    if not raw or not result:
        raise cands.CandidateError("the Glue candidate's trees.json or result.json cannot be read")
    names = [str(n) for n in result["features"]]
    df = apply_codes(inputs.frame("test"), result.get("codes") or {})
    picked = df.select(ROW_ID, sf.col(LABEL).cast("int").alias(LABEL), *names)
    scored = score_rows(picked, names, raw, result["calibrator"], load_xgboost)
    return scored.select(ROW_ID, LABEL, "score", "chance")


def cells_judge(frame: DataFrame, draws: int) -> dict[str, Any]:
    from ceap_jobs.brain.outcome import build_cells
    from ceap_jobs.trust.bins import judge_cells

    cols = [sf.col(c).cast("double").alias(c) for c in (LABEL, "score", "chance", "rule")]
    rows = pinned(frame.select(ROW_ID, *cols), ROW_ID).select(LABEL, "score", "chance", "rule")
    return judge_cells(build_cells(rows), draws=draws)


def rank_measures(frame: DataFrame, inputs: Any) -> dict[str, Any]:
    """judge_step.rank_measures: value at budget against the rule, AUC and calibration error."""
    k = int(inputs.manifest.get("k") or max(1, frame.count() // 100))
    mine, theirs = top_mean(frame, "chance", k), top_mean(frame, "rule", k)
    gain = (mine - theirs) / theirs if theirs else (1.0 if mine > 0 else 0.0)
    return {
        "rank": {
            "k": float(k),
            "valueAtBudget": mine,
            "championValue": theirs,
            "gainAtBudget": gain,
            "auc": exact_auc(frame, "chance", sf.col(LABEL) == 1, tie=1.0),
            "calibration": ece(frame, "chance"),
        }
    }


def meta_measure(inputs: Any, train: DataFrame, test: DataFrame) -> Callable[[], float | None]:
    """The metadata-only model's AUC for judge_step.too_good, on frames that carry _y."""
    from ceap_jobs.blocks import judge_step

    def measure() -> float | None:
        from ceap_jobs.brain.outcome import load_xgboost, train_xgboost

        columns = [str(c) for c in inputs.manifest.get("metadata") or []]
        tr, te = train, test
        if not columns:
            media = [
                str(m["column"])
                for m in inputs.manifest.get("media") or []
                if m.get("inputKind") in ("image", "video")
            ]
            if not media or media[0] not in train.columns:
                return None
            tr, te = key_columns(train, media[0]), key_columns(test, media[0])
            columns = judge_step.KEY_META
        if not columns or columns[0] not in tr.columns:
            return None
        top = tr.agg(sf.max("_y")).collect()[0][0] or 0
        classes = sorted(r[0] for r in tr.select("_y").distinct().collect()) if top > 1 else [1]

        def fit(picked: pd.DataFrame, yt: NDArray[Any]) -> tuple[Any, Any]:
            codes: dict[str, Any] = {}
            for col in columns:
                if not pd.api.types.is_numeric_dtype(picked[col]):
                    values = sorted(picked[col].astype(str).unique())
                    codes[col] = {v: float(i) for i, v in enumerate(values)}
            x = judge_step.metadata_frame(picked, columns, codes)
            raw, _ = train_xgboost(x, yt, np.ones(len(yt)), dict(judge_step.META_PARAMS), columns)
            run = load_xgboost(raw)
            return (lambda pdf: run(judge_step.metadata_frame(pdf, columns, dict(codes)))), raw

        return metadata_auc(tr, te, columns, fit, classes)

    return measure


def binary_y(inputs: Any, name: str) -> DataFrame:
    df: DataFrame = inputs.frame(name)
    return df.withColumn("_y", sf.col(LABEL).cast("int"))


def judge_binary(inputs: Any, c: dict[str, Any], rule: DataFrame, draws: int) -> None:
    from ceap_jobs.blocks import judge_step

    frame = binary_frame(inputs, c).join(rule, ROW_ID, "left").fillna(0.0, ["rule"]).persist()
    j = cells_judge(frame, draws)
    if inputs.purpose == "rank":
        j |= rank_measures(frame, inputs)
        j["passed"], j["failed"] = judge_step.rank_decision(j)
    measure = meta_measure(inputs, binary_y(inputs, "train"), binary_y(inputs, "test"))
    leak = judge_step.too_good(inputs, float(j["auc"]), measure)
    if leak:
        j |= {"passed": False, "failed": [*j.get("failed", []), leak], "tooGood": True}
    c["_frame"] = frame
    judge_step.finish(c, j, bool(j["passed"]), j.get("failed") or [])


def folded_y(df: DataFrame, fold: Mapping[str, str], kept: list[str]) -> DataFrame:
    """Rows whose label folds into a kept class, with _y the class's place in kept."""
    index = {k: i for i, k in enumerate(kept)}
    pairs = [x for v, to in fold.items() for x in (sf.lit(v), sf.lit(index[to]))]
    label = sf.col(LABEL).cast("string")
    return df.where(label.isin(list(fold))).withColumn("_y", sf.create_map(*pairs)[label])


def class_raws(df: DataFrame, fold: Mapping[str, str], kept: list[str]) -> DataFrame:
    for i, k in enumerate(kept):
        members = [sf.col(f"`{v}`") for v, to in fold.items() if to == k]
        total = members[0]
        for m in members[1:]:
            total = total + m
        df = df.withColumn(f"_r{i}", total)
    return df


def multiclass_probs(
    inputs: Any, c: Mapping[str, Any], fold: Mapping[str, str], kept: list[str]
) -> DataFrame:
    """judge_step.multiclass_probs: per-class isotonic on calibration, renormalised, the top label
    recalibrated; rows _y, _p<i>, _top and _pick."""
    from ceap_jobs.blocks.judge_step import retop
    from ceap_jobs.brain.outcome import calibrate
    from ceap_jobs.trust.multiclass import normalize

    classes, k = inputs.classes, len(kept)
    framed = {}
    for w in ("calibration", "test"):
        window = inputs.frame(w)
        scored = check_scores(window, inputs.scores_frame(c, w), classes, w)
        labelled = folded_y(window.select(ROW_ID, LABEL), fold, kept).select(ROW_ID, "_y")
        framed[w] = class_raws(scored.join(labelled, ROW_ID), fold, kept).select(
            ROW_ID, "_y", *[f"_r{i}" for i in range(k)]
        )
    cal = framed["calibration"]
    per = [
        fit_isotonic(cal.withColumn("_h", (sf.col("_y") == i).cast("double")), f"_r{i}", "_h")
        for i in range(k)
    ]

    def probs(pdf: pd.DataFrame) -> NDArray[Any]:
        stacked = [calibrate(per[i], pdf[f"_r{i}"].to_numpy(float)) for i in range(k)]
        out: NDArray[Any] = normalize(np.column_stack(stacked))
        return out

    def tops(batches: Iterable[pd.DataFrame]) -> Iterable[pd.DataFrame]:
        for pdf in batches:
            p = probs(pdf)
            right = (p.argmax(axis=1) == pdf["_y"].to_numpy(int)).astype(float)
            yield pd.DataFrame({"_top": p.max(axis=1), "_right": right})

    top = fit_isotonic(cal.mapInPandas(tops, "_top double, _right double"), "_top", "_right")
    names = [f"_p{i}" for i in range(k)]

    def test_rows(batches: Iterable[pd.DataFrame]) -> Iterable[pd.DataFrame]:
        for pdf in batches:
            p = probs(pdf)
            p = normalize(retop(p, calibrate(top, p.max(axis=1))))
            out = pd.DataFrame(p, columns=names)
            out.insert(0, "_y", pdf["_y"].to_numpy(int))
            out.insert(0, ROW_ID, pdf[ROW_ID].to_numpy())
            out["_top"], out["_pick"] = p.max(axis=1), p.argmax(axis=1).astype(int)
            yield out

    test = framed["test"]
    schema = ddl(test.select(ROW_ID), "_y int", *[f"{n} double" for n in names])
    return test.mapInPandas(test_rows, f"{schema}, _top double, _pick int")


def multiclass_baseline(inputs: Any, kept: list[str], fold: Mapping[str, str]) -> DataFrame:
    """judge_step.multiclass_baseline: per test row the train class shares within the category
    column that fits train best (add-one counts), or the overall train shares; rows _q<i>."""
    k = len(kept)
    train = folded_y(inputs.frame("train"), fold, kept)
    test = folded_y(inputs.frame("test"), fold, kept)
    counts = {int(r["_y"]): r["count"] for r in train.groupBy("_y").count().collect()}
    total = max(sum(counts.values()), 1)
    overall = [counts.get(i, 0) / total for i in range(k)]
    best, best_loss = None, float("inf")
    for col in [c for c in train.columns if str(c).startswith("k_")]:
        values = train.select(sf.col(f"`{col}`").cast("string").alias("_v"), "_y")
        table = values.groupBy("_v").pivot("_y", list(range(k))).count().fillna(0)
        size = sum((sf.col(str(i)) + 1 for i in range(k)), sf.lit(0.0))
        shares = table.select(
            "_v", *[((sf.col(str(i)) + 1) / size).alias(f"_s{i}") for i in range(k)]
        )
        picked = sf.element_at(sf.array(*[f"_s{i}" for i in range(k)]), sf.col("_y") + 1)
        loss = (
            values.join(shares, "_v", "left")
            .agg(sf.avg(-sf.log(sf.greatest(picked, sf.lit(EPS)))))
            .collect()[0][0]
        )
        if loss is not None and loss < best_loss:
            best, best_loss = (col, shares), float(loss)
    if best is None:
        return test.select(ROW_ID, *[sf.lit(overall[i]).alias(f"_q{i}") for i in range(k)])
    col, shares = best
    rows = test.select(ROW_ID, sf.col(f"`{col}`").cast("string").alias("_v")).join(
        shares, "_v", "left"
    )
    return rows.select(
        ROW_ID, *[sf.coalesce(f"_s{i}", sf.lit(overall[i])).alias(f"_q{i}") for i in range(k)]
    )


def picked_log(cols: list[str]) -> Any:
    chosen = sf.element_at(sf.array(*cols), sf.col("_y") + 1)
    return -sf.log(sf.greatest(sf.least(chosen, sf.lit(1.0)), sf.lit(EPS)))


def judge_multiclass(inputs: Any, c: dict[str, Any], fold: Mapping[str, str], draws: int) -> None:
    """judge_step.judge_multiclass on Spark frames; the point numbers are exact, the bounds come
    from Poisson resamples of BUCKETS row buckets."""
    from ceap_jobs.blocks import judge_step
    from ceap_jobs.trust import multiclass
    from ceap_jobs.trust.bins import CALIBRATION_BINS

    kept = sorted(set(fold.values()), key=lambda v: (v == multiclass.OTHER, v))
    k = len(kept)
    p_cols, q_cols = [f"_p{i}" for i in range(k)], [f"_q{i}" for i in range(k)]
    t = (
        multiclass_probs(inputs, c, fold, kept)
        .join(multiclass_baseline(inputs, kept, fold), ROW_ID)
        .withColumn("_b", bucket_of())
        .persist()
    )
    model = [exact_auc(t, p_cols[i], sf.col("_y") == i) for i in range(k)]
    rule = [exact_auc(t, q_cols[i], sf.col("_y") == i) for i in range(k)]
    sums = bucket_sums(t, [picked_log(p_cols), picked_log(q_cols), sf.lit(1.0)])
    lp, lq, n = sums.sum(axis=0)
    edges = quantile_edges(t, "_top", CALIBRATION_BINS)
    right = (sf.col("_pick") == sf.col("_y")).cast("double")
    gaps = (
        bucketed(t.select("_top", "_pick", "_y"), "_top", edges, "_g")
        .groupBy("_g")
        .agg(exact_sum(sf.col("_top")).alias("a"), sf.sum(right).alias("r"))
        .collect()
    )
    out: dict[str, Any] = {
        "classes": list(kept),
        "rows": int(n),
        "macro_auc": float(np.mean(model)),
        "rule_macro_auc": float(np.mean(rule)),
        "log_loss": float(lp / max(n, EPS)),
        "rule_log_loss": float(lq / max(n, EPS)),
        "calibration": float(sum(abs(r["a"] - r["r"]) for r in gaps) / max(n, 1)),
        "per_class_auc": dict(zip(kept, model, strict=True)),
    }
    out["auc"] = out["macro_auc"]
    out["log_loss_skill"] = 1 - out["log_loss"] / max(out["rule_log_loss"], EPS)
    hist = class_histograms(t, [*p_cols, *q_cols], k)
    exact_gap = out["macro_auc"] - out["rule_macro_auc"]
    out["auc_low"], out["auc_high"] = resampled_gaps(hist, k, draws, exact_gap)
    drawn = poisson(draws) @ sums
    mean_p = drawn[:, 0] / np.maximum(drawn[:, 2], EPS)
    mean_q = drawn[:, 1] / np.maximum(drawn[:, 2], EPS)
    out["skill_low"], out["skill_high"] = percentiles(1 - mean_p / np.maximum(mean_q, EPS))
    j = out | multiclass.decide(out)
    matrix = np.zeros((k, k), dtype=int)
    for r in t.groupBy("_y", "_pick").count().collect():
        matrix[int(r["_y"]), int(r["_pick"])] = r["count"]
    j["confusion"] = [[int(v) for v in row] for row in matrix]
    j["curves"] = {
        name: curves(t, p_cols[i], q_cols[i], sf.col("_y") == i) for i, name in enumerate(kept)
    }
    measure = meta_measure(
        inputs,
        folded_y(inputs.frame("train"), fold, kept),
        folded_y(inputs.frame("test"), fold, kept),
    )
    leak = judge_step.too_good(inputs, float(j["macro_auc"]), measure)
    if leak:
        j |= {"passed": False, "failed": [*j["failed"], leak], "tooGood": True}
    c["_table"], c["_aucs"], c["_k"] = t, model, k
    judge_step.finish(c, j, bool(j["passed"]), j["failed"])


def judge_forecast(inputs: Any, c: dict[str, Any], draws: int) -> None:
    """judge_step.judge_forecast: the WAPE gain over the baseline forecast, exact on every row, its
    lower bound from Poisson resamples of BUCKETS row buckets."""
    from ceap_jobs.blocks import judge_step

    test = inputs.frame("test")
    base_col = str(inputs.manifest.get("baseline") or "baseline")
    if base_col not in test.columns:
        raise cands.CandidateError("the export holds no baseline forecast to compare with")
    raw = check_scores(test, inputs.scores_frame(c, "test"), [], "test")
    values = test.select(
        ROW_ID,
        sf.col(LABEL).cast("double").alias("_yv"),
        sf.col(f"`{base_col}`").cast("double").alias("_bv"),
    )
    t = raw.join(values, ROW_ID).withColumn("_b", bucket_of())
    y, f, b = sf.col("_yv"), sf.col(RAW), sf.col("_bv")
    sums = bucket_sums(t, [sf.abs(y - f), sf.abs(y - b), sf.abs(y)])

    def gain(s: NDArray[Any]) -> NDArray[Any]:
        wape = s[..., 0] / np.maximum(s[..., 2], 1e-12)
        base = s[..., 1] / np.maximum(s[..., 2], 1e-12)
        out: NDArray[Any] = np.where(base > 0, 1 - wape / np.where(base > 0, base, 1), 0.0)
        return out

    full = float(gain(sums.sum(axis=0)))
    low = float(np.percentile(gain(poisson(draws) @ sums), 2.5))
    bar = judge_step.FORECAST_BAR
    failed = [] if full >= bar else [f"WAPE gain {full:.3f} < {bar}"]
    judge_step.finish(c, {"wapeGain": full, "wapeGain_low": low}, not failed, failed)


def gap_fn(draws: int) -> cands.GapFn:
    """judge_step.gap_fn on Spark frames."""
    from ceap_jobs.blocks import judge_step

    def gap(a: dict[str, Any], b: dict[str, Any]) -> dict[str, float]:
        if "_ari" in a:
            return judge_step.ari_gap(a, b)
        if "_table" in a:
            k = a["_k"]
            mine, other = [f"_p{i}" for i in range(k)], [f"_o{i}" for i in range(k)]
            ta = a["_table"].select(ROW_ID, "_y", "_b", *mine)
            tb = b["_table"].select(
                ROW_ID, *[sf.col(m).alias(o) for m, o in zip(mine, other, strict=True)]
            )
            hist = class_histograms(ta.join(tb, ROW_ID), [*mine, *other], k)
            exact = float(np.mean(a["_aucs"]) - np.mean(b["_aucs"]))
            low, high = resampled_gaps(hist, k, draws, exact)
            return {"gap": exact, "low": low, "high": high}
        frame = (
            a["_frame"]
            .select(ROW_ID, LABEL, "score", "chance")
            .join(b["_frame"].select(ROW_ID, sf.col("score").alias("rule")), ROW_ID)
        )
        g, low, high = judge_step.main_gap(cells_judge(frame, draws))
        return {"gap": g, "low": low, "high": high}

    return gap


def class_counts(df: DataFrame) -> dict[str, int]:
    labels = df.select(sf.col(LABEL).cast("string").alias("_l")).groupBy("_l").count()
    return {str(r["_l"]): int(r["count"]) for r in labels.collect()}


def fold_of(inputs: Any) -> tuple[dict[str, str], str]:
    """judge_step.fold_of with the class counts from Spark."""
    from ceap_jobs.trust import multiclass

    if len(inputs.classes) <= 2:
        return {}, ""
    train, test = class_counts(inputs.frame("train")), class_counts(inputs.frame("test"))
    folding = multiclass.fold_classes(train, test)
    inputs.manifest["folding"] = {k: v for k, v in folding.items() if k != "fold"}
    return dict(folding.get("fold") or {}), str(folding.get("refused") or "")


def split_groups(
    inputs: Any, frames: Mapping[str, DataFrame], key: str, used: Mapping[str, Any]
) -> tuple[dict[str, Any], list[str]]:
    from ceap_jobs.deep import split as splits

    report: dict[str, Any] = {}
    problems = []
    parts = [
        f.select(sf.col(f"`{key}`").alias("_k"), sf.lit(w).alias("_w")) for w, f in frames.items()
    ]
    seen = parts[0].unionByName(parts[1]).unionByName(parts[2])
    spread = (
        seen.where(sf.col("_k").isNotNull()).groupBy("_k").agg(sf.countDistinct("_w").alias("_n"))
    )
    report["groups"] = int(spread.count())
    report["groupsInTwoWindows"] = int(spread.where(sf.col("_n") > 1).count())
    if report["groupsInTwoWindows"]:
        problems.append(
            f"{report['groupsInTwoWindows']:,} groups have rows in more than one window"
        )
    if used.get("kind") == splits.HASH:
        seed = int(used.get("seed", splits.SEED))

        def off(batches: Iterable[pd.DataFrame]) -> Iterable[pd.DataFrame]:
            for pdf in batches:
                want = splits.hash_windows(pdf["_k"].tolist(), seed)
                yield pd.DataFrame({"_o": [int((want != pdf["_w"].to_numpy()).sum())]})

        got = seen.mapInPandas(off, "_o long").agg(sf.sum("_o")).collect()[0][0]
        report["rowsOffRule"] = int(got or 0)
        if report["rowsOffRule"]:
            problems.append(
                f"{report['rowsOffRule']:,} rows sit in a window their hash does not name"
            )
    return report, problems


def check_split(inputs: Any) -> str:
    """judge_step.check_split with the group, hash and time checks run in Spark."""
    from ceap_jobs.deep import split as splits

    used = dict(inputs.manifest.get("split") or {})
    time = inputs.manifest.get("time")
    frames = {w: inputs.frame(w) for w in splits.WINDOWS}
    key = inputs.key if inputs.key in frames["train"].columns else ""
    report: dict[str, Any] = {"kind": used.get("kind", "")}
    problems: list[str] = []
    ids = [f.select(ROW_ID) for f in frames.values()]
    every = ids[0].unionByName(ids[1]).unionByName(ids[2])
    counted = every.agg(sf.count(ROW_ID).alias("n"), sf.countDistinct(ROW_ID).alias("d")).collect()[
        0
    ]
    report["repeatedRowIds"] = int(counted["n"] - counted["d"])
    if report["repeatedRowIds"]:
        problems.append(
            f"{report['repeatedRowIds']:,} rows repeat a row id another row already has"
        )
    if key:
        found, more = split_groups(inputs, frames, key, used)
        report |= found
        problems += more
    if used.get("kind") == splits.TIME and time:
        ends = []
        for w in splits.WINDOWS:
            r = frames[w].agg(sf.min(time).alias("a"), sf.max(time).alias("b")).collect()[0]
            ends.append((r["a"], r["b"]))
        report["overlaps"] = int(
            sum(1 for a, b in zip(ends, ends[1:], strict=False) if a[1] > b[0])
        )
        if report["overlaps"]:
            problems.append("the time windows overlap")
    inputs.manifest["splitCheck"] = report
    return "the export does not follow the split rule: " + "; ".join(problems) if problems else ""


def judge_one(
    inputs: Any, c: dict[str, Any], fold: Mapping[str, str], rule: list[Any], draws: int
) -> None:
    from ceap_jobs.blocks import judge_step

    if inputs.purpose == "segment":
        judge_step.judge_segment(c)
    elif inputs.purpose == "forecast":
        judge_forecast(inputs, c, draws)
    elif fold:
        judge_multiclass(inputs, c, fold, draws)
    else:
        if not rule:
            rule.extend(rule_frame(inputs))
        judge_binary(inputs, c, rule[0], draws)


def release(judged: list[dict[str, Any]]) -> None:
    for c in judged:
        for key in [key for key in c if key.startswith("_")]:
            held = c.pop(key)
            if isinstance(held, DataFrame):
                held.unpersist()


def judge_all(inputs: Any, found: list[dict[str, Any]], draws: int) -> dict[str, Any]:
    """judge_step.judge_all for an export over the driver's cell cap."""
    judged = cands.ordered(found)
    fold, refused = fold_of(inputs)
    refused = check_split(inputs) or refused
    rule: list[Any] = []
    for c in judged:
        if c.get("status", cands.FIT) not in (cands.FIT, "not_judged"):
            continue
        if refused:
            c["status"], c["reason"] = cands.FAILED, refused
            continue
        try:
            judge_one(inputs, c, fold, rule, draws)
        except cands.CandidateError as e:
            c["status"], c["reason"] = cands.FAILED, str(e)
    winner = cands.pick_winner(judged, gap_fn(draws))
    release(judged)
    words = str(rule[1]) if rule else ""
    return {"candidates": judged, "winner": winner, "refused": refused, "ruleWords": words}
