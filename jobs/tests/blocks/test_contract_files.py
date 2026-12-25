import json
import os
import subprocess
import sys
import zipfile
from pathlib import Path

import pytest

from ceap_jobs.blocks import contract, run
from tests.blocks.test_run import FLOW, FakeS3, argv

KINDS_FIXTURE = contract.REPO_CONTRACTS.parent / "testdata/kinds/objects.json"

CARD = {
    "purpose": "classify",
    "inputKind": "mixed",
    "inputKinds": ["tabular", "text"],
    "learner": "finetune",
    "backend": "sagemaker",
    "verdict": {"state": "beats", "model": 0.9, "baseline": 0.7, "low": 0.1, "high": 0.2},
    "chart": {"kind": "confusion"},
    "split": {"kind": "hash", "seed": 7},
    "candidates": [
        {"id": "finetune-sagemaker", "learner": "finetune", "backend": "sagemaker", "status": "won"}
    ],
    "winner": "finetune-sagemaker",
    "gate": [{"check": "macro AUC gap lower bound", "number": 0.1, "bar": "> 0", "passed": True}],
    "cost": {"glueUsd": 0.02, "sagemakerUsd": 0.3, "bedrockUsd": 0.0},
}


def test_each_file_contract_validates_its_own_example() -> None:
    backend = {
        "rule": "candidates",
        "glueFit": True,
        "rows": 10,
        "bytes": 80,
        "candidates": [],
        "why": "pinned",
    }
    contract.validate_file("backend", backend)
    contract.validate_file("card", CARD)
    contract.validate_file("scores", {"row_id": "a", "raw_0": 0.1, "raw_1": 0.9})
    contract.validate_file("kinds", json.loads(Path(KINDS_FIXTURE).read_text()))
    assert contract.read_file("card", contract.write_file("card", CARD)) == CARD


def test_a_card_with_an_unknown_chart_kind_or_a_text_score_is_refused() -> None:
    with pytest.raises(contract.ContractError, match="chart.kind"):
        contract.validate_file("card", {**CARD, "chart": {"kind": "pie"}})
    with pytest.raises(contract.ContractError, match="raw_1"):
        contract.validate_file("scores", {"row_id": "a", "raw_1": "high"})
    with pytest.raises(contract.ContractError, match="not a file contract"):
        contract.load_file("train")


def test_a_row_id_depends_on_entity_time_and_span_only() -> None:
    a = contract.row_id("c1", "2026-01-01", "0-30")
    assert a == contract.row_id("c1", "2026-01-01", "0-30") and len(a) == 64
    assert a != contract.row_id("c1", "2026-01-01", "30-60") and a != contract.row_id(
        "c2", "2026-01-01", "0-30"
    )
    assert contract.row_id("c1", None) == contract.row_id("c1", "")


def test_the_judge_entry_writes_every_candidate_as_not_judged_with_why() -> None:
    s3 = FakeS3()
    fit = {"id": "xgboost-sagemaker", "learner": "xgboost", "backend": "sagemaker", "status": "fit"}
    failed = {"id": "finetune-sagemaker", "learner": "finetune", "backend": "sagemaker"}
    fits = [fit, failed | {"status": "failed", "reason": "quota 0"}]
    args = argv("train", {}) + [
        "--entry",
        "judge",
        "--candidates",
        json.dumps(fits),
        "--backend",
        json.dumps({"rule": "candidates"}),
    ]
    out = run.run_block(
        run.Context(FLOW, "train", {}, "b", s3, None, run.parse_args(args)),
        run.entry_handlers("judge"),
    )
    m = out["data"]["measured"]
    assert m["kind"] == "candidates" and m["winner"] == "" and out["data"]["model"] == []
    assert [c["status"] for c in m["candidates"]] == ["not_judged", "failed"]
    assert m["candidates"][0]["reason"].strip() and m["candidates"][1]["reason"] == "quota 0"
    contract.validate("train", out)
    contract.validate_file("candidates", m["candidates"])


def test_an_unknown_entry_is_refused() -> None:
    with pytest.raises(run.BlockError, match="no entry"):
        run.entry_handlers("nothing")


def test_the_export_entry_runs_the_train_block_through_the_window_export() -> None:
    from ceap_jobs.deep.export import run_export

    assert run.entry_handlers("export") == {"train": run_export}


def test_the_jobs_library_zip_alone_carries_the_file_contracts(tmp_path: Path) -> None:
    src = Path(__file__).resolve().parents[2] / "src"
    lib = tmp_path / "library.zip"
    with zipfile.ZipFile(lib, "w") as z:
        for top, _, names in os.walk(src, followlinks=True):
            for n in names:
                f = Path(top) / n
                if "__pycache__" not in f.parts:
                    z.write(f, f.relative_to(src).as_posix())
    code = "from ceap_jobs.blocks import contract as c; c.load_file('card'); print(c.CONTRACTS)"
    out = subprocess.run(
        [sys.executable, "-c", code],
        cwd=tmp_path,
        env={"PYTHONPATH": str(lib)},
        capture_output=True,
        text=True,
        check=True,
    )
    assert "library.zip" in out.stdout
