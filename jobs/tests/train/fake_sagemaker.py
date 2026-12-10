import math
from collections.abc import Mapping, Sequence
from dataclasses import dataclass
from typing import Any

STEPS = 300
RATE = 0.5


@dataclass(frozen=True)
class FakeModel:
    columns: tuple[str, ...]
    means: tuple[float, ...]
    scales: tuple[float, ...]
    weights: tuple[float, ...]
    bias: float

    def predict(self, row: Mapping[str, Any]) -> float:
        z = self.bias + sum(
            w * ((float(row.get(c) or 0.0) - m) / s)
            for c, m, s, w in zip(self.columns, self.means, self.scales, self.weights, strict=True)
        )
        return 1 / (1 + math.exp(-z))


def standardise(rows: Sequence[Mapping[str, Any]], columns: Sequence[str]) -> FakeModel:
    means, scales = [], []
    for c in columns:
        xs = [float(r.get(c) or 0.0) for r in rows]
        mean = sum(xs) / len(xs)
        means.append(mean)
        scales.append(math.sqrt(sum((x - mean) ** 2 for x in xs) / len(xs)) or 1.0)
    return FakeModel(tuple(columns), tuple(means), tuple(scales), (0.0,) * len(columns), 0.0)


def train_fake_model(rows: Sequence[Mapping[str, Any]], columns: Sequence[str]) -> FakeModel:
    model = standardise(rows, columns)
    for _ in range(STEPS):
        grads = [0.0] * len(columns)
        bias = 0.0
        for r in rows:
            err = model.predict(r) - int(r["label"])
            bias += err
            for i, (c, m, s) in enumerate(zip(columns, model.means, model.scales, strict=True)):
                grads[i] += err * (float(r.get(c) or 0.0) - m) / s
        weights = tuple(w - RATE * g / len(rows) for w, g in zip(model.weights, grads, strict=True))
        model = FakeModel(
            model.columns, model.means, model.scales, weights, model.bias - RATE * bias / len(rows)
        )
    return model
