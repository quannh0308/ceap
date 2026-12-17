import json
import re
from dataclasses import dataclass
from functools import cache
from importlib import resources

PLACEHOLDER = re.compile(r"<(EMAIL|UUID|IP|HEX|PATH|NUM)>")


@dataclass(frozen=True)
class MaskFile:
    version: int
    pattern: re.Pattern[str]
    types: tuple[str, ...]
    personal: dict[str, str]


@cache
def load_masks() -> MaskFile:
    body = json.loads(resources.files("ceap_jobs.logmine").joinpath("masks.json").read_text())
    masks = body["masks"]
    alternation = "|".join(f"(?P<{m['type']}>{m['regex']})" for m in masks)
    return MaskFile(
        int(body["version"]),
        re.compile(alternation),
        tuple(m["type"] for m in masks),
        dict(body["personal"]),
    )


def mask_line(text: str) -> tuple[str, list[tuple[str, str]]]:
    masks = load_masks()
    values: list[tuple[str, str]] = []

    def replace(m: re.Match[str]) -> str:
        kind = m.lastgroup or "NUM"
        values.append((kind, m.group(0)))
        return f"<{kind}>"

    return masks.pattern.sub(replace, text), values
