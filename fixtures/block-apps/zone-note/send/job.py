from typing import Any


def run(rows: list[dict[str, Any]], ctx: dict[str, Any]) -> dict[str, Any]:
    out = []
    for r in rows:
        rides = round(float(r.get("score") or 0))
        hour = int(r.get("hour") or 0)
        out.append({"unitKey": r["unitKey"], "message": f"Zone {r.get('zone')} expects about {rides} rides at {hour:02d}:00."})
    return {"rows": out}
