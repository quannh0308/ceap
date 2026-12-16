import argparse
import io
import json
import tarfile
import tempfile
from collections.abc import Mapping, Sequence
from dataclasses import dataclass
from datetime import UTC, date, datetime
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.features.job import FeatureProgram, join_as_of, render_features
from ceap_jobs.score import online
from ceap_jobs.session import Catalog, build_session

SCORE_SCHEMA = "subject string, score double, model_version int, scored_at timestamp, day date"
FEATURE_PREFIXES = ("avg_", "days_")


class ItemReader(Protocol):
    def get_item(self, **kwargs: Any) -> Any: ...


class ObjectReader(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...


class Scorer(Protocol):
    def predict(self, rows: Sequence[Mapping[str, Any]], columns: Sequence[str]) -> list[float]: ...


@dataclass(frozen=True)
class ChampionRef:
    model: str
    version: int
    artifact_uri: str


def list_score_columns(columns: Sequence[str]) -> list[str]:
    return [c for c in columns if c == "n_events" or c.startswith(FEATURE_PREFIXES)]


def read_subjects(spark: SparkSession, p: FeatureProgram, run_day: date) -> DataFrame:
    gaps = spark.table(p.table("gaps")).where(sf.col("program") == p.program)
    latest = gaps.where(sf.col("run_day") <= sf.lit(run_day)).agg(sf.max("run_day")).first()
    day = latest[0] if latest else None
    picked = gaps.where(sf.col("run_day") == sf.lit(day)).select("subject").distinct()
    start = sf.lit(run_day).cast("timestamp")
    return picked.select(
        sf.lit(None).cast("string").alias("action_id"),
        sf.lit(None).cast("string").alias("run_id"),
        sf.lit(None).cast("string").alias("gap_id"),
        "subject",
        start.alias("action_time"),
    )


@dataclass(frozen=True)
class ScoredGaps:
    frame: DataFrame
    rows: list[dict[str, Any]]
    columns: list[str]
    scores: list[float]


def score_gaps(
    spark: SparkSession,
    p: FeatureProgram,
    champion: ChampionRef,
    run_day: date,
    scorer: Scorer,
) -> ScoredGaps:
    events = render_features(spark, p, run_day)
    cutoff = sf.lit(run_day).cast("timestamp")
    features = join_as_of(
        read_subjects(spark, p, run_day), events.where(sf.col("event_time") < cutoff)
    )
    rows = [r.asDict() for r in features.collect()]
    columns = list_score_columns(features.columns)
    scores = scorer.predict(rows, columns)
    now = datetime.now(UTC).replace(tzinfo=None)
    out = [
        (r["subject"], s, champion.version, now, run_day) for r, s in zip(rows, scores, strict=True)
    ]
    return ScoredGaps(spark.createDataFrame(out, SCORE_SCHEMA), rows, columns, scores)


def publish_online(
    db: online.ItemWriter, table: str, program: str, scored: ScoredGaps, run_day: date
) -> dict[str, Any]:
    online.write_feature_rows(db, table, program, scored.rows, scored.columns)
    shadow = online.read_online_scores(db, table, program, run_day)
    subjects = [r["subject"] for r in scored.rows]
    agreement = online.measure_agreement(shadow, zip(subjects, scored.scores, strict=True))
    online.write_agreement(db, table, program, run_day, agreement)
    print(json.dumps({"program": program, "agreement": agreement}))
    return agreement


def read_champion(db: ItemReader, table: str, model: str) -> ChampionRef | None:
    def read(sk: str) -> Mapping[str, Any]:
        key = {"pk": {"S": f"MODEL#{model}"}, "sk": {"S": sk}}
        item: Mapping[str, Any] = (
            db.get_item(TableName=table, Key=key, ConsistentRead=True).get("Item") or {}
        )
        return item

    pointer = read("CHAMPION")
    if not pointer:
        return None
    version = int(pointer["version"]["N"])
    item = read(f"VERSION#{version:06d}")
    uri = item.get("artifactUri", {}).get("S")
    return ChampionRef(model, version, uri) if uri else None


class XGBoostScorer:
    def __init__(self, s3: ObjectReader, uri: str) -> None:
        bucket, _, key = uri.removeprefix("s3://").partition("/")
        self.archive = s3.get_object(Bucket=bucket, Key=key)["Body"].read()

    def predict(self, rows: Sequence[Mapping[str, Any]], columns: Sequence[str]) -> list[float]:
        import xgboost  # type: ignore[import-not-found]

        booster = xgboost.Booster()
        with (
            tempfile.TemporaryDirectory() as tmp,
            tarfile.open(fileobj=io.BytesIO(self.archive)) as tar,
        ):
            tar.extract("xgboost-model", tmp, filter="data")
            booster.load_model(f"{tmp}/xgboost-model")
        data = [[float(r.get(c) or 0.0) for c in columns] for r in rows]
        return [float(x) for x in booster.predict(xgboost.DMatrix(data))]


def report_skipped(program: str, model: str) -> None:
    metric = {
        "Namespace": "ceap",
        "Dimensions": [["Program"]],
        "Metrics": [{"Name": "ScoringSkipped"}],
    }
    doc = {
        "_aws": {"Timestamp": 0, "CloudWatchMetrics": [metric]},
        "Program": program,
        "ScoringSkipped": 1,
    }
    print(json.dumps({**doc, "model": model}))


def write_scores(scores: DataFrame, table: str) -> int:
    scores.writeTo(table).partitionedBy(sf.months("day")).createOrReplace()
    return scores.count()


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-score")
    parser.add_argument("--programs_json", required=True)
    parser.add_argument("--run_day", type=date.fromisoformat, default=datetime.now(UTC).date())
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--bus_name")
    parser.add_argument("--drift", action="store_true")
    args, _ = parser.parse_known_args(argv)
    return args


def watch_drift(
    spark: SparkSession, db: Any, args: argparse.Namespace, p: FeatureProgram, scored: ScoredGaps
) -> list[str]:
    train = spark.table(p.table(f"features_{p.program.replace('-', '_')}")).select(*scored.columns)
    train_cols = {c: [float(r[c] or 0.0) for r in train.collect()] for c in scored.columns}
    recent = {c: [float(r.get(c) or 0.0) for r in scored.rows] for c in scored.columns}
    psi = online.find_drift(train_cols, recent)
    drifted = online.write_drift(db, args.state_table, p.program, args.run_day, psi)
    online.write_health(
        db, args.state_table, getattr(args, "model", None) or p.program, args.run_day, psi
    )
    print(json.dumps({"program": p.program, "psi": psi}))
    if drifted and args.bus_name:
        event = online.build_drift_event(args.bus_name, p.program, args.run_day, drifted)
        args.events.put_events(Entries=[event])
    return drifted


def score_program(
    spark: SparkSession,
    db: Any,
    s3: ObjectReader,
    args: argparse.Namespace,
    spec: Mapping[str, Any],
) -> int:
    champion = read_champion(db, args.state_table, spec["model"])
    if champion is None:
        report_skipped(spec["program"], spec["model"])
        return 0
    p = FeatureProgram(spec["program"], spec["dataset"], spec["featuresSql"], catalog=args.catalog)
    args.model = spec["model"]
    scored = score_gaps(spark, p, champion, args.run_day, XGBoostScorer(s3, champion.artifact_uri))
    if spec.get("serving") == "online":
        publish_online(db, args.state_table, p.program, scored, args.run_day)
    if spec.get("serving") == "online" and (args.drift or args.run_day.weekday() == 0):
        watch_drift(spark, db, args, p, scored)
    return write_scores(scored.frame, p.table(f"scores_{p.program.replace('-', '_')}"))


def run(argv: list[str], db: Any, s3: ObjectReader, events: Any = None) -> int:
    args = parse_args(argv)
    args.events = events
    spark = build_session("ceap-score", Catalog(args.catalog, args.catalog_id, args.warehouse))
    return sum(score_program(spark, db, s3, args, spec) for spec in json.loads(args.programs_json))
