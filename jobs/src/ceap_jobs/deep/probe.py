import json
from pathlib import Path
from typing import Any

INPUT = Path("/opt/ml/input")


def try_read(s3: Any, bucket: str, key: str) -> dict[str, Any]:
    try:
        s3.get_object(Bucket=bucket, Key=key)["Body"].read(1)
        return {"key": key, "read": True, "error": ""}
    except Exception as e:
        code = getattr(e, "response", {}).get("Error", {}).get("Code", type(e).__name__)
        return {"key": key, "read": False, "error": str(code)}


def try_list(s3: Any, bucket: str, prefix: str) -> dict[str, Any]:
    try:
        s3.list_objects_v2(Bucket=bucket, Prefix=prefix, MaxKeys=1)
        return {"prefix": prefix, "listed": True, "error": ""}
    except Exception as e:
        code = getattr(e, "response", {}).get("Error", {}).get("Code", type(e).__name__)
        return {"prefix": prefix, "listed": False, "error": str(code)}


def main() -> None:
    import boto3

    hp = json.loads((INPUT / "config" / "hyperparameters.json").read_text())
    s3, bucket = boto3.client("s3"), hp["bucket"]
    result = {
        "own": try_read(s3, bucket, hp["own"]),
        "other": try_read(s3, bucket, hp["other"]),
        "otherList": try_list(s3, bucket, hp["otherPrefix"]),
    }
    print(json.dumps(result), flush=True)
    s3.put_object(Bucket=bucket, Key=f"{hp['out']}/probe.json", Body=json.dumps(result).encode())


if __name__ == "__main__":
    main()
