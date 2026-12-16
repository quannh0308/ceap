import argparse
import json
import time
from collections.abc import Callable, Sequence
from datetime import UTC, datetime, timedelta
from typing import Any

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.brain.bands import predict_by_band
from ceap_jobs.brain.examples import (
    LABEL_DEFINITIONS,
    NAMESPACE,
    OPEN_DAYS,
    build_base,
    build_examples,
    build_scoring,
    check_plan,
    rule_name,
)
from ceap_jobs.brain.goal import is_goal
from ceap_jobs.brain.job import Calibrated, load_booster, read_data_version, to_matrix
from ceap_jobs.monitor import concept, drift, health
from ceap_jobs.monitor.kinds import KINDS
from ceap_jobs.monitor.store import REF, ModelStore, read_prev
from ceap_jobs.remedy import gates, slices
from ceap_jobs.session import Catalog, build_session

DPU = 2
DPU_HOUR = 0.44
# shortcut: Glue bills its start-up, which the job cannot time (69 to 80 s on dev,
# 2026-12-16). Read DPUSeconds from the Glue API if this drifts.
STARTUP_SECONDS = 90
Predict = Callable[[list[dict[str, Any]]], list[float]]


def query_all(db: Any, table: str, pk: str) -> list[dict[str, Any]]:
    out = db.query(
        TableName=table,
        KeyConditionExpression="pk = :pk",
        ExpressionAttributeValues={":pk": {"S": pk}},
    )
    items: list[dict[str, Any]] = out.get("Items", [])
    return items


def pick_reference(
    db: Any, table: str, ref: str, data_version: int, replay: bool = False
) -> dict[str, Any] | None:
    items = query_all(db, table, f"MODEL#{ref}")
    refs = [json.loads(i["body"]["S"]) for i in items if i["sk"]["S"].startswith(REF)]
    refs = [r for r in refs if r.get("decider") != "proposal"]
    older = [r for r in refs if int(r["dataVersion"]) < data_version]
    if replay and any(r.get("replay") for r in older):
        older = [r for r in older if r.get("replay")]
    pointer = next((i for i in items if i["sk"]["S"] == "CHAMPION"), None)
    champion = int(pointer["version"]["N"]) if pointer else None
    mine = [r for r in older if int(r["version"]) == champion]
    if mine:
        found: dict[str, Any] = mine[0]
        return found
    return max(older, key=lambda r: int(r["version"])) if older else None


def read_trust(db: Any, table: str, ref: str, version: int) -> dict[str, Any]:
    key = {"pk": {"S": f"MODEL#{ref}"}, "sk": {"S": f"VERSION#{version:06d}"}}
    item = db.get_item(TableName=table, Key=key).get("Item") or {}
    trust: dict[str, Any] = json.loads(item.get("trust", {}).get("S", "{}"))
    return trust | {"status": item.get("status", {}).get("S", "")}


def model_predictor(
    ctx: dict[str, Any], ref: dict[str, Any], trust: dict[str, Any]
) -> Predict | None:
    store = ctx.get("store")
    if store is None or not ref.get("modelKey") or not trust.get("calibrator"):
        return None
    scorer = Calibrated(ctx["load"](store.get(ref["modelKey"])), trust["calibrator"])
    return lambda rows: list(scorer(to_matrix(rows))) if rows else []


def rule_predictor(ref: dict[str, Any], outcome: str) -> Predict:
    by_band = predict_by_band(ref["bands"])
    column = rule_name(outcome)
    key = column

    def predict(rows: list[dict[str, Any]]) -> list[float]:
        return by_band([float((r[key] if key in r else r.get("rule")) or 0.0) for r in rows])

    return predict


def decider_of(ctx: dict[str, Any], ref: dict[str, Any], outcome: str) -> tuple[str, Predict]:
    trust = read_trust(ctx["db"], ctx["table"], ref["ref"], int(ref["version"]))
    found = model_predictor(ctx, ref, trust) if ref.get("decider") == "model" else None
    if found is not None:
        return "model", found
    return "rule", rule_predictor(ref, outcome)


