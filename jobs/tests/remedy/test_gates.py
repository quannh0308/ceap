from datetime import datetime, timedelta
from typing import Any

import numpy as np

from ceap_jobs.remedy import gates

START = datetime(2018, 1, 1)


def labelled(n: int, chance: Any, seed: int = 2) -> list[dict[str, Any]]:
    rng = np.random.default_rng(seed)
    y = rng.random(n) < chance
    return [
        {"label": int(v), "label_time": START + timedelta(hours=i), "rule": float(c)}
        for i, (v, c) in enumerate(zip(y, chance, strict=True))
    ]


def test_the_fit_part_is_the_oldest_seventy_percent() -> None:
    times = [START + timedelta(days=d) for d in (5, 1, 9, 3, 7, 2, 8, 4, 6, 0)]
    fit, judge = gates.split_by_time(times)
    assert max(times[i] for i in fit) < min(times[i] for i in judge)
    assert len(fit) == 7 and len(judge) == 3


def test_a_recalibration_must_beat_the_current_map_on_the_newest_thirty_percent() -> None:
    truth = np.random.default_rng(1).uniform(0.05, 0.5, 6000)
    rows = labelled(6000, truth)
    y = np.asarray([r["label"] for r in rows], np.int64)
    off = np.clip(truth * 0.4, 0, 1)
    got = gates.judge_recalibration(off, y, [r["label_time"] for r in rows], draws=200)
    assert got["triggered"] and got["gate"] == "passed"
    assert got["new"] <= 0.05 < got["current"] and got["low"] > 0
    fine = gates.judge_recalibration(truth, y, [r["label_time"] for r in rows], draws=200)
    assert not fine["triggered"] and fine["gate"] == "failed"


def test_a_retune_picks_on_the_oldest_part_and_judges_on_the_newest() -> None:
    truth = np.random.default_rng(3).uniform(0.05, 0.6, 5000)
    rows = labelled(5000, truth)
    y = np.asarray([r["label"] for r in rows], np.int64)
    test = (truth * 0.5, np.asarray([r["label"] for r in labelled(5000, truth * 0.5, 4)]))
    got = gates.judge_retune(truth, y, [r["label_time"] for r in rows], test, draws=200)
    assert got["move"] > 1 / 3
    assert got["newCut"] > got["oldCut"]
    assert got["gate"] == "passed"


def test_the_rule_wins_only_when_its_lower_bound_is_above_zero() -> None:
    truth = np.random.default_rng(5).uniform(0.02, 0.6, 5000)
    rows = labelled(5000, truth)
    y = np.asarray([r["label"] for r in rows], np.int64)
    noise = np.random.default_rng(6).random(5000)
    assert gates.judge_rule(noise, truth, y, draws=200)["triggered"]
    assert not gates.judge_rule(truth, noise, y, draws=200)["triggered"]


def test_the_ladder_is_not_measured_without_new_labels() -> None:
    got = gates.check_ladder([], [], ([], []), "model")
    assert got["state"] == "not_measured"


def test_the_rule_and_recalibration_are_left_out_when_the_rule_decides() -> None:
    truth = np.random.default_rng(7).uniform(0.05, 0.5, 2000)
    rows = labelled(2000, truth)
    got = gates.check_ladder(rows, list(truth), (list(truth), [r["label"] for r in rows]), "rule")
    assert "rule" not in got and "recalibrate" not in got and "retune" in got
