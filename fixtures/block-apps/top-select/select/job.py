import math
from typing import Any


def run(rows: list[dict[str, Any]], ctx: dict[str, Any]) -> dict[str, Any]:
    n = int((ctx.get("settings") or {}).get("n") or 100)

    def weight(r: dict[str, Any]) -> float:
        return float(r.get("score") or 0) * (1 + 0.1 * math.log1p(float(r.get("rows") or 0)))

    ranked = sorted(rows, key=lambda r: (-weight(r), r["unitKey"]))[:n]
    picks = [
        {"unitKey": r["unitKey"], "rank": i + 1, "reason": "high score and long history"}
        for i, r in enumerate(ranked)
    ]
    return {"rows": picks, "report": {"picked": len(picks), "note": "this number is the app's own"}}
