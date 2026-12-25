import numpy as np
import pandas as pd
import pytest
from pyspark.sql import SparkSession

from ceap_jobs.deep import split


def objects_table(n: int = 600, segments: int = 4) -> pd.DataFrame:
    rng = np.random.default_rng(3)
    rows = [
        {"key": f"img/{i:05d}.png", "span": s, "bytes": int(rng.integers(1000, 9000))}
        for i in range(n)
        for s in range(segments)
    ]
    return pd.DataFrame(rows)


def test_no_time_splits_by_hash_and_keeps_an_objects_segments_together() -> None:
    df = objects_table()
    windows, used = split.split_frame(df, key="key")
    assert used == {"kind": "hash", "seed": split.SEED}
    per_object = pd.DataFrame({"key": df["key"], "w": windows}).groupby("key")["w"].nunique()
    assert per_object.max() == 1
    shares = windows.value_counts(normalize=True)
    assert shares["train"] == pytest.approx(0.6, abs=0.05)
    assert shares["test"] == pytest.approx(0.2, abs=0.05)


def test_a_renamed_copy_splits_the_same_way() -> None:
    df = objects_table(200)
    df["t"] = np.arange(len(df), dtype=float)
    renamed = df.rename(columns={"key": "zz_any", "t": "when_x", "bytes": "other"})
    a, sa = split.split_frame(df, key="key")
    b, sb = split.split_frame(renamed, key="zz_any")
    assert sa == sb and (a == b).all()
    a, sa = split.split_frame(df, key="key", time="t")
    b, sb = split.split_frame(renamed, key="zz_any", time="when_x")
    assert sa == sb and (a == b).all()


def test_time_split_matches_today_cuts_and_order() -> None:
    times = np.arange(1000, dtype=float)
    got = split.time_windows(times)
    order = {"train": 0, "calibration": 1, "test": 2}
    ranks = np.array([order[w] for w in got])
    assert (np.diff(ranks) >= 0).all()
    assert abs((got == "train").sum() - 600) <= 1 and abs((got == "test").sum() - 200) <= 1
    assert split.choose(True) == {"kind": "time"}
    assert "time" in split.describe({"kind": "time"})
    assert "seed 51" in split.describe(split.choose(False))


def test_seed_changes_the_hash_and_keys_are_read_as_text() -> None:
    assert split.hash_share("a", 1) != split.hash_share("a", 2)
    assert split.hash_share(7) == split.hash_share("7")
    assert split.hash_share(None) == split.hash_share("")
    assert 0 <= split.hash_share("x") < 1
    with pytest.raises(ValueError):
        split.time_cuts([float("nan")])


def test_spark_gives_the_same_windows(spark: SparkSession) -> None:
    df = objects_table(150, 2)
    df["t"] = np.arange(len(df), dtype=float)
    want, _ = split.split_frame(df, key="key")
    sdf = spark.createDataFrame(df)
    column, used = split.spark_windows(sdf, key="key")
    got = sdf.withColumn("w", column).select("key", "span", "w").toPandas()
    merged = df.merge(got, on=["key", "span"])
    assert used["kind"] == "hash"
    assert (merged["w"].to_numpy() == want.loc[merged.index].to_numpy()).all()
    column, used = split.spark_windows(sdf, key="key", time="t")
    assert used["kind"] == "time" and len(used["cuts"]) == 2
    counts = sdf.withColumn("w", column).groupBy("w").count().toPandas().set_index("w")["count"]
    assert counts["train"] == pytest.approx(180, abs=2)
