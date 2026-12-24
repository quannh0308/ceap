"""Phase 0 of spec 51: drives P0.1-P0.5 on a dev account with boto3 and writes measured JSON.

Usage: python proofs/phase0/run.py <step> [--run <id>]
Steps: export, p01, p02, p03, p04, p05, cleanup.
Settings are frozen in this file before any proof data is loaded.
"""

import argparse
import json
import sys
import time
from pathlib import Path
from typing import Any

import boto3

STAGE, REGION = "dev", "us-east-1"
STACK = f"ceap-{STAGE}-sm-phase0"
CATALOG, WORKGROUP = "s3tablescatalog/ceap-dev-tables", "ceap-dev"
OUT = Path(__file__).resolve().parent / "out"
IMAGES = json.loads(
    (Path(__file__).resolve().parents[2] / "jobs/src/ceap_jobs/deep/images.json").read_text()
)
TAB = {
    "family": "olist_orders",
    "recipe": "review-writer-olist-orders",
    "version": "3",
    "table": "ds_olist_orders__feat_review_writer_olist_orders",
    "rule": "rule_given",
}
TEXT = {
    "family": "nhtsa_complaints",
    "url": "https://static.nhtsa.gov/odi/ffdd/cmpl/COMPLAINTS_RECEIVED_2020-2024.zip",
    "base": "distilbert/distilroberta-base",
    "revision": "fb53ab8802853c8e4fbdbcd0529f21fc6f459b2b",
    "transformers": "4.46.3",
    "categories": ["make", "component", "state", "kind"],
    "lr": "5e-5",
    "batch": "32",
    "seed": "7",
}
UNPACK = "cd /tmp && python3 -m zipfile -e /opt/ml/input/data/code/*.zip c && cd c && "
CPU_SERVING = {"SAGEMAKER_TS_RESPONSE_TIMEOUT": "1800", "SAGEMAKER_MODEL_SERVER_WORKERS": "1"}
PIP = "pip install -q transformers==4.46.3 huggingface_hub==0.26.5 && "

SESSION = boto3.Session(region_name=REGION)
sm: Any = None
s3: Any = None
BUCKET = ""


def connect(profile: str | None) -> None:
    global SESSION, sm, s3, BUCKET
    SESSION = boto3.Session(profile_name=profile, region_name=REGION)
    account = SESSION.client("sts").get_caller_identity()["Account"]
    sm, s3 = SESSION.client("sagemaker"), SESSION.client("s3")
    BUCKET = f"ceap-{STAGE}-artifacts-{account}"


def save(name: str, body: Any) -> None:
    OUT.mkdir(exist_ok=True)
    (OUT / f"{name}.json").write_text(json.dumps(body, indent=2, default=str))


def load(name: str) -> Any:
    return json.loads((OUT / f"{name}.json").read_text())


def stack_outputs() -> dict[str, str]:
    cfn = SESSION.client("cloudformation")
    got = cfn.describe_stacks(StackName=STACK)["Stacks"][0]["Outputs"]
    return {o["OutputKey"]: o["OutputValue"] for o in got}


def role_of(family: str) -> str:
    key = "Role" + family.replace("_", "")
    return next(v for k, v in stack_outputs().items() if k.startswith(key))


def code_channel() -> dict[str, Any]:
    uri = stack_outputs()["CodeUri"]
    return channel("code", uri)


def channel(name: str, uri: str) -> dict[str, Any]:
    source = {"S3DataType": "S3Prefix", "S3Uri": uri, "S3DataDistributionType": "FullyReplicated"}
    return {"ChannelName": name, "DataSource": {"S3DataSource": source}}


def athena(sql: str) -> str:
    client = SESSION.client("athena")
    qid = client.start_query_execution(
        QueryString=sql,
        WorkGroup=WORKGROUP,
        QueryExecutionContext={"Catalog": CATALOG, "Database": "ceap"},
    )["QueryExecutionId"]
    while True:
        status = client.get_query_execution(QueryExecutionId=qid)["QueryExecution"]["Status"]
        if status["State"] in ("SUCCEEDED", "FAILED", "CANCELLED"):
            if status["State"] != "SUCCEEDED":
                raise RuntimeError(status.get("StateChangeReason"))
            return qid
        time.sleep(3)


