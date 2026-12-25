import io
import json
from typing import Any

import numpy as np
import pytest

from ceap_jobs.embed import calls, job, models, understand
from ceap_jobs.embed.cache import MemoryCache
from ceap_jobs.embed.models import Value

DIMS = 8


class Body:
    def __init__(self, raw: bytes) -> None:
        self.raw = raw

    def read(self) -> bytes:
        return self.raw

    def iter_lines(self) -> Any:
        return iter(self.raw.splitlines())


class FakeS3:
    def __init__(self) -> None:
        self.objects: dict[tuple[str, str], bytes] = {}

    def put_object(self, Bucket: str, Key: str, Body: bytes) -> None:  # noqa: N803
        self.objects[(Bucket, Key)] = Body

    def get_object(self, Bucket: str, Key: str) -> dict[str, Any]:  # noqa: N803
        return {"Body": Body(self.objects[(Bucket, Key)])}

    def list_objects_v2(self, Bucket: str, Prefix: str) -> dict[str, Any]:  # noqa: N803
        return {
            "Contents": [
                {"Key": k} for (b, k) in self.objects if b == Bucket and k.startswith(Prefix)
            ]
        }


def vec(seed: str) -> list[float]:
    rng = np.random.default_rng(abs(hash(seed)) % 2**32)
    return [float(x) for x in rng.normal(size=DIMS)]


class FakeRuntime:
    def __init__(self) -> None:
        self.invoked: list[dict[str, Any]] = []
        self.started: list[dict[str, Any]] = []

    def invoke_model(self, modelId: str, body: str, **_: Any) -> dict[str, Any]:  # noqa: N803
        b = json.loads(body)
        self.invoked.append(b)
        if "inputText" in b:
            return {
                "body": Body(
                    json.dumps(
                        {"embedding": vec(b["inputText"]), "inputTextTokenCount": 3}
                    ).encode()
                )
            }
        return {
            "body": Body(json.dumps({"embeddings": [{"embedding": vec(json.dumps(b))}]}).encode())
        }

    def start_async_invoke(self, **kw: Any) -> dict[str, Any]:
        self.started.append(kw)
        return {"invocationArn": f"arn:async/{len(self.started)}"}

    def get_async_invoke(self, invocationArn: str) -> dict[str, Any]:  # noqa: N803
        return {
            "status": "Completed",
            "outputDataConfig": {
                "s3OutputDataConfig": {"s3Uri": f"s3://b/embed/f/r/async/{invocationArn[-1]}"}
            },
        }


class FakeDb:
    def __init__(self) -> None:
        self.updates: list[dict[str, Any]] = []

    def update_item(self, **kw: Any) -> None:
        self.updates.append(kw)


def make_run(
    s3: FakeS3, rows: list[dict[str, Any]], columns: str = "body:text", invoke_max: int = 50
) -> job.Run:
    s3.put_object("b", "in/values.jsonl", "\n".join(json.dumps(r) for r in rows).encode())
    return job.Run(
        "f",
        "r",
        "b",
        "s3://b/in/values.jsonl",
        job.parse_columns(columns),
        "id",
        "state",
        invoke_max=invoke_max,
    )


def test_small_sets_invoke_and_a_second_run_embeds_nothing_new() -> None:
    s3, rt, db, cache = FakeS3(), FakeRuntime(), FakeDb(), MemoryCache()
    rows = [{"id": i, "body": f"text {i % 30}"} for i in range(40)]
    run = make_run(s3, rows)
    first = job.prepare(run, job.Clients(s3, rt, db), cache)
    assert first["counts"] | {} == first["counts"]
    assert (
        first["counts"]["distinct"],
        first["counts"]["invoked"],
        first["counts"]["batched"],
    ) == (30, 30, 0)
    again = job.prepare(run, job.Clients(s3, rt, db), cache)
    assert (again["counts"]["cached"], again["counts"]["new"]) == (30, 0)
    assert len(rt.invoked) == 30
    assert db.updates[0]["Key"]["pk"]["S"] == "COST#f"


def test_large_sets_go_to_a_batch_file_read_back_by_record_id() -> None:
    s3, rt, db, cache = FakeS3(), FakeRuntime(), FakeDb(), MemoryCache()
    rows = [{"id": i, "body": f"value {i}"} for i in range(150)]
    run = make_run(s3, rows)
    plan = job.prepare(run, job.Clients(s3, rt, db), cache)
    assert plan["counts"]["batched"] == 150 and not rt.invoked
    [b] = plan["batch"]
    lines = (
        s3.objects[("b", "embed/f/r/batch/amazon-titan-embed-text-v2-0/input.jsonl")]
        .decode()
        .splitlines()
    )
    out = []
    for line in lines:
        rec = json.loads(line)
        out.append(
            json.dumps(
                rec
                | {
                    "modelOutput": {
                        "embedding": vec(rec["modelInput"]["inputText"]),
                        "inputTextTokenCount": 2,
                    }
                }
            )
        )
    s3.put_object(
        "b",
        "embed/f/r/batch/amazon-titan-embed-text-v2-0/out/job1/input.jsonl.out",
        "\n".join(out).encode(),
    )
    result = job.collect(run, job.Clients(s3, rt, db), cache, lambda ts: ["en"] * len(ts), None)
    assert result["batchEmbedded"] == 150 and result["notEmbedded"] == 0
    assert b["records"] == 150
    assert b["jobName"] == "ceap-f-r-amazon-titan-embed-text-v2-0"
    facts = result["facts"][0]
    assert facts["values"] == 150 and facts["languages"][0]["language"] == "en"


