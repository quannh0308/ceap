import argparse
import json
import pkgutil
from collections import Counter
from dataclasses import dataclass
from datetime import UTC, datetime
from functools import cache
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql import types as st

URI = r"^s3://[a-z0-9][a-z0-9.\-]{1,61}[a-z0-9]/.+"
TIME_TYPES = ("date", "timestamp")
TABULAR, TEXT, IMAGE, VIDEO = "tabular", "text", "image", "video"
PROP = "ceap.objects."
URI_PROP, TYPE_PROP, FILE_PROP = PROP + "uri_column", PROP + "type_column", PROP + "file_columns"
LABEL_PROP = "ceap.label_column"

KINDS_SCHEMA = st.StructType(
    [
        st.StructField("table_name", st.StringType(), False),
        st.StructField("data_version", st.IntegerType(), False),
        st.StructField("column_name", st.StringType(), False),
        st.StructField("input_kind", st.StringType(), False),
        st.StructField("why", st.StringType(), True),
        st.StructField("event_time", st.BooleanType(), False),
        st.StructField("profiled_at", st.TimestampType(), False),
    ]
)


class ObjectStore(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...
    def put_object(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class Sniff:
    kind: str
    format: str
    content_type: str


@dataclass(frozen=True)
class ColumnKind:
    column: str
    input_kind: str
    why: str
    distinct: int
    probed: int = 0


@dataclass(frozen=True)
class Profiled:
    column_name: str
    data_type: str
    non_null_count: int
    distinct_count: int
    rows_per_day: str | None


@cache
def load_settings() -> dict[str, Any]:
    body = pkgutil.get_data(__package__ or "ceap_jobs.profile", "kinds.json")
    if body is None:
        raise FileNotFoundError("ceap_jobs/profile/kinds.json is missing from the jobs library")
    doc: dict[str, Any] = json.loads(body)
    return doc


def matches(head: bytes, at: int, hexed: str) -> bool:
    want = bytes.fromhex(hexed)
    return head[at : at + len(want)] == want


def sniff(head: bytes, content_type: str | None = None) -> Sniff | None:
    found = []
    for sig in load_settings()["signatures"]:
        also = sig.get("also")
        if not matches(head, sig["at"], sig["hex"]) or (
            also and not matches(head, also["at"], also["hex"])
        ):
            continue
        brands = sig.get("brands")
        if brands is not None and head[8:12].decode("latin-1") not in brands:
            continue
        found.append(Sniff(sig["kind"], sig["format"], sig["contentType"]))
    kinds = {f.kind for f in found}
    if len(kinds) > 1 and content_type:
        found = [f for f in found if content_type.startswith(f.kind + "/")] or found
    return found[0] if found else None


def string_stats(df: DataFrame, names: list[str]) -> dict[str, dict[str, float]]:
    if not names:
        return {}
    aggs = []
    for i, name in enumerate(names):
        col = sf.col(f"`{name}`")
        words = sf.size(sf.split(sf.trim(col), r"\s+"))
        aggs += [
            sf.percentile_approx(sf.length(col), 0.5, 1000).alias(f"m{i}"),
            sf.avg(sf.when(col.isNotNull(), words)).alias(f"w{i}"),
            sf.avg(sf.when(col.isNotNull(), col.rlike(URI).cast("int"))).alias(f"u{i}"),
        ]
    row = df.agg(*aggs).first()
    got = row.asDict() if row else {}
    return {
        n: {k: float(got.get(f"{k[0]}{i}") or 0.0) for k in ("median", "words", "uri")}
        for i, n in enumerate(names)
    }


def text_kind(p: Profiled, s: dict[str, float], role: str | None) -> ColumnKind:
    t = load_settings()["text"]
    least = load_settings()["minValues"]
    if role == TEXT:
        return ColumnKind(p.column_name, TEXT, "its business role is text", p.distinct_count)
    if p.non_null_count < least:
        why = f"{p.non_null_count} non-empty values, under {least}, too few to tell text"
        return ColumnKind(p.column_name, TABULAR, why, p.distinct_count)
    share = p.distinct_count / max(p.non_null_count, 1)
    facts = (
        f"median length {s['median']:.0f} characters, {share:.0%} distinct, "
        f"{s['words']:.1f} words per value"
    )
    is_text = (
        s["median"] >= t["medianLength"]
        and share >= t["distinctShare"]
        and s["words"] >= t["wordsPerValue"]
    )
    if is_text:
        return ColumnKind(p.column_name, TEXT, f"free text: {facts}", p.distinct_count)
    bar = (
        f"text needs at least {t['medianLength']} characters, "
        f"{t['distinctShare']:.0%} distinct and {t['wordsPerValue']} words"
    )
    return ColumnKind(p.column_name, TABULAR, f"short values: {facts}; {bar}", p.distinct_count)


def split_uri(uri: str) -> tuple[str, str]:
    bucket, _, key = uri.removeprefix("s3://").partition("/")
    return bucket, key


def read_head(s3: ObjectStore, uri: str) -> tuple[bytes, str | None]:
    bucket, key = split_uri(uri)
    rng = f"bytes=0-{load_settings()['headBytes'] - 1}"
    got = s3.get_object(Bucket=bucket, Key=key, Range=rng)
    return bytes(got["Body"].read()), got.get("ContentType")


def sample_uris(df: DataFrame, name: str) -> list[str]:
    n = int(load_settings()["probeObjects"])
    col = sf.col(f"`{name}`")
    rows = df.where(col.isNotNull()).select(col).limit(n * 10).distinct().limit(n).collect()
    return sorted(str(r[0]) for r in rows)


def probe_heads(s3: ObjectStore | None, uris: list[str]) -> tuple[Counter[str], list[str]]:
    seen: Counter[str] = Counter()
    errors: list[str] = []
    for uri in uris:
        try:
            if s3 is None:
                raise PermissionError("no S3 reader")
            found = sniff(*read_head(s3, uri))
            seen[found.kind if found else "unknown"] += 1
        except Exception as e:  # noqa: BLE001 - every read failure is counted and named
            errors.append(f"{type(e).__name__}: {str(e)[:120]}")
    return seen, errors


def typed_counts(df: DataFrame, type_column: str) -> Counter[str]:
    n = int(load_settings()["probeObjects"])
    rows = df.select(sf.col(f"`{type_column}`")).limit(n).collect()
    return Counter(str(r[0]).split("/")[0] if r[0] else "unknown" for r in rows)


def object_kind(p: Profiled, seen: Counter[str], errors: list[str], how: str) -> ColumnKind:
    probed = sum(seen.values()) + len(errors)
    media = {k: v for k, v in seen.items() if k in (IMAGE, VIDEO)}
    words = ", ".join(f"{v} {k}" for k, v in sorted(seen.items())) or "none readable"
    if errors:
        words += f", {len(errors)} unreadable ({errors[0]})"
    if not media:
        why = f"holds S3 URIs, but {how} of {probed} objects found no image or video: {words}"
        return ColumnKind(p.column_name, TABULAR, why, p.distinct_count, probed)
    kind, count = max(media.items(), key=lambda kv: (kv[1], kv[0] == IMAGE))
    if count / max(probed, 1) < load_settings()["kindShare"]:
        why = f"holds S3 URIs, but under half of {probed} objects are one kind: {words}"
        return ColumnKind(p.column_name, TABULAR, why, p.distinct_count, probed)
    why = f"{how} of {probed} objects: {words}"
    return ColumnKind(p.column_name, kind, why, p.distinct_count, probed)


def find_kinds(
    df: DataFrame,
    profiles: list[Profiled],
    s3: ObjectStore | None,
    props: dict[str, str],
    roles: dict[str, str],
) -> list[ColumnKind]:
    strings = [p.column_name for p in profiles if p.data_type == "string"]
    stats = string_stats(df, strings)
    out = []
    for p in profiles:
        if p.data_type != "string":
            out.append(
                ColumnKind(p.column_name, TABULAR, f"a {p.data_type} column", p.distinct_count)
            )
            continue
        s = stats[p.column_name]
        if p.non_null_count and s["uri"] >= load_settings()["uriShare"]:
            if props.get(URI_PROP) == p.column_name and props.get(TYPE_PROP):
                seen, errors = typed_counts(df, props[TYPE_PROP]), list[str]()
                how = "magic bytes the object load read"
            else:
                seen, errors = probe_heads(s3, sample_uris(df, p.column_name))
                how = "magic bytes"
            out.append(object_kind(p, seen, errors, how))
            continue
        out.append(text_kind(p, s, roles.get(p.column_name)))
    return out


def count_days(rows_per_day: str | None) -> int:
    return len(json.loads(rows_per_day)) if rows_per_day else 0


def labelled_days(df: DataFrame, names: list[str], label: str) -> dict[str, int]:
    if not names:
        return {}
    days = [
        sf.countDistinct(sf.to_date(sf.col(f"`{n}`"))).alias(f"d{i}") for i, n in enumerate(names)
    ]
    row = df.where(sf.col(f"`{label}`").isNotNull()).agg(*days).first()
    return {n: int(row[f"d{i}"]) if row else 0 for i, n in enumerate(names)}


def find_event_time(
    profiles: list[Profiled],
    file_columns: set[str],
    labelled: dict[str, int] | None = None,
    unlabelled: str = "no label is set yet",
) -> tuple[str | None, str]:
    least = int(load_settings()["eventTimeDays"])
    rows = "labelled rows" if labelled is not None else f"all rows, as {unlabelled}"
    times = [
        (
            labelled.get(p.column_name, 0) if labelled is not None else count_days(p.rows_per_day),
            -i,
            p.column_name,
        )
        for i, p in enumerate(profiles)
        if p.data_type.startswith(TIME_TYPES)
        and p.column_name not in file_columns
        and (labelled is None or p.column_name in labelled)
    ]
    if not times:
        skipped = f"; {len(file_columns)} file columns of the object load are not events"
        return None, "no time column" + (skipped if file_columns else "")
    days, _, name = max(times)
    if days < least:
        return (
            None,
            f"the best time column {name} has {days} distinct days among {rows}, under {least}",
        )
    why = f"{name} has {days} distinct days among {rows}, at least {least}"
    if labelled is None:
        why += "; the split counts them again on labelled rows"
    return name, why + " and refuses a column derived from the label"


def kinds_doc(
    table: str,
    version: int,
    kinds: list[ColumnKind],
    event_time: str | None,
    props: dict[str, str],
) -> dict[str, Any]:
    objects = None
    if props.get(f"{PROP}v{version}.prefix"):
        objects = {
            "prefix": props[f"{PROP}v{version}.prefix"],
            "count": int(props.get(f"{PROP}v{version}.count", "0")),
            "manifestSha256": props.get(f"{PROP}v{version}.manifest_sha256", ""),
        }
    return {
        "table": table,
        "dataVersion": version,
        "eventTime": event_time,
        "objects": objects,
        "columns": [
            {
                "column": k.column,
                "inputKind": k.input_kind,
                "why": k.why,
                "distinct": k.distinct,
                "probed": k.probed,
            }
            for k in kinds
        ],
    }


def read_props(spark: SparkSession, table: str) -> dict[str, str]:
    rows = spark.sql(f"SHOW TBLPROPERTIES {table}").collect()
    return {str(r[0]): str(r[1]) for r in rows}


def write_table(spark: SparkSession, table: str, doc: dict[str, Any], why_time: str) -> None:
    now = datetime.now(UTC).replace(tzinfo=None)
    version = int(doc["dataVersion"])
    rows = [
        (
            doc["table"],
            version,
            c["column"],
            c["inputKind"],
            c["why"],
            c["column"] == doc["eventTime"],
            now,
        )
        for c in doc["columns"]
    ]
    rows.append((doc["table"], version, "", "", why_time, doc["eventTime"] is not None, now))
    df = spark.createDataFrame(rows, KINDS_SCHEMA)
    columns = ", ".join(f"{f.name} {f.dataType.simpleString()}" for f in KINDS_SCHEMA.fields)
    by_version = "USING iceberg PARTITIONED BY (data_version)"
    spark.sql(f"CREATE TABLE IF NOT EXISTS {table} ({columns}) {by_version}")
    spark.sql(f"DELETE FROM {table} WHERE data_version = {version}")
    df.writeTo(table).append()


def write_json(s3: ObjectStore, uri: str, doc: dict[str, Any]) -> None:
    bucket, key = split_uri(uri)
    body = json.dumps(doc, sort_keys=True).encode()
    s3.put_object(Bucket=bucket, Key=key, Body=body, ContentType="application/json")


def read_roles(s3: ObjectStore | None, uri: str | None) -> dict[str, str]:
    if not uri or s3 is None:
        return {}
    bucket, key = split_uri(uri)
    roles: dict[str, str] = json.loads(s3.get_object(Bucket=bucket, Key=key)["Body"].read())
    return roles


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-profile-kinds")
    parser.add_argument("--summary_uri")
    parser.add_argument("--kinds_uri")
    parser.add_argument("--roles_uri")
    parser.add_argument("--label_column")
    args, _ = parser.parse_known_args(argv)
    if not args.kinds_uri and args.summary_uri:
        args.kinds_uri = args.summary_uri.rsplit("/", 1)[0] + "/kinds.json"
    return args


def record(
    spark: SparkSession,
    df: DataFrame,
    source: str,
    profiles: list[Any],
    version: int,
    argv: list[str],
    s3: Any,
) -> dict[str, Any]:
    args = parse_args(argv)
    props = read_props(spark, source)
    found = [
        Profiled(p.column_name, p.data_type, p.non_null_count, p.distinct_count, p.rows_per_day)
        for p in profiles
    ]
    kinds = find_kinds(df, found, s3, props, read_roles(s3, args.roles_uri))
    files = {c for c in props.get(FILE_PROP, "").split(",") if c}
    label = args.label_column or props.get(LABEL_PROP)
    labelled = None
    if label and label in df.columns:
        times = [
            p.column_name
            for p in found
            if p.data_type.startswith(TIME_TYPES) and p.column_name != label
        ]
        labelled = labelled_days(df, [t for t in times if t not in files], label)
    unlabelled = f"the label column {label} is not in the table" if label else "no label is set yet"
    event_time, why_time = find_event_time(found, files, labelled, unlabelled)
    table = source.rsplit(".", 1)[-1]
    doc = kinds_doc(table, version, kinds, event_time, props)
    write_table(spark, f"{source}__kinds", doc, why_time)
    if args.kinds_uri and s3 is not None:
        write_json(s3, args.kinds_uri, doc)
    return doc
