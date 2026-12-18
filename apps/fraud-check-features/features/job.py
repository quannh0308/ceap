from pathlib import Path
from typing import Any


def build(spark: Any, rows: Any, ctx: dict[str, Any]) -> Any:
    rows.createOrReplaceTempView("slot_input")
    sql = (Path(__file__).parent / "features.sql").read_text()
    return spark.sql(sql.replace("{{dataset}}", "slot_input"))
