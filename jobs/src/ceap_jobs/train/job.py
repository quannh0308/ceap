import argparse
import json
from collections.abc import Callable, Mapping, Sequence
from dataclasses import asdict, dataclass
from datetime import datetime, timedelta
from typing import Any, Protocol

from ceap_jobs.learn import train_xgboost
from ceap_jobs.train.trees import export_trees
from ceap_jobs.trust.calibrate import (
    apply_calibration,
    build_reliability,
    fit_calibration,
    measure_brier,
)
from ceap_jobs.trust.intervals import bootstrap_intervals
from ceap_jobs.trust.recipe import compact, list_code_versions

VALIDATION_DAYS = 28
VALIDATION_SHARE = 0.2
MIN_LABELS = 500
CHAMPION = "champion"
REJECTED = "rejected"
MAX_CALIBRATION = 0.05
DRAWS = 1000

Row = Mapping[str, Any]


class TrainError(Exception):
    def __init__(self, code: str, message: str) -> None:
        super().__init__(f"{code}: {message}")
        self.code = code


Learner = Callable[[list[list[float]], list[int], dict[str, Any], Sequence[str]], tuple[Any, Any]]


class ObjectStore(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...

    def get_object(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class Metrics:
    k: int
    value_at_budget: float
    champion_value: float
    gain_at_budget: float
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
    gain = (mine - theirs) / theirs if theirs else (1.0 if mine > 0 else 0.0)
    return Metrics(k, mine, theirs, gain, mine, score_auc(candidate, labels), replay_auc)


def decide_promotion(
    metrics: Metrics, min_gain_at_budget: float, calibration: float = 0.0
) -> Decision:
    if metrics.gain_at_budget < min_gain_at_budget:
        reason = (
            f"gain at budget over the champion {metrics.gain_at_budget:.4f} < {min_gain_at_budget}"
        )
        return Decision(REJECTED, reason)
    if calibration > MAX_CALIBRATION:
        return Decision(
            REJECTED, f"calibration error {calibration:.4f} > {MAX_CALIBRATION} after calibration"
        )
    return Decision(
        CHAMPION,
        f"gain at budget over the champion {metrics.gain_at_budget:.4f} >= {min_gain_at_budget}",
    )


def measure_ece(chances: Sequence[float], labels: Sequence[int]) -> float:
    table = build_reliability(chances, labels)
    return sum(abs(b["predicted"] - b["observed"]) for b in table) / len(table) if table else 0.0


def assess_trust(
    candidate: Sequence[float],
    baseline: Sequence[float],
    labels: Sequence[int],
    calibration: tuple[Sequence[float], Sequence[int]],
    draws: int = DRAWS,
) -> dict[str, Any]:
    calibrator = fit_calibration(calibration[0], calibration[1], len(labels))
    chances = apply_calibration(calibrator, candidate)
    return {
        "calibrationMethod": calibrator["method"],
        "calibrationBefore": round(measure_ece(candidate, labels), 4),
        "calibrationAfter": round(measure_ece(chances, labels), 4),
        "brierBefore": round(measure_brier(candidate, labels), 4),
        "brierAfter": round(measure_brier(chances, labels), 4),
        "reliability": build_reliability(chances, labels),
        "intervals": bootstrap_intervals(candidate, baseline, labels, draws),
        "calibrator": calibrator,
    }


def format_xgboost_csv(rows: Sequence[Row], columns: Sequence[str]) -> str:
    lines = []
    for r in rows:
        values = [str(int(r["label"]))] + [f"{float(r.get(c) or 0.0):.6g}" for c in columns]
        lines.append(",".join(values))
    return "\n".join(lines) + "\n"


def read_predictions(text: str) -> list[float]:
    return [float(line.split(",")[0]) for line in text.splitlines() if line.strip()]


def read_matrix(text: str) -> tuple[list[list[float]], list[int]]:
    rows = [[float(v) for v in line.split(",")] for line in text.splitlines() if line.strip()]
    return [r[1:] for r in rows], [int(r[0]) for r in rows]


def read_params(hyperparameters: Mapping[str, Any]) -> dict[str, Any]:
    return {k: parse_number(v) for k, v in hyperparameters.items()}


def parse_number(value: Any) -> Any:
    for kind in (int, float):
        try:
            return kind(value)
        except (TypeError, ValueError):
            continue
    return value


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


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-evaluate")
    parser.add_argument("--artifacts_bucket", required=True)
    parser.add_argument("--prefix", required=True)
    parser.add_argument("--k", type=int, required=True)
    parser.add_argument("--min_gain_at_budget", type=float, default=0.02)
    parser.add_argument("--champion_scores")
    parser.add_argument("--replay_auc", type=float)
    for part in ("train", "validation", "calibration", "manifest"):
        parser.add_argument(f"--{part}_key")
    parser.add_argument("--model_key", required=True)
    parser.add_argument("--trees_key", required=True)
    parser.add_argument("--hyperparameters", type=json.loads, default={})
    parser.add_argument("--code_version", default="")
    parser.add_argument("--draws", type=int, default=DRAWS)
    args, _ = parser.parse_known_args(argv)
    return args


def write_recipe(manifest: Mapping[str, Any], args: argparse.Namespace, rule: str) -> str:
    params = dict(args.hyperparameters)
    recipe = dict(manifest.get("recipe", {})) | {
        "hyperparameters": {k: v for k, v in params.items() if k != "scale_pos_weight"},
        "seed": int(params["seed"]) if "seed" in params else None,
        "rule": {"name": rule},
        "judge": {
            "measure": "gainAtBudget",
            "minGainAtBudget": args.min_gain_at_budget,
            "budget": args.k,
            "maxCalibration": MAX_CALIBRATION,
            "draws": args.draws,
        },
        "code": list_code_versions(args.code_version),
    }
    return json.dumps(compact(recipe), sort_keys=True)


def find_inputs(args: argparse.Namespace) -> dict[str, str]:
    p = args.prefix
    return {
        "train": args.train_key or f"{p}/train.csv",
        "validation": args.validation_key or f"{p}/score/validation.csv",
        "calibration": args.calibration_key or f"{p}/score/calibration.csv",
        "manifest": args.manifest_key or f"{p}/manifest.json",
    }


def run(argv: list[str], s3: ObjectStore, learn: Learner = train_xgboost) -> Decision:
    args = parse_args(argv)
    bucket, prefix, keys = args.artifacts_bucket, args.prefix, find_inputs(args)
    manifest = json.loads(read_text(s3, bucket, keys["manifest"]))
    names = list_model_features(manifest.get("columns", []))
    x, y = read_matrix(read_text(s3, bucket, keys["train"]))
    booster, _ = learn(x, y, read_params(args.hyperparameters), names)
    scored = {
        part: read_matrix(read_text(s3, bucket, keys[part]))
        for part in ("validation", "calibration")
    }
    candidate, labels = list(booster(scored["validation"][0])), scored["validation"][1]
    rule = "the champion model" if args.champion_scores else "the action order"
    champion = (
        read_predictions(read_text(s3, bucket, args.champion_scores))
        if args.champion_scores
        else score_rule_order([{}] * len(labels))
    )
    metrics = evaluate_candidate(candidate, champion, labels, args.k, args.replay_auc)
    calibration = (list(booster(scored["calibration"][0])), scored["calibration"][1])
    trust = dict(manifest.get("trust", {})) | assess_trust(
        candidate, champion, labels, calibration, args.draws
    )
    decision = decide_promotion(metrics, args.min_gain_at_budget, trust["calibrationAfter"])
    model = asdict(decision) | {
        "gainAtBudget": metrics.gain_at_budget,
        "recipe": write_recipe(manifest, args, rule),
    }
    model["trust"] = json.dumps(trust, sort_keys=True)
    write_outputs(s3, bucket, prefix, model, metrics)
    s3.put_object(Bucket=bucket, Key=args.model_key, Body=booster.save())
    s3.put_object(
        Bucket=bucket, Key=args.trees_key, Body=export_trees(booster.booster, names).encode()
    )
    return decision
