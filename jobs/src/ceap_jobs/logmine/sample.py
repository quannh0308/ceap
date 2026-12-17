HASH_RANGE = 2**31
RUN_CAP = 1_000_000
SECOND_PASS_CAP = 500_000


def allocate(unmatched: dict[tuple[str, str], int], cap: int) -> dict[tuple[str, str], int]:
    strata = sorted(k for k, n in unmatched.items() if n > 0)
    if not strata:
        return {}
    floor = cap // len(strata)
    got = {s: min(unmatched[s], floor) for s in strata}
    room = cap - sum(got.values())
    left = {s: unmatched[s] - got[s] for s in strata}
    total_left = sum(left.values())
    if room > 0 and total_left > 0:
        for s in strata:
            got[s] += min(left[s], room * left[s] // total_left)
    return got


def thresholds(unmatched: dict[tuple[str, str], int], cap: int) -> dict[tuple[str, str], int]:
    out = {}
    for stratum, take in allocate(unmatched, cap).items():
        n = unmatched[stratum]
        out[stratum] = HASH_RANGE if take >= n else max(1, HASH_RANGE * take // n)
    return out
