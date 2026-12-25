import argparse
import csv
import hashlib
import io
import json
import struct
import zlib
from collections.abc import Callable, Iterable, Iterator
from datetime import UTC, datetime
from typing import Any, Protocol

from pyspark.sql import DataFrame, Row, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.ingest import whole
from ceap_jobs.ingest.job import (
    add_ingest_columns,
    apply_column_types,
    infer_column_types,
    write_dataset,
)
from ceap_jobs.names import check_dataset_id
from ceap_jobs.profile import kinds
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
KEY, START, END, URI = "key", "start_seconds", "end_seconds", "object_uri"
PROBED = ("content_type", "bytes", "width", "height", "duration_seconds", "frames_per_second")
LISTED = ("bytes", "modified")
SKIPPED_SHOWN = 20
MAX_MOOV = 64 << 20
JPEG_HEAD = 1 << 20
PROBE_SCHEMA = st.StructType(
    [
        st.StructField(URI, st.StringType(), False),
        st.StructField("content_type", st.StringType(), True),
        st.StructField("bytes", st.LongType(), True),
        st.StructField("width", st.IntegerType(), True),
        st.StructField("height", st.IntegerType(), True),
        st.StructField("duration_seconds", st.DoubleType(), True),
        st.StructField("frames_per_second", st.DoubleType(), True),
        st.StructField("kind", st.StringType(), True),
        st.StructField("reason", st.StringType(), True),
    ]
)


class LoadError(Exception):
    pass


