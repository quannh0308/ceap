import csv
import hashlib
from datetime import datetime, timedelta
from pathlib import Path
from typing import Any

import pytest
from hypothesis import given, settings
from hypothesis import strategies as st

from ceap_jobs.outcomes.job import OutcomeError
from ceap_jobs.outcomes.replay import (
    ReplayModel,
    draw_answer,
    fit_replay_model,
    read_replay,
    score_auc,
    store_model,
)

FIXTURE = Path(__file__).parent.parent.parent.parent / "fixtures" / "olist_orders.csv"
START = datetime(2019, 1, 1, 9)
MODEL = ReplayModel(weight=-1.0, bias=0.0, mean=10.0, scale=5.0, auc=0.7)


def parse_time(value: str) -> datetime | None:
    return datetime.fromisoformat(value) if value else None


def read_fixture() -> list[dict[str, Any]]:
    with FIXTURE.open(encoding="utf-8", newline="") as handle:
        rows = list(csv.DictReader(handle))
    for row in rows:
        row["order_purchase_timestamp"] = parse_time(row["order_purchase_timestamp"])
        row["order_delivered_customer_date"] = parse_time(row["order_delivered_customer_date"])
        row["review_score"] = row["review_score"] or None
    return rows


def assign_arm(program: str, subject: str, share: float) -> str:
    digest = hashlib.sha256(f"holdout|{program}|{subject}".encode()).digest()
    bucket = int.from_bytes(digest[:8], "big") % 10_000
    return "holdout" if bucket < round(share * 10_000) else "treated"


def test_python_arm_matches_the_go_assign_arm() -> None:
    held = [f"s-{n}" for n in range(40) if assign_arm("review-request", f"s-{n}", 0.1) == "holdout"]
    assert held == ["s-2", "s-20", "s-25", "s-34"]


def test_replay_model_on_the_olist_fixture_beats_the_weak_bar() -> None:
    model = fit_replay_model(read_fixture())
    assert model.auc >= 0.55
    assert model.weight < 0


def test_score_auc_ranks_by_predicted_answers() -> None:
    def order(delay: float, reviewed: bool) -> dict[str, Any]:
        return {
            "order_purchase_timestamp": START,
            "order_delivered_customer_date": START + timedelta(days=delay),
            "review_score": "5" if reviewed else None,
        }

    assert score_auc(MODEL, [order(1, True), order(2, True), order(20, False)]) == 1.0
    assert score_auc(MODEL, [order(1, True)]) == 0.5


def test_fit_needs_orders_on_both_sides_of_the_split() -> None:
    with pytest.raises(OutcomeError, match="replay_model_weak"):
        fit_replay_model([])


def test_draw_answer_scales_the_holdout_and_stays_in_the_window() -> None:
    sure = ReplayModel(weight=0.0, bias=30.0, mean=0.0, scale=1.0)
    answer = draw_answer(sure, {"delay_days": 3}, "g-1", "treated", 0.1, START)
    assert answer is not None and START <= answer.captured_at < START + timedelta(days=14)
    assert draw_answer(sure, {"delay_days": 3}, "g-1", "holdout", 0.0, START) is None


@settings(max_examples=50, deadline=None)
@given(
    gap_id=st.text(min_size=1, max_size=20),
    delay=st.floats(0, 30),
    arm=st.sampled_from(["treated", "holdout"]),
)
def test_replay_is_deterministic(gap_id: str, delay: float, arm: str) -> None:
    first = draw_answer(MODEL, {"delay_days": delay}, gap_id, arm, 0.1, START)
    assert first == draw_answer(MODEL, {"delay_days": delay}, gap_id, arm, 0.1, START)


class FakeObjects:
    def __init__(self) -> None:
        self.puts: list[dict[str, Any]] = []

    def put_object(self, **kwargs: Any) -> Any:
        self.puts.append(kwargs)


def test_store_model_writes_the_auc_next_to_the_weights() -> None:
    s3 = FakeObjects()
    store_model(s3, "artifacts", "review-request", MODEL)
    assert s3.puts[0]["Key"] == "replay/review-request/model.json"
    assert b'"auc": 0.7' in s3.puts[0]["Body"]


class FakeConfig:
    def __init__(self, item: dict[str, Any]) -> None:
        self.item = item

    def get_item(self, **kwargs: Any) -> Any:
        return {"Item": self.item}

    def query(self, **kwargs: Any) -> Any:
        return {"Items": []}


def test_read_replay_returns_the_organic_factor_only_when_enabled() -> None:
    on = {"enabled": {"BOOL": True}, "organicFactor": {"N": "0.2"}}
    assert read_replay(FakeConfig({"replay": {"M": on}}), "state", "review-request") == 0.2
    assert read_replay(FakeConfig({"replay": {"M": {"enabled": {"BOOL": True}}}}), "s", "p") == 0.1
    assert read_replay(FakeConfig({}), "state", "review-request") is None
