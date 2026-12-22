import argparse
import json

from pyspark.sql import SparkSession

from ceap_jobs.cube.plan import Plan, read_plan
from ceap_jobs.find.changes.find import Row, find_changes
from ceap_jobs.find.changes.roles import TOTAL_GRAINS, first, roles_of, shape_of
from ceap_jobs.find.changes.sources import grains_of, read_frames, sum_keys_of
from ceap_jobs.find.common import (
    BODIES,
    StateTable,
    open_session,
    parse_run,
    read_grain,
    record_run,
    spark_schema,
    write_finder,
)

FINDER = "changes"
NO_TIME = "the cube has no calendar day, so there is no series to find a change in"
READINGS = (
    "these are weather readings: a change in how many readings a day there are says how the station kept "
    "its records, not what the weather did, so CEAP does not look for one"
)


def read_plan_arg(argv: list[str]) -> Plan | None:
    parser = argparse.ArgumentParser(add_help=False)
    parser.add_argument("--plan", default="")
    args, _ = parser.parse_known_args(argv)
    return read_plan(json.loads(args.plan)) if args.plan else None


def to_tuple(row: Row) -> tuple[object, ...]:
    return tuple(row.get(n) for n, _ in BODIES[FINDER])


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> int:
    job_run, args = parse_run(argv, FINDER)
    plan = read_plan_arg(argv)
    session = spark or open_session(job_run, args)
    grains = grains_of(session, job_run)
    total = first(TOTAL_GRAINS.get(shape_of(grains, plan), ()), grains)
    keys = sum_keys_of(read_grain(session, job_run, total)) if total else set()
    roles = roles_of(grains, keys, plan)
    if roles is None:
        record_run(db, job_run, None, 0, NO_TIME)
        return 0
    if roles.shape == "measurement":
        record_run(db, job_run, None, 0, READINGS)
        return 0
    found = find_changes(read_frames(session, job_run, roles), roles)
    if found.skip or found.judge is None:
        record_run(db, job_run, None, 0, found.skip)
        return 0
    df = session.createDataFrame(
        [to_tuple(r) for r in found.rows], schema=spark_schema(BODIES[FINDER])
    )
    written = write_finder(session, df, job_run, found.judge)
    record_run(db, job_run, found.judge, written)
    return written
