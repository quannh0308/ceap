import numpy as np

from ceap_jobs.monitor.kinds import CATEGORICAL, CONTINUOUS, COUNT
from ceap_jobs.remedy import slices

KINDS = {"state": CATEGORICAL, "days": CONTINUOUS, "items": COUNT}


def make_rows(n: int, seed: int = 1) -> tuple[list[dict[str, object]], list[float]]:
    rng = np.random.default_rng(seed)
    states = rng.choice(["SP", "RJ", "MG", "PR"], n)
    days = rng.uniform(1, 30, n)
    items = rng.integers(0, 9, n)
    chance = 0.1 + 0.02 * (days / 30)
    labels = rng.random(n) < chance
    rows = [
        {"state": str(s), "days": float(d), "items": int(i), "label": int(y)}
        for s, d, i, y in zip(states, days, items, labels, strict=True)
    ]
    return rows, [float(c) for c in chance]


def test_excess_is_zero_for_the_slice_constant() -> None:
    y = np.asarray([1, 0, 0, 0], float)
    loss = slices.log_loss(np.full(4, 0.25), y)
    assert abs(slices.measure_excess(loss, y)) < 1e-9


def test_a_perfect_model_at_base_rate_one_half_is_not_ranked_high() -> None:
    y = np.asarray([1, 0] * 200, float)
    perfect = slices.log_loss(np.where(y == 1, 0.99, 0.01), y)
    constant = slices.log_loss(np.full(len(y), 0.5), y)
    assert slices.measure_excess(perfect, y) < 0
    assert abs(slices.measure_excess(constant, y)) < 1e-9


def test_error_shares_sum_to_one_within_a_feature_with_other() -> None:
    rows, chances = make_rows(3000)
    rows[0]["state"] = None
    rows[1]["days"] = None
    rows[2]["items"] = None
    built = slices.build_slices(rows, KINDS)
    labels = np.asarray([float(str(r["label"])) for r in rows])
    loss = slices.log_loss(np.asarray(chances), labels)
    for feature in KINDS:
        mine = [s for s in built if s["feature"] == feature]
        assert mine[-1]["value"] in (slices.OTHER, slices.MISSING)
        share = sum(
            slices.describe_slice(s, np.asarray(chances), labels, loss)["errorShare"] for s in mine
        )
        assert abs(share - 1) < 0.01
        assert sum(len(s["rows"]) for s in mine) == len(rows)


def test_count_slices_are_zero_to_five_and_six_or_more() -> None:
    labels, idx = slices.cut_count([0, 5, 6, 40, None])
    assert labels == ["0", "1", "2", "3", "4", "5", "6 or more", "missing"]
    assert idx.tolist() == [0, 5, 6, 6, 7]


def test_continuous_slices_are_five_quantile_bins() -> None:
    labels, idx = slices.cut_continuous(list(range(100)))
    assert len(labels) == 6 and labels[-1] == slices.MISSING
    assert sorted(set(idx.tolist())) == [0, 1, 2, 3, 4]


def test_a_planted_bad_slice_is_confirmed_first() -> None:
    rows, chances = make_rows(6000)
    rng = np.random.default_rng(3)
    for r in rows:
        if r["state"] == "RJ":
            r["label"] = int(rng.random() < 0.6)
    got = slices.analyse(rows, chances, KINDS, draws=300)
    top = got["confirmed"][0]
    assert (top["feature"], top["value"]) == ("state", "RJ")
    assert top["low"] >= slices.MIN_LOW
    assert top["examples"] > 1000
    assert got["held"] >= len(got["confirmed"]) >= 1


def test_one_hundred_null_slices_confirm_none() -> None:
    rows, chances = make_rows(20000, seed=5)
    kinds = {f"noise{i}": CATEGORICAL for i in range(50)}
    rng = np.random.default_rng(9)
    for r in rows:
        for k in kinds:
            r[k] = str(rng.integers(0, 2))
    got = slices.analyse(rows, chances, kinds, draws=300)
    assert got["slices"] == 150
    assert got["confirmed"] == []


def test_small_slices_are_counted_and_skipped() -> None:
    rows, chances = make_rows(3000)
    for r in rows[:150]:
        r["state"] = "AC"
        r["label"] = 1
    got = slices.analyse(rows, chances, {"state": CATEGORICAL}, draws=200)
    assert got["tooSmall"] >= 1
    assert all(s["value"] != "AC" for s in got["confirmed"])


def test_drift_impact_counts_only_features_above_noise() -> None:
    features = [
        {"feature": "days", "psi": 0.4, "nullPsi": 0.01},
        {"feature": "price", "psi": 0.2, "nullPsi": 0.3},
        {"feature": "items", "psi": 0.1, "nullPsi": 0.01},
    ]
    got = slices.rank_drift_impact(features, {"days": 0.5, "items": 0.5, "price": 0.9})
    assert [g["feature"] for g in got] == ["days", "items"]
    assert abs(sum(g["impact"] for g in got) - 1) < 1e-3
    assert got[0]["impact"] == 0.8

