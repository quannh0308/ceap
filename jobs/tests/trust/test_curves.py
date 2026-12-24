import numpy as np

from ceap_jobs.trust.curves import SHARES, build_curves, curves_of_scores


def test_a_perfect_model_finds_every_positive_in_its_top_share() -> None:
    labels = [1] * 10 + [0] * 90
    model = [1.0 - i / 100 for i in range(100)]
    rule = [0.5] * 100
    points = curves_of_scores(model, rule, labels)
    assert [p["share"] for p in points] == list(SHARES)
    at_ten = next(p for p in points if p["share"] == 0.1)
    assert at_ten["recall"] == 1.0
    assert at_ten["fpr"] == 0.0
    assert at_ten["precision"] == 1.0
    assert at_ten["ruleRecall"] == 0.1
    assert points[-1]["recall"] == 1.0 and points[-1]["fpr"] == 1.0


def test_a_tied_bin_that_crosses_the_cut_is_taken_in_part() -> None:
    pos, neg = np.array([2.0, 0.0]), np.array([2.0, 6.0])
    points = build_curves(pos, neg, pos, neg)
    at_ten = next(p for p in points if p["share"] == 0.1)
    assert at_ten["recall"] == 0.25
    assert at_ten["precision"] == 0.5


def test_no_test_rows_draw_no_curve() -> None:
    zero = np.zeros(3)
    assert build_curves(zero, zero, zero, zero) == []


def test_chance_groups_count_rows_per_chance_bin_lowest_first() -> None:
    from ceap_jobs.trust.bins import Cells, chance_groups

    c = Cells(
        model=np.array([0, 1]),
        rule=np.array([0, 1]),
        positives=np.array([1.0, 3.0]),
        negatives=np.array([9.0, 1.0]),
        chance=np.array([0.1, 0.7]),
        chance_sq=np.array([0.01, 0.49]),
        chance_bin=np.array([0, 5]),
    )
    assert chance_groups(c) == [
        {"rows": 10, "chance": 0.1, "observed": 0.1},
        {"rows": 4, "chance": 0.7, "observed": 0.75},
    ]
