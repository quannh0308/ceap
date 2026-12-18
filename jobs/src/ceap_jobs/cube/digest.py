from collections.abc import Sequence

GRID = (0.0, 0.01, 0.05, 0.1, 0.25, 0.5, 0.75, 0.9, 0.95, 0.99, 1.0)


def grid_weights(grid: Sequence[float]) -> list[float]:
    """grid_weights puts one centroid on each quantile, its cumulative midpoint on that quantile.

    Read alone, the digest returns each grid quantile exactly; the minimum and maximum weigh 0.
    """
    out, seen = [], 0.0
    for p in grid:
        w = max(0.0, 2 * (p - seen))
        out.append(w)
        seen += w
    return out


WEIGHTS = tuple(grid_weights(GRID))

Centroid = tuple[float, float]


def from_quantiles(values: Sequence[float] | None, count: float) -> list[Centroid]:
    """from_quantiles turns quantiles at GRID into one centroid per quantile with weight."""
    if not values or count <= 0 or len(values) != len(GRID):
        return []
    return [(values[i], count * w) for i, w in enumerate(WEIGHTS) if w > 0]


def quantile(centroids: Sequence[Centroid], q: float) -> float | None:
    """quantile reads a quantile from centroids, each at the middle of its cumulative weight."""
    points = sorted((m, w) for m, w in centroids if w > 0)
    total = sum(w for _, w in points)
    if not points:
        return None
    target, seen, marks = q * total, 0.0, []
    for m, w in points:
        marks.append((seen + w / 2, m))
        seen += w
    if target <= marks[0][0]:
        return marks[0][1]
    for (c0, m0), (c1, m1) in zip(marks, marks[1:], strict=False):
        if target <= c1:
            return m0 + (m1 - m0) * (target - c0) / (c1 - c0)
    return marks[-1][1]


def merge(centroids: Sequence[Centroid]) -> list[Centroid]:
    """merge compresses many cells' centroids back to one centroid per GRID step."""
    points = [(m, w) for m, w in centroids if w > 0]
    if not points:
        return []
    values = [quantile(points, p) or 0.0 for p in GRID]
    return from_quantiles(values, sum(w for _, w in points))
