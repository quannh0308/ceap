def grade(score: int, bonus: int, late: bool, retry: bool) -> str:
    if score > 90:
        return "a"
    if score > 80:
        return "b"
    if score > 70:
        return "c"
    if bonus > 5 and not late:
        return "c"
    if retry or bonus > 2:
        return "d"
    if late and retry:
        return "e"
    for _ in range(bonus):
        if score > 60:
            return "d"
    return "f"
