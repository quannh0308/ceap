import numpy as np
import pandas as pd

from ceap_jobs.find.segments.model import (
    ARI_BAR,
    MIN_GROUP,
    Split,
    choose_split,
    pivot_profiles,
    ranked_groups,
    stability,
)
from ceap_jobs.find.segments.names import AVERAGE, check_name, name_group
from tests.find import fixtures


def card_profiles() -> pd.DataFrame:
    return pd.read_parquet(fixtures.DIR / "profiles.parquet")


def test_pivot_makes_one_standardized_row_per_entity() -> None:
    p = pivot_profiles(card_profiles())
    assert len(p.keys) == fixtures.CARDS
    assert p.measures == ["chip_share", "grocery_share", "night_share"]
    assert np.allclose(p.scaled.mean(axis=0), 0)
    assert np.allclose(p.scaled.std(axis=0), 1)


def test_pivot_drops_a_constant_measure_and_fills_a_gap_with_the_median() -> None:
    long = pd.DataFrame(
        [
            {"entity_key": k, "measure": m, "value": v}
            for k, m, v in [
                ("a", "flat", 1.0),
                ("b", "flat", 1.0),
                ("c", "flat", 1.0),
                ("a", "spend", 1.0),
                ("b", "spend", 3.0),
            ]
        ]
    )
    p = pivot_profiles(long)
    assert p.measures == ["spend"]
    assert p.raw[:, 0].tolist() == [1.0, 3.0, 2.0]


def test_the_cards_split_into_their_three_groups_and_hold_up() -> None:
    p = pivot_profiles(card_profiles())
    split = choose_split(p.scaled)
    assert split is not None
    assert split.k == 3
    assert np.bincount(split.labels).min() >= MIN_GROUP
    assert stability(p.scaled, split) >= ARI_BAR


def test_no_k_qualifies_when_three_groups_of_twenty_do_not_fit() -> None:
    rng = np.random.default_rng(1)
    assert choose_split(rng.normal(size=(59, 3))) is None


def test_k_skips_a_split_whose_smallest_group_is_under_twenty() -> None:
    rng = np.random.default_rng(2)
    big = [rng.normal(c, 0.05, size=(60, 2)) for c in ((0, 0), (5, 0), (0, 5))]
    x = np.vstack([*big, rng.normal((5, 5), 0.05, size=(5, 2))])
    split = choose_split(x)
    assert split is not None
    assert np.bincount(split.labels).min() >= MIN_GROUP


def test_noise_has_no_stable_groups() -> None:
    rng = np.random.default_rng(5)
    x = rng.uniform(size=(200, 4))
    x = (x - x.mean(axis=0)) / x.std(axis=0)
    split = choose_split(x)
    assert split is not None
    assert stability(x, split) < ARI_BAR


def test_groups_are_numbered_largest_first() -> None:
    labels = np.array([2, 2, 2, 0, 1, 1])
    assert ranked_groups(labels).tolist() == [0, 0, 0, 2, 1, 1]
    assert Split(3, labels, 0.5).k == 3


OVERALL = {"night_share": 0.3, "chip_share": 0.5, "grocery_share": 0.3}
SPREAD = {"night_share": 0.2, "chip_share": 0.2, "grocery_share": 0.2}
NIGHT = {"night_share": 0.6, "chip_share": 0.4, "grocery_share": 0.31}


def test_a_group_is_named_from_its_strongest_measures() -> None:
    assert name_group(NIGHT, OVERALL, SPREAD) == "High night share"
    assert name_group(OVERALL, OVERALL, SPREAD) == AVERAGE


def test_night_heavy_holds_only_above_the_overall_night_share() -> None:
    day = {**NIGHT, "night_share": 0.1}
    assert check_name("Night-heavy", NIGHT, OVERALL, SPREAD)
    assert not check_name("Night-heavy", day, OVERALL, SPREAD)
    assert check_name("Low night share and low chip share", day, OVERALL, SPREAD)
    assert not check_name("High night share, high chip share", NIGHT, OVERALL, SPREAD)


def test_a_name_with_a_claim_that_cannot_be_checked_is_refused() -> None:
    assert not check_name("Airport", NIGHT, OVERALL, SPREAD)
    assert not check_name("High fare share", NIGHT, OVERALL, SPREAD)
    assert not check_name(",", NIGHT, OVERALL, SPREAD)
    assert not check_name(AVERAGE, NIGHT, OVERALL, SPREAD)
    assert check_name(AVERAGE, OVERALL, OVERALL, SPREAD)
    assert check_name("Chip-light", NIGHT, OVERALL, SPREAD)
