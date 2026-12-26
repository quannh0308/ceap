"""A scan, by structure, of every BlockError's words. They may hold string literals and CEAP's own
values (names, states, counts, CEAP's stored files) only; a call's result, or a subscript or .get()
of one, is a reply CEAP did not write and fails the scan."""

import ast
import pathlib
from collections.abc import Sequence

SAFE_CALLS = {"len", "int", "float", "round", "min", "max", "sum", "abs", "sorted", "bool", "str"}
SAFE_CALLS |= {"repr", "list", "enumerate", "range", "zip", "set", "dict", "tuple"}
OWN_READS = {"read_json", "main_input", "output_of", "read_bytes"}
OWN_ERRORS = {"TrainError", "CandidateError", "BlockError"}


def call_name(e: ast.Call) -> str:
    return str(getattr(e.func, "id", None) or getattr(e.func, "attr", ""))


def own_error(handler: ast.ExceptHandler) -> bool:
    t = handler.type
    names = t.elts if isinstance(t, ast.Tuple) else [t]
    return all(getattr(n, "attr", getattr(n, "id", "")) in OWN_ERRORS for n in names if n)


def targets(n: ast.AST) -> list[tuple[ast.AST, ast.AST]]:
    """The (target, value) pairs an assignment or a loop binds."""
    if isinstance(n, ast.Assign):
        return [(t, n.value) for t in n.targets]
    if isinstance(n, ast.AnnAssign) and n.value is not None:
        return [(n.target, n.value)]
    if isinstance(n, (ast.For, ast.comprehension)):
        return [(n.target, n.iter)]
    return []


class Fn:
    """One function's own names: its parameters, the names it binds and what it binds them to."""

    def __init__(self, fn: ast.FunctionDef | ast.AsyncFunctionDef, own_funcs: set[str]) -> None:
        args = fn.args
        self.params = {a.arg for a in args.args + args.kwonlyargs + args.posonlyargs}
        self.own_funcs = own_funcs
        nodes = list(ast.walk(fn))
        handlers = [n for n in nodes if isinstance(n, ast.ExceptHandler) and n.name]
        self.own_errs = {h.name for h in handlers if own_error(h)}
        self.bound: dict[str, list[ast.AST]] = {}
        for target, value in (p for n in nodes for p in targets(n)):
            for x in ast.walk(target):
                if isinstance(x, ast.Name):
                    self.bound.setdefault(x.id, []).append(value)

    def from_call(self, e: ast.AST, seen: frozenset[str]) -> bool:
        """Whether a value was read out of what a call returned, as a service's reply is."""
        if isinstance(e, ast.Call):
            name = call_name(e)
            if name in SAFE_CALLS:
                return any(self.from_call(a, seen) for a in e.args)
            return name not in OWN_READS
        if isinstance(e, (ast.Subscript, ast.Attribute)):
            return self.from_call(e.value, seen)
        if isinstance(e, ast.Name) and e.id not in seen | self.params:
            return any(self.from_call(v, seen | {e.id}) for v in self.bound.get(e.id, []))
        return False

    def name(self, e: ast.Name, seen: frozenset[str]) -> str | None:
        if e.id in self.own_errs | seen | self.params:
            return None
        for v in self.bound.get(e.id, []):
            if b := self.bad(v, seen | {e.id}):
                return f"{e.id} = {b}"
        return None

    def read(self, e: ast.AST, base: ast.AST, seen: frozenset[str]) -> str | None:
        return ast.unparse(e)[:90] if self.from_call(base, seen) else None

    def call(self, e: ast.Call, seen: frozenset[str]) -> str | None:
        name = call_name(e)
        if name == "get" and isinstance(e.func, ast.Attribute):
            return self.read(e, e.func.value, seen)
        if name in self.own_funcs or name == "count":
            return None
        joins = name == "join" and isinstance(getattr(e.func, "value", None), ast.Constant)
        if name in SAFE_CALLS or joins:
            return self.first(e.args, seen)
        return ast.unparse(e)[:90]

    def first(self, kids: Sequence[ast.AST], seen: frozenset[str]) -> str | None:
        return next((b for k in kids if (b := self.bad(k, seen))), None)

    def bad(self, e: ast.AST, seen: frozenset[str] = frozenset()) -> str | None:
        """The first part of a BlockError's words CEAP did not write, or None."""
        if isinstance(e, ast.Constant):
            return None
        if isinstance(e, ast.Name):
            return self.name(e, seen)
        if isinstance(e, ast.Subscript):
            return self.read(e, e.value, seen)
        if isinstance(e, ast.Call):
            return self.call(e, seen)
        if isinstance(e, ast.Attribute):
            return (
                self.bad(e.value, seen) if isinstance(e.value, (ast.Call, ast.Subscript)) else None
            )
        kids = parts(e)
        return ast.unparse(e)[:90] if kids is None else self.first(kids, seen)


def parts(e: ast.AST) -> Sequence[ast.AST] | None:
    """The parts a words expression is built from, or None for a shape the scan does not know."""
    if isinstance(e, ast.Dict):
        return [k for k in e.keys if k is not None] + e.values
    shapes = {
        ast.JoinedStr: "values", ast.FormattedValue: "value", ast.Tuple: "elts", ast.List: "elts",
        ast.Set: "elts", ast.BoolOp: "values", ast.GeneratorExp: "elt", ast.ListComp: "elt",
    }  # fmt: skip
    if type(e) in shapes:
        got = getattr(e, shapes[type(e)])
        return got if isinstance(got, list) else [got]
    if isinstance(e, ast.BinOp):
        return [e.left, e.right]
    if isinstance(e, ast.IfExp):
        return [e.body, e.orelse]
    return None


def functions(tree: ast.AST) -> list[ast.FunctionDef | ast.AsyncFunctionDef]:
    return [n for n in ast.walk(tree) if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef))]


def scan(src: pathlib.Path) -> list[str]:
    trees = {p: ast.parse(p.read_text()) for p in sorted(pathlib.Path(src).rglob("*.py"))}
    own_funcs = {f.name for t in trees.values() for f in functions(t)}
    out = set()
    for path, tree in trees.items():
        for fn in functions(tree):
            f = Fn(fn, own_funcs)
            calls = [n for n in ast.walk(fn) if isinstance(n, ast.Call)]
            for n in calls:
                if call_name(n) == "BlockError" and n.args and (b := f.bad(n.args[0])):
                    out.add(f"{path.relative_to(src).as_posix()}:{n.lineno}: {b}")
    return sorted(out)
