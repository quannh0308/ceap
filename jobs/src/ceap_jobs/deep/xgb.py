from __future__ import annotations

import io
import json
import time
from pathlib import Path
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray

from ceap_jobs.deep.common import (
    BASE,
    CALIBRATION,
    SEARCH,
    TEST,
    TRAIN,
    calibrate,
    fit_isotonic,
    to_json,
    weighted_ap,
)

INPUT = Path("/opt/ml/input")
MODEL = Path("/opt/ml/model")
CHECKPOINTS = Path("/opt/ml/checkpoints")
PARITY_ROWS = 1000
EARLY_STOP = 30


def read_window(name: str, root: Path = INPUT / "data") -> pd.DataFrame:
    files = sorted(
        f for f in (root / name).rglob("*") if f.is_file() and not f.name.startswith("_")
    )
    return pd.concat([pd.read_parquet(f) for f in files], ignore_index=True)


def to_matrix(frame: pd.DataFrame, names: list[str]) -> NDArray[Any]:
    return frame[names].to_numpy(dtype=np.float32, na_value=np.nan)


def objective_of(classes: list[Any]) -> dict[str, Any]:
    if len(classes) <= 2:
        return BASE
    return {
        **BASE,
        "objective": "multi:softprob",
        "num_class": len(classes),
        "eval_metric": "mlogloss",
    }


def label_codes(frame: pd.DataFrame, classes: list[Any]) -> NDArray[Any]:
    index = {c: i for i, c in enumerate(classes)}
    return frame["label"].map(index).to_numpy(dtype=float)


def predict(booster: Any, frame: pd.DataFrame, names: list[str]) -> NDArray[Any]:
    return np.asarray(booster.inplace_predict(to_matrix(frame, names)), dtype=float)


def check_score(raw: NDArray[Any], y: NDArray[Any], classes: list[Any]) -> float:
    if len(classes) <= 2:
        return weighted_ap(raw, y, np.ones(len(y)))
    picked = raw[np.arange(len(y)), y.astype(int)]
    return float(np.mean(np.log(np.clip(picked, 1e-15, 1.0))))


def done_settings(folder: Path) -> list[dict[str, Any]]:
    path = folder / "tried.json"
    return json.loads(path.read_text()) if path.exists() else []


def search_best(
    fit: pd.DataFrame,
    check: pd.DataFrame,
    names: list[str],
    classes: list[Any],
    folder: Path = CHECKPOINTS,
) -> tuple[Any, dict[str, Any], list[dict[str, Any]], int]:
    import xgboost

    folder.mkdir(parents=True, exist_ok=True)
    base = objective_of(classes)
    fit_y, check_y = label_codes(fit, classes), label_codes(check, classes)
    train_m = xgboost.DMatrix(to_matrix(fit, names), label=fit_y, feature_names=names)
    check_m = xgboost.DMatrix(to_matrix(check, names), label=check_y, feature_names=names)
    tried = done_settings(folder)
    for i, setting in enumerate(SEARCH):
        if i < len(tried):
            continue
        started = time.time()
        params = {k: v for k, v in {**base, **setting}.items() if k != "num_round"}
        booster = xgboost.train(
            params,
            train_m,
            int(setting["num_round"]),
            evals=[(check_m, "check")],
            early_stopping_rounds=EARLY_STOP,
            verbose_eval=False,
        )
        booster = booster[: booster.best_iteration + 1]
        score = check_score(predict(booster, check, names), check_y, classes)
        booster.save_model(str(folder / f"setting-{i}.json"))
        tried.append(
            {
                "params": setting,
                "check": round(score, 6),
                "rounds": booster.num_boosted_rounds(),
                "seconds": time.time() - started,
            }
        )
        (folder / "tried.json").write_text(json.dumps(tried))
        print(json.dumps({"setting": i, "of": len(SEARCH), "check": score}), flush=True)
    best = max(range(len(tried)), key=lambda i: tried[i]["check"])
    booster = xgboost.Booster(model_file=str(folder / f"setting-{best}.json"))
    return booster, {**base, **SEARCH[best]}, tried, best


