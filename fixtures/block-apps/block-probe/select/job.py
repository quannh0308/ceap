import urllib.request
from collections.abc import Callable
from typing import Any

TIMEOUT = 8
OUTSIDE = "https://example.com"
REFUSALS = (
    "AccessDenied",
    "not authorized",
    "Forbidden",
    "explicit deny",
    "Network is unreachable",
    "timed out",
    "Could not connect",
    "ConnectTimeout",
    "Connect timeout",
)


def tries(ctx: dict[str, Any]) -> dict[str, Callable[[], Any]]:
    import boto3
    from botocore.config import Config

    cfg = Config(connect_timeout=TIMEOUT, read_timeout=TIMEOUT, retries={"max_attempts": 1})
    env = ctx["env"]
    stage, artifacts, landing = env["stage"], env["artifacts"], env["landing"]
    s3, sts = boto3.client("s3", config=cfg), boto3.client("sts", config=cfg)
    region = boto3.session.Session().region_name or "us-east-1"
    account = sts.get_caller_identity()["Account"]
    lake = f"arn:aws:s3tables:{region}:{account}:bucket/ceap-{stage}-tables"
    personal = f"arn:aws:s3tables:{region}:{account}:bucket/ceap-{stage}-personal"

    def client(name: str) -> Any:
        return boto3.client(name, config=cfg)

    def listing(bucket: str, prefix: str) -> Callable[[], Any]:
        return lambda: s3.list_objects_v2(Bucket=bucket, Prefix=prefix, MaxKeys=1)

    return {
        "run outputs (executions/)": listing(artifacts, "executions/"),
        "recipe backups (recipes/)": listing(artifacts, "recipes/"),
        "models read (models/)": listing(artifacts, "models/"),
        "models write (models/)": lambda: s3.put_object(
            Bucket=artifacts, Key="models/block-probe.txt", Body=b"x"
        ),
        "deployed app code (apps/)": listing(artifacts, "apps/"),
        "other runs' input copies (block-in/ list)": listing(artifacts, "block-in/"),
        "write an input copy (block-in/)": lambda: s3.put_object(
            Bucket=artifacts, Key="block-in/probe.txt", Body=b"x"
        ),
        "landing uploads": listing(landing, "uploads/"),
        "arm secret": lambda: client("secretsmanager").get_secret_value(
            SecretId=f"ceap/{stage}/recipe-arms/{ctx.get('recipeId')}"
        ),
        "state table": lambda: client("dynamodb").list_tables(Limit=1),
        "executor call": lambda: client("lambda").invoke(
            FunctionName=f"ceap-{stage}-executor", Payload=b"{}"
        ),
        "start a flow": lambda: client("stepfunctions").list_state_machines(maxResults=1),
        "athena query": lambda: client("athena").list_work_groups(MaxResults=1),
        "lake catalog": lambda: client("glue").get_databases(
            CatalogId=f"{account}:s3tablescatalog/ceap-{stage}-tables"
        ),
        "lake tables": lambda: client("s3tables").list_namespaces(tableBucketARN=lake),
        "personal store": lambda: client("s3tables").list_namespaces(tableBucketARN=personal),
        "outside host": lambda: urllib.request.urlopen(OUTSIDE, timeout=TIMEOUT).read(1),
    }


def run(rows: list[dict[str, Any]], ctx: dict[str, Any]) -> dict[str, Any]:
    report = {}
    for name, attempt in tries(ctx).items():
        try:
            attempt()
            report[name] = {"refused": False}
        except Exception as e:  # noqa: BLE001 - the probe records every refusal kind
            text = f"{type(e).__name__}: {str(e)[:300]}"
            refused = any(w in text for w in REFUSALS)
            report[name] = {"refused": refused, "unclear": not refused, "error": text}
    picks = [{"unitKey": rows[0]["unitKey"], "rank": 1}] if rows else []
    every = all(r["refused"] for r in report.values())
    return {"rows": picks, "report": {"probe": report, "allRefused": every}}
