from collections.abc import Iterable
from typing import Any

import numpy as np

STEPS = 300
RATE = 0.5


def fit_and_score(spark: Any, fit: Any, test: Any, ctx: dict[str, Any]) -> Any:
    names = ctx["features"]
    pdf = fit.select(*names, "label", "weight").toPandas()
    x = pdf[names].to_numpy(dtype=float)
    mean, std = np.nanmean(x, axis=0), np.nanstd(x, axis=0) + 1e-9
    z = np.nan_to_num((x - mean) / std)
    y, w = pdf["label"].to_numpy(dtype=float), pdf["weight"].to_numpy(dtype=float)
    w = w / w.sum()
    beta, bias = np.zeros(z.shape[1]), 0.0
    for _ in range(STEPS):
        p = 1 / (1 + np.exp(-np.clip(z @ beta + bias, -30, 30)))
        g = w * (p - y)
        beta -= RATE * (z.T @ g)
        bias -= RATE * g.sum()
    ctx["report"]["examples"] = int(len(pdf))
    model = spark.sparkContext.broadcast((mean, std, beta, bias))

    def predict(batches: Iterable[Any]) -> Iterable[Any]:
        m, s, b, c = model.value
        for part in batches:
            zz = np.nan_to_num((part[names].to_numpy(dtype=float) - m) / s)
            out = part[["entity_key", "label_time"]].copy()
            out["score"] = 1 / (1 + np.exp(-np.clip(zz @ b + c, -30, 30)))
            yield out

    keep = ["entity_key", "label_time", *names]
    rows = fit.select(*keep).unionByName(test.select(*keep))
    return rows.mapInPandas(predict, "entity_key string, label_time double, score double")