def export(run: str) -> None:
    glue = load("glue-result")
    cuts, names = glue["cuts"], glue["features"]
    window = (
        f"case when label_time < {cuts[0]!r} then 'train' "
        f"when label_time < {cuts[1]!r} then 'calibration' else 'test' end"
    )
    cols = ", ".join(["entity_key", "label_time", "label", TAB["rule"], *names])
    target = f"s3://{BUCKET}/sagemaker/{TAB['family']}/{run}/target/"
    started = time.time()
    qid = athena(
        f"UNLOAD (SELECT {cols}, {window} AS window FROM {TAB['table']} WHERE in_population) "
        f"TO '{target}' WITH (format = 'PARQUET', partitioned_by = ARRAY['window'])"
    )
    save(f"{run}-export", {"queryId": qid, "target": target, "seconds": time.time() - started})


def training_job(name: str, spec: dict[str, Any]) -> dict[str, Any]:
    family, run = spec["family"], spec["run"]
    prefix = f"s3://{BUCKET}/sagemaker/{family}/{run}"
    request: dict[str, Any] = {
        "TrainingJobName": name,
        "AlgorithmSpecification": {
            "TrainingImage": spec["image"],
            "TrainingInputMode": "File",
            "ContainerEntrypoint": ["bash", "-c"],
            "ContainerArguments": [spec["command"]],
        },
        "RoleArn": role_of(family),
        "InputDataConfig": [code_channel(), *spec.get("channels", [])],
        "OutputDataConfig": {"S3OutputPath": f"{prefix}/output/"},
        "ResourceConfig": {
            "InstanceType": spec["instance"],
            "InstanceCount": 1,
            "VolumeSizeInGB": 50,
        },
        "StoppingCondition": {
            "MaxRuntimeInSeconds": spec["max_seconds"],
            "MaxWaitTimeInSeconds": spec["max_seconds"] * 2,
        },
        "EnableManagedSpotTraining": True,
        "CheckpointConfig": {"S3Uri": f"{prefix}/checkpoints/"},
        "HyperParameters": spec["hp"] | {"bucket": BUCKET, "out": f"sagemaker/{family}/{run}"},
        "Tags": [
            {"Key": "ceap:phase0", "Value": "true"},
            {"Key": "ceap:stage", "Value": STAGE},
            {"Key": "ceap:family", "Value": family},
            {"Key": "ceap:run", "Value": run},
        ],
    }
    started = time.time()
    sm.create_training_job(**request)
    return wait_training(name, started)


def wait_training(name: str, started: float) -> dict[str, Any]:
    while True:
        d = sm.describe_training_job(TrainingJobName=name)
        if d["TrainingJobStatus"] in ("Completed", "Failed", "Stopped"):
            break
        time.sleep(30)
    keep = (
        "TrainingJobStatus",
        "FailureReason",
        "TrainingTimeInSeconds",
        "BillableTimeInSeconds",
        "SecondaryStatusTransitions",
        "ModelArtifacts",
        "AlgorithmSpecification",
        "ResourceConfig",
        "EnableManagedSpotTraining",
    )
    out = {k: d.get(k) for k in keep} | {"wallSeconds": time.time() - started, "name": name}
    out["interruptions"] = sum(
        1 for t in d.get("SecondaryStatusTransitions", []) if t["Status"] == "Interrupted"
    )
    return out


def read_json(key: str) -> Any:
    return json.loads(s3.get_object(Bucket=BUCKET, Key=key)["Body"].read())


def p01(run: str) -> None:
    glue = load("glue-result")
    base = f"s3://{BUCKET}/sagemaker/{TAB['family']}/{run}/target"
    spec = {
        "family": TAB["family"],
        "run": run,
        "image": IMAGES["sagemaker-xgboost"],
        "command": UNPACK + "python3 -m ceap_jobs.deep.xgb",
        "channels": [channel(w, f"{base}/window={w}/") for w in ("train", "calibration", "test")],
        "instance": "ml.m5.xlarge",
        "max_seconds": 3600,
        "hp": {"features": json.dumps(glue["features"]), "rule": TAB["rule"]},
    }
    job = training_job(f"ceap-dev-p0-xgb-{run}", spec)
    metrics = (
        read_json(f"sagemaker/{TAB['family']}/{run}/metrics.json")
        if job["TrainingJobStatus"] == "Completed"
        else {}
    )
    save(f"{run}-p01", {"job": job, "metrics": metrics})


