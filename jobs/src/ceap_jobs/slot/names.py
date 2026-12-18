import re
from typing import Any

from ceap_jobs.brain.generic import NAMESPACE, Spec, safe_name

SLOT_NAMESPACE = "ceap_slot"
# The slot input lives in its own table bucket: the slot role holds no right on the lake bucket.
SLOT_CATALOG = "ceapslot"
CUTS = 3
FEATURES, MODEL = "features", "model"
# A score run builds a new version's features with the champion app once, with no cuts and no judge.
SCORE = "score"
KEYS = ("entity_key", "label_time")
MODELS_PREFIX = "slot-models"


def run_id(run: str) -> str:
    rid = re.sub(r"[^a-z0-9]", "_", run.lower())[:60]
    if not rid:
        raise ValueError("a slot run needs a run id")
    return rid


def slot_table(run: str, part: str) -> str:
    return f"{SLOT_CATALOG}.{SLOT_NAMESPACE}.run_{run_id(run)}_{part}"


def input_parts(stage: str) -> list[str]:
    if stage == MODEL:
        return ["fit", "test"]
    return ["in", *[f"cut{i}_in" for i in range(1, CUTS + 1)]]


def output_part(part: str) -> str:
    """Names the app's table for an input: in -> feat, cut1_in -> cut1_feat, fit -> scores."""
    if part in ("fit", "test"):
        return "scores"
    return part.removesuffix("in") + "feat"


def base_table(catalog: str, spec: Spec) -> str:
    """The default features of the slot run's version, built in the CEAP namespace."""
    return f"{catalog}.{NAMESPACE}.ds_{spec['dataset']}__feat_{safe_name(spec['name'])}__slotbase"


def app_table(catalog: str, spec: Spec, app: str) -> str:
    name = f"ds_{spec['dataset']}__feat_{safe_name(spec['name'])}__{safe_name(app)}"
    return f"{catalog}.{NAMESPACE}.{name}"


def models_prefix(app: str, run: str) -> str:
    return f"{MODELS_PREFIX}/{app}/{run_id(run)}"


def slot_sk(spec: Spec, app: str) -> str:
    return f"SLOT#{spec['name']}#{app}"


def read_slot(raw: str) -> dict[str, Any]:
    import json

    slot: dict[str, Any] = json.loads(raw)
    if slot.get("stage") not in (FEATURES, MODEL):
        raise ValueError(f"unknown slot stage {slot.get('stage')!r}")
    if not re.fullmatch(r"[a-z][a-z0-9-]{2,39}", str(slot.get("app", ""))):
        raise ValueError(f"bad slot app {slot.get('app')!r}")
    slot.setdefault("config", {})
    return slot
