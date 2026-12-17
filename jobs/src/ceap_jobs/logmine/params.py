from ceap_jobs.logmine.masks import PLACEHOLDER, load_masks
from ceap_jobs.personal.hash import hash_value

MAX_PARAMS = 8
WILDCARD = "<*>"
NAME_CHARS = 80


def extract_params(
    template: str, masked: str, values: list[tuple[str, str]]
) -> list[tuple[str, str]]:
    pending = list(values)
    out: list[tuple[str, str]] = []
    shape = template.split()
    for i, token in enumerate(masked.split()):
        count = len(PLACEHOLDER.findall(token))
        used, pending = pending[:count], pending[count:]
        if count:
            out.extend(used)
        elif i < len(shape) and shape[i] == WILDCARD:
            out.append(("*", token))
    return out[:MAX_PARAMS]


def hash_personal(params: list[tuple[str, str]], key: bytes) -> list[tuple[str, str]]:
    personal = load_masks().personal
    return [(k, hash_value(key, personal[k], v) if k in personal else v) for k, v in params]


def rule_name(template: str) -> str:
    return template[:NAME_CHARS]