def choose_challenger(
    ctx: dict[str, Any], name: str, champion: int | None
) -> tuple[int, Predict] | None:
    db, table = ctx["db"], ctx["table"]
    prev = read_prev(db, table, name)
    versions = sorted(
        (int(i["sk"]["S"].removeprefix("VERSION#")), i.get("status", {}).get("S", ""))
        for i in query_all(db, table, f"MODEL#{name}")
        if i["sk"]["S"].startswith("VERSION#")
    )
    passed = [v for v, s in versions if s not in ("failed_checks", "no_labels") and v != champion]
    pick = prev if prev is not None and prev != champion else (passed[-1] if passed else None)
    if pick is None:
        return None
    ref = next(
        (
            json.loads(i["body"]["S"])
            for i in query_all(db, table, f"MODEL#{name}")
            if i["sk"]["S"] == f"{REF}{pick:06d}"
        ),
        None,
    )
    predict = model_predictor(ctx, ref or {}, read_trust(db, table, name, pick))
    return (pick, predict) if predict else None


def label_delay(
    outcome: str,
    examples: Sequence[dict[str, Any]],
    recent: Sequence[dict[str, Any]],
    now: datetime,
) -> dict[str, Any]:
    labelled = {str(r["entity_key"]) for r in examples}
    newest = max((r["label_time"] for r in examples), default=None)
    horizon = LABEL_DEFINITIONS.get(outcome, {}).get("horizonDays")
    waiting = sum(1 for r in recent if str(r["entity_key"]) not in labelled)
    late = bool(horizon and newest and (now - newest).days > int(horizon))
    return {
        "newestLabel": newest.strftime("%Y-%m-%dT%H:%M:%SZ") if newest else None,
        "waiting": waiting,
        "horizonDays": horizon,
        "late": late,
    }


def parse_time(value: str | None) -> datetime | None:
    return datetime.strptime(value, "%Y-%m-%dT%H:%M:%SZ") if value else None


def split_labels(
    examples: Sequence[dict[str, Any]], ref: dict[str, Any], predict: Predict
) -> dict[str, Any]:
    start, end = parse_time(ref.get("testFrom")), parse_time(ref.get("testEnd"))
    if end is None or start is None:
        return {"state": "not_measured", "reason": "the reference names no test set"}
    test = [r for r in examples if start <= r["label_time"] <= end]
    new = [r for r in examples if r["label_time"] > end]

    def part(rows: list[dict[str, Any]]) -> tuple[list[float], list[float], list[int]]:
        return (
            predict(rows),
            [float(r["rule"] or 0.0) for r in rows],
            [int(r["label"]) for r in rows],
        )

    return concept.judge_concept(part(test), part(new))


def pick_examples(
    examples: Sequence[dict[str, Any]], ref: dict[str, Any]
) -> tuple[str, list[dict[str, Any]]]:
    start, end = parse_time(ref.get("testFrom")), parse_time(ref.get("testEnd"))
    if end is None or start is None:
        return slices.TEST_SET, []
    new = [r for r in examples if r["label_time"] > end]
    if concept.enough([int(r["label"]) for r in new]):
        return slices.NEW_LABELS, new
    return slices.TEST_SET, [r for r in examples if start <= r["label_time"] <= end]


def run_ladder(
    ref: dict[str, Any], predict: Predict, examples: Sequence[dict[str, Any]], decider: str
) -> dict[str, Any]:
    start, end = parse_time(ref.get("testFrom")), parse_time(ref.get("testEnd"))
    if not examples or start is None or end is None:
        return {"state": "not_measured", "newLabels": 0}
    new = [r for r in examples if r["label_time"] > end]
    test = [r for r in examples if start <= r["label_time"] <= end]
    held = (predict(test) if test else [], [int(r["label"]) for r in test])
    return gates.check_ladder(new, predict(new) if new else [], held, decider)


def read_weights(db: Any, table: str, ref: str, version: int) -> dict[str, float]:
    key = {"pk": {"S": f"MODEL#{ref}"}, "sk": {"S": f"VERSION#{version:06d}"}}
    item = db.get_item(TableName=table, Key=key).get("Item") or {}
    drivers = json.loads(item.get("drivers", {}).get("S", "[]"))
    return {str(d["feature"]).removesuffix("_code"): float(d["weight"]) for d in drivers}


