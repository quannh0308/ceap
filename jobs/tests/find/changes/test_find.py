from datetime import date

import numpy as np
import pandas as pd
import pytest

from ceap_jobs.cube.frame import DAY_HOURS, NIGHT_HOURS
from ceap_jobs.cube.plan import read_plan
from ceap_jobs.find.changes.find import Frames, find_changes
from ceap_jobs.find.changes.roles import SUM_PREFIX, Roles, roles_of
from ceap_jobs.find.changes.series import (
    Series,
    build_series,
    outside_noise,
    seasonal_band,
    window,
)
from ceap_jobs.find.changes.split import COUNT_TOLERANCE, RATE_TOLERANCE
from tests.find import fixtures

TRIP_KEYS = {"trip_distance", "_duration"}


def band_of(hour: int) -> str:
    return "day" if hour in DAY_HOURS else "night" if hour in NIGHT_HOURS else "other"


def cube_frames(name: str, roles: Roles) -> Frames:
    cube = pd.read_parquet(fixtures.DIR / f"{name}.parquet")
    for key in roles.sum_keys():
        cube[SUM_PREFIX + key] = [dict(s).get(key, 0.0) for s in cube["sums"]]
    cube["day"] = pd.to_datetime(cube["day"])
    cube["hour_band"] = cube["hour"].map(band_of)
    numbers = ["rows", "clean_rows", "outcome", *(SUM_PREFIX + k for k in roles.sum_keys())]

    def by(column: str | None) -> pd.DataFrame:
        cells = cube.assign(value=cube[column].astype(str) if column else "")
        return cells.groupby(["day", "value"], as_index=False)[numbers].sum()

    dims = {d.name: by(d.column) for d in roles.dimensions if d.column in cube.columns}
    return Frames(by(None), dims)


@pytest.fixture(scope="module")
def trip() -> tuple[Roles, Frames]:
    roles = roles_of({"place_hour_day"}, TRIP_KEYS, None)
    assert roles is not None
    return roles, cube_frames("cube_place_hour_day", roles)


def daily(start: str, days: int, values: list[float] | None = None) -> pd.DataFrame:
    day = pd.date_range(start, periods=days, freq="D")
    rows = values if values is not None else [100.0] * days
    return pd.DataFrame({"day": day, "value": "", "rows": rows})


def test_roles_follow_the_cube_grains_and_sum_keys() -> None:
    roles = roles_of({"place_hour_day"}, TRIP_KEYS, None)
    assert roles is not None
    assert (roles.shape, roles.measure, roles.total_grain) == ("trip", "rides", "place_hour_day")
    assert [d.name for d in roles.dimensions] == ["place", "hour_band", "day_type", "payment"]
    assert [(r.name, r.scale) for r in roles.rates] == [("speed", 3600.0)]
    assert roles_of({"month", "type"}, set(), None) is None


def test_roles_read_the_cube_plan_when_one_is_given() -> None:
    raw = {"dataset": "card", "version": 3, "rows": 10, "shape": "transaction"}
    plan = read_plan({**raw, "type": "merchant_code", "amount": "amount"})
    roles = roles_of({"day", "base", "type"}, {"amount"}, plan)
    assert roles is not None
    assert [d.name for d in roles.dimensions] == ["merchant_code", "amount_band"]
    assert [r.name for r in roles.rates] == ["outcome_share", "average_amount"]
    taxi = read_plan({**raw, "shape": "trip", "amount": "fare_amount", "distance": "trip_distance"})
    roles = roles_of({"day", "place_day"}, {"fare_amount", "trip_distance", "_duration"}, taxi)
    assert roles is not None
    assert [(r.name, r.scale) for r in roles.rates] == [("speed", 3600.0), ("fare_per_mile", 1.0)]
    assert [d.column for d in roles.dimensions][:2] == ["place", "extra"]


def test_log_roles_split_by_level() -> None:
    roles = roles_of({"hour_level", "template"}, set(), None)
    assert roles is not None
    assert (roles.measure, [d.name for d in roles.dimensions]) == ("lines", ["level"])


def test_series_keep_full_periods_only_as_rows_per_day() -> None:
    month = build_series(daily("2015-06-01", 26 * 7), "month")
    assert [p.date() for p in month.periods][0] == date(2015, 6, 1)
    assert month.periods[-1].date() == date(2015, 10, 1)
    assert np.allclose(month.values, 100.0)
    week = build_series(daily("2015-06-03", 21), "week")
    assert [p.date() for p in week.periods] == [date(2015, 6, 8), date(2015, 6, 15)]


