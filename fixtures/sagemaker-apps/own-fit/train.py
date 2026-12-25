"""A customer training app for CEAP: fit on the train window, write raw scores for the calibration and test windows.

SageMaker runs it with network isolation. CEAP puts each exported window in its own input channel
(/opt/ml/input/data/<window>/) and the export manifest in the manifest channel. The app writes
scores/{calibration,test}.parquet under /opt/ml/output/data, which CEAP's judge reads: row_id plus one raw score
column (raw) for a two-value label, or one column per class for more.
"""

from __future__ import annotations

import glob
import json
import os
import sys

import numpy as np
import pandas as pd
import xgboost

DATA = "/opt/ml/input/data"
OUT = "/opt/ml/output/data/scores"
META = {"row_id", "entity_key", "label_time", "label", "rule", "window"}


def read_window(name: str) -> pd.DataFrame:
    files = sorted(glob.glob(f"{DATA}/{name}/**/*.parquet", recursive=True))
    if not files:
        sys.exit(f"the {name} channel holds no parquet file")
    return pd.concat([pd.read_parquet(f) for f in files], ignore_index=True)


def read_manifest() -> dict:
    files = glob.glob(f"{DATA}/manifest/**/*.json", recursive=True)
    return json.load(open(files[0])) if files else {}


def frame_of(df: pd.DataFrame, names: list[str], codes: dict[str, dict[str, int]]) -> np.ndarray:
    cols = []
    for n in names:
        if n in codes:
            cols.append(df[n].astype(str).map(codes[n]).astype(float))
        else:
            cols.append(pd.to_numeric(df[n], errors="coerce").astype(float))
    return np.column_stack(cols) if cols else np.zeros((len(df), 0))


def main() -> None:
    manifest = read_manifest()
    train, windows = read_window("train"), {w: read_window(w) for w in ("calibration", "test")}
    names = [n for n in (manifest.get("features") or train.columns) if n in train.columns and n not in META]
    codes = {n: {v: i for i, v in enumerate(sorted(train[n].astype(str).unique()))}
             for n in names if not pd.api.types.is_numeric_dtype(train[n])}
    classes = [str(c) for c in manifest.get("classes") or sorted(train["label"].astype(str).unique())]
    index = {c: i for i, c in enumerate(classes)}
    y = train["label"].astype(str).map(index).to_numpy()
    params = {"max_depth": 6, "eta": 0.1, "subsample": 0.9, "tree_method": "hist", "nthread": os.cpu_count() or 1}
    if len(classes) > 2:
        params.update(objective="multi:softprob", num_class=len(classes))
    else:
        params.update(objective="binary:logistic")
    model = xgboost.train(params, xgboost.DMatrix(frame_of(train, names, codes), label=y), num_boost_round=200)
    os.makedirs(OUT, exist_ok=True)
    for name, df in windows.items():
        p = model.predict(xgboost.DMatrix(frame_of(df, names, codes)))
        out = pd.DataFrame({"row_id": df["row_id"].astype(str)})
        if len(classes) > 2:
            for i, c in enumerate(classes):
                out[c] = p[:, i]
        else:
            out["raw"] = p
        out.to_parquet(f"{OUT}/{name}.parquet", index=False)
        print(f"wrote {len(out)} {name} scores from {len(names)} columns")


if __name__ == "__main__":
    main()
