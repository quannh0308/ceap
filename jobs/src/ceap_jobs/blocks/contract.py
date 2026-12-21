import json
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

CONTRACTS = Path(__file__).resolve().parents[4] / "services/internal/models/modelrecipe/contracts"
TYPES: dict[str, tuple[type, ...]] = {
    "string": (str,),
    "integer": (int,),
    "number": (int, float),
    "boolean": (bool,),
    "object": (dict,),
    "array": (list,),
}


class ContractError(ValueError):
    pass


def load(block: str, root: Path = CONTRACTS) -> dict[str, Any]:
    doc: dict[str, Any] = json.loads((root / f"{block}.json").read_text())
    return doc


def load_envelope(root: Path = CONTRACTS) -> dict[str, Any]:
    doc: dict[str, Any] = json.loads((root / "envelope.json").read_text())
    return doc


def fits(kind: str, value: object) -> bool:
    if kind == "null":
        return value is None
    if isinstance(value, bool) and kind in ("integer", "number"):
        return False
    if kind == "integer" and isinstance(value, float):
        return value.is_integer()
    return isinstance(value, TYPES[kind])


def type_fits(kind: object, value: object) -> bool:
    if kind is None:
        return True
    kinds = [kind] if isinstance(kind, str) else list(kind) if isinstance(kind, list) else []
    return any(fits(str(k), value) for k in kinds)


def check(schema: Mapping[str, Any], value: object, at: str, problems: list[str]) -> None:
    if not type_fits(schema.get("type"), value):
        problems.append(f"{at}: must be {schema.get('type')}")
        return
    if "enum" in schema and value not in schema["enum"]:
        problems.append(f"{at}: must be one of {schema['enum']}")
    low = schema.get("minimum")
    if low is not None and isinstance(value, int | float) and value < low:
        problems.append(f"{at}: must be at least {low}")
    if isinstance(value, dict):
        check_object(schema, value, at, problems)
    if isinstance(value, list) and "items" in schema:
        for i, item in enumerate(value):
            check(schema["items"], item, f"{at}[{i}]", problems)


def check_object(
    schema: Mapping[str, Any], value: Mapping[str, Any], at: str, problems: list[str]
) -> None:
    problems.extend(f"{at}.{r}: is required" for r in schema.get("required", []) if r not in value)
    props = schema.get("properties", {})
    extra = schema.get("additionalProperties")
    for key, item in value.items():
        if key in props:
            check(props[key], item, f"{at}.{key}", problems)
        elif extra is False:
            problems.append(f"{at}.{key}: is not allowed")
        elif isinstance(extra, dict):
            check(extra, item, f"{at}.{key}", problems)


def validate(block: str, output: Mapping[str, Any], root: Path = CONTRACTS) -> None:
    contract = load(block, root)
    problems: list[str] = []
    check(load_envelope(root), output, "$", problems)
    if output.get("contract") != contract["contract"] or output.get("block") != block:
        problems.append(f"$.contract: must be {contract['contract']} for block {block}")
    if output.get("state") in ("passed", "carried"):
        check(contract["data"], output.get("data"), "$.data", problems)
    if problems:
        raise ContractError("; ".join(sorted(problems)))


def side_input(block: str, name: str, given: Mapping[str, Any], root: Path = CONTRACTS) -> Any:
    declared = {s["name"] for s in load(block, root)["sideInputs"]}
    if name not in declared:
        raise ContractError(f"undeclared read: the {block} block declares no side input {name}")
    return given.get(name)


def envelope(
    run: Mapping[str, Any],
    block: str,
    counts: Sequence[int],
    sentence: str,
    data: Mapping[str, Any],
    started: datetime,
    cost: float = 0.0,
    root: Path = CONTRACTS,
) -> dict[str, Any]:
    out: dict[str, Any] = {
        "contract": load(block, root)["contract"],
        "recipeId": run["recipeId"],
        "recipeVersion": run["recipeVersion"],
        "modelVersion": run.get("modelVersion", 0),
        "block": block,
        "blockVersion": run.get("blockVersion", 1),
        "source": run.get("source", "default"),
        "runId": run["runId"],
        "startedAt": started.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "endedAt": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "costUsd": cost,
        "state": "passed",
        "counts": {"in": counts[0], "out": counts[1], "rejected": counts[2]},
        "error": None,
        "carry": dict(run.get("carry", {})),
        "sentence": sentence,
        "data": dict(data),
    }
    validate(block, out, root)
    return out
