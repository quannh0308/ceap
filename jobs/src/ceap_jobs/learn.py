from collections.abc import Sequence
from typing import Any


class Booster:
    def __init__(self, booster: Any, names: Sequence[str]) -> None:
        self.booster, self.names = booster, list(names)

    def __call__(self, rows: list[list[float]]) -> Sequence[float]:
        import xgboost  # type: ignore[import-not-found]

        matrix = xgboost.DMatrix(rows, feature_names=self.names)
        return [float(v) for v in self.booster.predict(matrix)]

    def save(self) -> bytes:
        return bytes(self.booster.save_raw("json"))


def load_booster(raw: bytes, names: Sequence[str]) -> Booster:
    import xgboost

    booster = xgboost.Booster()
    booster.load_model(bytearray(raw))
    return Booster(booster, names)


def train_xgboost(
    x: list[list[float]], y: list[int], params: dict[str, Any], names: Sequence[str]
) -> tuple[Booster, dict[str, float]]:
    import xgboost

    settings = {k: v for k, v in params.items() if k != "num_round"}
    matrix = xgboost.DMatrix(x, label=y, feature_names=list(names))
    booster = xgboost.train(settings, matrix, int(params["num_round"]))
    return Booster(booster, names), dict(booster.get_score(importance_type="total_gain"))
