import csv
from pathlib import Path

import pytest

from ceap_jobs.logmine import bench
from ceap_jobs.logmine.accuracy import group_lines, grouping_accuracy

FIXTURES = Path(__file__).parent / "fixtures"
FILES = ("app.jsonl", "system.log", "plain.log")


def test_grouping_accuracy_counts_only_exact_groups() -> None:
    assert grouping_accuracy(["a", "a", "b"], ["x", "x", "y"]) == 1.0
    assert grouping_accuracy(["a", "a", "a"], ["x", "x", "y"]) == 0.0
    assert grouping_accuracy(["a", "b", "c", "c"], ["x", "x", "y", "y"]) == 0.5
    with pytest.raises(ValueError, match="same lines"):
        grouping_accuracy(["a"], [])


def test_the_labelled_fixture_groups_at_095_or_more() -> None:
    files = {name: (FIXTURES / name).read_text().splitlines() for name in FILES}
    with (FIXTURES / "labels.csv").open() as f:
        truth = {(r["file"], int(r["line"])): r["template"] for r in csv.DictReader(f)}
    assert len(truth) >= 600 and {f for f, _ in truth} == set(FILES)
    predicted = group_lines(files)
    keys = sorted(truth)
    score = grouping_accuracy([predicted[k] for k in keys], [truth[k] for k in keys])
    assert score >= 0.95, f"grouping accuracy {score:.3f} on {len(keys)} lines"


def test_the_bench_scores_a_sample_from_its_folder(tmp_path: Path) -> None:
    rows = ["LineId,Content,EventId"]
    rows += [f"{i},Receiving block blk_{i} from 10.0.0.{i % 9 + 1},E1" for i in range(20)]
    rows += [f"{i},PacketResponder {i % 3} terminating,E2" for i in range(20)]
    (tmp_path / "HDFS_2k.log_structured.csv").write_text("\n".join(rows) + "\n")
    contents, events = bench.read_sample("HDFS", tmp_path)
    assert len(contents) == 40 and bench.score(contents, events) == 1.0
    assert len(bench.PUBLISHED) == 16
    assert round(sum(bench.PUBLISHED.values()) / 16, 3) == 0.865
