import json
import subprocess
import sys
from pathlib import Path

import pytest

CASES = Path(__file__).parent / "lint_cases"
ROOT = Path(__file__).parent.parent


def run_tool(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, "-m", *args],
        cwd=ROOT,
        capture_output=True,
        text=True,
        check=False,
    )


@pytest.mark.parametrize("code", ["C901", "PLR1702", "PLR0915"])
def test_ruff_rule_trips(code: str) -> None:
    case = str(CASES / f"{code.lower()}.py")
    result = run_tool("ruff", "check", "--no-cache", "--output-format", "json", case)
    codes = {finding["code"] for finding in json.loads(result.stdout)}
    assert result.returncode == 1
    assert code in codes


def test_mypy_strict_trips() -> None:
    result = run_tool("mypy", "--strict", str(CASES / "mypy_strict.py"))
    assert result.returncode == 1
    assert "no-untyped-def" in result.stdout