def p02(run: str) -> None:
    family = TEXT["family"]
    hp = {k: v for k, v in TEXT.items() if k not in ("family", "categories")}
    spec = {
        "family": family,
        "run": run,
        "image": IMAGES["pytorch-training-gpu"],
        "command": UNPACK + PIP + "python3 -m ceap_jobs.deep.text",
        "instance": "ml.g5.xlarge",
        "max_seconds": 3 * 3600,
        "hp": hp
        | {"categories": json.dumps(TEXT["categories"]), "cache": f"sagemaker/{family}/cache"},
    }
    job = training_job(f"ceap-dev-p0-text-{run}", spec)
    metrics = (
        read_json(f"sagemaker/{family}/{run}/metrics.json")
        if job["TrainingJobStatus"] == "Completed"
        else {}
    )
    save(f"{run}-p02", {"job": job, "metrics": metrics})


def create_model(name: str, image: str, text_run: str, env: dict[str, str] | None = None) -> None:
    job = load(f"{text_run}-p02")["job"]
    sm.create_model(
        ModelName=name,
        ExecutionRoleArn=role_of(TEXT["family"]),
        PrimaryContainer={
            "Image": image,
            "ModelDataUrl": job["ModelArtifacts"]["S3ModelArtifacts"],
            "Environment": {
                "SAGEMAKER_PROGRAM": "inference.py",
                "SAGEMAKER_SUBMIT_DIRECTORY": "/opt/ml/model/code",
                "SAGEMAKER_MODEL_SERVER_TIMEOUT": "600",
            }
            | (env or {}),
        },
        Tags=[{"Key": "ceap:phase0", "Value": "true"}],
    )


def read_lines(key: str) -> list[dict[str, Any]]:
    body = s3.get_object(Bucket=BUCKET, Key=key)["Body"].read().decode()
    return [json.loads(line) for line in body.splitlines() if line.strip()]


def compare(got: list[dict[str, Any]], expected: list[dict[str, Any]]) -> dict[str, Any]:
    want = {e["row_id"]: e for e in expected}
    gaps = [abs(g["score"] - want[g["row_id"]]["score"]) for g in got if g["row_id"] in want]
    return {
        "expected": len(want),
        "returned": len(got),
        "matched": len(gaps),
        "worstScoreGap": max(gaps) if gaps else None,
        "within1e3": sum(1 for g in gaps if g <= 1e-3),
    }


def p03(run: str, text_run: str) -> None:
    family, name = TEXT["family"], f"ceap-dev-p0-cpu-{run}"
    prefix = f"sagemaker/{family}/{text_run}"
    create_model(name, IMAGES["pytorch-inference-cpu"], text_run, CPU_SERVING)
    started = time.time()
    sm.create_transform_job(
        TransformJobName=name,
        ModelName=name,
        MaxConcurrentTransforms=1,
        MaxPayloadInMB=1,
        BatchStrategy="MultiRecord",
        ModelClientConfig={"InvocationsTimeoutInSeconds": 1800, "InvocationsMaxRetries": 1},
        TransformInput={
            "DataSource": {
                "S3DataSource": {
                    "S3DataType": "S3Prefix",
                    "S3Uri": f"s3://{BUCKET}/{prefix}/transform/in/",
                }
            },
            "ContentType": "application/jsonlines",
            "SplitType": "Line",
        },
        TransformOutput={
            "S3OutputPath": f"s3://{BUCKET}/{prefix}/transform/out/",
            "Accept": "application/jsonlines",
            "AssembleWith": "Line",
        },
        TransformResources={"InstanceType": "ml.m5.xlarge", "InstanceCount": 1},
        Tags=[{"Key": "ceap:phase0", "Value": "true"}],
    )
    while True:
        d = sm.describe_transform_job(TransformJobName=name)
        if d["TransformJobStatus"] in ("Completed", "Failed", "Stopped"):
            break
        time.sleep(30)
    wall = time.time() - started
    result: dict[str, Any] = {
        "job": {
            k: d.get(k)
            for k in (
                "TransformJobStatus",
                "FailureReason",
                "TransformStartTime",
                "TransformEndTime",
                "CreationTime",
                "TransformResources",
            )
        },
        "wallSeconds": wall,
    }
    if d["TransformJobStatus"] == "Completed":
        got = read_lines(f"{prefix}/transform/out/rows.jsonl.out")
        result["parity"] = compare(got, read_lines(f"{prefix}/transform/expected.jsonl"))
    sm.delete_model(ModelName=name)
    save(f"{run}-p03", result)


