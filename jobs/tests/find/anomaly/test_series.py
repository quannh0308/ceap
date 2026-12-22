import numpy as np
import pandas as pd
import pytest

from ceap_jobs.find.anomaly import series
from tests.find import fixtures


def read_points(name: str, entity: str) -> pd.DataFrame:
    cube = pd.read_parquet(fixtures.DIR / f"{name}.parquet")
    points = pd.DataFrame(
        {
            "entity": cube[entity].astype(str) if entity else "",
            "hour": cube["hour"] if entity else -1,
            "day": cube["day"],
            "value": cube["rows"].astype("float64"),
        }
    )
    return points.groupby(["entity", "hour", "day"])["value"].sum().reset_index()


def days_of(points: pd.DataFrame) -> "pd.Index[str]":
    return pd.Index([str(d) for d in sorted(points["day"].unique())])


def test_eligible_entities_hold_95_percent_of_the_measure() -> None:
    totals = pd.Series({"a": 60.0, "b": 30.0, "c": 6.0, "d": 4.0, "e": 0.0})
    assert series.pick_entities(totals) == ["a", "b", "c"]
    assert series.pick_entities(pd.Series({"a": 0.0})) == []


def test_a_flat_or_short_series_is_too_sparse_to_judge() -> None:
    assert series.fit_series(np.full(60, 5.0)) is None
    assert series.fit_series(np.arange(20, dtype="float64")) is None
    days = pd.Index([f"d{i:03d}" for i in range(60)])
    flat = pd.DataFrame({"entity": "z", "hour": 3, "day": days, "value": 0.0})
    scan = series.summarize(series.scan_group(flat, days))
    assert (scan.eligible, scan.sparse) == (0, 1)


def test_the_injected_taxi_spike_is_the_strongest_flag() -> None:
    points = read_points("cube_place_hour_day", "place")
    scan = series.scan_series(points)
    top = scan.flags.loc[scan.flags["score"].abs().idxmax()]
    assert (top["entity"], top["hour"], top["day"]) == ("237", 18, "2015-10-14")
    assert top["value"] > 4 * top["expected"]
    assert scan.eligible == 6 * 24
    assert len(scan.flags) < 0.01 * len(points)


def test_a_spike_does_not_leave_ghost_dips_on_the_same_weekday() -> None:
    points = read_points("cube_place_hour_day", "place")
    scan = series.scan_series(points[(points["entity"] == "237") & (points["hour"] == 18)])
    later = scan.flags[scan.flags["day"] > "2015-10-14"]
    assert later.empty


@pytest.mark.parametrize(
    ("name", "entity"),
    [("cube_place_hour_day", "place"), ("cube_hour_level", "kind"), ("cube_day", "")],
)
def test_the_injected_spike_judge_passes_on_every_fixture(name: str, entity: str) -> None:
    points = read_points(name, entity)
    scan = series.scan_series(points)
    days = days_of(points)
    plan = series.plan_spikes(scan.mads, len(days))
    assert len(plan) == series.SPIKES
    for key, _, size in plan:
        bar = series.threshold(scan.mads[key])
        assert series.SPIKE_LOW * bar <= size <= series.SPIKE_HIGH * bar
    assert series.spike_recall(points, plan, days) >= series.RECALL_BAR


def test_the_log_series_keep_only_the_levels_that_hold_the_volume() -> None:
    scan = series.scan_series(read_points("cube_hour_level", "kind"))
    assert {e for e, _ in scan.mads} == {"INFO"}


def test_no_series_means_no_spikes_and_zero_recall() -> None:
    assert series.plan_spikes({}, 100) == []
    assert series.spike_recall(pd.DataFrame(), [], pd.Index([], dtype=str)) == 0.0


def test_the_budget_keeps_the_20_largest_flags_of_each_month() -> None:
    flags = pd.DataFrame(
        {
            "entity": [f"z{i}" for i in range(30)] + ["y"],
            "hour": 1,
            "day": ["2015-06-02"] * 30 + ["2015-07-01"],
            "value": 1.0,
            "expected": 1.0,
            "score": [float(i) for i in range(30)] + [-4.5],
        }
    )
    kept = series.keep_budget(flags, flags["day"].str[:7])
    june = kept[kept["day"].str.startswith("2015-06")]
    assert len(june) == series.MONTH_BUDGET
    assert june["score"].min() == 10.0
    assert list(kept[kept["day"] == "2015-07-01"]["entity"]) == ["y"]
    assert series.keep_budget(flags.head(0), flags["day"].head(0)).empty


def test_series_names_read_place_at_hour() -> None:
    assert series.series_name("237", 18) == "237 at 18"
    assert series.series_name("", -1) == "all"


