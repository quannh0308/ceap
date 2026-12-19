from collections.abc import Callable, Sequence
from typing import Any, cast

import numpy as np
from numpy.typing import NDArray

Matrix = Any


class Booster:
    def __init__(self, booster: Any, names: Sequence[str]) -> None:
        self.booster, self.names = booster, list(names)

    def __call__(self, rows: Matrix) -> Sequence[float]:
        import xgboost

        matrix = xgboost.DMatrix(rows, feature_names=self.names)
        return [float(v) for v in self.booster.predict(matrix)]

    def save(self) -> bytes:
        return bytes(self.booster.save_raw("json"))


def load_booster(raw: bytes, names: Sequence[str]) -> Booster:
    import xgboost

    booster = xgboost.Booster()
    booster.load_model(bytearray(raw))
    return Booster(booster, names)


def load_predictor(raw: bytes) -> Callable[[NDArray[Any]], NDArray[Any]]:
    """Reads a trees.json and predicts chances for a float32 matrix, as the scorer reads the same
    file.
    """
    import xgboost

    booster = xgboost.Booster()
    booster.load_model(bytearray(raw))

    def predict(x: NDArray[Any]) -> NDArray[Any]:
        return np.asarray(booster.inplace_predict(x), dtype=float)

    return predict


def train_xgboost(
    x: Matrix,
    y: Sequence[int] | NDArray[Any],
    params: dict[str, Any],
    names: Sequence[str],
    weights: NDArray[Any] | None = None,
) -> tuple[Booster, dict[str, float]]:
    """Trains on lists or a numpy matrix; with weights the class balance comes from them, not
    scale_pos_weight.
    """
    import xgboost

    skip = {"num_round"} | ({"scale_pos_weight"} if weights is not None else set())
    settings = {k: v for k, v in params.items() if k not in skip}
    matrix = xgboost.DMatrix(x, label=y, weight=weights, feature_names=list(names))
    booster = xgboost.train(settings, matrix, int(params["num_round"]))
    gains = cast(dict[str, float], booster.get_score(importance_type="total_gain"))
    return Booster(booster, names), gains
