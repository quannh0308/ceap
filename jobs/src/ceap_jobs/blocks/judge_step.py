import argparse
import json
import re
import sys
from collections.abc import Callable, Mapping
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray

from ceap_jobs.blocks import candidates as cands
from ceap_jobs.blocks import card
from ceap_jobs.blocks.run import BlockError, Context, Result

DRAWS = 1000
SEGMENT_BAR = 0.8
FORECAST_BAR = 0.10
RANK_GAIN = 0.02
RANK_CALIBRATION = 0.05
LABEL, ROW_ID = "label", cands.ROW_ID
CELL_CAP = 20_000_000
META_PARAMS = {
    "objective": "binary:logistic",
    "tree_method": "hist",
    "max_depth": 4,
    "eta": 0.2,
    "num_round": 60,
    "seed": 7,
}

Reader = Callable[[str], pd.DataFrame]
BytesReader = Callable[[str], bytes]
FrameReader = Callable[[str], Any]


class Inputs:
    """The judge step's inputs: the export of the run's windows and how to read its files."""

    def __init__(
        self,
        manifest: Mapping[str, Any],
        read: Reader,
        prefix: str,
        spark: Any,
        read_bytes: BytesReader | None = None,
        read_frame: FrameReader | None = None,
        cell_cap: int = CELL_CAP,
    ) -> None:
        self.manifest = dict(manifest)
        self.read = read
        self.read_bytes = read_bytes or (lambda key: b"")
        self.read_frame = read_frame or (lambda key: spark.createDataFrame(read(key)))
        self.prefix = prefix.rstrip("/")
        self.spark = spark
        self.cell_cap = cell_cap
        self.windows: dict[str, pd.DataFrame] = {}
        self.frames: dict[str, Any] = {}
        self.cells: int | None = None

    def window(self, name: str) -> pd.DataFrame:
        if name not in self.windows:
            read = self.read(f"{self.prefix}/window={name}/")
            if ROW_ID in read.columns:
                read = read.sort_values(ROW_ID, kind="stable").reset_index(drop=True)
            self.windows[name] = read
        return self.windows[name]

    def frame(self, name: str) -> Any:
        """The window as a Spark frame, never collected to the driver."""
        if name not in self.frames:
            self.frames[name] = self.read_frame(f"{self.prefix}/window={name}/")
        return self.frames[name]

    def scores_frame(self, c: Mapping[str, Any], window: str) -> Any:
        return self.read_frame(scores_key(self, c, window))

    @property
    def big(self) -> bool:
        """Whether the export's windows hold more cells (rows times columns) than cell_cap, so the
        judge keeps every window in Spark instead of reading it whole to the driver."""
        if self.cells is None:
            self.cells = sum(
                self.frame(w).count() * len(self.frame(w).columns) for w in cands.WINDOWS
            )
        return self.cells > self.cell_cap

    @property
    def purpose(self) -> str:
        return str(self.manifest.get("purpose") or "classify")

    @property
    def classes(self) -> list[str]:
        return [str(c) for c in self.manifest.get("classes") or []]

    @property
    def media(self) -> bool:
        return any(k != "tabular" for k in self.kinds)

    @property
    def kinds(self) -> list[str]:
        named = [str(m.get("inputKind")) for m in self.manifest.get("media") or []]
        return sorted(set(self.manifest.get("kinds") or []) | set(named)) or ["tabular"]

    @property
    def key(self) -> str:
        return str(self.manifest.get("key") or "entity_key")


def scores_key(inputs: Inputs, c: Mapping[str, Any], window: str) -> str:
    run = inputs.prefix.rsplit("/target", 1)[0]
    key = str(c.get("scoresKey") or f"{run}/candidates/{c.get('id', '')}/scores").rstrip("/")
    return f"{key}/{window}.parquet"


def scores_of(inputs: Inputs, c: Mapping[str, Any], window: str) -> pd.DataFrame:
    return inputs.read(scores_key(inputs, c, window))


def rule_columns(df: pd.DataFrame, manifest: Mapping[str, Any]) -> pd.DataFrame:
    """What today's rule reads: the label, the category columns and the rule columns."""
    rule = manifest.get("rule") or {}
    named = {f"k_{c}" for c in rule.get("columns") or []} | (
        {"rule_given"} if rule.get("kind") == "given" else set()
    )
    keep = [c for c in df.columns if str(c).startswith(("k_", "r_", "h_")) or c in named]
    out = df[[ROW_ID, LABEL, *keep]].copy()
    for c in keep:
        if str(c).startswith("k_"):
            out[c] = out[c].astype(str)
    out[LABEL] = out[LABEL].astype(int)
    return out