def p04(run: str, text_run: str) -> None:
    family, name = TEXT["family"], f"ceap-dev-p0-gpu-{run}"
    prefix = f"sagemaker/{family}/{text_run}"
    create_model(name, IMAGES["pytorch-inference-gpu"], text_run)
    sm.create_endpoint_config(
        EndpointConfigName=name,
        ProductionVariants=[
            {
                "VariantName": "main",
                "ModelName": name,
                "InstanceType": "ml.g5.xlarge",
                "InitialInstanceCount": 1,
                "ContainerStartupHealthCheckTimeoutInSeconds": 900,
            }
        ],
        Tags=[{"Key": "ceap:phase0", "Value": "true"}],
    )
    started = time.time()
    sm.create_endpoint(
        EndpointName=name, EndpointConfigName=name, Tags=[{"Key": "ceap:phase0", "Value": "true"}]
    )
    result: dict[str, Any] = {}
    try:
        sm.get_waiter("endpoint_in_service").wait(
            EndpointName=name, WaiterConfig={"Delay": 30, "MaxAttempts": 60}
        )
        result["inServiceSeconds"] = time.time() - started
        result |= call_endpoint(name, read_lines(f"{prefix}/endpoint/rows.jsonl"))
    except Exception as e:
        result["error"] = str(e)
    finally:
        result["endpointSeconds"] = time.time() - started
        sm.delete_endpoint(EndpointName=name)
        sm.get_waiter("endpoint_deleted").wait(EndpointName=name)
        sm.delete_endpoint_config(EndpointConfigName=name)
        sm.delete_model(ModelName=name)
        result["deleted"] = prove_gone(name)
        save(f"{run}-p04", result)


