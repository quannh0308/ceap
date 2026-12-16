import numpy as np

from ceap_jobs.monitor import concept, health
from tests.checks.test_job import FakeDb


def scored(n: int, seed: int, related: bool) -> tuple[list[float], list[float], list[int]]:
    rng = np.random.default_rng(seed)
    p = rng.uniform(0.05, 0.95, n)
    y = (rng.uniform(0, 1, n) < (p if related else 0.5)).astype(int)
    return p.tolist(), [0.0] * n, y.tolist()


def test_concept_drift_needs_the_upper_bound_below_zero() -> None:
    test = scored(3000, 1, True)
    assert concept.judge_concept(test, scored(3000, 2, True), 200)["state"] == "stable"
    worse = concept.judge_concept(test, scored(3000, 3, False), 200)
    assert worse["state"] == "drifted" and worse["aucGap"]["high"] < 0


def test_concept_drift_is_not_measured_after_a_relearn() -> None:
    got = concept.judge_concept(scored(3000, 1, True), ([], [], []), 200)
    assert got["state"] == "not_measured" and got["newLabels"] == 0


def test_attention_needs_the_same_flag_on_two_versions() -> None:
    drift = {"records": 900, "tooFew": False, "features": [], "prediction": None}
    once = health.judge_health(drift, ["drift:price"], [], False, False)
    assert once[0] == "watch"
    twice = health.judge_health(drift, ["drift:price"], ["drift:price"], False, False)
    assert twice[0] == "attention"
    other = health.judge_health(drift, ["drift:price"], ["concept"], False, False)
    assert other[0] == "watch"
    few = health.judge_health({"records": 52, "tooFew": True}, [], [], False, False)
    assert few == ("not_monitored", "too few records to judge (52, need 500)")


def test_one_change_raises_one_event() -> None:
    db = FakeDb()
    assert health.settle_state(db, "t", "m@d", "healthy", "ok") is None
    assert health.settle_state(db, "t", "m@d", "attention", "x") == "healthy"
    assert health.settle_state(db, "t", "m@d", "attention", "x") is None
    assert health.settle_state(db, "t", "m@d", "healthy", "ok") == "attention"


def test_an_older_data_version_does_not_move_the_state() -> None:
    db = FakeDb()
    assert health.settle_state(db, "t", "m@d", "watch", "x", 107) == "not_monitored"
    assert health.settle_state(db, "t", "m@d", "not_monitored", "no reference", 1) is None
    assert db.items[("HEALTHSTATE#m@d", "STATE")]["state"]["S"] == "watch"
    assert health.settle_state(db, "t", "m@d", "not_monitored", "too few", 108) is None
