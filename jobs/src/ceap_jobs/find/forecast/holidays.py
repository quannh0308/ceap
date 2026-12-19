from datetime import date, timedelta

FIXED = ((1, 1, 0), (6, 19, 2021), (7, 4, 0), (11, 11, 0), (12, 25, 0))
NTH_MONDAY = ((1, 3), (2, 3), (9, 1), (10, 2))
THURSDAY, MONDAY = 3, 0


def kept(d: date) -> date:
    if d.weekday() == 5:
        return d - timedelta(days=1)
    if d.weekday() == 6:
        return d + timedelta(days=1)
    return d


def nth_weekday(year: int, month: int, weekday: int, nth: int) -> date:
    d = date(year, month, 1)
    d += timedelta(days=(weekday - d.weekday()) % 7)
    return d + timedelta(days=7 * (nth - 1))


def last_monday(year: int, month: int) -> date:
    d = date(year, month + 1, 1) - timedelta(days=1)
    return d - timedelta(days=(d.weekday() - MONDAY) % 7)


def federal_days(year: int) -> set[date]:
    days = {kept(date(year, m, d)) for m, d, since in FIXED if year >= since}
    days |= {nth_weekday(year, m, MONDAY, n) for m, n in NTH_MONDAY}
    days |= {last_monday(year, 5), nth_weekday(year, 11, THURSDAY, 4)}
    return days


def holidays_between(first: date, last: date) -> set[date]:
    days: set[date] = set()
    for year in range(first.year - 1, last.year + 2):
        days |= {d for d in federal_days(year) if first <= d <= last}
    return days
