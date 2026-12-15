import csv
import random
from collections.abc import Iterator
from datetime import datetime, timedelta
from pathlib import Path

CLIENTS = 2000
ACCOUNTS = 3000
TRANSACTIONS = 60000
CARDS = 1200
TYPO_SHARE = 0.02
START = datetime(2024, 1, 1)
DAYS = 540
FAMILY = ["Nguyễn", "Trần", "Lê", "Phạm", "Hoàng", "Huỳnh", "Phan", "Vũ", "Võ", "Đặng", "Bùi", "Đỗ"]
MIDDLE = ["Văn", "Thị", "Hữu", "Minh", "Thanh", "Ngọc", "Đức", "Quốc", "Thu", "Gia"]
GIVEN = ["An", "Bình", "Cường", "Dũng", "Hà", "Hải", "Hạnh", "Hùng", "Lan", "Linh", "Mai", "Nam"]
GIVEN += ["Phương", "Quân", "Sơn", "Thảo", "Trang", "Tuấn", "Việt", "Yến", "Khoa", "Long"]
STREETS = ["Lê Lợi", "Trần Hưng Đạo", "Nguyễn Huệ", "Hai Bà Trưng", "Lý Thường Kiệt"]
BRANCHES = ["HN01", "HN02", "HCM01", "HCM02", "DN01"]
TYPES = ["TRANSFER", "CASH_OUT", "CASH_IN", "PAYMENT"]
PROVINCES = ["001", "031", "048", "079", "092"]
PREFIXES = ["090", "091", "093", "097", "098", "086"]

CLIENT_HEADER = [
    "client_id",
    "ho_ten",
    "so_dien_thoai",
    "cccd",
    "birth_number",
    "dia_chi",
    "branch",
]
ACCOUNT_HEADER = ["account_id", "client_id", "account_number", "opened_on", "kind"]
TRANSACTION_HEADER = ["txn_id", "account_id", "txn_time", "type", "amount", "balance", "is_fraud"]
CARD_HEADER = ["card_id", "account_id", "card_number", "issued_on"]

Row = list[str]


def add_typo(rng: random.Random, text: str) -> str:
    if len(text) < 3 or rng.random() >= TYPO_SHARE:
        return text
    i = rng.randrange(1, len(text) - 1)
    return text[:i] + text[i + 1 :]


def make_phone(rng: random.Random) -> str:
    rest = "".join(str(rng.randrange(10)) for _ in range(7))
    prefix = rng.choice(PREFIXES)
    if rng.random() < 0.5:
        return prefix + rest
    return f"+84 {prefix[1:]} {rest[:3]} {rest[3:]}"


def make_birth_code(rng: random.Random) -> str:
    born = datetime(1950, 1, 1) + timedelta(days=rng.randrange(365 * 55))
    month = born.month + (50 if rng.random() < 0.5 else 0)
    return f"{born.year % 100:02d}{month:02d}{born.day:02d}"


def make_card(rng: random.Random) -> str:
    body = "4" + "".join(str(rng.randrange(10)) for _ in range(14))
    for check in range(10):
        number = body + str(check)
        if luhn_total(number) % 10 == 0:
            return number
    return body + "0"


def luhn_total(digits: str) -> int:
    total = 0
    for i, c in enumerate(reversed(digits)):
        d = int(c) * (2 if i % 2 else 1)
        total += d - 9 if d > 9 else d
    return total


def build_clients(rng: random.Random) -> Iterator[Row]:
    for n in range(1, CLIENTS + 1):
        name = f"{rng.choice(FAMILY)} {rng.choice(MIDDLE)} {rng.choice(GIVEN)}"
        citizen = rng.choice(PROVINCES) + "".join(str(rng.randrange(10)) for _ in range(9))
        address = f"{rng.randint(1, 300)} {rng.choice(STREETS)}"
        phone = add_typo(rng, make_phone(rng))
        birth = make_birth_code(rng)
        yield [
            f"K{n:06d}",
            add_typo(rng, name),
            phone,
            citizen,
            birth,
            address,
            rng.choice(BRANCHES),
        ]


def build_accounts(rng: random.Random) -> Iterator[Row]:
    for n in range(1, ACCOUNTS + 1):
        client = n if n <= CLIENTS else rng.randint(1, CLIENTS)
        number = "1" + "".join(str(rng.randrange(10)) for _ in range(12))
        opened = START + timedelta(days=rng.randrange(DAYS // 2))
        kind = rng.choice(["current", "saving"])
        yield [f"A{n:06d}", f"K{client:06d}", number, opened.date().isoformat(), kind]


def build_transactions(rng: random.Random) -> Iterator[Row]:
    balances = [rng.uniform(1e6, 5e7) for _ in range(ACCOUNTS)]
    for n in range(1, TRANSACTIONS + 1):
        account = rng.randrange(ACCOUNTS)
        kind = rng.choice(TYPES)
        amount = round(rng.lognormvariate(13, 1.2))
        fraud = kind in ("TRANSFER", "CASH_OUT") and rng.random() < 0.004
        sign = 1 if kind == "CASH_IN" else -1
        balances[account] = max(balances[account] + sign * amount, 0.0)
        when = START + timedelta(seconds=rng.randrange(DAYS * 86400))
        time = when.isoformat(sep=" ")
        balance = f"{balances[account]:.0f}"
        yield [
            f"T{n:07d}",
            f"A{account + 1:06d}",
            time,
            kind,
            str(amount),
            balance,
            str(int(fraud)),
        ]


def build_cards(rng: random.Random) -> Iterator[Row]:
    for n, account in enumerate(rng.sample(range(1, ACCOUNTS + 1), CARDS), start=1):
        issued = START + timedelta(days=rng.randrange(DAYS))
        yield [f"C{n:06d}", f"A{account:06d}", make_card(rng), issued.date().isoformat()]


def write_bank(out_dir: Path, seed: int = 42) -> list[Path]:
    out_dir.mkdir(parents=True, exist_ok=True)
    tables = [
        ("clients", CLIENT_HEADER, build_clients),
        ("accounts", ACCOUNT_HEADER, build_accounts),
        ("transactions", TRANSACTION_HEADER, build_transactions),
        ("cards", CARD_HEADER, build_cards),
    ]
    paths = []
    for name, header, build in tables:
        path = out_dir / f"bank_{name}.csv"
        with path.open("w", encoding="utf-8", newline="") as handle:
            writer = csv.writer(handle)
            writer.writerow(header)
            writer.writerows(build(random.Random(f"{seed}:bank:{name}")))
        paths.append(path)
    return paths
