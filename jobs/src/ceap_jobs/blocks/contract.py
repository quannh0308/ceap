import hashlib
import json
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime
from importlib.resources import files
from importlib.resources.abc import Traversable
from pathlib import Path
from typing import Any

REPO_CONTRACTS = (
    Path(__file__).resolve().parents[4] / "services/internal/models/modelrecipe/contracts"
)


def find_contracts() -> Traversable:
    """The contracts packaged in ceap_jobs, from a zip or a folder alike, else the repo's own."""
    packaged = files("ceap_jobs") / "contracts"
    if (packaged / "envelope.json").is_file():
        return packaged
    return REPO_CONTRACTS


CONTRACTS = find_contracts()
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


def load(block: str, root: Traversable = CONTRACTS) -> dict[str, Any]:
    doc: dict[str, Any] = json.loads((root / f"{block}.json").read_text())
    return doc


def load_gates(name: str = "train", root: Traversable = CONTRACTS) -> dict[str, Any]:
    """The counts a train step needs, from the one file the Go recipe filer and checks read too."""
    doc: dict[str, Any] = json.loads((root / "gates" / f"{name}.json").read_text())
    return doc


TRAIN_GATES = load_gates()


def load_envelope(root: Traversable = CONTRACTS) -> dict[str, Any]:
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


def validate(block: str, output: Mapping[str, Any], root: Traversable = CONTRACTS) -> None:
    contract = load(block, root)
    problems: list[str] = []
    check(load_envelope(root), output, "$", problems)
    if output.get("contract") != contract["contract"] or output.get("block") != block:
        problems.append(f"$.contract: must be {contract['contract']} for block {block}")
    if output.get("state") in ("passed", "carried"):
        check(contract["data"], output.get("data"), "$.data", problems)
    if problems:
        raise ContractError("; ".join(sorted(problems)))


def side_input(
    block: str, name: str, given: Mapping[str, Any], root: Traversable = CONTRACTS
) -> Any:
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
    root: Traversable = CONTRACTS,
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


FILES = CONTRACTS / "files"
FILE_CONTRACTS = ("backend", "candidates", "card", "kinds", "scores")


def load_file(name: str, root: Traversable = FILES) -> dict[str, Any]:
    if name not in FILE_CONTRACTS:
        raise ContractError(f"{name} is not a file contract; known: {', '.join(FILE_CONTRACTS)}")
    doc: dict[str, Any] = json.loads((root / f"{name}.json").read_text())
    return doc


def validate_file(name: str, value: object, root: Traversable = FILES) -> None:
    problems: list[str] = []
    check(load_file(name, root)["schema"], value, "$", problems)
    if problems:
        raise ContractError(f"{name}: " + "; ".join(sorted(problems)))


def write_file(name: str, value: object, root: Traversable = FILES) -> bytes:
    validate_file(name, value, root)
    return json.dumps(value, sort_keys=True, default=float).encode()


def read_file(name: str, body: bytes, root: Traversable = FILES) -> Any:
    value = json.loads(body)
    validate_file(name, value, root)
    return value


def row_id(entity: object, label_time: object, span: object = "") -> str:
    joined = "\x1f".join("" if v is None else str(v) for v in (entity, label_time, span))
    return hashlib.sha256(joined.encode()).hexdigest()
