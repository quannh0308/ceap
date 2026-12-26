"""No error or service reply text ever reaches a block's owner words, whatever path it takes.

Every fake a driver installs is a failure point: the test fails each one in turn, as an error
that carries a marker and as a reply whose every text field is the marker, runs the block
through run_block, and checks the envelope's words and sentence never hold the marker while
the job's log does. A new fake in a driver joins the test by itself, and so does a new block
handler, which the generic sweep runs with every client poisoned."""

import argparse
import contextlib
import io
import json
from collections.abc import Callable
from typing import Any

import pytest

from ceap_jobs.blocks import app_features, run
from ceap_jobs.serve import batch

MARKER = "Quokka leak marker zv connect refused by wombat"


class Reply(dict[str, Any]):
    """A service reply whose every field is the marker."""

    def __missing__(self, key: str) -> str:
        return MARKER

    def get(self, key: str, default: Any = None) -> Any:
        return MARKER


class Poison:
    """A client whose every call raises the marker, or returns a reply made of the marker."""

    def __init__(self, reply: bool) -> None:
        self.reply = reply

    def __getattr__(self, name: str) -> Callable[..., Any]:
        def call(*_: Any, **__: Any) -> Any:
            if self.reply:
                return Reply()
            raise RuntimeError(MARKER)

        return call


class Quiet:
    """A client whose every call succeeds with nothing."""

    def __getattr__(self, name: str) -> Callable[..., Any]:
        return lambda *_, **__: None


class S3:
    def __init__(self) -> None:
        self.objects: dict[str, bytes] = {}

    def put_object(self, **kw: Any) -> None:
        self.objects[kw["Key"]] = kw["Body"]

    def get_object(self, **kw: Any) -> dict[str, Any]:
        return {"Body": io.BytesIO(self.objects.get(kw["Key"], b"{}"))}


class Frame:
    columns = ["entity_key", "review_comment_message"]

    def dropDuplicates(self, _: Any) -> "Frame":  # noqa: N802 - the Spark name
        return self

    def count(self) -> int:
        return 3

    def select(self, *_: Any) -> "Frame":
        return self

    def collect(self) -> list[dict[str, str]]:
        return [{"entity_key": "k1", "review_comment_message": "x"}]


def context(block: str) -> run.Context:
    flow = {
        "recipeId": "leak",
        "flow": "train",
        "recipeVersion": 1,
        "modelVersion": 0,
        "runId": "r-leak",
    }
    args = argparse.Namespace(
        output_key=f"executions/r-leak/{block}/output.json", block_app_job="ceap-dev-block-app"
    )
    return run.Context(flow, block, {}, "bkt", S3(), None, args)


def objects(ctx: run.Context) -> dict[str, bytes]:
    s3 = ctx.s3
    assert isinstance(s3, S3)
    return s3.objects


def app_fakes() -> dict[str, Callable[..., Any]]:
    return {
        "write_copy": lambda *a, **k: ([], {}),
        "glue_client": lambda: None,
        "run_app_job": lambda *a, **k: {"JobRunState": "SUCCEEDED"},
        "boto3.client": lambda *a, **k: Quiet(),
    }


def app_block(ctx: run.Context) -> run.Result:
    app_features.add_app_columns(
        ctx, Frame(), {"app": "leak-app", "sha256": "a" * 64, "entry": "m:f"}
    )
    return run.Result("Added the app's columns.", {})


def serve_fakes() -> dict[str, Callable[..., Any]]:
    return {
        "network_rows": lambda *a, **k: (Frame(), ["review_comment_message"]),
        "create_network_model": lambda *a, **k: None,
        "run_transform": lambda *a, **k: {"TransformJobStatus": "Completed"},
        "boto3.client": lambda *a, **k: Quiet(),
    }


def serve_block(ctx: run.Context) -> run.Result:
    req = {"modelVersion": 1, "family": "leak", "stage": "dev", "recipeId": "leak"}
    return batch.serve_network(ctx, req, {})


# Each driver runs one block on fakes; its fakes are its failure points.
DRIVERS = {
    "app_features": (app_features, app_fakes, app_block),
    "serve": (batch, serve_fakes, serve_block),
}


def points() -> list[tuple[str, str, bool]]:
    return [
        (d, fake, reply)
        for d, (_, fakes, _) in DRIVERS.items()
        for fake in fakes()
        for reply in (False, True)
    ]


def owner_text(ctx: run.Context) -> str:
    env = json.loads(objects(ctx)[ctx.args.output_key])
    return json.dumps([(env.get("error") or {}).get("words"), env.get("sentence"), env.get("data")])


def run_once(
    ctx: run.Context, handler: Callable[[run.Context], run.Result]
) -> tuple[str, str, str]:
    """The block's owner words, the job's log and the envelope's cause after one run."""
    out = io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.suppress(Exception):
        run.run_block(ctx, {ctx.block: handler})
    env = json.loads(objects(ctx)[ctx.args.output_key])
    return owner_text(ctx), out.getvalue(), str((env.get("error") or {}).get("cause", ""))


@pytest.mark.parametrize(("driver", "fake", "reply"), points())
def test_no_fake_reply_or_error_reaches_owner_words(
    driver: str, fake: str, reply: bool, monkeypatch: pytest.MonkeyPatch
) -> None:
    module, fakes, block = DRIVERS[driver]
    client = Poison(reply) if fake == "boto3.client" else Quiet()
    monkeypatch.setattr("boto3.client", lambda *a, **k: client)
    for name, value in fakes().items():
        if name != "boto3.client":
            poisoned = getattr(Poison(reply), name) if name == fake else value
            monkeypatch.setattr(module, name, poisoned)
    words, log, cause = run_once(context("data"), block)
    assert MARKER not in words, (
        f"{driver} {fake} (reply {reply}) put the marker in owner words: {words}"
    )
    if MARKER in cause:
        lines = [line for line in log.splitlines() if MARKER in line]
        assert len(lines) == 1, (
            f"{driver} {fake} (reply {reply}): {len(lines)} log lines hold the marker"
        )


def all_handlers() -> dict[str, run.Handler]:
    out = dict(run.handlers())
    for entry in run.ENTRIES:
        for block, h in run.entry_handlers(entry).items():
            out[f"{entry}:{block}"] = h
    return out


@pytest.mark.parametrize("name", sorted(all_handlers()))
@pytest.mark.parametrize("reply", [False, True])
def test_every_handler_with_every_client_poisoned_keeps_owner_words_clean(
    name: str, reply: bool, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr("boto3.client", lambda *a, **k: Poison(reply))
    ctx = context(name.split(":")[-1])
    objects(ctx)["executions/x/main.json"] = json.dumps({"error": MARKER}).encode()
    words, _, _ = run_once(ctx, all_handlers()[name])
    assert MARKER not in words, f"{name} (reply {reply}) put the marker in owner words: {words}"


def test_the_python_sentence_catalogue_is_current() -> None:
    import pathlib
    import subprocess
    import sys

    script = pathlib.Path(__file__).resolve().parents[3] / "scripts/sentence_catalogue.py"
    done = subprocess.run([sys.executable, str(script), "--check"], capture_output=True, text=True)
    assert done.returncode == 0, done.stdout
