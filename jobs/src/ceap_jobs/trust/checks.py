import math
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any

import numpy as np

from ceap_jobs.trust.stats import TOP_SHARE, score_auc_fast

MIN_CLASS = 10
MIN_TOP = 5
MAX_SINGLE_AUC = 0.98
PASSED = "passed"
FAILED = "failed_checks"


@dataclass(frozen=True)
class Split:
    labels: Sequence[int]
    keys: Sequence[str]


@dataclass(frozen=True)
class Maturity:
    ends: Sequence[datetime]
    data_end: datetime
    horizon_days: int


@dataclass(frozen=True)
class LabelReport:
    base_rate: float
    checks: list[dict[str, Any]] = field(default_factory=list)

    @property
    def passed(self) -> bool:
        return all(c["passed"] for c in self.checks)

    @property
    def state(self) -> str:
        return PASSED if self.passed else FAILED

    @property
    def reason(self) -> str:
        failed = [f"{c['name']} ({c['detail']})" for c in self.checks if not c["passed"]]
        return "failed checks: " + "; ".join(failed) if failed else "passed all label checks"

    def as_dict(self) -> dict[str, Any]:
        return {"baseRate": round(self.base_rate, 4), "checks": self.checks}


def build_check(name: str, passed: bool, detail: str) -> dict[str, Any]:
    return {"name": name, "passed": passed, "detail": detail}


def check_classes(train: Split, test: Split) -> list[dict[str, Any]]:
    out = []
    for name, value in (("positives", 1), ("negatives", 0)):
        counts = {
            "train split": sum(1 for y in train.labels if y == value),
            "test set": sum(1 for y in test.labels if y == value),
        }
        low = [f"{n} in the {part}" for part, n in counts.items() if n < MIN_CLASS]
        detail = "; ".join(low) or ", ".join(f"{n} in the {part}" for part, n in counts.items())
        out.append(build_check(name, not low, f"{detail}; need {MIN_CLASS} in each"))
    return out


def check_top(test: Split) -> dict[str, Any]:
    reach = min(sum(test.labels), max(1, math.ceil(len(test.labels) * TOP_SHARE)))
    detail = f"a top-10% list can hold {reach} positives; need {MIN_TOP}"
    return build_check("top10", reach >= MIN_TOP, detail)


def check_maturity(maturity: Maturity | None) -> dict[str, Any]:
    if maturity is None:
        return build_check("maturity", True, "the label is observed when the example is made")
    late = sum(1 for end in maturity.ends if end > maturity.data_end)
    detail = f"{late} examples lack {maturity.horizon_days} days of follow-up"
    return build_check("maturity", late == 0, detail)


def check_entities(train: Split, test: Split) -> dict[str, Any]:
    shared = len(set(train.keys) & set(test.keys))
    return build_check("entities", shared == 0, f"{shared} entities in both train and test")


def check_leak(features: Mapping[str, Sequence[float]], labels: Sequence[int]) -> dict[str, Any]:
    y = np.asarray(labels, int)
    worst, name = 0.5, ""
    for feature, values in features.items():
        x = np.asarray(values, float)
        known = ~np.isnan(x)
        auc = score_auc_fast(x[known], y[known])
        auc = max(auc, 1 - auc)
        if auc > worst:
            worst, name = auc, feature
    best = name or "none"
    detail = f"best single feature {best} has AUC {worst:.3f}; stop above {MAX_SINGLE_AUC}"
    return build_check("leak", worst <= MAX_SINGLE_AUC, detail)


def check_labels(
    train: Split,
    test: Split,
    features: Mapping[str, Sequence[float]],
    maturity: Maturity | None = None,
) -> LabelReport:
    labels = [*train.labels, *test.labels]
    base = sum(labels) / len(labels) if labels else 0.0
    checks = [
        *check_classes(train, test),
        check_top(test),
        check_maturity(maturity),
        check_entities(train, test),
        check_leak(features, train.labels),
    ]
    return LabelReport(base, checks)