def test_a_long_series_keeps_only_its_latest_periods() -> None:
    month = build_series(daily("2000-01-01", 366 * 15), "month")
    assert len(month.periods) == 120
    assert month.periods[-1].date() == date(2014, 12, 1)
    week = build_series(daily("2000-01-03", 366 * 15), "week")
    assert len(week.periods) == 260


def test_a_window_is_rows_per_day_by_value() -> None:
    cells = pd.concat([daily("2015-06-01", 14).assign(value="a"), daily("2015-06-01", 14)])
    week = build_series(daily("2015-06-01", 14), "week")
    out = window(cells.assign(value=cells["value"].replace("", "b")), week, 0, 2)
    assert out["rows"].to_dict() == {"a": 100.0, "b": 100.0}


def test_the_noise_band_is_the_year_on_year_band_when_a_year_is_there() -> None:
    periods = list(pd.date_range("2013-01-01", periods=36, freq="MS"))
    values = np.array([100.0 + (i % 12) for i in range(24)] + [80.0 + (i % 12) for i in range(12)])
    series = Series("month", periods, np.full(36, 30.0), values)
    band = seasonal_band(series, 24)
    assert band is not None
    assert band[0] == pytest.approx(0.0) and band[2] < -0.15
    assert outside_noise(series, 12, 24, 36)
    assert seasonal_band(series, 12) is None


def test_the_noise_band_falls_back_to_the_spread_before_the_change() -> None:
    periods = list(pd.date_range("2015-06-01", periods=8, freq="W-MON"))
    values = np.array([100.0, 101.0, 99.0, 100.0, 99.5, 100.5, 100.0, 99.0])
    series = Series("week", periods, np.full(8, 7.0), values)
    assert not outside_noise(series, 0, 4, 8)


def test_the_fixture_step_is_found_in_months_and_weeks(trip: tuple[Roles, Frames]) -> None:
    roles, frames = trip
    found = find_changes(frames, roles)
    assert found.judge is not None and found.judge.passed
    changes = [r for r in found.rows if r["row_kind"] == "change" and r["measure"] == "rides"]
    at = {r["grain"]: r["at"] for r in reversed(changes)}
    assert at["month"] == date(2015, 9, 1)
    assert at["week"] in (date(2015, 8, 31), date(2015, 9, 7))
    month = next(r for r in changes if r["grain"] == "month")
    assert month["after"] / month["before"] == pytest.approx(0.8, abs=0.03)


def test_the_count_parts_add_up_to_the_change(trip: tuple[Roles, Frames]) -> None:
    roles, frames = trip
    found = find_changes(frames, roles)
    month = next(r for r in found.rows if r["row_kind"] == "change" and r["grain"] == "month")
    total = month["after"] - month["before"]
    for dim in ("place", "hour_band", "day_type"):
        parts = [
            r
            for r in found.rows
            if r["row_kind"] == "count_part" and r["grain"] == "month" and r["dimension"] == dim
        ]
        assert parts, dim
        assert sum(p["part"] for p in parts) == pytest.approx(total, abs=COUNT_TOLERANCE)
        assert all(abs(p["sum_check"]) <= COUNT_TOLERANCE for p in parts)
    places = {r["value"] for r in found.rows if r.get("dimension") == "place"}
    assert places == set(fixtures.ZONES)


def test_speed_splits_into_mix_and_rate(trip: tuple[Roles, Frames]) -> None:
    roles, frames = trip
    found = find_changes(frames, roles)
    speed = next(
        r
        for r in found.rows
        if r["row_kind"] == "change" and r["measure"] == "speed" and r["grain"] == "month"
    )
    parts = [
        r
        for r in found.rows
        if r["measure"] == "speed"
        and r["row_kind"] in ("mix", "rate")
        and r["grain"] == "month"
        and r["dimension"] == "place"
    ]
    assert speed["after"] > speed["before"]
    total = speed["after"] - speed["before"]
    assert sum(p["part"] for p in parts) == pytest.approx(total, abs=RATE_TOLERANCE)
    assert any(p["row_kind"] == "rate" and p["part"] > 0 for p in parts)


def test_a_flat_series_has_no_change_and_a_passing_judge() -> None:
    rng = np.random.default_rng(3)
    total = daily("2015-01-05", 7 * 30, list(1000 + rng.normal(0, 5, 7 * 30)))
    roles = roles_of({"hour_level"}, set(), None)
    assert roles is not None
    found = find_changes(Frames(total), roles)
    assert found.rows == [] and found.judge is not None and found.judge.passed


def test_a_short_series_is_skipped_with_a_reason() -> None:
    roles = roles_of({"hour_level"}, set(), None)
    assert roles is not None
    found = find_changes(Frames(daily("2015-01-05", 20)), roles)
    assert found.judge is None and "fewer than 5" in found.skip
