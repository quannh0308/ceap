import math

import numpy as np
import ruptures as rpt
from numpy.typing import NDArray

MIN_SIZE = 2
MAX_MOVE = 1
PENALTY_FACTOR = 4
TRIM_SHARE = 10
MAD_SCALE = 1.4826
MAX_LEAVE_OUT = 120


def trimmed_sigma(diffs: NDArray[np.float64]) -> float:
    drop = max(1, diffs.size // TRIM_SHARE)
    keep = np.sort(np.abs(diffs))[:-drop]
    return float(np.sqrt(np.mean(keep**2))) if keep.size else 0.0


def noise_sigma(signal: NDArray[np.float64]) -> float:
    diffs = np.diff(signal)
    if diffs.size == 0:
        return 0.0
    mad = MAD_SCALE * float(np.median(np.abs(diffs - np.median(diffs))))
    return max(mad, trimmed_sigma(diffs)) / math.sqrt(2)


def bic_penalty(signal: NDArray[np.float64]) -> float:
    sigma = noise_sigma(signal)
    return PENALTY_FACTOR * sigma**2 * math.log(max(signal.size, 2))


def find_points(signal: NDArray[np.float64], pen: float) -> list[int]:
    if signal.size < 2 * MIN_SIZE or pen <= 0:
        return []
    algo = rpt.Pelt(model="l2", min_size=MIN_SIZE, jump=1).fit(signal.reshape(-1, 1))
    return [int(b) for b in algo.predict(pen=pen)[:-1]]


def map_back(points: list[int], left_out: int) -> list[set[int]]:
    out = []
    for b in points:
        if b < left_out:
            out.append({b})
        elif b > left_out:
            out.append({b + 1})
        else:
            out.append({left_out, left_out + 1})
    return out


def distance(at: int, candidates: list[set[int]], size: int) -> int:
    near = [abs(c - at) for one in candidates for c in one]
    return min(near) if near else size


def leave_out_positions(size: int, points: list[int]) -> list[int]:
    if size <= MAX_LEAVE_OUT:
        return list(range(size))
    spread = np.linspace(0, size - 1, MAX_LEAVE_OUT).astype(int).tolist()
    near = [i for at in points for i in range(at - 2, at + 2) if 0 <= i < size]
    return sorted({*spread, *near})


def leave_one_out_moves(signal: NDArray[np.float64], points: list[int], pen: float) -> list[int]:
    moves = [0] * len(points)
    for i in leave_out_positions(signal.size, points):
        rest = find_points(np.delete(signal, i), pen)
        candidates = map_back(rest, i)
        for k, at in enumerate(points):
            moves[k] = max(moves[k], distance(at, candidates, signal.size))
    return moves


def change_points(signal: NDArray[np.float64]) -> list[tuple[int, int]]:
    pen = bic_penalty(signal)
    points = find_points(signal, pen)
    return list(zip(points, leave_one_out_moves(signal, points, pen), strict=True))