def call_endpoint(name: str, rows: list[dict[str, Any]]) -> dict[str, Any]:
    runtime = SESSION.client("sagemaker-runtime")
    times, got = [], []
    for r in rows:
        body = json.dumps({"row_id": r["row_id"], "text": r["text"]})
        t = time.perf_counter()
        resp = runtime.invoke_endpoint(
            EndpointName=name,
            ContentType="application/json",
            Accept="application/jsonlines",
            Body=body,
        )
        times.append(time.perf_counter() - t)
        got.extend(json.loads(x) for x in resp["Body"].read().decode().splitlines() if x.strip())
    ordered = sorted(times)
    return {
        "calls": len(times),
        "firstCallSeconds": times[0],
        "p50": ordered[len(ordered) // 2],
        "p99": ordered[min(len(ordered) - 1, int(len(ordered) * 0.99))],
        "max": ordered[-1],
        "parity": compare(got, rows),
    }


def prove_gone(name: str) -> dict[str, str]:
    out = {}
    for kind, call in (
        ("endpoint", lambda: sm.describe_endpoint(EndpointName=name)),
        ("endpointConfig", lambda: sm.describe_endpoint_config(EndpointConfigName=name)),
        ("model", lambda: sm.describe_model(ModelName=name)),
    ):
        try:
            call()
            out[kind] = "still exists"
        except sm.exceptions.ClientError as e:
            out[kind] = e.response["Error"]["Message"]
    return out


def p05(run: str, text_run: str, tab_run: str) -> None:
    iam = SESSION.client("iam")
    role = role_of(TEXT["family"])
    other = f"sagemaker/{TAB['family']}/{tab_run}/metrics.json"
    own = f"sagemaker/{TEXT['family']}/cache/complaints.zip"
    sim = [
        r
        for key in (other, own)
        for r in iam.simulate_principal_policy(
            PolicySourceArn=role,
            ActionNames=["s3:GetObject", "s3:PutObject"],
            ResourceArns=[f"arn:aws:s3:::{BUCKET}/{key}"],
        )["EvaluationResults"]
    ]
    spec = {
        "family": TEXT["family"],
        "run": run,
        "image": IMAGES["sagemaker-xgboost"],
        "command": UNPACK + "python3 -m ceap_jobs.deep.probe",
        "instance": "ml.m5.large",
        "max_seconds": 900,
        "hp": {
            "own": own,
            "other": other,
            "otherPrefix": f"sagemaker/{TAB['family']}/",
        },
    }
    job = training_job(f"ceap-dev-p0-probe-{run}", spec)
    live = (
        read_json(f"sagemaker/{TEXT['family']}/{run}/probe.json")
        if job["TrainingJobStatus"] == "Completed"
        else {}
    )
    save(
        f"{run}-p05",
        {
            "simulation": [
                {
                    "action": r["EvalActionName"],
                    "resource": r["EvalResourceName"],
                    "decision": r["EvalDecision"],
                }
                for r in sim
            ],
            "live": live,
            "job": job,
        },
    )


def delete_prefix(bucket: str, prefix: str) -> int:
    count = 0
    for page in s3.get_paginator("list_objects_v2").paginate(Bucket=bucket, Prefix=prefix):
        keys = [{"Key": o["Key"]} for o in page.get("Contents", [])]
        if keys:
            s3.delete_objects(Bucket=bucket, Delete={"Objects": keys, "Quiet": True})
            count += len(keys)
    return count


def delete_streams() -> int:
    logs, count = SESSION.client("logs"), 0
    for group in ("TrainingJobs", "TransformJobs"):
        name = f"/aws/sagemaker/{group}"
        pages = logs.get_paginator("describe_log_streams").paginate(
            logGroupName=name, logStreamNamePrefix="ceap-dev-p0"
        )
        for page in pages:
            for stream in page["logStreams"]:
                logs.delete_log_stream(logGroupName=name, logStreamName=stream["logStreamName"])
                count += 1
    endpoints = logs.describe_log_groups(logGroupNamePrefix="/aws/sagemaker/Endpoints/ceap-dev-p0")
    for g in endpoints["logGroups"]:
        logs.delete_log_group(logGroupName=g["logGroupName"])
        count += 1
    return count


def cleanup() -> None:
    removed = {f: delete_prefix(BUCKET, f"sagemaker/{f}/") for f in (TAB["family"], TEXT["family"])}
    streams = delete_streams()
    after = {
        "endpoints": sm.list_endpoints(NameContains="ceap-dev-p0")["Endpoints"],
        "endpointConfigs": sm.list_endpoint_configs(NameContains="ceap-dev-p0")["EndpointConfigs"],
        "models": sm.list_models(NameContains="ceap-dev-p0")["Models"],
        "runningTraining": sm.list_training_jobs(
            NameContains="ceap-dev-p0", StatusEquals="InProgress"
        )["TrainingJobSummaries"],
        "runningTransform": sm.list_transform_jobs(
            NameContains="ceap-dev-p0", StatusEquals="InProgress"
        )["TransformJobSummaries"],
        "objectsLeft": {
            f: s3.list_objects_v2(Bucket=BUCKET, Prefix=f"sagemaker/{f}/").get("KeyCount", 0)
            for f in (TAB["family"], TEXT["family"])
        },
    }
    save("cleanup", {"objectsDeleted": removed, "logStreamsDeleted": streams, "after": after})


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("step")
    parser.add_argument("--run", default="p0")
    parser.add_argument("--text-run", default="p0-2")
    parser.add_argument("--tab-run", default="p0-1")
    parser.add_argument("--profile")
    a = parser.parse_args()
    connect(a.profile)
    steps = {
        "export": lambda: export(a.run),
        "p01": lambda: p01(a.run),
        "p02": lambda: p02(a.run),
        "p03": lambda: p03(a.run, a.text_run),
        "p04": lambda: p04(a.run, a.text_run),
        "p05": lambda: p05(a.run, a.text_run, a.tab_run),
        "cleanup": cleanup,
    }
    steps[a.step]()


if __name__ == "__main__":
    sys.exit(main())
