import platform
from collections.abc import Sequence
from datetime import datetime
from importlib import metadata
from typing import Any

from pyspark.sql import SparkSession

Recipe = dict[str, Any]


def describe_rows(times: Sequence[datetime]) -> dict[str, Any]:
    if not times:
        return {"rows": 0}
    return {"rows": len(times), "from": stamp(min(times)), "to": stamp(max(times))}


def stamp(t: datetime) -> str:
    return t.strftime("%Y-%m-%dT%H:%M:%SZ")


def read_version(package: str) -> str:
    try:
        return metadata.version(package)
    except metadata.PackageNotFoundError:
        return "not installed"


def list_code_versions(git_sha: str, xgboost: str = "") -> dict[str, str]:
    import numpy

    return {
        "gitSha": git_sha or "unknown",
        "xgboost": xgboost or read_version("xgboost"),
        "python": platform.python_version(),
        "numpy": numpy.__version__,
    }


def read_snapshot(spark: SparkSession, table: str) -> str | None:
    try:
        rows = spark.sql(
            f"SELECT snapshot_id FROM {table}.snapshots ORDER BY committed_at DESC LIMIT 1"
        ).collect()
    except Exception:
        return None
    return str(rows[0][0]) if rows else None


def weigh_classes(labels: Sequence[int]) -> float:
    positives = sum(labels)
    return round((len(labels) - positives) / positives, 4) if positives else 1.0


def compact(parts: dict[str, Any]) -> dict[str, Any]:
    return {k: v for k, v in parts.items() if v is not None}