def rule_scores(inputs: Inputs) -> pd.DataFrame:
    """Today's baseline rule from build_rule on the train window, applied to the test window."""
    from ceap_jobs.brain.outcome import apply_rule, build_rule

    spark = inputs.spark
    train = spark.createDataFrame(rule_columns(inputs.window("train"), inputs.manifest)).coalesce(1)
    test = spark.createDataFrame(rule_columns(inputs.window("test"), inputs.manifest)).coalesce(1)
    rule = build_rule({"rule": inputs.manifest.get("rule") or {}}, train)
    pdf = apply_rule(rule, test).select(ROW_ID, "rule").toPandas()
    joined = inputs.window("test")[[ROW_ID]].merge(pdf, on=ROW_ID, how="left")
    out = joined.set_index(inputs.window("test").index)
    out.attrs["words"] = rule.words
    return out


def binary_scored(inputs: Inputs, c: Mapping[str, Any]) -> pd.DataFrame:
    """The test rows with the candidate's raw score and its chance from isotonic on calibration."""
    from ceap_jobs.brain.outcome import calibrate, fit_isotonic

    if c.get("backend") == "glue":
        return glue_rescored(inputs, c)
    cal, test = inputs.window("calibration"), inputs.window("test")
    cal_scores = cands.check_scores(cal, scores_of(inputs, c, "calibration"), [], "calibration")
    test_scores = cands.check_scores(test, scores_of(inputs, c, "test"), [], "test")
    raw_cal = cal_scores.iloc[:, 1].to_numpy(float)
    calibrator = fit_isotonic(raw_cal, cal[LABEL].to_numpy(float), np.ones(len(cal)))
    raw = test_scores.iloc[:, 1].to_numpy(float)
    return pd.DataFrame(
        {
            ROW_ID: test[ROW_ID].to_numpy(),
            LABEL: test[LABEL].to_numpy(int),
            "score": raw,
            "chance": calibrate(calibrator, raw),
        },
        index=test.index,
    )


def glue_rescored(inputs: Inputs, c: Mapping[str, Any]) -> pd.DataFrame:
    """A Glue candidate is today's learn run as is; its stored trees.json and calibrator score the
    export's test window with today's score_rows, so it is compared on the same rows."""
    from ceap_jobs.brain.generic import apply_codes
    from ceap_jobs.brain.outcome import load_xgboost, score_rows

    raw = inputs.read_bytes(str(c.get("modelKey") or ""))
    body = inputs.read_bytes(str(c.get("resultKey") or "")) if raw else b""
    result = json.loads(body) if body else {}
    if not raw or not result:
        raise cands.CandidateError("the Glue candidate's trees.json or result.json cannot be read")
    test = inputs.window("test")
    names = [str(n) for n in result["features"]]
    df = apply_codes(inputs.spark.createDataFrame(test), result.get("codes") or {})
    scored = score_rows(
        df.select(ROW_ID, LABEL, *names), names, raw, result["calibrator"], load_xgboost
    )
    pdf = scored.select(ROW_ID, LABEL, "score", "chance").toPandas()
    return test[[ROW_ID]].merge(pdf, on=ROW_ID, how="left").set_index(test.index)


def cells_judge(inputs: Inputs, frame: pd.DataFrame, draws: int) -> dict[str, Any]:
    """Today's build_cells and judge_cells on a frame of score, chance, rule and label."""
    from ceap_jobs.brain.outcome import build_cells
    from ceap_jobs.trust.bins import judge_cells

    rows = frame[[LABEL, "score", "chance", "rule"]].astype(float)
    sdf = inputs.spark.createDataFrame(rows).coalesce(1)
    return judge_cells(build_cells(sdf), draws=draws)


def main_gap(j: Mapping[str, Any]) -> tuple[float, float, float]:
    if j.get("rare"):
        return (
            float(j["pr_auc"] - j["rule_pr_auc"]),
            float(j["pr_auc_low"]),
            float(j["pr_auc_high"]),
        )
    return float(j["auc"] - j["rule_auc"]), float(j["auc_low"]), float(j["auc_high"])


def metadata_frame(df: pd.DataFrame, columns: list[str], codes: dict[str, Any]) -> NDArray[Any]:
    out = []
    for col in columns:
        v = df[col]
        if pd.api.types.is_numeric_dtype(v):
            out.append(v.to_numpy(float))
        else:
            out.append(v.astype(str).map(codes.setdefault(col, {})).fillna(-1).to_numpy(float))
    return np.column_stack(out) if out else np.zeros((len(df), 0))


