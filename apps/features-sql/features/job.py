from typing import Any


def build(spark: Any, rows: Any, ctx: dict[str, Any]) -> Any:
    rows.createOrReplaceTempView("slot_input")
    return spark.sql(ctx["config"]["sql"].replace("{{input}}", "slot_input"))
