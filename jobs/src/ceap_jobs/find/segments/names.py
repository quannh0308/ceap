import re

NAME_Z = 0.5
MAX_CLAIMS = 2
AVERAGE = "Close to average"
HIGH_WORDS = ("high ", "more ")
LOW_WORDS = ("low ", "less ")
HIGH_ENDS = ("-heavy",)
LOW_ENDS = ("-light",)

Values = dict[str, float]


def words(measure: str) -> str:
    return measure.replace("_", " ")


def leaning(centre: Values, overall: Values, spread: Values) -> list[tuple[str, float]]:
    z = {m: (centre[m] - overall[m]) / spread[m] for m in centre if spread.get(m, 0) > 0}
    strong = [(m, v) for m, v in z.items() if abs(v) >= NAME_Z]
    return sorted(strong, key=lambda mv: (-abs(mv[1]), mv[0]))[:MAX_CLAIMS]


def name_group(centre: Values, overall: Values, spread: Values) -> str:
    claims = [
        ("high " if z > 0 else "low ") + words(m) for m, z in leaning(centre, overall, spread)
    ]
    if not claims:
        return AVERAGE
    text = ", ".join(claims)
    return text[0].upper() + text[1:]


def find_measure(phrase: str, measures: list[str]) -> str | None:
    wanted = phrase.strip().replace(" ", "_")
    for m in measures:
        if m in (wanted, f"{wanted}_share"):
            return m
    return None


def read_claim(phrase: str, measures: list[str]) -> tuple[str, int] | None:
    for starts, sign in ((HIGH_WORDS, 1), (LOW_WORDS, -1)):
        for word in starts:
            if phrase.startswith(word):
                m = find_measure(phrase[len(word) :], measures)
                return (m, sign) if m else None
    for ends, sign in ((HIGH_ENDS, 1), (LOW_ENDS, -1)):
        for end in ends:
            if phrase.endswith(end):
                m = find_measure(phrase[: -len(end)], measures)
                return (m, sign) if m else None
    return None


def check_name(name: str, centre: Values, overall: Values, spread: Values) -> bool:
    if name == AVERAGE:
        return not leaning(centre, overall, spread)
    phrases = [p for p in re.split(r",| and ", name.lower()) if p.strip()]
    if not phrases:
        return False
    for phrase in phrases:
        claim = read_claim(phrase.strip(), list(centre))
        if claim is None:
            return False
        m, sign = claim
        if (centre[m] - overall[m]) * sign <= 0:
            return False
    return True
