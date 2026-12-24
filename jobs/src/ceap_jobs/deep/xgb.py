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
    judge,
    make_row_id,
    to_json,
    weighted_ap,
)
from ceap_jobs.trust.stats import score_auc_fast

INPUT = Path("/opt/ml/input")
PARITY_ROWS = 1000


def read_window(name: str) -> pd.DataFrame:
    files = sorted((INPUT / "data" / name).rglob("*"))
    return pd.concat([pd.read_parquet(f) for f in files if f.is_file()], ignore_index=True)


def train_booster(frame: pd.DataFrame, names: list[str], params: dict[str, Any]) -> Any:
    import xgboost

    settings = {k: v for k, v in params.items() if k != "num_round"}
    matrix = xgboost.DMatrix(
        to_matrix(frame, names), label=frame["label"].to_numpy(), feature_names=names
    )
    return xgboost.train(settings, matrix, int(params["num_round"]))


def to_matrix(frame: pd.DataFrame, names: list[str]) -> NDArray[Any]:
    return frame[names].to_numpy(dtype=np.float32, na_value=np.nan)


def predict(booster: Any, frame: pd.DataFrame, names: list[str]) -> NDArray[Any]:
    return np.asarray(booster.inplace_predict(to_matrix(frame, names)), dtype=float)


def search_best(
    fit: pd.DataFrame, check: pd.DataFrame, names: list[str]
) -> tuple[Any, dict[str, Any], list[dict[str, Any]]]:
    y, w = check["label"].to_numpy(float), np.ones(len(check))
    tried, best = [], None
    for setting in SEARCH:
        started = time.time()
        booster = train_booster(fit, names, BASE | setting)
        ap = weighted_ap(predict(booster, check, names), y, w)
        tried.append(
            {"params": setting, "calibrationPrAuc": round(ap, 5), "seconds": time.time() - started}
        )
        if best is None or ap > best[0]:
            best = (ap, booster, BASE | setting)
    assert best is not None
    return best[1], best[2], tried


def write_parity(test: pd.DataFrame, names: list[str], raw: NDArray[Any]) -> bytes:
    lines = []
    for i in range(min(PARITY_ROWS, len(test))):
        row = {n: (None if pd.isna(v) else float(v)) for n, v in test.iloc[i][names].items()}
        lines.append(json.dumps({"row": row, "score": float(raw[i])}))
    return ("\n".join(lines) + "\n").encode()


def write_rows(test: pd.DataFrame, names: list[str]) -> bytes:
    keep = test[[*names, "label"]].astype(float)
    rows = [
        {k: (None if pd.isna(v) else v) for k, v in r.items()}
        for r in keep.to_dict(orient="records")
    ]
    return ("\n".join(json.dumps(r) for r in rows) + "\n").encode()


def to_parquet(frame: pd.DataFrame) -> bytes:
    out = io.BytesIO()
    frame.to_parquet(out, index=False)
    return out.getvalue()


def main() -> None:
    import boto3

    hp = json.loads((INPUT / "config" / "hyperparameters.json").read_text())
    names, bucket, out = json.loads(hp["features"]), hp["bucket"], hp["out"].rstrip("/")
    started = time.time()
    frames = {w: read_window(w) for w in (TRAIN, CALIBRATION, TEST)}
    fit, check, test = frames[TRAIN], frames[CALIBRATION], frames[TEST]
    booster, params, tried = search_best(fit, check, names)
    cal_raw = predict(booster, check, names)
    calibrator = fit_isotonic(cal_raw, check["label"].to_numpy(float), np.ones(len(check)))
    raw = predict(booster, test, names)
    test = test.assign(score=raw, chance=calibrate(calibrator, raw), rule=test[hp["rule"]])
    test["row_id"] = [
        make_row_id(str(k), float(t))
        for k, t in test[["entity_key", "label_time"]].itertuples(index=False)
    ]
    judged = judge(test)
    metrics = {
        "rows": {w: len(f) for w, f in frames.items()},
        "scored": int(np.isfinite(raw).sum()),
        "auc": score_auc_fast(raw, test["label"].to_numpy(int)),
        "judge": judged,
        "params": params,
        "search": tried,
        "xgboost": __import__("xgboost").__version__,
        "seconds": time.time() - started,
    }
    s3 = boto3.client("s3")
    puts = {
        "model/trees.json": bytes(booster.save_raw("json")),
        "model/calibrator.json": to_json(calibrator).encode(),
        "scores/test.parquet": to_parquet(test[["row_id", "label", "score", "chance"]]),
        "parity/rows.jsonl": write_parity(test, names, raw),
        "parity/test_rows.jsonl": write_rows(test, names),
        "metrics.json": to_json(metrics).encode(),
    }
    for key, body in puts.items():
        s3.put_object(Bucket=bucket, Key=f"{out}/{key}", Body=body)


if __name__ == "__main__":
    main()
