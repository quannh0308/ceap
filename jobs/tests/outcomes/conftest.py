from datetime import date, datetime

from pyspark.sql import DataFrame, SparkSession

GAP_SCHEMA = (
    "run_id string, program string, program_version int, run_day date, gap_id string, "
    "subject string"
)
ACTION_SCHEMA = (
    "run_id string, program string, gap_id string, subject string, kind string, status string, "
    "dry_run boolean, chosen_at timestamp, executed_at timestamp, arm string"
)
RESULT_SCHEMA = (
    "program string, gap_id string, kind string, source string, captured_at timestamp, "
    "action_id string"
)
SNAPSHOT_SCHEMA = "subject string, seen_on date"
RUN = "01JF3Q8M6Y4K2T9W0B5N7C1D2E"
RUN_DAY = date(2026, 12, 1)
CHOSEN = datetime(2026, 12, 1, 9)

Gap = tuple[str, str, int, date, str, str]
Action = tuple[str, str, str, str, str, str, bool, datetime, datetime | None, str | None]
Result = tuple[str, str, str, str, datetime, str | None]


def build_gap(gap_id: str, run_id: str = RUN, program: str = "review-request") -> Gap:
    return (run_id, program, 1, RUN_DAY, gap_id, f"s-{gap_id}")


def build_action(
    gap_id: str,
    arm: str = "treated",
    kind: str = "ask",
    executed: datetime | None = CHOSEN,
    run_id: str = RUN,
) -> Action:
    status = "held_out" if arm == "holdout" else "executed"
    return (
        run_id,
        "review-request",
        gap_id,
        f"s-{gap_id}",
        kind,
        status,
        False,
        CHOSEN,
        executed,
        arm,
    )


def build_result(gap_id: str, at: datetime, kind: str = "ask", source: str = "person") -> Result:
    return ("review-request", gap_id, kind, source, at, None)


def build_frames(
    spark: SparkSession, gaps: list[Gap], actions: list[Action], results: list[Result]
) -> tuple[DataFrame, DataFrame, DataFrame]:
    return (
        spark.createDataFrame(gaps, GAP_SCHEMA),
        spark.createDataFrame(actions, ACTION_SCHEMA),
        spark.createDataFrame(results, RESULT_SCHEMA),
    )


def collect_by_gap(df: DataFrame) -> dict[str, dict[str, object]]:
    return {row["gap_id"]: row.asDict() for row in df.collect()}
