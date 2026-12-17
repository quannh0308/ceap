import csv
from datetime import datetime, timedelta
from pathlib import Path

from ceap_jobs.data.__main__ import main
from ceap_jobs.data.telco import SESSIONS, SUBSCRIBERS, write_telco
from ceap_jobs.logmine.formats import detect_format, parse_line


def read(path: Path) -> list[dict[str, str]]:
    with path.open() as f:
        return list(csv.DictReader(f))


def test_the_telco_fixture_is_dated_seeded_and_writes_syslog_events(tmp_path: Path) -> None:
    paths = write_telco(tmp_path / "a")
    subs = read(tmp_path / "a" / "telco_subscribers.csv")
    assert len(subs) == SUBSCRIBERS and len(read(tmp_path / "a" / "telco_sessions.csv")) == SESSIONS
    churned = [s for s in subs if s["churned"] == "1"]
    assert 0.06 < len(churned) / SUBSCRIBERS < 0.10 and all(s["churn_date"] for s in churned)
    assert all(not s["churn_date"] for s in subs if s["churned"] == "0")
    lines = (tmp_path / "a" / "telco_network.log").read_text().splitlines()
    assert detect_format(lines) == "syslog5424"
    first = parse_line(lines[0], "syslog5424", 2025)
    assert first.event and first.fields["cell"].startswith("C") and first.time
    write_telco(tmp_path / "b")
    assert [p.read_bytes() for p in paths] == [
        (tmp_path / "b" / p.name).read_bytes() for p in paths
    ]


def test_complaints_follow_a_cells_error_events_within_7_days(tmp_path: Path) -> None:
    write_telco(tmp_path)
    errors: dict[str, list[datetime]] = {}
    for line in (tmp_path / "telco_network.log").read_text().splitlines():
        p = parse_line(line, "syslog5424", 2025)
        if p.event in {"LINK_DOWN", "CALL_DROP", "HANDOVER_FAIL"} and p.time:
            errors.setdefault(p.fields["cell"], []).append(p.time.replace(tzinfo=None))
    complaints = read(tmp_path / "telco_complaints.csv")
    week = timedelta(days=7)

    def after_errors(c: dict[str, str]) -> bool:
        at = datetime.fromisoformat(c["complaint_time"])
        return any(timedelta(0) <= at - t <= week for t in errors.get(c["cell_id"], []))

    near = sum(after_errors(c) for c in complaints)
    assert near / len(complaints) > 0.5


def test_the_cli_writes_the_telco_tables(tmp_path: Path, capsys: object) -> None:
    main(["telco", str(tmp_path)])
    assert (tmp_path / "telco_cells.csv").exists() and (tmp_path / "telco_plans.csv").exists()
