import csv
import json
import re
from collections.abc import Callable
from dataclasses import dataclass, field
from typing import Literal

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

SourceFormat = Literal["csv", "parquet"]
NUMBER = re.compile(r"^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$")
INTEGERS = ("tinyint", "smallint", "int")
NUMBERS = ["int", "bigint", "double"]
TIMES = {"timestamp", "timestamp_ntz"}


class IngestError(Exception):
    pass


@dataclass
class Group:
    schema: str
    files: list[str] = field(default_factory=list)
    columns: list[str] = field(default_factory=list)


@dataclass(frozen=True)
class Manifest:
    files: list[str]
    format: SourceFormat


def read_manifest(read_text: Callable[[str], str], uri: str) -> Manifest:
    body = json.loads(read_text(uri))
    files = [str(f) for f in body.get("files") or []]
    if not files:
        raise IngestError(f"the manifest {uri} lists no files")
    fmt = body.get("format")
    if fmt not in ("csv", "parquet"):
        raise IngestError(f"the manifest {uri} names format {fmt!r}, not csv or parquet")
    return Manifest(files, fmt)


def parse_header(line: str | None) -> list[str]:
    if line is None or not line.strip():
        raise IngestError("no header row: the file is empty")
    names = next(csv.reader([line]))
    if any(not name.strip() or NUMBER.match(name.strip()) for name in names):
        raise IngestError("no header row: the first line has empty or numeric column names")
    return names


def read_schema(spark: SparkSession, path: str, fmt: SourceFormat) -> str:
    if fmt == "parquet":
        return spark.read.parquet(path).schema.simpleString()
    first = spark.read.text(path).first()
    return json.dumps(parse_header(None if first is None else str(first[0])))


def group_files(spark: SparkSession, files: list[str], fmt: SourceFormat) -> list[Group]:
    groups: dict[str, Group] = {}
    for path in files:
        schema = read_schema(spark, path, fmt)
        groups.setdefault(schema, Group(schema)).files.append(path)
    return list(groups.values())


def widen(kinds: list[str]) -> str:
    found = {"int" if k in INTEGERS else "double" if k == "float" else k for k in kinds}
    if len(found) == 1:
        return found.pop()
    if found <= set(NUMBERS):
        return max(found, key=NUMBERS.index)
    if found <= TIMES:
        return "timestamp_ntz"
    return "string"


def pick_types(frames: list[DataFrame]) -> dict[str, str]:
    seen: dict[str, list[str]] = {}
    for df in frames:
        for name, kind in df.dtypes:
            seen.setdefault(name, []).append(kind)
    return {name: widen(kinds) for name, kinds in seen.items()}


def union_frames(frames: list[DataFrame], types: dict[str, str]) -> DataFrame:
    cast = [
        df.select(*[sf.col(f"`{n}`").cast(types[n]).alias(n) for n in df.columns]) for df in frames
    ]
    first, *rest = cast
    for df in rest:
        first = first.unionByName(df, allowMissingColumns=True)
    order = list(types)
    return first.select(*[sf.col(f"`{n}`") for n in order])


def schemas_report(groups: list[Group]) -> list[dict[str, object]]:
    return [{"schema": g.schema, "columns": g.columns, "files": g.files} for g in groups]