def empty_reason(outcome: str, examples: Sequence[dict[str, Any]], ref: dict[str, Any]) -> str:
    if is_goal(outcome):
        return (
            "A goal model's label joins several outcomes, "
            "and the monitor does not build goal examples yet."
        )
    if not examples:
        return "The monitor found no labels for this outcome."
    return (
        f"No labelled example falls in the test set of version {int(ref['version'])}, "
        "and no new labels arrived."
    )


def run_gaps(
    ctx: dict[str, Any],
    base: dict[str, Any],
    ref: dict[str, Any],
    scorer: tuple[str, Predict],
    examples: Sequence[dict[str, Any]],
    found: dict[str, Any],
) -> dict[str, Any]:
    decider, predict = scorer
    source, rows = pick_examples(examples, ref)
    raw = ctx.get("raw", {})
    rows = [r | raw.get(str(r["entity_key"]), {}) for r in rows]
    body = base | {"source": source, "modelVersion": int(ref["version"]), "decider": decider}
    body |= {"testFrom": ref.get("testFrom"), "testEnd": ref.get("testEnd")}
    if rows:
        body |= slices.analyse(rows, predict(rows), KINDS, ctx.get("slice_draws", slices.DRAWS))
    else:
        body |= {"examples": 0, "positives": 0, "slices": 0, "tooSmall": 0, "confirmed": []}
        body["reason"] = empty_reason(base["ref"].split("@")[0], examples, ref)
    weights = read_weights(ctx["db"], ctx["table"], ref["ref"], int(ref["version"]))
    body["features"] = slices.rank_drift_impact(found.get("features", []), weights)
    ctx["db"].put_item(
        TableName=ctx["table"], Item=slices.gaps_item(base["ref"], ctx["version"], body)
    )
    return body


def shadow_table(catalog: str, dataset: str, outcome: str) -> str:
    return f"{catalog}.{NAMESPACE}.shadow_{dataset}_{outcome.replace('-', '_')}"


def write_shadow(
    spark: SparkSession, table: str, rows: list[tuple[Any, ...]], version: int
) -> None:
    schema = (
        "entity_key string, data_version int, champion_version int, challenger_version int, "
        "champion_chance double, challenger_chance double, decider string, run_id string, "
        "scored_at timestamp"
    )
    frame = spark.createDataFrame(rows, schema)
    if not spark.catalog.tableExists(table):
        frame.limit(0).writeTo(table).using("iceberg").partitionedBy(
            sf.col("data_version")
        ).create()
    if "scored_at" not in spark.table(table).columns:
        spark.sql(f"ALTER TABLE {table} ADD COLUMNS (scored_at timestamp)")
    spark.sql(f"DELETE FROM {table} WHERE data_version = {int(version)}")
    frame.writeTo(table).append()


def read_points(
    spark: SparkSession, table: str, examples: Sequence[dict[str, Any]], version: int
) -> list[dict[str, Any]]:
    if not spark.catalog.tableExists(table):
        return []
    labels = {str(r["entity_key"]): (int(r["label"]), r["label_time"]) for r in examples}
    old = (
        spark.table(table)
        .where(sf.col("data_version") < version)
        .where("challenger_version IS NOT NULL")
    )
    rows = [
        r
        for r in (x.asDict() for x in old.collect())
        if arrived_after(labels.get(r["entity_key"]), r)
    ]
    points = []
    for v in sorted({r["data_version"] for r in rows}):
        part = [r for r in rows if r["data_version"] == v]
        y = [labels[str(r["entity_key"])][0] for r in part]
        if concept.enough(y) or (len(y) >= 50 and 0 < sum(y) < len(y)):
            got = concept.compare_shadow(
                [r["champion_chance"] for r in part], [r["challenger_chance"] for r in part], y
            )
            pair = {
                "championVersion": part[0]["champion_version"],
                "challengerVersion": part[0]["challenger_version"],
            }
            points.append({"dataVersion": v} | pair | got)
    return points


def arrived_after(label: tuple[int, Any] | None, row: dict[str, Any]) -> bool:
    scored = row.get("scored_at")
    return label is not None and scored is not None and label[1] > scored


