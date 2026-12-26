#!/usr/bin/env python3
"""Write the Python half of CEAP's sentence catalogue: every sentence fragment jobs/src can write.

Each string literal, f-string, module string constant and string concatenation in jobs/src with two or more words
becomes a template; an f-string value or another value in a concatenation becomes a slot ({}). Templates are split
at the separators the guard splits owner words at (": ", "; ", ". ", ", "). The Go half is
services/internal/models/modelrecipe/plain/catalogue_go.txt, which a Go test writes the same way.
Usage: sentence_catalogue.py [--check]. --check fails when the stored file is not current."""

import ast
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[1]
OUT = ROOT / "services/internal/models/modelrecipe/plain/catalogue_py.txt"
SLOT = "{}"
SEPARATORS = re.compile(r": |; |\. |, ")
TWO_WORDS = re.compile(r"[A-Za-z]{2,}\W+[A-Za-z]{2,}")


def constants(tree: ast.AST) -> dict[str, str]:
    out = {}
    for node in ast.walk(tree):
        if isinstance(node, ast.Assign) and isinstance(node.value, ast.Constant):
            for t in node.targets:
                if isinstance(t, ast.Name) and isinstance(node.value.value, str):
                    out[t.id] = node.value.value
    return out


def template(node: ast.AST, consts: dict[str, str]) -> str | None:
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return node.value
    if isinstance(node, ast.Name) and node.id in consts:
        return consts[node.id]
    if isinstance(node, ast.JoinedStr):
        return "".join(v.value if isinstance(v, ast.Constant) else SLOT for v in node.values)
    if isinstance(node, ast.BinOp) and isinstance(node.op, ast.Add):
        left, right = template(node.left, consts), template(node.right, consts)
        if left is None and right is None:
            return None
        return (SLOT if left is None else left) + (SLOT if right is None else right)
    return None


def fold(part: str) -> str:
    """A fragment with a capital opening a word lowered, as the guard compares them; an acronym (CEAP) stays."""
    return part[:1].lower() + part[1:] if part[1:2].islower() else part


def fragments(text: str) -> list[str]:
    out = []
    for part in SEPARATORS.split(text.replace("\n", " ")):
        part = part.strip().rstrip(".").strip()
        if part and len(part) <= 300 and re.search(r"[A-Za-z]", part):
            out.append(fold(part))
    return out


def catalogue() -> str:
    found: set[str] = set()
    for path in sorted((ROOT / "jobs/src").rglob("*.py")):
        tree = ast.parse(path.read_text())
        consts = constants(tree)
        for node in ast.walk(tree):
            text = template(node, consts)
            if text is not None and TWO_WORDS.search(text):
                found.update(fragments(text))
    return "\n".join(sorted(found)) + "\n"


def main() -> int:
    text = catalogue()
    if "--check" in sys.argv:
        if not OUT.exists() or OUT.read_text() != text:
            print(f"{OUT.relative_to(ROOT)} is not current: run scripts/sentence_catalogue.py")
            return 1
        print(f"python sentence catalogue current: {text.count(chr(10))} fragment templates")
        return 0
    OUT.write_text(text)
    print(f"wrote {text.count(chr(10))} fragment templates to {OUT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
