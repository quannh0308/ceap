import argparse
import io
import json
import tarfile
import tempfile
from collections.abc import Callable, Mapping, Sequence
from dataclasses import asdict, dataclass
from datetime import datetime, timedelta
from typing import Any, Protocol

from ceap_jobs.train.trees import export_trees

VALIDATION_DAYS = 28
VALIDATION_SHARE = 0.2
MIN_LABELS = 500
CHAMPION = "champion"
REJECTED = "rejected"

Row = Mapping[str, Any]


class TrainError(Exception):
    def __init__(self, code: str, message: str) -> None:
        super().__init__(f"{code}: {message}")
        self.code = code


class ObjectStore(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...

    def get_object(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class Metrics:
    k: int
    value_at_budget: float
    champion_value: float
    lift: float
    precision_at_k: float
    auc: float
    replay_auc: float | None = None


@dataclass(frozen=True)
class Decision:
    status: str
    reason: str


def split_by_time(
    rows: Sequence[Row], validation_days: int = VALIDATION_DAYS
) -> tuple[list[Row], list[Row]]:
    labelled = sorted(
        (r for r in rows if r.get("label") is not None),
        key=lambda r: (r["action_time"], str(r.get("action_id"))),
    )
    if len(labelled) < MIN_LABELS:
        raise TrainError("not_enough_labels", f"{len(labelled)} labelled rows, need {MIN_LABELS}")
    last: datetime = labelled[-1]["action_time"]
    start = last - timedelta(days=validation_days)
    train = [r for r in labelled if r["action_time"] <= start]
    if not train:
        cut = len(labelled) - max(1, int(len(labelled) * VALIDATION_SHARE))
        return labelled[:cut], labelled[cut:]
    return train, labelled[len(train) :]


def rank_top(scores: Sequence[float], k: int) -> list[int]:
    order = sorted(range(len(scores)), key=lambda i: -scores[i])
    return order[: max(k, 0)]


def value_at_budget(scores: Sequence[float], labels: Sequence[int], k: int) -> float:
    top = rank_top(scores, k)
    if not top:
        return 0.0
    return sum(labels[i] for i in top) / len(top)


def score_rule_order(rows: Sequence[Row]) -> list[float]:
    return [float(len(rows) - i) for i in range(len(rows))]


def score_auc(scores: Sequence[float], labels: Sequence[int]) -> float:
    ranked = sorted(zip(scores, labels, strict=True))
    positives = sum(labels)
    negatives = len(labels) - positives
    if not positives or not negatives:
        return 0.5
    rank_sum = sum(n + 1 for n, (_, y) in enumerate(ranked) if y)
    return (rank_sum - positives * (positives + 1) / 2) / (positives * negatives)


def evaluate_candidate(
    candidate: Sequence[float],
    champion: Sequence[float],
    labels: Sequence[int],
    k: int,
    replay_auc: float | None = None,
) -> Metrics:
    if not len(candidate) == len(champion) == len(labels):
        raise TrainError("bad_scores", "candidate, champion and labels must cover the same rows")
    mine = value_at_budget(candidate, labels, k)
    theirs = value_at_budget(champion, labels, k)
    lift = (mine - theirs) / theirs if theirs else (1.0 if mine > 0 else 0.0)
    return Metrics(k, mine, theirs, lift, mine, score_auc(candidate, labels), replay_auc)


def decide_promotion(metrics: Metrics, min_lift: float) -> Decision:
    if metrics.lift >= min_lift:
        return Decision(CHAMPION, f"lift {metrics.lift:.4f} >= {min_lift}")
    return Decision(REJECTED, f"lift {metrics.lift:.4f} < {min_lift}")


def format_xgboost_csv(rows: Sequence[Row], columns: Sequence[str]) -> str:
    lines = []
    for r in rows:
        values = [str(int(r["label"]))] + [f"{float(r.get(c) or 0.0):.6g}" for c in columns]
        lines.append(",".join(values))
    return "\n".join(lines) + "\n"


def read_predictions(text: str) -> list[float]:
    return [float(line.split(",")[0]) for line in text.splitlines() if line.strip()]


def write_outputs(
    s3: ObjectStore, bucket: str, prefix: str, model: Mapping[str, Any], metrics: Metrics
) -> None:
    s3.put_object(Bucket=bucket, Key=f"{prefix}/model.json", Body=json.dumps(model).encode())
    s3.put_object(
        Bucket=bucket, Key=f"{prefix}/metrics.json", Body=json.dumps(asdict(metrics)).encode()
    )


def read_text(s3: ObjectStore, bucket: str, key: str) -> str:
    body: bytes = s3.get_object(Bucket=bucket, Key=key)["Body"].read()
    return body.decode()


def list_model_features(columns: Sequence[str]) -> list[str]:
    return [c for c in columns if c == "n_events" or c.startswith(("avg_", "days_"))]


def load_booster(archive: bytes) -> Any:
    import xgboost  # type: ignore[import-not-found]

    booster = xgboost.Booster()
    with (
        tempfile.TemporaryDirectory() as tmp,
        tarfile.open(fileobj=io.BytesIO(archive)) as tar,
    ):
        tar.extract("xgboost-model", tmp, filter="data")
        booster.load_model(f"{tmp}/xgboost-model")
    return booster


def write_trees(
    s3: ObjectStore,
    bucket: str,
    args: argparse.Namespace,
    load: Callable[[bytes], Any] = load_booster,
) -> None:
    manifest = json.loads(read_text(s3, bucket, f"{args.prefix}/manifest.json"))
    model_bucket, _, key = args.model_artifact.removeprefix("s3://").partition("/")
    archive: bytes = s3.get_object(Bucket=model_bucket, Key=key)["Body"].read()
    trees = export_trees(load(archive), list_model_features(manifest["columns"]))
    s3.put_object(Bucket=bucket, Key=args.trees_key, Body=trees.encode())


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-evaluate")
    parser.add_argument("--artifacts_bucket", required=True)
    parser.add_argument("--prefix", required=True)
    parser.add_argument("--k", type=int, required=True)
    parser.add_argument("--min_lift", type=float, default=0.02)
    parser.add_argument("--champion_scores")
    parser.add_argument("--replay_auc", type=float)
    parser.add_argument("--model_artifact")
    parser.add_argument("--trees_key")
    args, _ = parser.parse_known_args(argv)
    return args


def run(argv: list[str], s3: ObjectStore, load: Callable[[bytes], Any] = load_booster) -> Decision:
    args = parse_args(argv)
    bucket, prefix = args.artifacts_bucket, args.prefix
    labels = [int(x) for x in read_predictions(read_text(s3, bucket, f"{prefix}/validation.csv"))]
    candidate = read_predictions(read_text(s3, bucket, f"{prefix}/predictions/validation.csv.out"))
    champion = (
        read_predictions(read_text(s3, bucket, args.champion_scores))
        if args.champion_scores
        else score_rule_order([{}] * len(labels))
    )
    metrics = evaluate_candidate(candidate, champion, labels, args.k, args.replay_auc)
    decision = decide_promotion(metrics, args.min_lift)
    write_outputs(s3, bucket, prefix, {**asdict(decision), "lift": metrics.lift}, metrics)
    if args.model_artifact and args.trees_key:
        write_trees(s3, bucket, args, load)
    return decision
