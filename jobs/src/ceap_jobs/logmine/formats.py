import json
import re
from collections import Counter
from dataclasses import dataclass, field
from datetime import UTC, datetime

DETECT_LINES = 200
LEVELS = {"TRACE", "DEBUG", "INFO", "NOTICE", "WARN", "WARNING", "ERROR", "FATAL", "CRITICAL"}
SYSLOG_5424 = re.compile(r"^<(\d{1,3})>1 (\S+) (\S+) (\S+) (\S+) (\S+) (-|\[.*?\]) ?(.*)$")
SYSLOG_3164 = re.compile(
    r"^(?:<(\d{1,3})>)?([A-Z][a-z]{2} [ \d]\d \d\d:\d\d:\d\d) (\S+) ([^:\[\s]+)(?:\[\d+\])?: ?(.*)$"
)
ISO_TIME = re.compile(
    r"^\[?(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2})(?:[.,](\d+))?(Z|[+-]\d{2}:?\d{2})?\]?\s+"
)
COMPACT_TIME = re.compile(r"^(\d{6}) (\d{6})\s+")
PID = re.compile(r"^\d+\s+")
JSON_MESSAGE = ("message", "msg", "log")
JSON_TIME = ("time", "timestamp", "@timestamp", "ts")
JSON_EVENT = ("event", "type")
SD_PARAM = re.compile(r'([\w.-]+)="((?:[^"\\]|\\.)*)"')
SYSLOG_SEVERITY = ("EMERG", "ALERT", "CRIT", "ERROR", "WARN", "NOTICE", "INFO", "DEBUG")


@dataclass
class Parsed:
    content: str
    time: datetime | None = None
    host: str | None = None
    level: str | None = None
    app: str | None = None
    event: str | None = None
    fields: dict[str, str] = field(default_factory=dict)


def detect_format(lines: list[str]) -> str:
    votes: Counter[str] = Counter()
    for line in lines[:DETECT_LINES]:
        if not line.strip():
            continue
        votes[classify(line)] += 1
    if not votes:
        return "plain"
    return sorted(votes.items(), key=lambda kv: (-kv[1], kv[0]))[0][0]


def classify(line: str) -> str:
    if line.startswith("{"):
        try:
            if isinstance(json.loads(line), dict):
                return "jsonl"
        except ValueError:
            pass
    if SYSLOG_5424.match(line):
        return "syslog5424"
    if SYSLOG_3164.match(line):
        return "syslog3164"
    return "plain"


def parse_line(line: str, fmt: str, year: int, time_field: str | None = None) -> Parsed:
    if fmt == "jsonl":
        return parse_json(line, time_field) or parse_plain(line)
    if fmt == "syslog5424":
        return parse_5424(line) or parse_plain(line)
    if fmt == "syslog3164":
        return parse_3164(line, year) or parse_plain(line)
    return parse_plain(line)


def parse_iso(text: str) -> datetime | None:
    try:
        t = datetime.fromisoformat(text.replace("Z", "+00:00"))
    except ValueError:
        return None
    return t.replace(tzinfo=UTC) if t.tzinfo is None else t.astimezone(UTC)


def parse_json(line: str, time_field: str | None) -> Parsed | None:
    try:
        doc = json.loads(line)
    except ValueError:
        return None
    if not isinstance(doc, dict):
        return None
    flat = {str(k): v if isinstance(v, str) else json.dumps(v) for k, v in doc.items()}
    message = next((flat.pop(k) for k in JSON_MESSAGE if k in flat), "")
    time_keys = (time_field,) if time_field else JSON_TIME
    raw_time = next((flat.pop(k) for k in time_keys if k and k in flat), None)
    level = flat.pop("level", None)
    return Parsed(
        content=message,
        time=parse_iso(raw_time) if raw_time else None,
        host=flat.pop("host", None),
        level=level.upper() if level else None,
        event=next((flat.pop(k) for k in JSON_EVENT if k in flat), None),
        fields=flat,
    )


def parse_5424(line: str) -> Parsed | None:
    m = SYSLOG_5424.match(line)
    if not m:
        return None
    pri, ts, host, app = int(m.group(1)), m.group(2), m.group(3), m.group(4)
    fields = dict(SD_PARAM.findall(m.group(7)))
    return Parsed(
        content=m.group(8),
        time=None if ts == "-" else parse_iso(ts),
        host=None if host == "-" else host,
        level=SYSLOG_SEVERITY[pri % 8],
        app=None if app == "-" else app,
        event=next((fields.pop(k) for k in JSON_EVENT if k in fields), None),
        fields=fields,
    )


def parse_3164(line: str, year: int) -> Parsed | None:
    m = SYSLOG_3164.match(line)
    if not m:
        return None
    try:
        t = datetime.strptime(f"{year} {m.group(2)}", "%Y %b %d %H:%M:%S").replace(tzinfo=UTC)
    except ValueError:
        t = None
    level = SYSLOG_SEVERITY[int(m.group(1)) % 8] if m.group(1) else None
    return Parsed(content=m.group(5), time=t, host=m.group(3), level=level, app=m.group(4))


def parse_plain(line: str) -> Parsed:
    rest, t = line, None
    if m := ISO_TIME.match(rest):
        t = parse_iso(m.group(1).replace(" ", "T") + (m.group(3) or ""))
        rest = rest[m.end() :]
    elif m := COMPACT_TIME.match(rest):
        try:
            t = datetime.strptime(m.group(1) + m.group(2), "%y%m%d%H%M%S").replace(tzinfo=UTC)
        except ValueError:
            t = None
        rest = rest[m.end() :]
    if t is not None and (m := PID.match(rest)):
        rest = rest[m.end() :]
    level = None
    head, _, tail = rest.partition(" ")
    if head.strip("[]:").upper() in LEVELS:
        level, rest = head.strip("[]:").upper(), tail
    return Parsed(content=rest.strip(), time=t, level=level)
