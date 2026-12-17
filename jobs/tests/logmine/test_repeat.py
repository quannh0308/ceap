import gzip
import io
import json
from typing import Any

import pytest

from ceap_jobs.logmine import repeat

HDFS = (
    b"081109 203518 143 INFO dfs.DataNode: Receiving block blk_1\n"
    b"081110 000001 9 WARN x: y\nno date here\n"
)


class FakeS3:
    class exceptions:  # noqa: N801
        NoSuchKey = KeyError

    def __init__(self) -> None:
        self.objects: dict[str, bytes] = {}

    def put_object(self, Bucket: str, Key: str, Body: bytes) -> None:  # noqa: N803
        self.objects[f"{Bucket}/{Key}"] = Body

    def get_object(self, Bucket: str, Key: str) -> dict[str, Any]:  # noqa: N803
        return {"Body": io.BytesIO(self.objects[f"{Bucket}/{Key}"])}


def test_shift_moves_each_date_by_the_copy_and_keeps_the_rest() -> None:
    out = repeat.shift_lines(HDFS, 89).split(b"\n")
    assert out[0] == b"090206 203518 143 INFO dfs.DataNode: Receiving block blk_1"
    assert out[1].startswith(b"090207 000001")
    assert out[2] == b"no date here"
    assert repeat.shift_lines(HDFS, 0) == HDFS


def test_parts_split_on_line_ends_near_the_size() -> None:
    lines = [b"a" * 9 + b"\n"] * 25
    parts = list(repeat.split_parts(lines, part_bytes=100))
    assert [len(p) for p in parts] == [100, 100, 50]
    assert all(p.endswith(b"\n") for p in parts)
    assert repeat.count_lines(b"a\nb") == 2 and repeat.count_lines(b"") == 0


def test_batches_take_ten_copies_each_and_nine_in_all() -> None:
    assert list(repeat.batch_copies(1)) == list(range(10))
    assert list(repeat.batch_copies(9)) == list(range(80, 90))
    with pytest.raises(repeat.RepeatError):
        repeat.batch_copies(10)


def test_a_batch_writes_every_copy_of_every_part_and_reports_lines() -> None:
    s3 = FakeS3()
    repeat.write_source(s3, "b", [HDFS, HDFS], "abc")
    report = repeat.repeat_batch(
        s3, "b", 2, lambda tasks: [repeat.copy_part(s3, "b", t) for t in tasks]
    )
    assert report["files"] == 10 and report["lines"] == 60 and report["copies"][0] == 10
    copy = gzip.decompress(s3.objects["b/" + repeat.copy_key(2, 15, 1)])
    assert copy.startswith(b"081124 203518")
    assert json.loads(s3.objects["b/" + repeat.report_key(2)])["bytes"] == report["bytes"]
    assert repeat.copy_key(1, 3, 2) == "hdfs-1b/logs/batch=1/copy=03/part-00002.gz"


def test_a_source_of_the_wrong_size_is_refused(tmp_path: Any) -> None:
    class Landed(FakeS3):
        def download_file(self, bucket: str, key: str, path: str) -> None:
            with open(path, "wb") as f:
                f.write(b"short")

    with pytest.raises(repeat.RepeatError, match="5 bytes"):
        repeat.download(Landed(), "s3://landing/imports/x/HDFS_v1.zip", str(tmp_path / "z"))


def test_the_telco_network_log_is_written_on_aws_not_the_host(tmp_path: Any) -> None:
    s3 = FakeS3()
    got = repeat.write_telco_log(s3, "b", tmp_path)
    assert got["lines"] > 50_000 and s3.objects["b/" + repeat.TELCO_KEY].startswith(b"<")
