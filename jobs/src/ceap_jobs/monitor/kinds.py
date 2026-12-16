CONTINUOUS = "continuous"
COUNT = "count"
CATEGORICAL = "categorical"
KINDS: dict[str, str] = {
    "days_to_delivery": CONTINUOUS,
    "days_late": CONTINUOUS,
    "freight_share": CONTINUOUS,
    "price": CONTINUOUS,
    "description_length": CONTINUOUS,
    "days_since_prev": CONTINUOUS,
    "item_count": COUNT,
    "photos": COUNT,
    "past_orders": COUNT,
    "past_reviews": COUNT,
    "past_written": COUNT,
    "category": CATEGORICAL,
    "region": CATEGORICAL,
}
CODE_OF = {"category": "category_code", "region": "region_code"}
MANY_VALUES = 20


def guess_kind(distinct: int) -> str:
    return CONTINUOUS if distinct > MANY_VALUES else COUNT