class ObjectStore(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...
    def put_object(self, **kwargs: Any) -> Any: ...
    def get_paginator(self, name: str) -> Any: ...


class Ranged:
    def __init__(self, s3: ObjectStore, uri: str) -> None:
        self.s3, (self.bucket, self.key), self.size = s3, kinds.split_uri(uri), 0

    def read(self, start: int, length: int) -> bytes:
        if self.size and start >= self.size:
            return b""
        rng = f"bytes={start}-{start + length - 1}"
        got = self.s3.get_object(Bucket=self.bucket, Key=self.key, Range=rng)
        total = str(got.get("ContentRange") or "").rpartition("/")[2]
        self.size = int(total) if total.isdigit() else int(got.get("ContentLength") or 0)
        return bytes(got["Body"].read())


def image_size(head: bytes, fmt: str) -> tuple[int, int] | None:
    if fmt == "png" and len(head) >= 24:
        return struct.unpack(">II", head[16:24])
    if fmt == "gif" and len(head) >= 10:
        return struct.unpack("<HH", head[6:10])
    if fmt == "bmp" and len(head) >= 26:
        w, h = struct.unpack("<ii", head[18:26])
        return w, abs(h)
    if fmt == "webp":
        return webp_size(head)
    if fmt == "jpeg":
        return jpeg_size(head)
    return None


def webp_size(head: bytes) -> tuple[int, int] | None:
    chunk = head[12:16]
    if chunk == b"VP8X" and len(head) >= 30:
        w = int.from_bytes(head[24:27], "little") + 1
        return w, int.from_bytes(head[27:30], "little") + 1
    if chunk == b"VP8L" and len(head) >= 25:
        bits = int.from_bytes(head[21:25], "little")
        return (bits & 0x3FFF) + 1, ((bits >> 14) & 0x3FFF) + 1
    if chunk == b"VP8 " and len(head) >= 30:
        w, h = struct.unpack("<HH", head[26:30])
        return w & 0x3FFF, h & 0x3FFF
    return None


def jpeg_size(head: bytes) -> tuple[int, int] | None:
    i = 2
    while i + 9 <= len(head):
        if head[i] != 0xFF:
            return None
        marker = head[i + 1]
        if marker in (0xD8, 0x01) or 0xD0 <= marker <= 0xD7:
            i += 2
            continue
        length = struct.unpack(">H", head[i + 2 : i + 4])[0]
        if 0xC0 <= marker <= 0xCF and marker not in (0xC4, 0xC8, 0xCC):
            h, w = struct.unpack(">HH", head[i + 5 : i + 9])
            return w, h
        i += 2 + length
    return None


def boxes(data: bytes, start: int = 0, end: int | None = None) -> Iterator[tuple[str, int, int]]:
    i, stop = start, len(data) if end is None else end
    while i + 8 <= stop:
        size, kind = struct.unpack(">I4s", data[i : i + 8])
        head = 8
        if size == 1 and i + 16 <= stop:
            size, head = struct.unpack(">Q", data[i + 8 : i + 16])[0], 16
        size = stop - i if size == 0 else size
        if size < head:
            return
        yield kind.decode("latin-1"), i + head, min(i + size, stop)
        i += size


def child(data: bytes, start: int, end: int, name: str) -> tuple[int, int] | None:
    for kind, s, e in boxes(data, start, end):
        if kind == name:
            return s, e
    return None


def find_moov(r: Ranged) -> bytes | None:
    at = 0
    while True:
        head = r.read(at, 16)
        if len(head) < 8:
            return None
        size, kind = struct.unpack(">I4s", head[:8])
        hdr = 8
        if size == 1:
            size, hdr = struct.unpack(">Q", head[8:16])[0], 16
        size = r.size - at if size == 0 else size
        if kind == b"moov":
            return r.read(at + hdr, min(size - hdr, MAX_MOOV)) if size <= MAX_MOOV else None
        if size < hdr:
            return None
        at += size


def timing(data: bytes, s: int) -> tuple[int, int]:
    if data[s] == 1:
        return struct.unpack(">IQ", data[s + 20 : s + 32])
    return struct.unpack(">II", data[s + 12 : s + 20])


def video_track(moov: bytes) -> dict[str, float] | None:
    for kind, s, e in boxes(moov):
        mdia = child(moov, s, e, "mdia") if kind == "trak" else None
        hdlr = child(moov, *mdia, "hdlr") if mdia else None
        if not mdia or not hdlr or moov[hdlr[0] + 8 : hdlr[0] + 12] != b"vide":
            continue
        tkhd = child(moov, s, e, "tkhd")
        out: dict[str, float] = {}
        if tkhd:
            at = tkhd[0] + (88 if moov[tkhd[0]] == 1 else 76)
            w, h = struct.unpack(">II", moov[at : at + 8])
            out["width"], out["height"] = w >> 16, h >> 16
        mdhd = child(moov, *mdia, "mdhd")
        scale, duration = timing(moov, mdhd[0]) if mdhd else (0, 0)
        stts = find_path(moov, mdia, ["minf", "stbl", "stts"])
        if stts and scale and duration:
            n = struct.unpack(">I", moov[stts[0] + 4 : stts[0] + 8])[0]
            at = stts[0] + 8
            samples = sum(
                struct.unpack(">I", moov[at + 8 * k : at + 8 * k + 4])[0] for k in range(n)
            )
            out["frames_per_second"] = round(samples * scale / duration, 3)
        return out
    return None


def find_path(data: bytes, at: tuple[int, int], names: list[str]) -> tuple[int, int] | None:
    found: tuple[int, int] | None = at
    for name in names:
        found = child(data, *found, name) if found else None
    return found


def video_probe(r: Ranged) -> dict[str, Any]:
    moov = find_moov(r)
    if moov is None:
        return {}
    out: dict[str, Any] = {}
    mvhd = child(moov, 0, len(moov), "mvhd")
    if mvhd:
        scale, duration = timing(moov, mvhd[0])
        out["duration_seconds"] = round(duration / scale, 3) if scale else None
    out.update(video_track(moov) or {})
    return out


NEEDS = {
    kinds.IMAGE: ("width", "height"),
    kinds.VIDEO: ("duration_seconds", "frames_per_second", "width", "height"),
}
WORDS = {
    "width": "width",
    "height": "height",
    "duration_seconds": "length",
    "frames_per_second": "frame rate",
}


def tiff_size(r: Ranged, head: bytes) -> tuple[int, int] | None:
    order = "<" if head[:2] == b"II" else ">"
    at = struct.unpack(order + "I", head[4:8])[0]
    ifd = head[at:] if at + 2 <= len(head) else r.read(at, 4096)
    count = struct.unpack(order + "H", ifd[:2])[0]
    found = {}
    for k in range(count):
        tag, kind, _, value = struct.unpack(order + "HHI4s", ifd[2 + 12 * k : 14 + 12 * k])
        if tag in (256, 257):
            short = struct.unpack(order + "H", value[:2])[0]
            found[tag] = short if kind == 3 else struct.unpack(order + "I", value)[0]
    return (found[256], found[257]) if len(found) == 2 else None


def heif_size(head: bytes) -> tuple[int, int] | None:
    meta = child(head, 0, len(head), "meta")
    body = (meta[0] + 4, meta[1]) if meta else None
    ipco = find_path(head, body, ["iprp", "ipco"]) if body else None
    if not body or not ipco:
        return None
    props = dict(enumerate(boxes(head, *ipco), start=1))
    pitm = child(head, *body, "pitm")
    ipma = find_path(head, body, ["iprp", "ipma"])
    if pitm and ipma:
        wide = head[pitm[0]] > 0
        item = head[pitm[0] + 4 : pitm[0] + (8 if wide else 6)]
        chosen = item_properties(head, ipma[0], int.from_bytes(item))
    else:
        chosen = [n for n, (kind, _, _) in props.items() if kind == "ispe"][:1]
    return displayed_size(head, [props[n] for n in chosen if n in props])


def displayed_size(head: bytes, props: list[tuple[str, int, int]]) -> tuple[int, int] | None:
    size: tuple[int, int] | None = None
    for kind, s, _ in props:
        if kind == "ispe":
            size = struct.unpack(">II", head[s + 4 : s + 12])
        elif kind == "clap" and size:
            wn, wd, hn, hd = struct.unpack(">IIII", head[s : s + 16])
            size = (round(wn / wd), round(hn / hd)) if wd and hd else size
        elif kind == "irot" and size and head[s] & 1:
            size = (size[1], size[0])
    return size


def item_properties(head: bytes, at: int, item: int) -> list[int]:
    version, flags = head[at], head[at + 3]
    count, at = struct.unpack(">I", head[at + 4 : at + 8])[0], at + 8
    for _ in range(count):
        wide = 4 if version else 2
        got = struct.unpack(">I" if version else ">H", head[at : at + wide])[0]
        n, at = head[at + wide], at + wide + 1
        step = 2 if flags & 1 else 1
        raw = [int.from_bytes(head[at + k * step : at + (k + 1) * step]) for k in range(n)]
        at += n * step
        if got == item:
            return [v & (0x7FFF if step == 2 else 0x7F) for v in raw]
    return []


def avi_probe(head: bytes) -> dict[str, Any]:
    if head[12:16] != b"LIST" or head[20:28] != b"hdrlavih":
        return {}
    micro, frames = struct.unpack("<I12xI", head[32:52])
    w, h = struct.unpack("<II", head[64:72])
    if not micro:
        return {}
    fps = 1e6 / micro
    return {
        "duration_seconds": round(frames / fps, 3),
        "frames_per_second": round(fps, 3),
        "width": w,
        "height": h,
    }


def measure(r: Ranged, head: bytes, found: kinds.Sniff) -> dict[str, Any]:
    if found.kind == kinds.IMAGE:
        if found.format == "tiff":
            size = tiff_size(r, head)
        elif found.format in ("heif", "avif"):
            size = heif_size(head)
        else:
            size = image_size(head, found.format)
        if size is None and found.format == "jpeg" and r.size > len(head):
            size = jpeg_size(r.read(0, JPEG_HEAD))
        return dict(zip(("width", "height"), size, strict=True)) if size else {}
    if found.format in ("mp4", "mov"):
        return video_probe(r)
    if found.format == "avi":
        return avi_probe(head)
    return {}


def missing(found: kinds.Sniff, got: dict[str, Any]) -> str | None:
    lost = [WORDS[k] for k in NEEDS[found.kind] if not got.get(k) or got[k] <= 0]
    if not lost:
        return None
    return f"cannot read the {' and '.join(lost)} of this {found.format} {found.kind}"


def probe(s3: ObjectStore, uri: str) -> dict[str, Any]:
    r = Ranged(s3, uri)
    out: dict[str, Any] = {URI: uri, "reason": None}
    try:
        head = r.read(0, int(kinds.load_settings()["headBytes"]))
    except Exception as e:  # noqa: BLE001 - the reason goes on the load card
        return {**out, "reason": f"cannot read: {type(e).__name__}: {str(e)[:160]}"}
    found = kinds.sniff(head)
    if found is None:
        return {**out, "bytes": r.size, "reason": "not an image or video by its first bytes"}
    out.update(kind=found.kind, content_type=found.content_type, bytes=r.size)
    name = found.format.upper()
    try:
        out.update(measure(r, head, found))
    except (struct.error, IndexError, KeyError, ValueError):
        return {**out, "reason": f"the {name} header is cut short"}
    except Exception as e:  # noqa: BLE001 - a header that cannot be read is a skip, with the reason
        return {**out, "reason": f"cannot read the {name} header: {type(e).__name__}: {e}"[:300]}
    return {
        **out,
        "reason": missing(found, out) or too_many_pixels(found, out) or read_whole(r, found),
    }


def too_many_pixels(found: kinds.Sniff, got: dict[str, Any]) -> str | None:
    cap = int(kinds.load_settings()["wholeImagePixels"])
    if found.kind != kinds.IMAGE or got["width"] * got["height"] <= cap:
        return None
    return (
        f"it declares {got['width']} x {got['height']} pixels, over the {cap} pixel limit"
        " for decoding an image"
    )


def read_whole(r: Ranged, found: kinds.Sniff) -> str | None:
    try:
        return check_whole(r, found)
    except (struct.error, IndexError, KeyError, ValueError):
        return f"the file is not whole: its {found.format.upper()} structure is cut short"
    except zlib.error:
        return "the file is not whole: its image data does not decompress"
    except Exception as e:  # noqa: BLE001 - a body that cannot be read is a skip, with the reason
        return f"cannot read the whole file: {type(e).__name__}: {e}"[:300]


def box_list(data: bytes, start: int, end: int) -> list[tuple[str, int, int]]:
    return list(boxes(data, start, end))


def check_whole(r: Ranged, found: kinds.Sniff) -> str | None:
    if found.kind == kinds.IMAGE:
        cap = int(kinds.load_settings()["wholeImageBytes"])
        if r.size > cap:
            return f"it is {r.size} bytes, over the {cap} byte limit for reading an image whole"
        data = r.read(0, r.size)
        why = whole.IMAGES[found.format](data) or whole.decode_image(data, found.format)
    elif found.format in ("mp4", "mov"):
        why = whole.iso_video(r, find_moov(r) or b"", box_list) or whole.decode_video(r)
    else:
        why = whole.avi(r) or whole.decode_video(r)
    return None if why is None else f"the file is not whole: {why}"


def boto3_client() -> ObjectStore:
    import boto3  # noqa: PLC0415 - each executor makes its own client

    client: ObjectStore = boto3.client("s3")
    return client


def probe_partition(make: Callable[[], ObjectStore]) -> Callable[[Iterable[Any]], Iterator[Row]]:
    def run(uris: Iterable[Any]) -> Iterator[Row]:
        s3 = make()
        for uri in uris:
            got = probe(s3, uri)
            yield Row(**{f.name: cast(f, got.get(f.name)) for f in PROBE_SCHEMA.fields})

    return run


def cast(field: st.StructField, value: Any) -> Any:
    if value is None:
        return None
    if isinstance(field.dataType, st.IntegerType | st.LongType):
        return int(value)
    if isinstance(field.dataType, st.DoubleType):
        return float(value)
    return value


def read_bytes(s3: ObjectStore, uri: str) -> bytes:
    bucket, key = kinds.split_uri(uri)
    return bytes(s3.get_object(Bucket=bucket, Key=key)["Body"].read())


def parse_manifest(body: bytes, uri: str) -> list[dict[str, str | None]]:
    text = body.decode("utf-8-sig")
    if uri.endswith((".jsonl", ".json", ".ndjson")):
        rows = [json.loads(line) for line in text.splitlines() if line.strip()]
        return [{str(k): None if v is None else str(v) for k, v in r.items()} for r in rows]
    return [dict(r) for r in csv.DictReader(io.StringIO(text))]


def list_prefix(s3: ObjectStore, prefix: str) -> tuple[list[dict[str, Any]], str]:
    bucket, base = kinds.split_uri(prefix)
    found, digest = [], hashlib.sha256()
    try:
        for page in s3.get_paginator("list_objects_v2").paginate(Bucket=bucket, Prefix=base):
            found += [o for o in page.get("Contents", []) if not o["Key"].endswith("/")]
    except Exception as e:  # noqa: BLE001 - the S3 error is the refusal, in words
        raise LoadError(f"cannot list {prefix}: {type(e).__name__}: {e}") from e
    found.sort(key=lambda o: o["Key"])
    for o in found:
        digest.update(f"{o['Key']}\t{o['Size']}\t{o.get('ETag', '')}\n".encode())
    rows = [listed_row(o, base) for o in found]
    return rows, digest.hexdigest()


def listed_row(o: dict[str, Any], base: str) -> dict[str, Any]:
    key = o["Key"][len(base) :]
    row: dict[str, Any] = {KEY: key, "bytes": int(o["Size"]), "modified": o["LastModified"]}
    for i, part in enumerate(key.split("/")[:-1], start=1):
        row[f"folder_{i}"] = part
    return row


def listing_frame(spark: SparkSession, rows: list[dict[str, Any]]) -> DataFrame:
    depth = max((sum(1 for k in r if k.startswith("folder_")) for r in rows), default=0)
    folders = [f"folder_{i}" for i in range(1, depth + 1)]
    schema = st.StructType(
        [
            st.StructField(KEY, st.StringType(), False),
            st.StructField("bytes", st.LongType(), False),
            st.StructField("modified", st.TimestampType(), False),
            *[st.StructField(f, st.StringType(), True) for f in folders],
        ]
    )
    data = [
        (r[KEY], r["bytes"], r["modified"].astimezone(UTC).replace(tzinfo=None))
        + tuple(r.get(f) for f in folders)
        for r in rows
    ]
    return spark.createDataFrame(data, schema).drop("bytes")


def manifest_frame(spark: SparkSession, rows: list[dict[str, str | None]]) -> DataFrame:
    names = list(dict.fromkeys(n for r in rows for n in r))
    if KEY not in names or any(not r.get(KEY) for r in rows):
        raise LoadError(f"every manifest row needs a {KEY}")
    clash = sorted(set(names) & {URI, *PROBED})
    if clash:
        raise LoadError(f"manifest columns {', '.join(clash)} are columns the load writes")
    if (START in names) != (END in names):
        raise LoadError(f"a segment row needs both {START} and {END}")
    schema = st.StructType([st.StructField(n, st.StringType(), True) for n in names])
    df = spark.createDataFrame([tuple(r.get(n) for n in names) for r in rows], schema)
    types = infer_column_types(df.drop(KEY))
    df = apply_column_types(
        df, {**types, **({START: "double", END: "double"} if START in names else {})}
    )
    return df


def add_uri(df: DataFrame, prefix: str) -> DataFrame:
    key = sf.col(KEY)
    base = prefix if prefix.endswith("/") else prefix + "/"
    full = sf.when(key.startswith("s3://"), key).otherwise(sf.concat(sf.lit(base), key))
    return df.withColumn(URI, full)


def refuse_duplicates(df: DataFrame) -> None:
    keys = [KEY, *([START, END] if START in df.columns else [])]
    twice = df.groupBy(*keys).count().where("count > 1").limit(5).collect()
    if twice:
        named = "; ".join(" ".join(str(r[k]) for k in keys) for r in twice)
        raise LoadError(f"row keys appear twice: {named}")


def segment_reason(df: DataFrame) -> DataFrame:
    if START not in df.columns:
        return df
    start, end, kind = sf.col(START), sf.col(END), sf.col("kind")
    spanned = start.isNotNull() | end.isNotNull()
    reason = (
        sf.when(sf.col("reason").isNotNull(), sf.col("reason"))
        .when(spanned & (kind != kinds.VIDEO), sf.lit("a span on an object that is not a video"))
        .when(
            spanned & (start.isNull() | end.isNull() | (start < 0) | (start >= end)),
            sf.lit("a span must have 0 <= start < end"),
        )
        .when(
            spanned & (end > sf.col("duration_seconds") + 0.5),
            sf.lit("the span ends after the clip"),
        )
    )
    return df.withColumn("reason", reason)


def probe_all(spark: SparkSession, df: DataFrame, make: Callable[[], ObjectStore]) -> DataFrame:
    uris = df.select(URI).distinct().rdd.map(lambda r: r[0])
    parts = max(1, min(200, uris.count() // 50))
    probed = uris.repartition(parts).mapPartitions(probe_partition(make))
    return spark.createDataFrame(probed, PROBE_SCHEMA)


def check_readable(probes: DataFrame) -> None:
    if probes.where("reason IS NULL").limit(1).count():
        return
    first = probes.select("reason").limit(1).collect()
    reason = first[0]["reason"] if first else "no objects"
    raise LoadError(f"no object under the prefix could be opened: {reason}")


def set_props(spark: SparkSession, table: str, version: int, values: dict[str, str]) -> None:
    pairs = {f"{kinds.PROP}v{version}.{k}": v for k, v in values.items()}
    body = ", ".join(f"'{k}' = '{v}'" for k, v in sorted(pairs.items()))
    spark.sql(f"ALTER TABLE {table} SET TBLPROPERTIES ({body})")


def mark_table(spark: SparkSession, table: str, listed: bool) -> None:
    files = ",".join(("modified", *PROBED) if listed else PROBED)
    props = {kinds.URI_PROP: URI, kinds.TYPE_PROP: "content_type", kinds.FILE_PROP: files}
    body = ", ".join(f"'{k}' = '{v}'" for k, v in props.items())
    spark.sql(f"ALTER TABLE {table} SET TBLPROPERTIES ({body})")


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-objects")
    parser.add_argument("--dataset_id", type=check_dataset_id, required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--prefix", required=True)
    parser.add_argument("--manifest_uri")
    parser.add_argument("--summary_uri")
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    if not args.prefix.startswith("s3://"):
        raise LoadError("the prefix must be an s3:// URI")
    return args


def read_rows(
    spark: SparkSession, s3: ObjectStore, args: argparse.Namespace
) -> tuple[DataFrame, str]:
    if args.manifest_uri:
        body = read_bytes(s3, args.manifest_uri)
        rows = manifest_frame(spark, parse_manifest(body, args.manifest_uri))
        return rows, hashlib.sha256(body).hexdigest()
    listed, digest = list_prefix(s3, args.prefix)
    if not listed:
        raise LoadError(f"no objects under {args.prefix}")
    return listing_frame(spark, listed), digest


def load(
    spark: SparkSession,
    s3: ObjectStore,
    args: argparse.Namespace,
    make: Callable[[], ObjectStore] = boto3_client,
) -> dict[str, Any]:
    rows, digest = read_rows(spark, s3, args)
    rows = add_uri(rows, args.prefix)
    refuse_duplicates(rows)
    probes = probe_all(spark, rows, make).persist()
    check_readable(probes)
    joined = segment_reason(rows.join(probes, URI, "left"))
    skipped = joined.where("reason IS NOT NULL").select(KEY, "reason").orderBy(KEY).collect()
    kept = joined.where("reason IS NULL").drop("kind", "reason")
    table = f"{args.catalog}.{NAMESPACE}.ds_{args.dataset_id}"
    full = add_ingest_columns(kept, args.dataset_version, datetime.now(UTC).date())
    count = write_dataset(full, table, args.dataset_version)
    objects = kept.select(URI).distinct().count()
    mark_table(spark, table, not args.manifest_uri)
    set_props(
        spark,
        table,
        args.dataset_version,
        {"prefix": args.prefix, "count": str(objects), "manifest_sha256": digest},
    )
    probes.unpersist()
    return {
        "rowCount": count,
        "columnCount": len([c for c in kept.columns if not c.startswith("_")]),
        "objectCount": objects,
        "segmentRows": kept.where(sf.col(START).isNotNull()).count()
        if START in kept.columns
        else 0,
        "manifestSha256": digest,
        "manifest": bool(args.manifest_uri),
        "skipped": len(skipped),
        "skippedKeys": [{"key": r[KEY], "reason": r["reason"]} for r in skipped[:SKIPPED_SHOWN]],
    }


def main(argv: list[str], s3: ObjectStore) -> dict[str, Any]:
    args = parse_args(argv)
    spark = build_session("ceap-objects", Catalog(args.catalog, args.catalog_id, args.warehouse))
    summary = load(spark, s3, args)
    if args.summary_uri:
        bucket, key = kinds.split_uri(args.summary_uri)
        s3.put_object(
            Bucket=bucket,
            Key=key,
            Body=json.dumps(summary).encode(),
            ContentType="application/json",
        )
    return summary
