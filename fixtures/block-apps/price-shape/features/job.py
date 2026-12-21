import math
from typing import Any


def run(rows: list[dict[str, Any]], ctx: dict[str, Any]) -> dict[str, Any]:
    out = []
    for r in rows:
        price = r.get("r_price")
        hour = r.get("t_hour")
        out.append({
            "unitKey": r["unitKey"],
            "log_price": None if price is None else math.log1p(max(float(price), 0.0)),
            "cheap": None if price is None else float(float(price) < 1.0),
            "evening": None if hour is None else float(float(hour) >= 17),
        })
    return {"rows": out, "report": {"rows": len(out)}}
