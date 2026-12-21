from ceap_jobs.blocks import train
from tests.brain.test_outcome import card_spec


def test_a_null_list_from_the_go_encoder_reads_as_empty() -> None:
    raw = dict(card_spec("o_null")) | {"distinct": None, "amounts": None, "population": None}
    spec = train.brain_spec(raw)
    assert "distinct" not in spec and spec["numbers"] == ["amount"]
