"""Today's train block learns a committed fixture; its outputs must equal the committed ones."""

import hashlib
import json
import os
from pathlib import Path
from typing import Any

from pyspark.sql import SparkSession

from ceap_jobs.blocks import run, train
from tests.blocks.test_run import FakeS3

HERE = Path(__file__).resolve().parent
FIXTURE = HERE / "fixture.csv"
EXPECTED = HERE / "expected.json"
SCHEMA = (
    "entity_key string, label_time double, label int, in_population boolean, k_region string, "
    "r_amount double, r_age double, t_hour double"
)
FLOW = {
    "recipeId": "golden",
    "recipeVersion": 1,
    "modelVersion": 0,
    "runId": "golden-run",
    "flow": "train",
}
SPEC = {"categories": ["region"], "leakage": []}
TIMED = ("seconds",)


def without_times(value: Any) -> Any:
    if isinstance(value, dict):
        return {k: without_times(v) for k, v in value.items() if k not in TIMED}
    if isinstance(value, list):
        return [without_times(v) for v in value]
    return value


def digest(body: bytes) -> str:
    return hashlib.sha256(body).hexdigest()


def run_golden(spark: SparkSession) -> dict[str, Any]:
    spark.read.csv(str(FIXTURE), header=True, schema=SCHEMA).createOrReplaceTempView(
        "golden_examples"
    )
    s3 = FakeS3()
    s3.objects["executions/golden-run/target/output.json"] = json.dumps(
        {"data": {"examples": {"table": "golden_examples"}, "cuts": []}}
    ).encode()
    s3.objects["executions/golden-run/data/output.json"] = json.dumps(
        {"data": {"modelPath": "models/golden/1/"}}
    ).encode()
    carry = {
        "target": "executions/golden-run/target/output.json",
        "data": "executions/golden-run/data/output.json",
    }
    argv = [
        "--flow_input", json.dumps(FLOW), "--block", "train", "--carry", json.dumps(carry),
        "--output_key", "executions/golden-run/train/output.json",
        "--artifacts_bucket", "b", "--catalog", "local",
    ]  # fmt: skip
    ctx = run.Context(FLOW, "train", carry, "b", s3, None, run.parse_args(argv))
    ctx.spark = spark
    result = train.column_train(ctx, SPEC)
    trees = s3.objects["models/golden/1/trees.json"]
    learned = json.loads(s3.objects["models/golden/1/result.json"])
    return {
        "sentence": result.sentence,
        "counts": list(result.counts),
        "data": without_times(result.data),
        "treesSha256": digest(trees),
        "result": without_times(learned),
    }


def test_the_glue_train_path_gives_the_committed_outputs(spark: SparkSession) -> None:
    got = json.loads(json.dumps(run_golden(spark), sort_keys=True, default=float))
    if os.environ.get("CEAP_GOLDEN_WRITE") == "1":
        EXPECTED.write_text(json.dumps(got, sort_keys=True, indent=1) + "\n")
    want = json.loads(EXPECTED.read_text())
    assert got["treesSha256"] == want["treesSha256"], "the trees.json the Glue path writes changed"
    assert got == want
