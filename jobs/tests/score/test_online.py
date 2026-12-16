from datetime import date
from typing import Any

from hypothesis import given
from hypothesis import strategies as st

from ceap_jobs.score import online

COLS = ["avg_a", "avg_b", "n_events"]


class FakeDb:
    def __init__(self, unprocessed: int = 0, pages: list[dict[str, Any]] | None = None) -> None:
        self.writes: list[dict[str, Any]] = []
        self.puts: list[dict[str, Any]] = []
        self.unprocessed = unprocessed
        self.pages = pages or []

    def batch_write_item(self, **kwargs: Any) -> Any:
        self.writes.append(kwargs["RequestItems"])
        if self.unprocessed:
            self.unprocessed -= 1
            return {"UnprocessedItems": kwargs["RequestItems"]}
        return {}

    def put_item(self, **kwargs: Any) -> Any:
        self.puts.append(kwargs)

    def query(self, **kwargs: Any) -> Any:
        return self.pages.pop(0)


def batch_vector(row: dict[str, Any]) -> list[float]:
    return [float(row.get(c) or 0.0) for c in COLS]


@given(
    st.dictionaries(
        st.sampled_from(COLS), st.one_of(st.none(), st.floats(-1e6, 1e6, allow_nan=False))
    )
)
def test_stored_online_vector_equals_the_batch_vector(row: dict[str, Any]) -> None:
    item = online.feature_item("p", "s", online.build_vector(row, COLS))
    stored = {k: float(v["N"]) for k, v in item["features"]["M"].items()}
    assert [stored[c] for c in COLS] == batch_vector(row)


def test_write_feature_rows_chunks_and_retries() -> None:
    db = FakeDb(unprocessed=1)
    rows = [{"subject": f"s{i}", "avg_a": i} for i in range(30)]
    assert online.write_feature_rows(db, "t", "p", rows, ["avg_a"]) == 30
    assert [len(w["t"]) for w in db.writes] == [25, 25, 5]
    assert db.writes[0]["t"][0]["PutRequest"]["Item"]["pk"] == {"S": "FEATURES#p"}


def test_read_online_scores_pages() -> None:
    item = {"subject": {"S": "s1"}, "score": {"N": "0.5"}}
    db = FakeDb(pages=[{"Items": [item], "LastEvaluatedKey": {"k": 1}}, {"Items": []}])
    assert online.read_online_scores(db, "t", "p", date(2026, 12, 13)) == {"s1": 0.5}


def test_measure_agreement_and_write() -> None:
    a = online.measure_agreement({"s1": 0.5, "s2": 0.2}, [("s1", 0.505), ("s2", 0.3), ("s3", 0.1)])
    assert a == {"pairs": 2, "agreed": 1, "share": 0.5, "leaveShadow": False}
    assert online.measure_agreement({}, [])["leaveShadow"] is False
    assert online.measure_agreement({"s1": 0.5}, [("s1", 0.5)])["leaveShadow"] is True
    db = FakeDb()
    online.write_agreement(db, "t", "p", date(2026, 12, 13), a)
    assert db.puts[0]["Item"]["sk"] == {"S": "DAY#2026-12-13"}


def test_psi_is_small_for_the_same_data_and_large_for_a_shift() -> None:
    base = [float(i % 50) for i in range(500)]
    shifted = [v + 40 for v in base]
    assert online.measure_psi(base, base) < 0.01
    assert online.measure_psi(base, shifted) > online.PSI_LIMIT
    assert online.measure_psi([], base) == 0.0
    assert online.find_drift({"avg_a": base}, {"avg_a": shifted})["avg_a"] > online.PSI_LIMIT


def test_write_drift_flags_features_above_the_limit() -> None:
    db = FakeDb()
    drifted = online.write_drift(db, "t", "p", date(2026, 12, 14), {"avg_a": 0.5, "avg_b": 0.01})
    assert drifted == ["avg_a"]
    assert db.puts[0]["Item"]["pk"] == {"S": "DRIFT#p"}
    event = online.build_drift_event("bus", "p", date(2026, 12, 14), drifted)
    assert event["DetailType"] == "ModelDrifted"
    assert "avg_a" in event["Detail"]


def test_the_weekly_psi_writes_the_shared_health_record() -> None:
    db = FakeDb()
    body = online.write_health(
        db, "t", "response-propensity", date(2026, 12, 14), {"a": 0.3, "b": 0.01}
    )
    assert body["state"] == "attention" and body["drift"]["features"][0]["feature"] == "a"
    item = db.puts[0]["Item"]
    assert item["pk"]["S"] == "HEALTH#response-propensity" and item["sk"]["S"] == "T#20261214"
    assert online.write_health(db, "t", "m", date(2026, 12, 14), {"a": 0.15})["state"] == "watch"
