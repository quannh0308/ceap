"""The embedding cache: one row per content hash and model in the family's Iceberg table, so a
value is embedded once.
"""

from collections.abc import Iterable, Sequence
from datetime import UTC, datetime
from typing import Any

from ceap_jobs.embed import models
from ceap_jobs.embed.calls import Embedded
from ceap_jobs.embed.models import Vec

NAMESPACE = "ceap"
CHUNK = 5000
SCHEMA = (
    "content_sha256 string, model_id string, kind string, dims int, vector string, "
    "masked boolean, cost double, embedded_at timestamp"
)


def cache_table(catalog: str, family: str) -> str:
    return f"{catalog}.{NAMESPACE}.ds_{family}__embed_cache"


class Cache:
    """Reads and appends the cache table through Spark."""

    def __init__(self, spark: Any, table: str) -> None:
        self.spark = spark
        self.table = table

    def exists(self) -> bool:
        return bool(self.spark.catalog.tableExists(self.table))

    def read(self, hashes: Iterable[str]) -> dict[str, Vec]:
        wanted = sorted(set(hashes))
        if not wanted or not self.exists():
            return {}
        from pyspark.sql import functions as sf

        keys = self.spark.createDataFrame([(h,) for h in wanted], "content_sha256 string")
        rows = (
            self.spark.table(self.table)
            .join(sf.broadcast(keys), "content_sha256")
            .groupBy("content_sha256")
            .agg(sf.first("vector").alias("vector"))
            .collect()
        )
        return {r["content_sha256"]: models.unpack(r["vector"]) for r in rows}

    def append(self, done: Sequence[Embedded]) -> int:
        if not done:
            return 0
        from pyspark.sql import functions as sf

        now = datetime.now(UTC).replace(tzinfo=None)
        if not self.exists():
            empty = self.spark.createDataFrame([], SCHEMA)
            empty.writeTo(self.table).using("iceberg").partitionedBy(
                sf.bucket(8, "content_sha256")
            ).create()
        for i in range(0, len(done), CHUNK):
            rows = [
                (
                    e.value.hash,
                    e.value.model,
                    e.value.kind,
                    int(e.vector.shape[0]),
                    models.pack(e.vector),
                    e.value.masked,
                    float(e.usd),
                    now,
                )
                for e in done[i : i + CHUNK]
            ]
            self.spark.createDataFrame(rows, SCHEMA).writeTo(self.table).append()
        return len(done)


class MemoryCache:
    """The same calls on a dict, for tests and for a stage with no lake."""

    def __init__(self) -> None:
        self.rows: dict[str, Vec] = {}

    def read(self, hashes: Iterable[str]) -> dict[str, Vec]:
        return {h: self.rows[h] for h in hashes if h in self.rows}

    def append(self, done: Sequence[Embedded]) -> int:
        for e in done:
            self.rows.setdefault(e.value.hash, e.vector)
        return len(done)
