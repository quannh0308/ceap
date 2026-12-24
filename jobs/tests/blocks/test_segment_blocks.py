import json

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks import run, train
from tests.blocks.test_run import FakeS3
from tests.find import fixtures

DATA = "executions/r1/data/output.json"


def context(
    spark: SparkSession, block: str, table: str, s3: FakeS3, segments: int = 0
) -> run.Context:
    compiled = {
        "purpose": "segment",
        "segment": {"table": table, "key": ["k"], "segments": segments},
    }
    data = {"compiled": compiled, "dataVersion": fixtures.VERSION, "modelPath": "models/seg/2/"}
    s3.objects[DATA] = json.dumps({"data": data}).encode()
    flow = {"recipeId": "seg", "recipeVersion": 1, "runId": "r1", "flow": "train"}
    argv = ["--flow_input", json.dumps(flow), "--block", block, "--carry", "{}"]
    argv += ["--output_key", "o", "--artifacts_bucket", "b", "--catalog", "local"]
    ctx = run.Context(flow, block, {"data": DATA}, "b", s3, None, run.parse_args(argv))
    ctx.spark = spark
    return ctx


def test_segments_train_saves_the_centres_and_measures_the_halves(spark: SparkSession) -> None:
    fixtures.load_table(spark, "local.ceap.ds_fxbseg__profiles", "profiles")
    target = train.run_target(context(spark, "target", "fxbseg", FakeS3()))
    assert target.data["valueStats"]["entities"] >= 30
    s3 = FakeS3()
    out = train.run_train(context(spark, "train", "fxbseg", s3))
    measured = out.data["measured"]
    assert measured["kind"] == "segment" and 0 <= measured["ari"] <= 1 and measured["segments"] >= 3
    model = json.loads(s3.objects["models/seg/2/segments.json"])
    assert len(model["centres"]) == measured["segments"] == len(model["sizes"])
    fixed = train.run_train(context(spark, "train", "fxbseg", FakeS3(), segments=3))
    assert fixed.data["measured"]["segments"] == 3


def test_no_profiles_refuses_the_target(spark: SparkSession) -> None:
    with pytest.raises(run.BlockError, match="no entity profiles"):
        train.run_target(context(spark, "target", "fxbnone", FakeS3()))


def test_a_classify_recipe_with_neither_label_shape_is_refused() -> None:
    s3 = FakeS3()
    s3.objects[DATA] = json.dumps(
        {"data": {"compiled": {"purpose": "classify", "plan": {}}}}
    ).encode()
    flow = {"recipeId": "x", "recipeVersion": 1, "runId": "r1", "flow": "train"}
    argv = ["--flow_input", json.dumps(flow), "--block", "train", "--carry", "{}"]
    argv += ["--output_key", "o", "--artifacts_bucket", "b"]
    ctx = run.Context(flow, "train", {"data": DATA}, "b", s3, None, run.parse_args(argv))
    with pytest.raises(run.BlockError, match="neither a column label nor an event label"):
        train.run_train(ctx)


def test_each_group_names_the_measures_it_sits_furthest_from_the_average_on() -> None:
    from ceap_jobs.blocks.segment import describe_groups

    model = {
        "measures": ["rides", "tips", "km"],
        "sizes": [30, 70],
        "centres": [[2.0, -0.1, -1.5], [-0.5, 0.2, 0.9]],
    }
    groups = describe_groups(model)
    assert groups[0] == {"rows": 30, "high": ["rides"], "low": ["km"]}
    assert groups[1] == {"rows": 70, "high": ["km"], "low": ["rides"]}
