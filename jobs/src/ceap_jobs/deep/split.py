from __future__ import annotations

import hashlib
from collections.abc import Iterable
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray

TRAIN, CALIBRATION, TEST = "train", "calibration", "test"
WINDOWS = (TRAIN, CALIBRATION, TEST)
CUTS = (0.6, 0.8)
TIME, HASH = "time", "hash"
SEED = 51
HEX = 13
SPAN = float(16**HEX)


def choose(has_time: bool, seed: int = SEED) -> dict[str, Any]:
    if has_time:
        return {"kind": TIME}
    return {"kind": HASH, "seed": int(seed)}


def describe(split: dict[str, Any]) -> str:
    if split.get("kind") == TIME:
        return (
            "split by time: the oldest 60% of labelled rows train, the next 20% calibrate "
            "and the newest 20% test"
        )
    return (
        f"split by a seeded hash (seed {split.get('seed', SEED)}) of each row's group, "
        "60% train, 20% calibrate, 20% test, so every row of one group lands in one window"
    )


def key_text(key: Any) -> str:
    if key is None or (isinstance(key, float) and np.isnan(key)):
        return ""
    return key if isinstance(key, str) else str(key)


def hash_share(key: Any, seed: int = SEED) -> float:
    digest = hashlib.sha256(f"{seed}\x1f{key_text(key)}".encode()).hexdigest()
    return int(digest[:HEX], 16) / SPAN


def window_of_share(shares: NDArray[Any]) -> NDArray[Any]:
    return np.where(shares < CUTS[0], TRAIN, np.where(shares < CUTS[1], CALIBRATION, TEST))


def time_cuts(times: Iterable[float]) -> list[float]:
    values = np.asarray(list(times), dtype=float)
    values = values[np.isfinite(values)]
    if not len(values):
        raise ValueError("a time split needs at least one row with a time")
    return [float(v) for v in np.quantile(values, list(CUTS), method="inverted_cdf")]


def time_windows(times: Iterable[float], cuts: list[float] | None = None) -> NDArray[Any]:
    values = np.asarray(list(times), dtype=float)
    edges = cuts if cuts is not None else time_cuts(values)
    return np.where(values < edges[0], TRAIN, np.where(values < edges[1], CALIBRATION, TEST))


def hash_windows(keys: Iterable[Any], seed: int = SEED) -> NDArray[Any]:
    return window_of_share(np.asarray([hash_share(k, seed) for k in keys], dtype=float))


def split_frame(
    df: pd.DataFrame, key: str, time: str | None = None, seed: int = SEED
) -> tuple[pd.Series[Any], dict[str, Any]]:
    """The window of every row and the split used. The caller names the columns by role (group
    key, event time) so a renamed table splits the same way."""
    split = choose(time is not None, seed)
    if time is not None:
        cuts = time_cuts(df[time].to_numpy(float))
        split["cuts"] = cuts
        got = time_windows(df[time].to_numpy(float), cuts)
    else:
        got = hash_windows(df[key].tolist(), seed)
    return pd.Series(got, index=df.index, name="window"), split


def spark_hash_share(column: Any, seed: int = SEED) -> Any:
    from pyspark.sql import functions as sf

    text = sf.coalesce(column.cast("string"), sf.lit(""))
    digest = sf.sha2(sf.concat(sf.lit(f"{seed}\x1f"), text), 256)
    return sf.conv(sf.substring(digest, 1, HEX), 16, 10).cast("double") / sf.lit(SPAN)


def spark_windows(df: Any, key: str, time: str | None = None, seed: int = SEED) -> Any:
    """The same split as split_frame, as a Spark column, and the split used."""
    from pyspark.sql import functions as sf

    split = choose(time is not None, seed)
    if time is not None:
        cuts = [float(v) for v in df.approxQuantile(time, list(CUTS), 0.0001)]
        split["cuts"] = cuts
        value = sf.col(time)
    else:
        cuts = list(CUTS)
        value = spark_hash_share(sf.col(key), seed)
    column = sf.when(value < cuts[0], TRAIN).when(value < cuts[1], CALIBRATION).otherwise(TEST)
    return column, split
