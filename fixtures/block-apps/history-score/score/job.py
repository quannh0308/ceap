from typing import Any


def run(rows: list[dict[str, Any]], ctx: dict[str, Any]) -> dict[str, Any]:
    out = []
    for r in rows:
        past = float((r.get("features") or {}).get("past_orders") or 0)
        score = 0.7 * float(r.get("score") or 0) + 0.3 * min(1.0, past / 10)
        out.append({"unitKey": r["unitKey"], "score": round(min(1.0, max(0.0, score)), 6)})
    return {"rows": out, "report": {"scored": len(out), "note": "this number is the app's own"}}
