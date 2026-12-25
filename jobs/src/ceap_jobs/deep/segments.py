from __future__ import annotations

import io
import json
import time
from pathlib import Path
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray

from ceap_jobs.deep.common import CALIBRATION, TEST, TRAIN, to_json

INPUT = Path("/opt/ml/input")
EMBEDDING_PREFIX = "e_"
K_RANGE = range(2, 13)
SILHOUETTE_ROWS = 20_000
SEED = 7


def read_window(name: str, root: Path = INPUT / "data") -> pd.DataFrame:
    files = sorted(
        f for f in (root / name).rglob("*") if f.is_file() and not f.name.startswith("_")
    )
    return pd.concat([pd.read_parquet(f) for f in files], ignore_index=True)


def embedding_columns(frame: pd.DataFrame) -> list[str]:
    cols = [c for c in frame.columns if c.startswith(EMBEDDING_PREFIX)]
    if not cols:
        raise ValueError("the export has no embedding columns to group")
    return cols


def pick_k(x: NDArray[Any]) -> dict[str, Any]:
    from sklearn.cluster import MiniBatchKMeans  # type: ignore[import-untyped]
    from sklearn.metrics import silhouette_score  # type: ignore[import-untyped]

    rng = np.random.default_rng(SEED)
    sample = x[rng.choice(len(x), min(SILHOUETTE_ROWS, len(x)), replace=False)]
    tried = []
    for k in K_RANGE:
        if k >= len(sample):
            break
        fit = MiniBatchKMeans(n_clusters=k, random_state=SEED, n_init=3).fit(sample)
        tried.append({"k": k, "silhouette": float(silhouette_score(sample, fit.labels_))})
    best = max(tried, key=lambda t: t["silhouette"])
    return {"k": best["k"], "tried": tried}


def main() -> None:
    import boto3
    from sklearn.cluster import MiniBatchKMeans

    hp = json.loads((INPUT / "config" / "hyperparameters.json").read_text())
    bucket, out = hp["bucket"], hp["out"].rstrip("/")
    started = time.time()
    frames = {w: read_window(w) for w in (TRAIN, CALIBRATION, TEST)}
    cols = embedding_columns(frames[TRAIN])
    x = frames[TRAIN][cols].to_numpy(dtype=np.float32)
    picked = pick_k(x)
    model = MiniBatchKMeans(n_clusters=picked["k"], random_state=SEED, n_init=3).fit(x)
    s3 = boto3.client("s3")
    for w, f in frames.items():
        groups = f[["row_id"]].assign(group=model.predict(f[cols].to_numpy(dtype=np.float32)))
        body = io.BytesIO()
        groups.to_parquet(body, index=False)
        s3.put_object(Bucket=bucket, Key=f"{out}/scores/{w}.parquet", Body=body.getvalue())
    centers = {"columns": cols, "centers": model.cluster_centers_.tolist(), **picked}
    s3.put_object(Bucket=bucket, Key=f"{out}/model/centers.json", Body=to_json(centers).encode())
    metrics = {
        "rows": {w: len(f) for w, f in frames.items()},
        **picked,
        "seconds": time.time() - started,
    }
    s3.put_object(Bucket=bucket, Key=f"{out}/metrics.json", Body=to_json(metrics).encode())


if __name__ == "__main__":
    main()
