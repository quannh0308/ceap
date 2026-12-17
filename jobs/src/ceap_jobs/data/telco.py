import csv
import random
from datetime import datetime, timedelta
from pathlib import Path

SUBSCRIBERS = 5000
SESSIONS = 200_000
CELLS = 40
CHURN_SHARE = 0.08
START = datetime(2025, 1, 1)
DAYS = 365
PLANS = [("P10", "Basic 10 GB", 15), ("P30", "Plus 30 GB", 25), ("P99", "Unlimited", 45)]
EVENTS = [
    ("LINK_DOWN", 3, "link {iface} down on cell {cell} after {n} seconds"),
    ("CALL_DROP", 3, "call dropped on cell {cell} after {n} seconds"),
    ("HANDOVER_FAIL", 4, "handover from cell {cell} failed with cause {n}"),
    ("HIGH_LOAD", 4, "cell {cell} load at {n} percent"),
    ("LINK_UP", 6, "link {iface} up on cell {cell}"),
    ("HEARTBEAT", 6, "cell {cell} heartbeat ok in {n} ms"),
]
ERRORS = {"LINK_DOWN", "CALL_DROP", "HANDOVER_FAIL"}
EVENTS_PER_DAY = 160
OUTAGES = 30
COMPLAINT_SHARE = 0.03


def cell_id(i: int) -> str:
    return f"C{i:02d}"


def write_csv(path: Path, header: list[str], rows: list[list[str]]) -> Path:
    with path.open("w", newline="") as f:
        out = csv.writer(f)
        out.writerow(header)
        out.writerows(rows)
    return path


def make_subscribers(rng: random.Random) -> tuple[list[list[str]], list[str]]:
    rows, homes = [], []
    for i in range(SUBSCRIBERS):
        signup = START - timedelta(days=rng.randrange(900))
        churn = ""
        if rng.random() < CHURN_SHARE:
            churn = (START + timedelta(days=rng.randrange(DAYS))).date().isoformat()
        home = cell_id(rng.randrange(CELLS))
        homes.append(home)
        plan = rng.choice(PLANS)[0]
        device = f"D{rng.randrange(10**9):09d}"
        rows.append(
            [
                f"S{i:05d}",
                plan,
                signup.date().isoformat(),
                device,
                home,
                "1" if churn else "0",
                churn,
            ]
        )
    return rows, homes


def make_sessions(rng: random.Random, homes: list[str]) -> list[list[str]]:
    rows = []
    for i in range(SESSIONS):
        sub = rng.randrange(SUBSCRIBERS)
        cell = homes[sub] if rng.random() < 0.8 else cell_id(rng.randrange(CELLS))
        start = START + timedelta(seconds=rng.randrange(DAYS * 86400))
        rows.append(
            [
                f"X{i:06d}",
                f"S{sub:05d}",
                cell,
                start.isoformat(),
                str(rng.randrange(5, 3600)),
                f"{rng.random() * 500:.1f}",
            ]
        )
    return rows


def make_network(rng: random.Random) -> tuple[list[str], list[tuple[str, datetime]]]:
    outages = [
        (cell_id(rng.randrange(CELLS)), START + timedelta(days=rng.randrange(DAYS)))
        for _ in range(OUTAGES)
    ]
    picks = [e for e in EVENTS if e[0] not in ERRORS]
    events = []
    for day in range(DAYS):
        for _ in range(EVENTS_PER_DAY):
            events.append(
                (
                    rng.choice(picks),
                    cell_id(rng.randrange(CELLS)),
                    START + timedelta(days=day, seconds=rng.randrange(86400)),
                )
            )
    for cell, when in outages:
        for _ in range(rng.randrange(20, 60)):
            kind = rng.choice([e for e in EVENTS if e[0] in ERRORS])
            events.append((kind, cell, when + timedelta(seconds=rng.randrange(6 * 3600))))
    events.sort(key=lambda e: e[2])
    lines = []
    for (name, severity, text), cell, when in events:
        message = text.format(cell=cell, iface=f"eth{rng.randrange(4)}", n=rng.randrange(1, 900))
        host = f"bts-{cell.lower()}"
        stamp = when.strftime("%Y-%m-%dT%H:%M:%SZ")
        sd = f'[net cell="{cell}" event="{name}"]'
        lines.append(
            f"<{8 + severity}>1 {stamp} {host} netmon {rng.randrange(100, 999)} - {sd} {message}"
        )
    return lines, outages


def make_complaints(
    rng: random.Random, homes: list[str], outages: list[tuple[str, datetime]]
) -> list[list[str]]:
    rows = []
    for cell, when in outages:
        for sub, home in enumerate(homes):
            if home == cell and rng.random() < COMPLAINT_SHARE * 10:
                at = when + timedelta(hours=rng.randrange(1, 7 * 24))
                rows.append(
                    [f"S{sub:05d}", cell, at.isoformat(), rng.choice(["app", "call", "shop"])]
                )
    for _ in range(int(SUBSCRIBERS * COMPLAINT_SHARE)):
        sub = rng.randrange(SUBSCRIBERS)
        at = START + timedelta(seconds=rng.randrange(DAYS * 86400))
        rows.append(
            [f"S{sub:05d}", homes[sub], at.isoformat(), rng.choice(["app", "call", "shop"])]
        )
    rows.sort(key=lambda r: r[2])
    return [[f"K{i:05d}", *r] for i, r in enumerate(rows)]


def write_telco(out_dir: Path, seed: int = 42) -> list[Path]:
    rng = random.Random(seed)
    out_dir.mkdir(parents=True, exist_ok=True)
    subscribers, homes = make_subscribers(rng)
    sessions = make_sessions(rng, homes)
    network, outages = make_network(rng)
    complaints = make_complaints(rng, homes, outages)
    log = out_dir / "telco_network.log"
    log.write_text("\n".join(network) + "\n")
    return [
        write_csv(
            out_dir / "telco_subscribers.csv",
            [
                "subscriber_id",
                "plan",
                "signup_date",
                "device_id",
                "home_cell",
                "churned",
                "churn_date",
            ],
            subscribers,
        ),
        write_csv(
            out_dir / "telco_plans.csv",
            ["plan", "plan_name", "monthly_fee"],
            [[p, n, str(f)] for p, n, f in PLANS],
        ),
        write_csv(
            out_dir / "telco_sessions.csv",
            ["session_id", "subscriber_id", "cell_id", "start_time", "duration_s", "data_mb"],
            sessions,
        ),
        write_csv(
            out_dir / "telco_cells.csv",
            ["cell_id", "site", "band"],
            [
                [cell_id(i), f"site-{i // 4}", rng.choice(["700", "1800", "3500"])]
                for i in range(CELLS)
            ],
        ),
        write_csv(
            out_dir / "telco_complaints.csv",
            ["complaint_id", "subscriber_id", "cell_id", "complaint_time", "channel"],
            complaints,
        ),
        log,
    ]
