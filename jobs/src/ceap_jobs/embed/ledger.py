"""The embedding spend in the cost ledger: the same COST#<family> / DAY# items and ADD fields the
Go ledger writes.
"""

from datetime import UTC, datetime, timedelta
from typing import Any

COST_PREFIX = "COST#"
ALL = "_all"
STAGE = "_stage"
TTL_DAYS = 400
NANO = 1e9


def add_embed_spend(
    db: Any,
    table: str,
    family: str,
    tokens: int,
    usd: float,
    calls: int,
    at: datetime | None = None,
) -> None:
    if calls <= 0:
        return
    now = (at or datetime.now(UTC)).astimezone(UTC)
    ttl = int(
        (
            now.replace(hour=0, minute=0, second=0, microsecond=0) + timedelta(days=TTL_DAYS)
        ).timestamp()
    )
    for pk in (family or STAGE, ALL):
        db.update_item(
            TableName=table,
            Key={"pk": {"S": COST_PREFIX + pk}, "sk": {"S": f"DAY#{now:%Y-%m-%d}"}},
            UpdateExpression="ADD #t :t, #u :u, #w :w SET #ttl = :ttl",
            ExpressionAttributeNames={
                "#t": "embedTokens",
                "#u": "embedNanoUsd",
                "#w": "writers.bedrock",
                "#ttl": "ttl",
            },
            ExpressionAttributeValues={
                ":t": {"N": str(int(tokens))},
                ":u": {"N": str(round(usd * NANO))},
                ":w": {"N": str(int(calls))},
                ":ttl": {"N": str(ttl)},
            },
        )


def add_model_spend(
    db: Any,
    table: str,
    family: str,
    model: str,
    tokens_in: int,
    tokens_out: int,
    usd: float,
    tries: int,
) -> None:
    """One model's tries, in the Go ledger's bedrock.<model>.in/out/nanoUsd/tries fields."""
    if tries <= 0:
        return
    now = datetime.now(UTC)
    ttl = int(
        (
            now.replace(hour=0, minute=0, second=0, microsecond=0) + timedelta(days=TTL_DAYS)
        ).timestamp()
    )
    m = f"bedrock.{model}."
    names = {
        "#i": m + "in",
        "#o": m + "out",
        "#u": m + "nanoUsd",
        "#n": m + "tries",
        "#w": "writers.bedrock",
        "#ttl": "ttl",
    }
    values = {
        ":i": {"N": str(tokens_in)},
        ":o": {"N": str(tokens_out)},
        ":u": {"N": str(round(usd * NANO))},
        ":n": {"N": str(tries)},
        ":w": {"N": str(tries)},
        ":ttl": {"N": str(ttl)},
    }
    for pk in (family or STAGE, ALL):
        db.update_item(
            TableName=table,
            Key={"pk": {"S": COST_PREFIX + pk}, "sk": {"S": f"DAY#{now:%Y-%m-%d}"}},
            UpdateExpression="ADD #i :i, #o :o, #u :u, #n :n, #w :w SET #ttl = :ttl",
            ExpressionAttributeNames=names,
            ExpressionAttributeValues=values,
        )