def run_shadow(
    ctx: dict[str, Any],
    name: str,
    outcome: str,
    champion: tuple[str, int, list[float]],
    examples: Sequence[dict[str, Any]],
) -> dict[str, Any]:
    decider, version, chances = champion
    table = shadow_table(ctx["catalog"], ctx["dataset"], outcome)
    challenger = choose_challenger(ctx, name, version if decider == "model" else None)
    out: dict[str, Any] = {"table": table.split(".")[-1], "challenger": None}
    if challenger is not None:
        pick, predict = challenger
        theirs = predict(ctx["recent"])
        rows = [
            (
                str(r["entity_key"]),
                ctx["version"],
                version if decider == "model" else None,
                pick,
                float(a),
                float(b),
                decider,
                ctx["run_id"],
                ctx["now"],
            )
            for r, a, b in zip(ctx["recent"], chances, theirs, strict=True)
        ]
        write_shadow(ctx["spark"], table, rows, ctx["version"])
        out |= {"challenger": pick, "scored": len(rows)}
    out["points"] = read_points(ctx["spark"], table, examples, ctx["version"])
    return out


def monitor_model(ctx: dict[str, Any], model: dict[str, Any]) -> dict[str, Any] | None:
    outcome = model["name"]
    name = f"{outcome}@{ctx['dataset']}"
    ref = pick_reference(ctx["db"], ctx["table"], name, ctx["version"], bool(ctx["replay"]))
    base = {
        "ref": name,
        "dataVersion": ctx["version"],
        "versions": ctx["versions"],
        "replay": ctx["replay"],
    }
    base |= {"runId": ctx["run_id"], "at": ctx["stamp"]}
    if ref is None:
        body = base | {
            "state": health.NOT_MONITORED,
            "reason": "no reference from an older data version",
        }
        ctx["db"].put_item(
            TableName=ctx["table"], Item=health.health_item(name, ctx["version"], body)
        )
        return body
    decider, predict = decider_of(ctx, ref, outcome)
    chances = predict(ctx["recent"])
    sample = (
        ctx["store"].get_rows(ref["sampleKey"]) if ctx.get("store") and ref.get("sampleKey") else []
    )
    found = drift.compare(ref["distribution"], sample, ctx["recent"], chances, ctx["draws"])
    examples = [] if is_goal(outcome) else ctx["examples"](outcome)
    measured = (
        split_labels(examples, ref, predict)
        if examples
        else {"state": "not_measured", "reason": "no labels for this outcome"}
    )
    delay = label_delay(outcome, examples, ctx["recent"], ctx["now"])
    shadow = run_shadow(ctx, name, outcome, (decider, int(ref["version"]), chances), examples)
    flags = health.find_flags(found, measured)
    previous = health.read_previous(ctx["db"], ctx["table"], name, ctx["version"]) or {}
    state, reason = health.judge_health(
        found, flags, previous.get("flags", []), bool(ref.get("failedChecks")), delay["late"]
    )
    if flags:
        gaps = run_gaps(ctx, base, ref, (decider, predict), examples, found)
        base = base | {"gaps": {"confirmed": len(gaps["confirmed"]), "source": gaps["source"]}}
    body = base | {"state": state, "reason": reason, "flags": flags, "decider": decider}
    body |= {"modelVersion": int(ref["version"]), "referenceDataVersion": int(ref["dataVersion"])}
    body |= {"referenceReplay": ref.get("replay"), "referenceBuiltAt": ref.get("builtAt")}
    body["ladder"] = run_ladder(ref, predict, examples, decider)
    body |= {
        "drift": found,
        "concept": measured,
        "labels": delay,
        "shadow": shadow,
        "skew": ref["distribution"]["skew"],
    }
    ctx["db"].put_item(TableName=ctx["table"], Item=health.health_item(name, ctx["version"], body))
    raise_change(ctx, name, state, reason)
    send_checked(ctx, name)
    return body


def send_checked(ctx: dict[str, Any], name: str) -> None:
    if ctx.get("events") is None or not ctx.get("bus"):
        return
    detail = {"ref": name, "dataVersion": ctx["version"]}
    event = {"Source": "ceap", "DetailType": "ModelChecked", "EventBusName": ctx["bus"]}
    ctx["events"].put_events(Entries=[event | {"Detail": json.dumps(detail)}])


def raise_change(ctx: dict[str, Any], name: str, state: str, reason: str) -> None:
    old = health.settle_state(ctx["db"], ctx["table"], name, state, reason, ctx["version"])
    if old is not None and ctx.get("events") is not None and ctx.get("bus"):
        event = health.drift_event(ctx["bus"], name, old, state, reason, ctx["version"])
        ctx["events"].put_events(Entries=[event])


