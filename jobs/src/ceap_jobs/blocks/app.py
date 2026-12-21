"""Runs a code app that fills one recipe block, under the block role.

The loader is CEAP's: it downloads the bundle pinned by its SHA-256, refuses a bundle whose
bytes do not match the pin, reads the input copy CEAP wrote for this run, calls the app's
run(rows, ctx), and writes what came back to block-out/. The block role reads only block-apps/
and block-in/ and writes only block-out/, in a subnet with no internet, so the app can reach
nothing else. CEAP checks the output against the block's contract after the job ends; the
loader checks nothing the app says about itself.
"""

import hashlib
import io
import json
import signal
import time
import zipfile
from pathlib import Path
from types import FrameType, ModuleType
from typing import Any, Protocol

from ceap_jobs.slot.launcher import load_entry

APP_DIR = Path("/tmp/ceap-block-app")
BUNDLES = "block-apps"


class Objects(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...

    def put_object(self, **kwargs: Any) -> Any: ...


class OverTimeError(BaseException):
    """A BaseException, so an app's own except Exception cannot swallow the stop."""


def read_json(s3: Objects, bucket: str, key: str) -> Any:
    return json.loads(s3.get_object(Bucket=bucket, Key=key)["Body"].read())


def unpack_pinned(s3: Objects, bucket: str, app: str, sha256: str, into: Path) -> Path:
    raw = s3.get_object(Bucket=bucket, Key=f"{BUNDLES}/{app}/{sha256}/bundle.zip")["Body"].read()
    if hashlib.sha256(raw).hexdigest() != sha256:
        raise ValueError(f"the bundle of {app} does not match its pin {sha256[:12]}")
    into.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        for name in z.namelist():
            if not (into / name).resolve().is_relative_to(into.resolve()):
                raise ValueError(f"the bundle has a path outside its folder: {name}")
        z.extractall(into)
    return into


def call_app(module: ModuleType, rows: list[dict[str, Any]], ctx: dict[str, Any]) -> dict[str, Any]:
    result = module.run(rows, ctx)
    if isinstance(result, dict):
        return {"rows": result.get("rows"), "report": result.get("report") or {}}
    return {"rows": result, "report": {}}


def stop_at(seconds: int) -> None:
    def over(_sig: int, _frame: FrameType | None) -> None:
        raise OverTimeError(f"stopped at twice its estimate ({seconds} s)")

    signal.signal(signal.SIGALRM, over)
    signal.alarm(max(seconds, 1))


def launch(s3: Objects, args: dict[str, Any], folder: Path = APP_DIR) -> dict[str, Any]:
    bucket = args["artifacts_bucket"]
    started = time.time()
    try:
        stop_at(int(float(args.get("seconds") or 0)))
        copy = read_json(s3, bucket, args["in_key"])
        module = load_entry(
            unpack_pinned(s3, bucket, args["app"], args["sha256"], folder / args["app"]),
            args["entry"],
        )
        ctx = {
            "block": args["block"],
            "recipeId": copy.get("recipeId"),
            "purpose": copy.get("purpose"),
            "settings": copy.get("settings") or {},
            "env": {
                "stage": args.get("stage"),
                "artifacts": bucket,
                "landing": args.get("landing_bucket"),
            },
        }
        out = call_app(module, copy.get("units") or [], ctx)
    except (Exception, OverTimeError) as err:  # noqa: BLE001 - every failure becomes the block's reason
        out = {"error": f"{type(err).__name__}: {str(err)[:400]}"}
    finally:
        signal.alarm(0)
    out["seconds"] = round(time.time() - started, 1)
    body = json.dumps(out, default=str).encode()
    s3.put_object(Bucket=bucket, Key=args["out_key"], Body=body)
    return out


def parse_args(argv: list[str]) -> dict[str, Any]:
    import argparse

    parser = argparse.ArgumentParser(prog="ceap-block-app")
    for name in (
        "--app",
        "--sha256",
        "--entry",
        "--block",
        "--in_key",
        "--out_key",
        "--artifacts_bucket",
    ):
        parser.add_argument(name, required=True)
    for name in ("--seconds", "--stage", "--landing_bucket"):
        parser.add_argument(name, default="")
    args, _ = parser.parse_known_args(argv)
    return vars(args)


def main(argv: list[str], s3: Objects) -> dict[str, Any]:
    return launch(s3, parse_args(argv))
