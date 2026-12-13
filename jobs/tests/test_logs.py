import io
import json
import logging

from hypothesis import given
from hypothesis import strategies as st

from ceap_jobs.logs import configure_logging


def read_lines(buf: io.StringIO) -> list[dict[str, object]]:
    return [json.loads(line) for line in buf.getvalue().splitlines()]


def test_lines_are_json_with_the_run_id() -> None:
    buf = io.StringIO()
    configure_logging("run-1", buf)
    logging.getLogger("ceap.gaps").info("found %d", 3, extra={"fields": {"program": "p"}})
    line = read_lines(buf)[0]
    assert line["runId"] == "run-1"
    assert line["msg"] == "found 3"
    assert line["program"] == "p"
    assert line["logger"] == "ceap.gaps"


def test_errors_and_no_run_id() -> None:
    buf = io.StringIO()
    configure_logging(None, buf)
    try:
        raise ValueError("boom")
    except ValueError:
        logging.getLogger("ceap.x").exception("failed")
    line = read_lines(buf)[0]
    assert "runId" not in line
    assert "boom" in str(line["error"])


@given(st.text(min_size=1, max_size=30), st.lists(st.text(max_size=20), min_size=1, max_size=10))
def test_every_line_carries_the_run_id(run_id: str, messages: list[str]) -> None:
    buf = io.StringIO()
    configure_logging(run_id, buf)
    for m in messages:
        logging.getLogger("ceap.p").info(m)
    assert all(line["runId"] == run_id for line in read_lines(buf))
