import gzip
import json
from pathlib import Path

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.logmine import job
from ceap_jobs.logmine.job import Settings, Store, first_pass, second_pass, source_name

KEY = b"k"


def memory_store() -> tuple[Store, dict[str, bytes]]:
    data: dict[str, bytes] = {}
    return Store(lambda u: data.get(u), lambda u, b: data.__setitem__(u, b)), data


def write_hdfs(path: Path, start: int, n: int) -> str:
    lines = []
    for i in range(start, start + n):
        t = f"081109 2035{i % 60:02d}"
        ip = f"10.0.0.{i % 200}:5{i % 9}"
        lines.append(f"{t} 148 INFO dfs.DataNode: Receiving block blk_{i} src: /{ip}")
        lines.append(f"{t} 149 INFO dfs.FSNamesystem: BLOCK* allocate blk_{i} for /user/f{i}/part")
        if i % 10 == 0:
            lines.append(f"081110 1000{i % 60:02d} 150 WARN dfs.DataNode: Got error for user{i}")
    with gzip.open(path, "wt") as f:
        f.write("\n".join(lines) + "\n")
    return str(path)


def settings(tmp: Path, run: int) -> Settings:
    staging = str(tmp / f"run{run}") + "/"
    return Settings("logs_demo", run, staging, str(tmp / "state" / "drain3.state"), KEY, 2026)


def read_events(
    spark: SparkSession, staging: str, data: dict[str, bytes]
) -> list[dict[str, object]]:
    dirs = json.loads(data[staging + "events.json"])["files"]
    rows = spark.read.parquet(*dirs).collect()
    return sorted(
        (r.asDict() for r in rows), key=lambda r: json.dumps(r, default=str, sort_keys=True)
    )


def test_first_run_learns_templates_and_writes_typed_hashed_rows(
    spark: SparkSession, tmp_path: Path
) -> None:
    files = [write_hdfs(tmp_path / "HDFS.log.part-00001.gz", 0, 300)]
    store, data = memory_store()
    s = settings(tmp_path, 1)
    s.formats = job.detect_formats(spark, files)
    report = first_pass(spark, files, s, store)
    assert report.lines == 630
    assert report.first_matched == 0
    assert report.templates == 3
    assert report.other_lines == 0
    rows = read_events(spark, s.staging, data)
    assert len(rows) == 630
    block = next(r for r in rows if r["param_types"] == "NUM,IP,NUM")
    assert block["source"] == "HDFS.log"
    assert block["level"] == "INFO"
    assert str(block["event_type"]).startswith("dfs.DataNode: Receiving block blk_<NUM>")
    assert len(str(block["param_2"])) == 64
    templates = json.loads(data[s.staging + "templates.json"])
    assert sum(t["count"] for t in templates.values()) == 630


def test_a_rerun_gives_the_same_ids_and_rows_and_a_later_run_keeps_ids(
    spark: SparkSession, tmp_path: Path
) -> None:
    files = [write_hdfs(tmp_path / "a.log.gz", 0, 200)]
    store, data = memory_store()
    s1 = settings(tmp_path, 1)
    s1.formats = job.detect_formats(spark, files)
    first_pass(spark, files, s1, store)
    rows1 = read_events(spark, s1.staging, data)
    again = settings(tmp_path, 1)
    again.staging = str(tmp_path / "rerun") + "/"
    again.formats = s1.formats
    first_pass(spark, files, again, store)
    assert read_events(spark, again.staging, data) == rows1
    data[s1.state_uri] = data[s1.staging + "drain3.state"]
    data[str(tmp_path / "state" / "columns.json")] = data[s1.staging + "columns.json"]
    later = [write_hdfs(tmp_path / "b.log.gz", 500, 100)]
    s2 = settings(tmp_path, 2)
    s2.formats = job.detect_formats(spark, later)
    report = first_pass(spark, later, s2, store)
    assert report.first_matched == report.lines
    assert report.sample_lines == 0
    ids1 = {r["template_id"] for r in rows1}
    assert {r["template_id"] for r in read_events(spark, s2.staging, data)} <= ids1


def test_second_pass_mines_the_stored_other_lines(
    spark: SparkSession, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    files = [write_hdfs(tmp_path / "c.log.gz", 0, 50)]
    store, data = memory_store()
    s = settings(tmp_path, 1)
    s.formats = job.detect_formats(spark, files)
    monkeypatch.setattr(job, "RUN_CAP", 2)
    first = first_pass(spark, files, s, store)
    assert first.sample_lines == 2
    assert json.loads(first.to_json())["secondPass"] is True
    report = second_pass(spark, s, store)
    assert report.lines == first.other_lines
    assert report.other_lines == 0
    assert json.loads(data[s.staging + "templates.json"]).get("other", {"count": 0})["count"] == 0
    assert len(read_events(spark, s.staging, data)) == first.lines


def test_json_lines_keep_top_keys_and_extra(spark: SparkSession, tmp_path: Path) -> None:
    path = tmp_path / "app.jsonl"
    path.write_text(
        "\n".join(
            json.dumps(
                {
                    "time": f"2026-01-01T00:00:0{i % 9}Z",
                    "msg": f"paid order {i}",
                    "level": "info",
                    "user": f"u{i}",
                    "event": "pay",
                }
            )
            for i in range(40)
        )
        + "\n"
    )
    store, data = memory_store()
    s = settings(tmp_path, 1)
    s.formats = job.detect_formats(spark, [str(path)])
    assert s.formats == {str(path): "jsonl"}
    first_pass(spark, [str(path)], s, store)
    rows = read_events(spark, s.staging, data)
    assert {r["event_type"] for r in rows} == {"pay"}
    assert str(rows[0]["j_user"]).startswith("u")


def test_source_names_drop_dates_and_part_numbers() -> None:
    assert source_name("s3://b/logwork/d/1/in/HDFS.log.part-00001.gz", None) == "HDFS.log"
    assert source_name("s3://b/imports/d/1/data/app__2026-01-02.log.gz", None) == "app.log"
    assert source_name("s3://b/x/HDFS.log.part-00003.gz", None) == "HDFS.log"
    assert source_name("anything", "sshd") == "sshd"
