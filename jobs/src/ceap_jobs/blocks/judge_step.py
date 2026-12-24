import json
from typing import Any

from ceap_jobs.blocks.run import Context, Result

NOT_BUILT = "the judge step is not built yet in milestone 51, so this candidate was not judged"


def candidates_of(ctx: Context) -> list[dict[str, Any]]:
    raw = getattr(ctx.args, "candidates", "") or "[]"
    found = json.loads(raw)
    return [c for c in found if isinstance(c, dict)]


def run_judge(ctx: Context) -> Result:
    backend = json.loads(getattr(ctx.args, "backend", "") or "{}")
    judged = []
    for c in candidates_of(ctx):
        status = str(c.get("status") or "failed")
        reason = str(c.get("reason") or "")
        if status == "fit":
            status, reason = "not_judged", NOT_BUILT
        judged.append(
            {
                "id": str(c.get("id", "")),
                "learner": str(c.get("learner", "")),
                "backend": str(c.get("backend", "")),
                "status": status,
                "reason": reason,
                "costUsd": float(c.get("costUsd") or 0.0),
                "billableS": int(c.get("billableS") or 0),
            }
        )
    measured = {"kind": "candidates", "candidates": judged, "winner": ""}
    words = (
        f"Read {len(judged)} candidates; none was judged, because the judge step is not built yet."
    )
    data = {"model": [], "backend": backend, "candidates": judged, "measured": measured}
    return Result(words, data, (len(judged), 0, len(judged)), ctx.glue_cost())
