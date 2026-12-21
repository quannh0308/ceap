import hashlib
import io
import json
import zipfile
from pathlib import Path
from typing import Any

from ceap_jobs.blocks.app import launch


class FakeS3:
    def __init__(self) -> None:
        self.objects: dict[str, bytes] = {}

    def get_object(self, **kw: Any) -> Any:
        return {"Body": io.BytesIO(self.objects[kw["Key"]])}

    def put_object(self, **kw: Any) -> Any:
        self.objects[kw["Key"]] = kw["Body"]


def bundle(code: str) -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr("app.yaml", "app: top-select\n")
        z.writestr("select/job.py", code)
    return buf.getvalue()


def rig(code: str, pin: str | None = None, seconds: str = "30") -> tuple[FakeS3, dict[str, Any]]:
    s3 = FakeS3()
    raw = bundle(code)
    sha = pin or hashlib.sha256(raw).hexdigest()
    s3.objects[f"block-apps/top-select/{sha}/bundle.zip"] = raw
    units = [{"unitKey": "h1", "score": 0.2}, {"unitKey": "h2", "score": 0.9}]
    s3.objects["block-in/r-1/select/in.json"] = json.dumps(
        {"purpose": "classify", "units": units}
    ).encode()
    args = {
        "app": "top-select",
        "sha256": sha,
        "entry": "select/job.py",
        "block": "select",
        "in_key": "block-in/r-1/select/in.json",
        "out_key": "block-out/r-1/select/out.json",
        "artifacts_bucket": "artifacts",
        "seconds": seconds,
    }
    return s3, args


def test_the_loader_runs_the_pinned_entry_and_writes_its_rows(tmp_path: Path) -> None:
    code = "def run(rows, ctx):\n    return sorted(rows, key=lambda r: -r['score'])[:1]\n"
    s3, args = rig(code)
    out = launch(s3, args, tmp_path)
    written = json.loads(s3.objects["block-out/r-1/select/out.json"])
    assert out["rows"] == [{"unitKey": "h2", "score": 0.9}] == written["rows"]


def test_a_bundle_that_does_not_match_its_pin_never_runs(tmp_path: Path) -> None:
    code = "def run(rows, ctx):\n    raise SystemExit('ran')\n"
    s3, args = rig(code, pin="0" * 64)
    out = launch(s3, args, tmp_path)
    assert "does not match its pin" in out["error"]


def test_an_app_past_twice_its_estimate_is_stopped(tmp_path: Path) -> None:
    code = "import time\ndef run(rows, ctx):\n    time.sleep(5)\n    return rows\n"
    s3, args = rig(code, seconds="1")
    out = launch(s3, args, tmp_path)
    assert "stopped at twice its estimate" in out["error"]


def test_an_app_failure_becomes_the_reason(tmp_path: Path) -> None:
    s3, args = rig("def run(rows, ctx):\n    raise ValueError('bad input')\n")
    assert "ValueError: bad input" in launch(s3, args, tmp_path)["error"]


def test_an_app_cannot_swallow_its_stop(tmp_path: Path) -> None:
    code = (
        "import time\n"
        "def run(rows, ctx):\n"
        "    try:\n"
        "        time.sleep(5)\n"
        "    except Exception:\n"
        "        return rows\n"
        "    return rows\n"
    )
    s3, args = rig(code, seconds="1")
    out = launch(s3, args, tmp_path)
    assert "stopped at twice its estimate" in out["error"]