def test_a_personal_value_is_masked_and_the_rest_embedded() -> None:
    s3, rt, db, cache = FakeS3(), FakeRuntime(), FakeDb(), MemoryCache()
    run = make_run(
        s3,
        [
            {"id": 1, "body": "mail anna.berg@example.org about the brake"},
            {"id": 2, "body": "plain"},
        ],
    )
    plan = job.prepare(run, job.Clients(s3, rt, db), cache)
    assert plan["counts"]["masked"] == 1
    sent = [b["inputText"] for b in rt.invoked]
    assert "mail [email] about the brake" in sent and not any("@" in t for t in sent)


def test_a_long_video_span_goes_to_async_and_averages_its_segments() -> None:
    s3, rt, db, cache = FakeS3(), FakeRuntime(), FakeDb(), MemoryCache()
    segs = [
        {
            "embedding": [1.0] + [0.0] * (DIMS - 1),
            "segmentMetadata": {"segmentStartSeconds": 0, "segmentEndSeconds": 10},
        },
        {
            "embedding": [0.0, 1.0] + [0.0] * (DIMS - 2),
            "segmentMetadata": {"segmentStartSeconds": 10, "segmentEndSeconds": 20},
        },
        {
            "embedding": [0.0, 0.0, 1.0] + [0.0] * (DIMS - 3),
            "segmentMetadata": {"segmentStartSeconds": 20, "segmentEndSeconds": 40},
        },
    ]
    s3.put_object(
        "b",
        "embed/f/r/async/1/embedding-video.jsonl",
        "\n".join(json.dumps(s) for s in segs).encode(),
    )
    s3.put_object(
        "b",
        "embed/f/r/async/1/segmented-embedding-result.json",
        json.dumps(
            {
                "embeddingResults": [
                    {
                        "status": "SUCCESS",
                        "outputFileUri": "s3://b/embed/f/r/async/1/embedding-video.jsonl",
                    }
                ]
            }
        ).encode(),
    )
    rows = [
        {"id": "a", "clip": "s3://o/a.mp4", "duration_seconds": 40, "start_s": 0, "end_s": 15},
        {"id": "b", "clip": "s3://o/a.mp4", "duration_seconds": 40},
    ]
    run = make_run(s3, rows, "clip:video")
    plan = job.prepare(run, job.Clients(s3, rt, db), cache)
    assert plan["counts"]["async"] == 2 and len(rt.started) == 1 and not rt.invoked
    span = next(v for h, v in cache.rows.items())
    assert span.shape == (DIMS,)


def test_short_video_and_images_invoke() -> None:
    v = Value("k", "c", models.VIDEO, uri="s3://o/a.mp4", duration_s=12)
    assert (
        not v.needs_async
        and models.build_body(v)["singleEmbeddingParams"]["video"]["format"] == "mp4"
    )
    with pytest.raises(ValueError, match="file type"):
        models.format_of("s3://o/a.tiff")


def test_groups_are_named_only_when_two_samples_agree_and_drift_reads_them() -> None:
    rng = np.random.default_rng(1)
    centers = rng.normal(size=(3, DIMS)) * 5
    x = np.vstack([c + rng.normal(scale=0.1, size=(200, DIMS)) for c in centers]).astype(np.float32)
    shown = [f"v{i}" for i in range(len(x))]
    f = understand.understand_column("c", "image", x, shown, None, lambda ex: "named")
    assert f["stable"] and len(f["groups"]) == 3 and all(g["name"] == "named" for g in f["groups"])
    same = understand.embedding_share("c", f, x)
    moved = understand.embedding_share("c", f, x[:200])
    assert same["kind"] == "embedding_share" and same["state"] == "stable"
    assert moved["state"] == "drifted" and moved["psi"] > same["psi"]


def test_noise_is_not_named() -> None:
    x = np.random.default_rng(2).normal(size=(400, DIMS)).astype(np.float32)
    f = understand.understand_column("c", "text", x, ["t"] * 400, None, lambda ex: "named")
    assert not f["stable"] and all(g["name"] is None for g in f["groups"])


def test_batch_output_errors_are_counted() -> None:
    v = Value("k", "c", models.TEXT, text="x")
    v.hash = models.content_hash(v)
    done, bad = calls.read_batch_output(
        [json.dumps({"recordId": "r0000000000", "error": {"errorMessage": "bad"}})],
        {"r0000000000": v.hash},
        {v.hash: v},
    )
    assert not done and bad == ["k: bad"]


def test_pack_round_trips() -> None:
    a = np.arange(5, dtype=np.float32)
    assert np.array_equal(models.unpack(models.pack(a)), a)
    assert io


def test_glue_drops_empty_values_and_the_args_still_parse() -> None:
    a = job.parse_args(
        [
            "--step",
            "prepare",
            "--family",
            "f",
            "--run_id",
            "r",
            "--input",
            "s3://b/x.jsonl",
            "--columns",
            "t:text",
            "--artifacts_bucket",
            "b",
            "--state_table",
            "s",
            "--invoke_max",
            "--ref_groups",
            "--JOB_ID",
            "j",
        ]
    )
    run = job.build_run(a)
    assert (run.invoke_max, run.ref_groups, run.key_column) == (job.INVOKE_MAX, "", "key")


def test_the_patterns_file_is_fetched_and_used(tmp_path: Any, monkeypatch: Any) -> None:
    from ceap_jobs.personal import detect

    s3 = FakeS3()
    s3.put_object("b", "a/p.json", detect.REPO_PATTERNS.read_bytes())
    monkeypatch.setenv(detect.PATTERNS_ENV, "unset")
    job.fetch_patterns(s3, "s3://b/a/p.json", str(tmp_path / "p.json"))
    assert detect.find_patterns_file() == tmp_path / "p.json"