KEY_META = ["_key_length", "_key_suffix", "_key_folder", "_key_depth"]


def key_metadata(inputs: Inputs, df: pd.DataFrame) -> pd.DataFrame:
    """The object's own columns read from its key when the export carries no probe columns: the
    key's length, file suffix, folder and folder depth."""
    media = [
        str(m["column"])
        for m in inputs.manifest.get("media") or []
        if m.get("inputKind") in ("image", "video")
    ]
    if not media or media[0] not in df.columns:
        return df
    key = df[media[0]].astype(str)
    return df.assign(
        _key_length=key.str.len().astype(float),
        _key_suffix=key.str.rsplit(".", n=1).str[-1].str.lower(),
        _key_folder=key.str.rsplit("/", n=1).str[0],
        _key_depth=key.str.count("/").astype(float),
    )


def metadata_auc(inputs: Inputs, labels: tuple[NDArray[Any], NDArray[Any]]) -> float | None:
    """AUC of a small XGBoost that reads only the objects' own columns (bytes, format, size,
    duration, key text, folders), trained on train and measured on test."""
    from ceap_jobs.brain.outcome import load_xgboost, train_xgboost
    from ceap_jobs.trust.stats import score_auc_fast

    columns = [str(c) for c in inputs.manifest.get("metadata") or []]
    train, test = inputs.window("train"), inputs.window("test")
    if not columns:
        train, test, columns = key_metadata(inputs, train), key_metadata(inputs, test), KEY_META
    if not columns or columns[0] not in train.columns:
        return None
    codes: dict[str, Any] = {}
    for col in columns:
        if not pd.api.types.is_numeric_dtype(train[col]):
            codes[col] = {
                v: float(i) for i, v in enumerate(sorted(train[col].astype(str).unique()))
            }
    x_train, x_test = metadata_frame(train, columns, codes), metadata_frame(test, columns, codes)
    y_train, y_test = labels
    aucs = []
    for k in sorted(set(int(v) for v in y_train)) if y_train.max() > 1 else [1]:
        yt = (y_train == k).astype(float)
        raw, _ = train_xgboost(x_train, yt, np.ones(len(yt)), dict(META_PARAMS), columns)
        aucs.append(score_auc_fast(load_xgboost(raw)(x_test), (y_test == k).astype(int)))
    return float(np.mean(aucs))


def too_good(inputs: Inputs, auc: float, measure: Callable[[], float | None]) -> str:
    """Today's too-good rule; a model that reads a non-tabular input clears it only when a
    metadata-only model, measured only then, stays below LEAK_AUC."""
    from ceap_jobs.brain.outcome import LEAK_AUC, TOO_GOOD, TOO_GOOD_AUC

    if auc < TOO_GOOD_AUC:
        return ""
    if not inputs.media:
        return TOO_GOOD
    meta = measure()
    if meta is None:
        return TOO_GOOD + "; no metadata columns to rule out a leak"
    if meta >= LEAK_AUC:
        return (
            f"a leak: a model of the objects' own columns alone reaches AUC {meta:.3f} "
            f"(at or above {LEAK_AUC}), so the label is in the metadata"
        )
    return ""


def judge_binary(inputs: Inputs, c: dict[str, Any], rule: pd.DataFrame, draws: int) -> None:
    frame = binary_scored(inputs, c)
    frame["rule"] = rule["rule"].fillna(0.0).to_numpy(float)
    j = cells_judge(inputs, frame, draws)
    if inputs.purpose == "rank":
        j |= rank_measures(frame, inputs)
        j["passed"], j["failed"] = rank_decision(j)
    labels = (inputs.window("train")[LABEL].to_numpy(int), frame[LABEL].to_numpy(int))
    leak = too_good(inputs, float(j["auc"]), lambda: metadata_auc(inputs, labels))
    if leak:
        j |= {"passed": False, "failed": [*j.get("failed", []), leak], "tooGood": True}
    c["_frame"] = frame
    finish(c, j, bool(j["passed"]), j.get("failed") or [])


