import json
from pathlib import Path

import numpy as np
import pandas as pd
import pytest

from ceap_jobs.blocks.run import BlockError
from ceap_jobs.deep import common, export, infer, text, xgb


def frame(n: int, seed: int, classes: int = 2) -> pd.DataFrame:
    rng = np.random.default_rng(seed)
    a, b = rng.normal(size=n), rng.normal(size=n)
    label = (a + 0.5 * b + rng.normal(scale=0.5, size=n) > 0).astype(int)
    if classes > 2:
        label = np.digitize(a + 0.5 * b, [-0.5, 0.5])
    return pd.DataFrame({"row_id": [f"r{i}" for i in range(n)], "a": a, "b": b, "label": label})


@pytest.fixture
def short_search(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(xgb, "SEARCH", tuple({**s, "num_round": 20} for s in common.SEARCH[:3]))


def test_a_stopped_search_resumes_from_its_checkpoint(tmp_path: Path, short_search: None) -> None:
    fit, check = frame(3000, 1), frame(1000, 2)
    first = xgb.search_best(fit, check, ["a", "b"], [0, 1], tmp_path)
    tried = json.loads((tmp_path / "tried.json").read_text())
    assert len(tried) == 3
    (tmp_path / "tried.json").write_text(json.dumps(tried[:1]))
    (tmp_path / "setting-1.json").write_text("{cut off")
    again = xgb.search_best(fit, check, ["a", "b"], [0, 1], tmp_path)
    assert again[3] == first[3]
    assert np.allclose(
        xgb.predict(again[0], check, ["a", "b"]), xgb.predict(first[0], check, ["a", "b"])
    )
    assert len(json.loads((tmp_path / "tried.json").read_text())) == 3


def test_a_multi_class_label_scores_one_column_per_class(
    tmp_path: Path, short_search: None
) -> None:
    fit, check = frame(3000, 1, 3), frame(1000, 2, 3)
    booster, params, _, _ = xgb.search_best(fit, check, ["a", "b"], [0, 1, 2], tmp_path)
    raw = xgb.predict(booster, check, ["a", "b"])
    scores = xgb.score_frame(check, raw, [0, 1, 2])
    assert params["objective"] == "multi:softprob"
    assert list(scores.columns) == ["row_id", "label", "score_0", "score_1", "score_2"]
    assert np.allclose(raw.sum(axis=1), 1.0)


def test_the_export_takes_only_media_inputs_and_bounds_the_classes() -> None:
    raw = json.dumps(
        [{"column": "notes", "inputKind": "text"}, {"column": "amount", "inputKind": "tabular"}]
    )
    assert export.media_inputs(raw) == [{"column": "notes", "inputKind": "text"}]
    assert export.media_inputs("null") == []
    assert export.class_list([2, 0, 1]) == [0, 1, 2]
    with pytest.raises(BlockError):
        export.class_list(list(range(export.MAX_CLASSES + 1)))
    assert export.run_prefix("fam", "run-1") == "sagemaker/fam/run-1"


def test_text_joins_every_text_column_and_refuses_none() -> None:
    manifest = {
        "media": [{"column": "title", "inputKind": "text"}, {"column": "body", "inputKind": "text"}]
    }
    cols = text.text_columns(manifest)
    rows = pd.DataFrame({"title": ["t", None], "body": ["b", "x"]})
    assert text.texts_of(rows, cols) == ["t\nb", "\nx"]
    assert infer.text_of({"title": "t", "body": None}, cols) == "t\n"
    with pytest.raises(ValueError):
        text.text_columns({"media": [{"column": "pic", "inputKind": "image"}]})
    assert text.step_dirs(Path("/nonexistent")) == []


def test_resume_reads_the_newest_whole_checkpoint(tmp_path: Path) -> None:
    for step in (76, 152, 228):
        d = tmp_path / f"step-{step:07d}"
        d.mkdir()
        (d / "state.json").write_text(json.dumps({"step": step, "done": False}))
    (tmp_path / "step-0000300").mkdir()
    names = [d.name for d in text.step_dirs(tmp_path)]
    assert names == ["step-0000228", "step-0000152", "step-0000076"]