def score_frame(frame: pd.DataFrame, raw: NDArray[Any], classes: list[Any]) -> pd.DataFrame:
    out = frame[["row_id", "label"]].copy()
    if raw.ndim == 1:
        out["score"] = raw
        return out
    for i in range(raw.shape[1]):
        out[f"score_{i}"] = raw[:, i]
    return out


def parity_lines(test: pd.DataFrame, names: list[str], raw: NDArray[Any]) -> bytes:
    lines = []
    for i in range(min(PARITY_ROWS, len(test))):
        row = {n: (None if pd.isna(v) else float(v)) for n, v in test.iloc[i][names].items()}
        lines.append(json.dumps({"row": row, "score": float(raw[i])}))
    return ("\n".join(lines) + "\n").encode()


def to_parquet(frame: pd.DataFrame) -> bytes:
    out = io.BytesIO()
    frame.to_parquet(out, index=False)
    return out.getvalue()


def write_model(
    booster: Any, calibrator: dict[str, Any] | None, manifest: dict[str, Any], folder: Path = MODEL
) -> bytes:
    folder.mkdir(parents=True, exist_ok=True)
    trees = bytes(booster.save_raw("json"))
    (folder / "trees.json").write_bytes(trees)
    (folder / "calibrator.json").write_text(to_json(calibrator or {}))
    (folder / "manifest.json").write_text(to_json(manifest))
    return trees


def main() -> None:
    import boto3
    import xgboost

    hp = json.loads((INPUT / "config" / "hyperparameters.json").read_text())
    bucket, out = hp["bucket"], hp["out"].rstrip("/")
    manifest = json.loads((INPUT / "data" / "manifest" / "manifest.json").read_text())
    names, classes = list(manifest["features"]), list(manifest["classes"])
    started = time.time()
    frames = {w: read_window(w) for w in (TRAIN, CALIBRATION, TEST)}
    fit, check, test = frames[TRAIN], frames[CALIBRATION], frames[TEST]
    loaded = time.time()
    booster, params, tried, best = search_best(fit, check, names, classes)
    cal_raw, raw = predict(booster, check, names), predict(booster, test, names)
    calibrator = None
    if raw.ndim == 1:
        calibrator = fit_isotonic(cal_raw, label_codes(check, classes), np.ones(len(check)))
    trees = write_model(booster, calibrator, manifest)
    metrics = {
        "rows": {w: len(f) for w, f in frames.items()},
        "scored": int(np.isfinite(raw).all(axis=-1).sum())
        if raw.ndim > 1
        else int(np.isfinite(raw).sum()),
        "classes": len(classes),
        "params": params,
        "best": best,
        "search": tried,
        "xgboost": xgboost.__version__,
        "seconds": {"load": loaded - started, "total": time.time() - started},
    }
    s3 = boto3.client("s3")
    puts = {
        "model/trees.json": trees,
        "model/calibrator.json": to_json(calibrator or {}).encode(),
        "scores/calibration.parquet": to_parquet(score_frame(check, cal_raw, classes)),
        "scores/test.parquet": to_parquet(score_frame(test, raw, classes)),
        "metrics.json": to_json(metrics).encode(),
    }
    if raw.ndim == 1:
        puts["parity/rows.jsonl"] = parity_lines(test, names, raw)
        puts["scores/chance.parquet"] = to_parquet(
            test[["row_id"]].assign(chance=calibrate(calibrator or {}, raw))
        )
    for key, body in puts.items():
        s3.put_object(Bucket=bucket, Key=f"{out}/{key}", Body=body)
    if hp.get("model"):
        s3.put_object(Bucket=bucket, Key=f"{hp['model'].rstrip('/')}/trees.json", Body=trees)
        s3.put_object(
            Bucket=bucket,
            Key=f"{hp['model'].rstrip('/')}/calibrator.json",
            Body=to_json(calibrator or {}).encode(),
        )


if __name__ == "__main__":
    main()