def rank_measures(frame: pd.DataFrame, inputs: Inputs) -> dict[str, Any]:
    from ceap_jobs.train.job import evaluate_candidate, measure_ece

    k = int(inputs.manifest.get("k") or max(1, len(frame) // 100))
    labels = frame[LABEL].astype(int).tolist()
    m = evaluate_candidate(frame["chance"].tolist(), frame["rule"].tolist(), labels, k)
    return {
        "rank": {
            "k": float(m.k),
            "valueAtBudget": m.value_at_budget,
            "championValue": m.champion_value,
            "gainAtBudget": m.gain_at_budget,
            "auc": m.auc,
            "calibration": measure_ece(frame["chance"].tolist(), labels),
        }
    }


def rank_decision(j: Mapping[str, Any]) -> tuple[bool, list[str]]:
    r = j["rank"]
    failed = []
    if r["gainAtBudget"] < RANK_GAIN:
        failed.append(f"value at budget gain {r['gainAtBudget']:.4f} < {RANK_GAIN}")
    if r["calibration"] > RANK_CALIBRATION:
        failed.append(f"calibration error {r['calibration']:.4f} > {RANK_CALIBRATION}")
    return not failed, failed


def multiclass_probs(inputs: Inputs, c: Mapping[str, Any], fold: Mapping[str, str]) -> NDArray[Any]:
    """One-vs-rest isotonic per kept class on calibration, renormalised, then the top label's chance
    recalibrated on calibration, so the gate's top-label check reads calibrated chances."""
    from ceap_jobs.brain.outcome import calibrate, fit_isotonic
    from ceap_jobs.trust.multiclass import OTHER, normalize

    classes = inputs.classes
    windows = {w: inputs.window(w) for w in ("calibration", "test")}
    scored = {
        w: cands.check_scores(f, scores_of(inputs, c, w), classes, w) for w, f in windows.items()
    }
    keep = {w: f[LABEL].astype(str).isin(set(fold)).to_numpy() for w, f in windows.items()}
    kept = sorted(set(fold.values()), key=lambda v: (v == OTHER, v))
    y_cal = windows["calibration"][LABEL].astype(str).map(fold)[keep["calibration"]]
    per_class: dict[str, list[NDArray[Any]]] = {"calibration": [], "test": []}
    for k in kept:
        members = [v for v, to in fold.items() if to == k]
        raw = {w: scored[w][members].to_numpy(float).sum(axis=1)[keep[w]] for w in scored}
        hit = (y_cal == k).to_numpy(float)
        calibrator = fit_isotonic(raw["calibration"], hit, np.ones(len(hit)))
        for w in per_class:
            per_class[w].append(calibrate(calibrator, raw[w]))
    cal_p = normalize(np.column_stack(per_class["calibration"]))
    test_p = normalize(np.column_stack(per_class["test"]))
    right = (
        cal_p.argmax(axis=1) == y_cal.map({k: i for i, k in enumerate(kept)}).to_numpy()
    ).astype(float)
    top = fit_isotonic(cal_p.max(axis=1), right, np.ones(len(right)))
    return retop(test_p, calibrate(top, test_p.max(axis=1)))


def retop(probs: NDArray[Any], top: NDArray[Any]) -> NDArray[Any]:
    """Sets each row's top chance and shares the rest among the other classes in their own ratio."""
    out = probs.copy()
    rows = np.arange(len(probs))
    best = probs.argmax(axis=1)
    rest = 1 - probs[rows, best]
    scale = np.where(rest > 0, (1 - top) / np.where(rest > 0, rest, 1.0), 0.0)
    out *= scale[:, None]
    out[rows, best] = top
    return out


def folded(df: pd.DataFrame, fold: Mapping[str, str]) -> pd.DataFrame:
    return df[df[LABEL].astype(str).isin(set(fold))]


def multiclass_baseline(inputs: Inputs, kept: list[str], fold: Mapping[str, str]) -> NDArray[Any]:
    """The rule's class shares: the train class shares within the category column that fits
    train best, or the overall train shares when the table has no category column."""
    from ceap_jobs.trust.multiclass import class_shares, log_loss

    train, test = folded(inputs.window("train"), fold), folded(inputs.window("test"), fold)
    y_train = train[LABEL].astype(str).map(fold)
    overall = class_shares(y_train.tolist(), kept)
    best, best_loss = np.tile(overall, (len(test), 1)), np.inf
    index = {k: i for i, k in enumerate(kept)}
    yi = y_train.map(index).to_numpy(int)
    for col in [c for c in train.columns if str(c).startswith("k_")]:
        table = pd.crosstab(train[col].astype(str), y_train).reindex(columns=kept, fill_value=0) + 1
        shares = table.div(table.sum(axis=1), axis=0)
        fit = shares.reindex(train[col].astype(str)).fillna(0).to_numpy(float)
        fit = np.where(fit.sum(axis=1, keepdims=True) > 0, fit, overall)
        loss = log_loss(fit, yi, np.ones(len(yi)))
        if loss < best_loss:
            on_test = shares.reindex(test[col].astype(str)).to_numpy(float)
            on_test = np.where(np.isnan(on_test).any(axis=1, keepdims=True), overall, on_test)
            best, best_loss = on_test, loss
    return np.asarray(best, dtype=float)


def judge_multiclass(
    inputs: Inputs, c: dict[str, Any], fold: Mapping[str, str], draws: int
) -> None:
    from ceap_jobs.trust import multiclass
    from ceap_jobs.trust.curves import curves_of_scores

    kept = sorted(set(fold.values()), key=lambda v: (v == multiclass.OTHER, v))
    probs = multiclass_probs(inputs, c, fold)
    test = folded(inputs.window("test"), fold)
    y = test[LABEL].astype(str).map(fold).map({k: i for i, k in enumerate(kept)}).to_numpy(int)
    base = multiclass_baseline(inputs, kept, fold)
    j = multiclass.judge(probs, base, y, kept, draws)
    j["confusion"] = multiclass.confusion(probs, y)
    j["curves"] = {
        k: curves_of_scores(
            probs[:, i].tolist(), base[:, i].tolist(), (y == i).astype(int).tolist()
        )
        for i, k in enumerate(kept)
    }
    train_y = folded(inputs.window("train"), fold)[LABEL].astype(str).map(fold)
    labels = (train_y.map({k: i for i, k in enumerate(kept)}).to_numpy(int), y)
    leak = too_good(inputs, float(j["macro_auc"]), lambda: metadata_auc(inputs, labels))
    if leak:
        j |= {"passed": False, "failed": [*j["failed"], leak], "tooGood": True}
    c["_probs"], c["_y"] = probs, y
    finish(c, j, bool(j["passed"]), j["failed"])


def judge_segment(c: dict[str, Any]) -> None:
    ari = [float(v) for v in c.get("ari") or []]
    if not ari:
        raise cands.CandidateError("the segment candidate wrote no ARI numbers")
    mean = float(np.mean(ari))
    failed = [] if mean >= SEGMENT_BAR else [f"groups agree at ARI {mean:.3f}, below {SEGMENT_BAR}"]
    c["_ari"] = ari
    finish(c, {"ari": mean, "seeds": len(ari)}, not failed, failed)


def judge_forecast(inputs: Inputs, c: dict[str, Any], draws: int) -> None:
    test = inputs.window("test")
    base_col = str(inputs.manifest.get("baseline") or "baseline")
    if base_col not in test.columns:
        raise cands.CandidateError("the export holds no baseline forecast to compare with")
    raw = cands.check_scores(test, scores_of(inputs, c, "test"), [], "test").iloc[:, 1]
    y, f, b = test[LABEL].to_numpy(float), raw.to_numpy(float), test[base_col].to_numpy(float)
    rng = np.random.default_rng(7)

    def gain(w: NDArray[Any]) -> float:
        wape = np.sum(w * np.abs(y - f)) / max(np.sum(w * np.abs(y)), 1e-12)
        base = np.sum(w * np.abs(y - b)) / max(np.sum(w * np.abs(y)), 1e-12)
        return float(1 - wape / base) if base > 0 else 0.0

    full = gain(np.ones(len(y)))
    low = float(np.percentile([gain(rng.poisson(1.0, len(y))) for _ in range(draws)], 2.5))
    failed = [] if full >= FORECAST_BAR else [f"WAPE gain {full:.3f} < {FORECAST_BAR}"]
    finish(c, {"wapeGain": full, "wapeGain_low": low}, not failed, failed)


def finish(c: dict[str, Any], measured: Mapping[str, Any], passed: bool, failed: list[str]) -> None:
    c["measured"] = {k: v for k, v in measured.items() if not str(k).startswith("_")}
    c["status"] = cands.PASSED if passed else cands.FAILED
    c["reason"] = "" if passed else "; ".join(failed)


def gap_fn(inputs: Inputs, draws: int) -> cands.GapFn:
    """Pairwise gap on the same test rows: for a label, today's judge_cells with candidate a in the
    model slot and b in the rule slot; for groups, the paired ARI over the same split seeds."""
    from ceap_jobs.trust import multiclass

    def gap(a: dict[str, Any], b: dict[str, Any]) -> dict[str, float]:
        if "_ari" in a:
            return ari_gap(a, b)
        if "_probs" in a:
            return multiclass.paired_gap(a["_probs"], b["_probs"], a["_y"], draws)
        frame = a["_frame"].copy()
        frame["rule"] = b["_frame"]["score"].to_numpy(float)
        g, low, high = main_gap(cells_judge(inputs, frame, draws))
        return {"gap": g, "low": low, "high": high}

    return gap


def ari_gap(a: Mapping[str, Any], b: Mapping[str, Any]) -> dict[str, float]:
    diffs = np.asarray(a["_ari"]) - np.asarray(b["_ari"])
    low, high = np.percentile(diffs, [2.5, 97.5])
    return {"gap": float(diffs.mean()), "low": float(low), "high": float(high)}


def fold_of(inputs: Inputs) -> tuple[dict[str, str], str]:
    """The class folding of a multi-class label, or none for a two-value label."""
    from ceap_jobs.trust import multiclass

    if len(inputs.classes) <= 2:
        return {}, ""
    counts = {
        w: inputs.window(w)[LABEL].astype(str).value_counts().to_dict() for w in ("train", "test")
    }
    folding = multiclass.fold_classes(counts["train"], counts["test"])
    inputs.manifest["folding"] = {k: v for k, v in folding.items() if k != "fold"}
    return dict(folding.get("fold") or {}), str(folding.get("refused") or "")


def judge_one(
    inputs: Inputs, c: dict[str, Any], fold: Mapping[str, str], rules: dict[str, Any], draws: int
) -> None:
    if inputs.purpose == "segment":
        judge_segment(c)
    elif inputs.purpose == "forecast":
        judge_forecast(inputs, c, draws)
    elif fold:
        judge_multiclass(inputs, c, fold, draws)
    else:
        if "rule" not in rules:
            rules["rule"] = rule_scores(inputs)
        judge_binary(inputs, c, rules["rule"], draws)


def check_split(inputs: Inputs) -> str:
    """Checks that the export used the split rule: every group key sits in one window and, for a
    hash split, in the window its seeded hash names; time windows do not overlap."""
    from ceap_jobs.deep import split as splits

    used = dict(inputs.manifest.get("split") or {})
    time = inputs.manifest.get("time")
    key = inputs.key if inputs.key in inputs.window("train").columns else ""
    frames = {w: inputs.window(w) for w in splits.WINDOWS}
    report: dict[str, Any] = {"kind": used.get("kind", "")}
    problems = []
    report["repeatedRowIds"] = int(
        pd.concat([f[ROW_ID] for f in frames.values()]).duplicated().sum()
    )
    if report["repeatedRowIds"]:
        problems.append(
            f"{report['repeatedRowIds']:,} rows repeat a row id another row already has"
        )
    if key:
        seen = pd.concat([f[[key]].assign(_w=w) for w, f in frames.items()])
        spread = seen.groupby(key)["_w"].nunique()
        report["groups"], report["groupsInTwoWindows"] = int(len(spread)), int((spread > 1).sum())
        if report["groupsInTwoWindows"]:
            problems.append(
                f"{report['groupsInTwoWindows']:,} groups have rows in more than one window"
            )
        if used.get("kind") == splits.HASH:
            want = splits.hash_windows(seen[key].tolist(), int(used.get("seed", splits.SEED)))
            report["rowsOffRule"] = int((want != seen["_w"].to_numpy()).sum())
            if report["rowsOffRule"]:
                problems.append(
                    f"{report['rowsOffRule']:,} rows sit in a window their hash does not name"
                )
    if used.get("kind") == splits.TIME and time:
        ends = [(frames[w][time].min(), frames[w][time].max()) for w in splits.WINDOWS]
        report["overlaps"] = int(
            sum(1 for a, b in zip(ends, ends[1:], strict=False) if a[1] > b[0])
        )
        if report["overlaps"]:
            problems.append("the time windows overlap")
    inputs.manifest["splitCheck"] = report
    return "the export does not follow the split rule: " + "; ".join(problems) if problems else ""


SDK_TEXT = re.compile(
    r"\(Service: |\b(?:Error|Status) Code:|operation error \w|An error occurred \(|"
    r"arn:aws|Request ?ID|"
    r"\b[A-Za-z]+Exception\b|\b[A-Z][A-Za-z0-9]*Error\b|"
    r"\b[A-Z][a-z]+(?:[A-Z][a-z]+)+(?:Exceeded|Fault|Denied)\b"
)
APP_ROLE = re.compile(
    r"role/(?:[\w+=,.@-]+/)*app/([a-z0-9][a-z0-9-]*?)(?:-[0-9a-f]{8,})?(?:[^\w-]|$)"
)
ASSUME_TRIES = "after 7 tries over about 5 minutes"


def sdk_words(text: str) -> str:
    """A reason that holds SageMaker, IAM or other SDK text, in words by its kind; CEAP's own
    words pass. The same kinds as services' plain.Scrub, so a stored row and the reply agree."""
    if not SDK_TEXT.search(text):
        return text
    print(f"candidate failed on a raw error: {text[:4000]}")
    low = text.lower()
    if "could not assume role" in low:
        app = APP_ROLE.search(text)
        role = f"the app's install role {app.group(1)}" if app else "the job's role"
        return (
            f"SageMaker could not use {role} {ASSUME_TRIES}; "
            "the stage owner can check that the role exists and trusts SageMaker"
        )
    if "resourcelimitexceeded" in low or "service limit" in low:
        return (
            "SageMaker has no room for this job in the account's quota; "
            "the stage owner can ask AWS for more"
        )
    if "throttl" in low or "rate exceeded" in low:
        return "AWS asked CEAP to slow down, so it can run again later"
    if "accessdenied" in low or "not authorized" in low or "access denied" in low:
        return "access was denied; the stage owner can check the job's access"
    return "its job stopped on an error CEAP did not expect; the stage's logs have the reason"


def failure_words(reason: Any) -> str:
    """A failed candidate's reason as the owner reads it. CEAP's own words pass; the Step
    Functions cause of a failed job (a JSON dump of the SageMaker or Lambda error, with ARNs
    and ids) becomes words, and its raw text stays in the job's log."""
    text = str(reason or "").strip()
    try:
        cause = json.loads(text)
    except ValueError:
        return sdk_words(text)
    if not isinstance(cause, dict):
        return sdk_words(text)
    message = str(cause.get("errorMessage") or "")
    if message.startswith("permanent: "):
        return message.removeprefix("permanent: ")
    print(f"candidate failed on a raw error: {text[:4000]}")
    failure = str(cause.get("FailureReason") or "")
    code = re.search(r"exit code:?\s*(\d+)", failure)
    if code:
        return (
            f"its training job stopped with exit code {code.group(1)}; "
            "the job's own log on this stage has its reason"
        )
    if cause.get("TrainingJobStatus") or failure:
        return "its training job failed; the job's own log on this stage has the reason"
    return "its job stopped on an error CEAP did not expect; the stage's logs have the reason"


def word_failures(found: list[dict[str, Any]]) -> None:
    for c in found:
        if c.get("status") == cands.FAILED:
            c["reason"] = failure_words(c.get("reason"))


def judge_all(inputs: Inputs, found: list[dict[str, Any]], draws: int = DRAWS) -> dict[str, Any]:
    """Judges every candidate; an export over the cell cap is judged by judge_big, which keeps the
    windows in Spark so the driver's memory does not grow with the rows."""
    word_failures(found)
    if inputs.big:
        from ceap_jobs.blocks import judge_big

        return judge_big.judge_all(inputs, found, draws)
    judged = cands.ordered(found)
    fold, refused = fold_of(inputs)
    refused = check_split(inputs) or refused
    rules: dict[str, Any] = {}
    for c in judged:
        if c.get("status", cands.FIT) not in (cands.FIT, "not_judged"):
            continue
        if refused:
            c["status"], c["reason"] = cands.FAILED, refused
            continue
        try:
            judge_one(inputs, c, fold, rules, draws)
        except cands.CandidateError as e:
            c["status"], c["reason"] = cands.FAILED, str(e)
    winner = cands.pick_winner(judged, gap_fn(inputs, draws))
    for c in judged:
        for k in [k for k in c if k.startswith("_")]:
            c.pop(k)
    words = str(rules["rule"].attrs.get("words", "")) if "rule" in rules else ""
    return {"candidates": judged, "winner": winner, "refused": refused, "ruleWords": words}


def read_manifest(ctx: Context, prefix: str) -> dict[str, Any]:
    return ctx.read_json(f"{prefix.rstrip('/')}/manifest.json")


def export_prefix(ctx: Context, found: list[dict[str, Any]]) -> str:
    for c in found:
        if c.get("exportKey"):
            return str(c["exportKey"]).rstrip("/")
    family = judge_args().family or ctx.flow.get("family") or ctx.flow.get("recipeId")
    return f"sagemaker/{family}/{ctx.flow['runId']}/target"


def judge_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-judge")
    parser.add_argument("--family", default="")
    parser.add_argument("--cell-cap", type=int, default=CELL_CAP)
    args, _ = parser.parse_known_args(sys.argv)
    return args


def s3_inputs(ctx: Context, prefix: str) -> Inputs:
    def parquet(key: str) -> pd.DataFrame:
        pdf: pd.DataFrame = ctx.spark.read.parquet(f"s3://{ctx.bucket}/{key}").toPandas()
        return pdf

    def raw(key: str) -> bytes:
        body: bytes = ctx.s3.get_object(Bucket=ctx.bucket, Key=key)["Body"].read()
        return body

    def frame(key: str) -> Any:
        return ctx.spark.read.parquet(f"s3://{ctx.bucket}/{key}")

    manifest = read_manifest(ctx, prefix)
    cap = judge_args().cell_cap
    return Inputs(manifest, parquet, prefix, ctx.spark, raw, frame, cap)


def candidates_of(ctx: Context) -> list[dict[str, Any]]:
    return cands.parse(getattr(ctx.args, "candidates", "") or "[]")


def run_judge(ctx: Context) -> Result:
    backend = json.loads(getattr(ctx.args, "backend", "") or "{}")
    found = candidates_of(ctx)
    if not found:
        raise BlockError("the judge step got no candidates")
    prefix = export_prefix(ctx, found)
    try:
        inputs = s3_inputs(ctx, prefix)
    except (KeyError, FileNotFoundError):
        return unjudged(backend, found, prefix, ctx.glue_cost())
    except Exception as e:
        if not missing(e):
            raise
        return unjudged(backend, found, prefix, ctx.glue_cost())
    inputs.manifest.setdefault("purpose", purpose_of_run(ctx))
    out = judge_all(inputs, found)
    print(json.dumps({"judgeMemory": peak_memory(ctx.spark), "cells": inputs.cells}), flush=True)
    measured = {"kind": "candidates", "candidates": out["candidates"], "winner": out["winner"]}
    if out["refused"]:
        measured["refused"] = out["refused"]
    made = card.build(inputs.manifest, backend, out)
    prefix = model_prefix(ctx)
    key = ctx.put(f"{prefix}/card.json", card.write(made))
    judged = out["candidates"]
    passed = sum(1 for c in judged if c["status"] in (cands.WON, cands.LOST))
    data = {
        "model": [key],
        "backend": backend,
        "candidates": judged,
        "measured": measured,
        "card": key,
        "split": inputs.manifest.get("split") or {},
    }
    return Result(
        card.sentence(out), data, (len(judged), passed, len(judged) - passed), ctx.glue_cost()
    )


def peak_memory(spark: Any) -> dict[str, float]:
    """Peak resident memory in MiB of this Python driver and of the driver JVM, from /proc."""

    def peak(pid: str) -> float:
        try:
            with open(f"/proc/{pid}/status") as f:
                for line in f:
                    if line.startswith("VmHWM:"):
                        return round(int(line.split()[1]) / 1024, 1)
        except OSError:
            pass
        return -1.0

    out = {"pythonMiB": peak("self")}
    try:
        name = spark._jvm.java.lang.management.ManagementFactory.getRuntimeMXBean().getName()
        out["jvmMiB"] = peak(str(name).split("@")[0])
    except Exception:
        out["jvmMiB"] = -1.0
    return out


def missing(e: Exception) -> bool:
    """An object store error that says the object is not there."""
    words = f"{type(e).__name__} {e}"
    return "NoSuchKey" in words or "Not Found" in words or "404" in words


NO_EXPORT = "the run wrote no window export at {prefix}, so no candidate could be judged"


def unjudged(
    backend: Mapping[str, Any], found: list[dict[str, Any]], prefix: str, cost: float
) -> Result:
    """A run whose candidates wrote no export (a fixture fit) is recorded with every candidate not
    judged and the reason, so the recipe shows why no model came out."""
    why = NO_EXPORT.format(prefix=prefix)
    judged = [
        c | {"status": "not_judged", "reason": why}
        if c.get("status", cands.FIT) == cands.FIT
        else dict(c)
        for c in cands.ordered(found)
    ]
    measured = {"kind": "candidates", "candidates": judged, "winner": ""}
    data = {"model": [], "backend": dict(backend), "candidates": judged, "measured": measured}
    words = f"Read {len(judged)} candidates; none was judged, because {why}."
    return Result(words, data, (len(judged), 0, len(judged)), cost)


def purpose_of_run(ctx: Context) -> str:
    """The recipe's purpose from the data block's compiled recipe; a column or event label is
    classify."""
    try:
        return str(ctx.output_of("data")["data"]["compiled"]["purpose"])
    except Exception:
        return "classify"


def model_prefix(ctx: Context) -> str:
    try:
        return str(ctx.output_of("data")["data"]["modelPath"]).rstrip("/")
    except Exception:
        return f"executions/{ctx.flow['runId']}"
