import json
from pathlib import Path

from ceap_jobs.personal.detect import REPO_PATTERNS, find_all_in_text, find_in_text, mask_text

CASES = REPO_PATTERNS.parent / "testdata" / "text-cases.json"


def test_python_finds_the_same_values_as_go_in_the_shared_fixture() -> None:
    cases = json.loads(Path(CASES).read_text())["cases"]
    assert len(cases) >= 10
    for c in cases:
        masked, found = mask_text(c["text"])
        assert masked == c["masked"], c["text"]
        assert [(f.kind, f.value) for f in found] == [(f["Kind"], f["Value"]) for f in c["found"]]
        assert bool(find_in_text(c["text"])) == bool(c["found"])


def test_overlapping_finds_keep_the_first_rule() -> None:
    found = find_all_in_text("mail 4111111111111111@x.io")
    assert [f.kind for f in found] == ["email"]