def test_month_end_postings_are_a_calendar_pattern_not_unusual_days() -> None:
    span = pd.date_range("1996-01-01", "1998-12-31", freq="D")
    days = pd.Index([d.strftime("%Y-%m-%d") for d in span])
    rng = np.random.default_rng(7)
    week = [170.0, 180.0, 175.0, 185.0, 190.0, 120.0, 100.0]
    growth = np.linspace(1.0, 3.0, len(days))
    values = np.tile(week, len(days) // 7 + 1)[: len(days)] * growth + rng.normal(0, 8, len(days))
    keys = series.month_days(days, len(days))
    ends = keys == series.MONTH_END
    values[ends] = 40.0 * values[ends] * rng.uniform(0.98, 1.02, int(ends.sum()))
    values[days.get_loc("1998-03-17")] *= 3.0
    points = pd.DataFrame({"entity": "", "hour": -1, "day": days, "value": values})
    flagged = set(series.summarize(series.scan_group(points, days)).flags["day"])
    assert int(ends.sum()) == 36
    assert not flagged & set(days[ends])
    assert "1998-03-17" in flagged


def test_a_series_with_no_calendar_days_keeps_its_fit() -> None:
    days = pd.Index([f"d{i:03d}" for i in range(60)])
    assert not series.month_days(days, 60).any()
    assert not series.month_days(None, 5).any()
    flat = np.full(60, 5.0)
    assert (series.month_factors(flat, series.month_days(days, 60)) == 1.0).all()


def test_rain_flags_only_its_rarest_days_against_a_usual_rainy_day() -> None:
    days = pd.Index([str(d) for d in range(10_000, 12_000)])
    rng = np.random.default_rng(7)
    rain = np.where(rng.random(len(days)) < 0.3, rng.gamma(1.0, 50.0, len(days)), 0.0)
    rain[100] = 5_000.0
    group = pd.DataFrame({"entity": "PRCP", "hour": -1, "day": days, "value": rain})
    out = series.scan_group(group, days, tail=True)
    flags = out[out["row"] == series.FALLS]
    assert 0 < len(flags) <= 0.002 * len(days) + 1
    top = flags.sort_values("score", ascending=False).iloc[0]
    assert top["day"] == days[100] and top["value"] == 5_000.0
    assert top["expected"] == pytest.approx(float(np.median(rain[rain > 0])))
    assert (out["row"] == "tail").sum() == 1


def test_a_temperature_keeps_its_fit_when_tails_are_on() -> None:
    days = pd.Index([str(d) for d in range(10_000, 10_400)])
    temp = 150.0 + 50.0 * np.sin(np.arange(len(days)) / 58.0)
    group = pd.DataFrame({"entity": "TMAX", "hour": -1, "day": days, "value": temp})
    out = series.scan_group(group, days, tail=True)
    assert (out["row"] == "tail").sum() == 0


def test_a_reading_kept_on_few_days_is_sparse_and_a_sentinel_is_no_reading() -> None:
    days = pd.Index([str(d) for d in range(10_000, 12_000)])
    rng = np.random.default_rng(3)
    few = pd.DataFrame({"entity": "TSUN", "hour": -1, "day": days[::5], "value": rng.random(400)})
    assert (series.scan_group(few, days, tail=True)["row"] == "sparse").sum() == 1
    late = days[1_000:]
    gust = 100.0 + rng.normal(0, 5, len(late))
    gust[10] = 32_767.0
    group = pd.DataFrame({"entity": "WSF2", "hour": -1, "day": late, "value": gust})
    out = series.scan_group(group, days, tail=True)
    assert (out["row"] == "fit").sum() == 1
    assert not (out["value"] == 32_767.0).any()
    assert set(out.loc[out["row"] == "flag", "day"]) <= set(late)


def test_a_heavy_tailed_reading_flags_at_most_its_rarest_days() -> None:
    days = pd.Index([str(d) for d in range(10_000, 15_000)])
    rng = np.random.default_rng(11)
    wind = 30.0 + rng.standard_t(2, len(days)) * 5
    group = pd.DataFrame({"entity": "AWND", "hour": -1, "day": days, "value": wind})
    flags = series.scan_group(group, days, tail=True)
    assert 0 < (flags["row"] == "flag").sum() <= series.RAREST * len(days) + 1


def heavy_readings() -> tuple[pd.DataFrame, "pd.Index[str]"]:
    rng = np.random.default_rng(7)
    days = pd.Index([str(d.date()) for d in pd.date_range("2020-01-01", periods=1400)])
    values = 20 + 5 * np.sin(np.arange(len(days)) / 58) + rng.standard_t(2, len(days))
    keep = rng.random(len(days)) > 0.1
    group = pd.DataFrame(
        {"entity": "air_temp", "hour": -1, "day": days[keep], "value": values[keep]}
    )
    return group, days


def test_the_planted_spike_check_reads_a_heavy_tailed_reading_with_gaps_by_the_scan_rule() -> None:
    group, days = heavy_readings()
    scanned = series.summarize(series.scan_group(group, days, tail=True))
    plan = series.plan_spikes(scanned.mads, len(days))
    assert plan
    assert series.spike_recall(group, plan, days, tail=True) >= series.RECALL_BAR
    picked = series.series_values(group, days, True)
    assert isinstance(picked, tuple)
    values, read_days = picked
    for _, at, size in plan[:8]:
        at = series.spike_at(group, values, at)
        day = read_days[at]
        factor = series.month_factors(values.to_numpy(), series.month_days(read_days, len(values)))[
            at
        ]
        planted = group.copy()
        planted.loc[planted["day"] == day, "value"] += size * factor
        flagged = set(series.summarize(series.scan_group(planted, days, tail=True)).flags["day"])
        assert series.inject_one(values, at, size, read_days, True) == (day in flagged)
