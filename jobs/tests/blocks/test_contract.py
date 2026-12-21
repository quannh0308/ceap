from datetime import UTC, datetime

import pytest

from ceap_jobs.blocks import contract

RUN = {"recipeId": "nyc-yellow-busy-zone-hours", "recipeVersion": 1, "runId": "r-1"}
NOW = datetime(2026, 12, 22, 3, 0, tzinfo=UTC)


def test_a_select_output_passes_its_contract() -> None:
    data = {"picked": {"table": "ceap.picked", "snapshot": 7}, "rule": "peak", "pickedCount": 10}
    out = contract.envelope(RUN, "select", (34944, 10, 0), "Picked 10 zone-hours.", data, NOW)
    assert out["contract"] == "select/1"
    assert out["counts"] == {"in": 34944, "out": 10, "rejected": 0}


@pytest.mark.parametrize(
    ("block", "data", "want"),
    [
        ("select", {"picked": {"table": "t"}}, "$.data.rule: is required"),
        ("select", {"picked": {"table": "t", "x": 1}, "rule": "r"}, "$.data.picked.x: is not"),
        ("select", {"picked": {"table": "t"}, "rule": "r", "pickedCount": 1.5}, "pickedCount"),
        ("accept", {"decision": "maybe"}, "must be one of"),
        ("filter", {"kept": {"table": "t"}, "rejectedBy": {"cooldown": -1}}, "at least 0"),
        ("send", {"sent": True, "practice": True}, "$.data.sent: must be"),
        ("measure", {"windowDone": True, "ci95": ["a"]}, "ci95[0]"),
    ],
)
def test_outputs_off_contract_are_refused(block: str, data: dict[str, object], want: str) -> None:
    with pytest.raises(contract.ContractError, match=want.replace("[", r"\[").replace("$", r"\$")):
        contract.envelope(RUN, block, (1, 1, 0), "x", data, NOW)


def test_the_envelope_names_its_block() -> None:
    out = contract.envelope(RUN, "store", (1, 1, 0), "x", {"scoreTable": "t", "rows": 1}, NOW)
    out["block"] = "select"
    with pytest.raises(contract.ContractError, match="must be store/1"):
        contract.validate("store", out)
    out["block"], out["state"] = "store", "failed"
    out["error"] = {"kind": "permanent", "words": "no rows"}
    out["data"] = {}
    contract.validate("store", out)


def test_an_undeclared_side_input_is_refused() -> None:
    assert contract.side_input("select", "pairs", {"pairs": [1]}) == [1]
    with pytest.raises(contract.ContractError, match="undeclared read"):
        contract.side_input("select", "zoneMap", {"zoneMap": {}})


def test_type_fits() -> None:
    assert contract.type_fits(["string", "null"], None)
    assert not contract.type_fits("integer", True)
    assert not contract.type_fits(7, 1)
    assert contract.type_fits(None, 1)
