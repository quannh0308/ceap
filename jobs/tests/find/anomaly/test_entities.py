import numpy as np
import pandas as pd

from ceap_jobs.find.anomaly import entities
from tests.find import fixtures


def read_cards() -> tuple[pd.DataFrame, pd.DataFrame]:
    profiles = pd.read_parquet(fixtures.DIR / "profiles.parquet")
    labels = pd.read_parquet(fixtures.DIR / "profile_labels.parquet")
    return profiles, labels


def test_the_flag_count_is_the_top_tenth_of_a_percent_within_1_and_20() -> None:
    assert entities.flag_count(120) == 1
    assert entities.flag_count(6_139) == 7
    assert entities.flag_count(1_000_000) == 20


def test_the_forest_flags_an_odd_card_first() -> None:
    profiles, _ = read_cards()
    [scored] = entities.score_entities(profiles)
    assert scored.kind == "card"
    assert scored.eligible == fixtures.CARDS
    assert list(scored.flagged["entity_key"]) == [fixtures.OUTLIERS[0]]


def test_the_label_share_compares_flagged_cards_with_all_cards() -> None:
    profiles, labels = read_cards()
    [scored] = entities.score_entities(profiles)
    assert entities.label_shares(scored, labels) == (1.0, 2 / fixtures.CARDS)
    assert entities.label_shares(scored, labels.head(0)) is None


def test_too_few_entities_are_not_scored() -> None:
    rng = np.random.default_rng(1)
    few = pd.DataFrame(
        {
            "entity_kind": "zone",
            "entity_key": [f"z{i}" for i in range(10)],
            "measure": "speed",
            "value": rng.normal(10, 1, 10),
        }
    )
    assert entities.score_entities(few) == []


def test_missing_measures_take_the_median() -> None:
    profiles = pd.DataFrame(
        {
            "entity_key": ["a", "a", "b", "c", "c"],
            "measure": ["x", "y", "x", "x", "y"],
            "value": [1.0, 2.0, 3.0, 5.0, 4.0],
        }
    )
    wide = entities.widen(profiles)
    assert wide.loc["b", "y"] == 3.0