def record_cost(db: Any, table: str, dataset: str, seconds: float, now: datetime) -> float:
    cost = round((seconds + STARTUP_SECONDS) / 3600 * DPU * DPU_HOUR, 4)
    db.update_item(
        TableName=table,
        Key={"pk": {"S": f"MONITORCOST#{dataset}"}, "sk": {"S": f"M#{now:%Y-%m}"}},
        UpdateExpression="ADD cost :c, runs :one",
        ExpressionAttributeValues={":c": {"N": str(cost)}, ":one": {"N": "1"}},
    )
    return cost


def read_models(db: Any, table: str, dataset: str) -> list[dict[str, Any]]:
    got = db.get_item(TableName=table, Key={"pk": {"S": f"BRAIN#{dataset}"}, "sk": {"S": "LATEST"}})
    item = got.get("Item")
    models = json.loads(item["body"]["S"]).get("models", []) if item else []
    return [m for m in models if m.get("version") and m.get("state") != "no_labels"]


def recent_rows(scoring: DataFrame) -> list[dict[str, Any]]:
    now = scoring.agg(sf.max("ordered")).collect()[0][0]
    start = now - timedelta(days=OPEN_DAYS)
    return [r.asDict() for r in scoring.where(sf.col("ordered") >= sf.lit(start)).collect()]


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-monitor")
    parser.add_argument("--plan", type=lambda v: check_plan(json.loads(v)), required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--artifacts_bucket")
    parser.add_argument("--bus_name")
    parser.add_argument("--JOB_RUN_ID", default="local")
    args, _ = parser.parse_known_args(argv)
    return args


def run(
    argv: list[str],
    db: Any,
    spark: SparkSession | None = None,
    s3: Any = None,
    events: Any = None,
    draws: int = drift.NULL_DRAWS,
    load: Callable[[bytes], Any] = load_booster,
) -> dict[str, Any]:
    started = time.monotonic()
    args = parse_args(argv)
    plan = args.plan
    spark = spark or build_session(
        "ceap-monitor", Catalog(args.catalog, args.catalog_id, args.warehouse)
    )
    base, reviews = build_base(spark, args.catalog, plan)
    base = base.cache()
    scoring = build_scoring(base, reviews)
    recent = recent_rows(scoring)
    now = base.agg(sf.max("ordered")).collect()[0][0]
    ctx: dict[str, Any] = {
        "db": db,
        "table": args.state_table,
        "spark": spark,
        "catalog": args.catalog,
    }
    ctx |= {
        "dataset": plan["dataset"],
        "version": read_data_version(plan),
        "recent": recent,
        "now": now,
    }
    ctx |= {
        "versions": {
            t["dataset"]: int(t["version"])
            for t in (plan.get(p) for p in ("orders", "reviews", "people", "lines", "products"))
            if t
        }
    }
    ctx |= {
        "replay": (plan.get("replay") or {}).get("label"),
        "run_id": args.JOB_RUN_ID,
        "draws": draws,
    }
    ctx |= {
        "stamp": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "events": events,
        "bus": args.bus_name,
    }
    ctx["load"] = load
    ctx["raw"] = {
        str(r["entity_key"]): {"category": r["category"], "region": r["region"]}
        for r in scoring.select("entity_key", "category", "region").collect()
    }
    ctx["examples"] = lambda o: [r.asDict() for r in build_examples(base, reviews, o).collect()]
    if s3 is not None and args.artifacts_bucket:
        ctx["store"] = ModelStore(s3, args.artifacts_bucket)
    results = [
        b
        for m in read_models(db, args.state_table, plan["dataset"])
        if (b := monitor_model(ctx, m))
    ]
    cost = record_cost(
        db, args.state_table, plan["dataset"], time.monotonic() - started, datetime.now(UTC)
    )
    summary = {
        "dataset": plan["dataset"],
        "dataVersion": ctx["version"],
        "records": len(recent),
        "cost": cost,
    }
    summary["models"] = [
        {"ref": b["ref"], "state": b["state"], "reason": b["reason"]} for b in results
    ]
    print(json.dumps(summary))
    return summary
