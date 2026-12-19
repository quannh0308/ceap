import numpy as np
import pandas as pd
from hypothesis import given
from hypothesis import strategies as hs
from numpy.typing import NDArray

from ceap_jobs.find.changes.find import run_judge, segments
from ceap_jobs.find.changes.points import (
    MAX_LEAVE_OUT,
    change_points,
    find_points,
    leave_out_positions,
    map_back,
)
from ceap_jobs.find.changes.split import (
    COUNT_TOLERANCE,
    RATE_TOLERANCE,
    count_parts,
    holds,
    rate_split,
    residual,
)

ZONES = ["161", "162", "186", "230"]
amounts = hs.lists(hs.floats(0, 1e6), min_size=len(ZONES), max_size=len(ZONES))
weights = hs.lists(
    hs.one_of(hs.just(0.0), hs.floats(0.01, 1e6)), min_size=len(ZONES), max_size=len(ZONES)
)


def step(
    n: int, at: int, low: float, high: float, noise: float, seed: int = 1
) -> NDArray[np.float64]:
    rng = np.random.default_rng(seed)
    values = np.where(np.arange(n) < at, low, high)
    return values + rng.normal(0, noise, n)


def by_zone(values: list[float]) -> "pd.Series[float]":
    return pd.Series(values, index=ZONES, dtype=float)


def test_pelt_finds_a_step_and_it_holds_when_any_one_period_is_left_out() -> None:
    points = change_points(step(40, 25, 100.0, 80.0, 1.5))
    assert len(points) == 1
    assert points[0][0] == 25
    assert points[0][1] <= 1


def test_pelt_finds_no_change_in_noise() -> None:
    rng = np.random.default_rng(7)
    assert change_points(100 + rng.normal(0, 2.0, 60)) == []


def test_a_series_too_short_or_with_no_penalty_has_no_change() -> None:
    assert find_points(np.array([1.0, 2.0, 3.0]), 1.0) == []
    assert find_points(np.ones(10), 0.0) == []


def test_a_left_out_period_maps_back_to_the_full_series() -> None:
    assert map_back([3, 7], 5) == [{3}, {8}]
    assert map_back([5], 5) == [{5, 6}]


def test_the_judge_is_the_worst_move_of_the_kept_points() -> None:
    assert run_judge([0, 1, 4]).value == 1 and run_judge([0, 1, 4]).passed
    assert run_judge([0, 0]).value == 0
    assert run_judge([3]).value == 0 and run_judge([]).passed


def test_segments_run_from_one_change_to_the_next() -> None:
    assert segments([4, 9], 12) == [(0, 4, 9), (4, 9, 12)]


def test_count_parts_add_up_to_the_total_change_with_a_value_that_appears() -> None:
    before = pd.Series({"161": 100.0, "162": 50.0})
    after = pd.Series({"161": 80.0, "230": 10.0})
    parts = count_parts(before, after)
    assert {p.value: p.part for p in parts} == {"161": -20.0, "162": -50.0, "230": 10.0}
    assert residual(parts, 90.0 - 150.0) == 0.0


@given(amounts, amounts)
def test_count_parts_always_sum_to_the_total(b: list[float], a: list[float]) -> None:
    parts = count_parts(by_zone(b), by_zone(a))
    assert holds(parts, sum(a) - sum(b), COUNT_TOLERANCE)


def test_mix_and_rate_by_hand() -> None:
    num0, den0 = pd.Series({"a": 20.0, "b": 10.0}), pd.Series({"a": 2.0, "b": 2.0})
    num1, den1 = pd.Series({"a": 30.0, "b": 10.0}), pd.Series({"a": 3.0, "b": 1.0})
    split = rate_split(num0, den0, num1, den1, 1.0)
    assert split is not None
    assert (split.before, split.after) == (7.5, 10.0)
    mix = {p.value: p.part for p in split.mix}
    rate = {p.value: p.part for p in split.rate}
    assert mix == {"a": 2.5, "b": -1.875}
    assert rate == {"a": 0.0, "b": 1.875}
    assert residual(split.mix + split.rate, 2.5) == 0.0


@given(amounts, weights, amounts, weights, hs.sampled_from([1.0, 60.0, 3600.0]))
def test_mix_plus_rate_always_sums_to_the_rate_change(
    n0: list[float], d0: list[float], n1: list[float], d1: list[float], scale: float
) -> None:
    split = rate_split(by_zone(n0), by_zone(d0), by_zone(n1), by_zone(d1), scale)
    if split is None:
        assert sum(d0) <= 0 or sum(d1) <= 0
        return
    size = max([1.0, *(abs(x) for p in split.rate for x in (p.before, p.after))])
    assert abs(residual(split.mix + split.rate, split.after - split.before)) <= 1e-9 * size
    assert holds(split.mix + split.rate, split.after - split.before, RATE_TOLERANCE * size)


def test_a_rate_value_with_no_rows_on_one_side_is_all_mix() -> None:
    split = rate_split(
        pd.Series({"a": 10.0}),
        pd.Series({"a": 1.0}),
        pd.Series({"a": 10.0, "b": 40.0}),
        pd.Series({"a": 1.0, "b": 1.0}),
        1.0,
    )
    assert split is not None
    assert {p.value: p.part for p in split.rate} == {"a": 0.0, "b": 0.0}
    assert holds(split.mix + split.rate, split.after - split.before, 1e-12)


def test_a_long_series_leaves_out_a_bounded_spread_and_each_period_near_a_point() -> None:
    got = leave_out_positions(530, [300])
    assert len(got) <= MAX_LEAVE_OUT + 4
    assert {298, 299, 300, 301} <= set(got)
    assert leave_out_positions(50, [10]) == list(range(50))


def test_a_rate_with_no_denominator_has_no_split() -> None:
    zero = pd.Series({"a": 0.0})
    assert rate_split(zero, zero, pd.Series({"a": 1.0}), pd.Series({"a": 1.0}), 1.0) is None
