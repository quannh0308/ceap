import re

DATASET_ID = re.compile(r"^[a-z][a-z0-9_]{1,39}$")


def check_dataset_id(value: str) -> str:
    if not DATASET_ID.match(value):
        raise ValueError(f"dataset id {value!r} must match {DATASET_ID.pattern}")
    return value
