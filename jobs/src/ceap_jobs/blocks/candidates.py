import json
from collections.abc import Callable, Mapping, Sequence
from typing import Any

import numpy as np
import pandas as pd

ORDER = {"xgboost": 0, "kmeans": 0, "embed_xgboost": 1, "embed_kmeans": 1, "finetune": 2, "app": 3}
ROW_ID = "row_id"
RAW = "raw"
WINDOWS = ("train", "calibration", "test")
PASSED, FAILED, WON, LOST, FIT = "passed", "failed", "won", "lost", "fit"


class CandidateError(Exception):
    pass


def ordered(found: Sequence[Mapping[str, Any]]) -> list[dict[str, Any]]:
    """Candidates simplest first; ties keep the rule's order."""
    indexed = list(enumerate(found))
    indexed.sort(key=lambda p: (ORDER.get(str(p[1].get("learner")), 9), p[0]))
    return [dict(c) for _, c in indexed]


def parse(raw: str) -> list[dict[str, Any]]:
    found = json.loads(raw or "[]")
    if isinstance(found, dict):
        found = found.get("candidates", [])
    out = [c for c in found if isinstance(c, dict)]
    for c in out:
        if c.get("reason"):
            words, logs = job_failure(str(c["reason"]))
            c["reason"] = words
            if logs and not c.get("logUrl"):
                c["logUrl"] = logs
    return out


OUT_OF_MEMORY = ("more memory", "out of memory", "OutOfMemory", "MemoryError")
JOB_PREFIXES = ("ClientError: ", "AlgorithmError: ", "InternalServerError: ")
LOG_GROUP = "/aws/sagemaker/TrainingJobs"


def plain_reason(reason: str) -> str:
    return job_failure(reason)[0]


def job_failure(reason: str) -> tuple[str, str]:
    """A failed fit's reason in words and the link to its job's log stream: a SageMaker job's
    description becomes its failure reason, and a machine that ran out of memory says it was too
    small, with the size used and the size CEAP estimated, never the raw service text."""
    try:
        job = json.loads(reason)
    except ValueError:
        job = None
    if not isinstance(job, dict) or not ("TrainingJobName" in job or "FailureReason" in job):
        return memory_words(reason, {}) or reason, ""
    name = str(job.get("TrainingJobName") or "")
    why = str(job.get("FailureReason") or job.get("TrainingJobStatus") or "it gave no reason")
    for p in JOB_PREFIXES:
        if why.startswith(p):
            why = why[len(p) :]
    why = why.removesuffix(", exit code: 1").strip()
    words = (
        memory_words(why, job)
        or stopped_words(job)
        or f"the SageMaker training job {name} failed: {why}"
    )
    return words, log_url(job)


def stopped_words(job: Mapping[str, Any]) -> str:
    """A job SageMaker or a person stopped: at its time limit, or before it ended."""
    name = str(job.get("TrainingJobName") or "")
    if job.get("SecondaryStatus") == "MaxRuntimeExceeded":
        limit = int((job.get("StoppingCondition") or {}).get("MaxRuntimeInSeconds") or 0) // 60
        return (
            f"the SageMaker training job {name} ran past its time limit of {limit} minutes,"
            " so SageMaker stopped it"
        )
    if job.get("TrainingJobStatus") == "Stopped" and not job.get("FailureReason"):
        return f"the SageMaker training job {name} was stopped before it ended, so it made no model"
    return ""


def memory_words(why: str, job: Mapping[str, Any]) -> str:
    if not any(k.lower() in why.lower() for k in OUT_OF_MEMORY):
        return ""
    name = str(job.get("TrainingJobName") or "")
    instance = str((job.get("ResourceConfig") or {}).get("InstanceType") or "")
    hyper = job.get("HyperParameters") or {}
    has, needs = hyper.get("machineGb"), hyper.get("memoryGb")
    used = f"{instance}, which has {has} GB" if instance and has else instance or "its machine"
    estimate = f", and CEAP had estimated it needs about {float(needs):.1f} GB" if needs else ""
    who = f"the SageMaker training job {name}" if name else "the training job"
    return (
        f"the machine was too small: {who} ran on {used}{estimate}, but the data it read needed"
        " more memory than that machine has"
    )


def log_url(job: Mapping[str, Any]) -> str:
    """The console page of the job's own log stream, <job>/algo-1-<start epoch>, in the job's
    region; the job's stream list when it never started."""
    from urllib.parse import quote

    name = str(job.get("TrainingJobName") or "")
    arn = str(job.get("TrainingJobArn") or "")
    parts = arn.split(":")
    if not name or len(parts) < 4 or not parts[3]:
        return ""
    region = parts[3]

    def esc(s: str) -> str:
        return quote(s, safe="").replace("%", "$25")

    base = (
        f"https://{region}.console.aws.amazon.com/cloudwatch/home?region={region}"
        f"#logsV2:log-groups/log-group/{esc(LOG_GROUP)}"
    )
    start = started_at(job.get("TrainingStartTime"))
    if start:
        return f"{base}/log-events/{esc(f'{name}/algo-1-{start}')}"
    return f"{base}$3FlogStreamNameFilter$3D{esc(name)}"


def started_at(raw: Any) -> int:
    from datetime import datetime

    if isinstance(raw, (int, float)) and raw > 0:
        return int(raw / 1000) if raw > 1e11 else int(raw)
    if isinstance(raw, str) and raw:
        try:
            return int(datetime.fromisoformat(raw.replace("Z", "+00:00")).timestamp())
        except ValueError:
            return 0
    return 0


def score_columns(scores: pd.DataFrame, classes: Sequence[str]) -> list[str]:
    """The raw score columns: one per class named by the class or by its place in the class list
    (score_<i>), or one column (raw or score) for a two-value label."""
    if len(classes) > 2:
        if all(c in scores.columns for c in classes):
            return list(classes)
        placed = [f"score_{i}" for i in range(len(classes))]
        if all(c in scores.columns for c in placed):
            return placed
        raise CandidateError(f"the scores have no column for each of the {len(classes)} classes")
    for name in (RAW, "score"):
        if name in scores.columns:
            return [name]
    numeric = [c for c in scores.columns if c not in (ROW_ID, "label")]
    if len(numeric) != 1:
        raise CandidateError("a two-value label needs one raw score column per row")
    return numeric


def check_scores(
    window: pd.DataFrame, scores: pd.DataFrame, classes: Sequence[str], name: str = "test"
) -> pd.DataFrame:
    """The window's rows with the candidate's raw scores, in the window's order; any missing,
    extra, repeated or not finite score fails the candidate with the counts."""
    if ROW_ID not in scores.columns:
        raise CandidateError(f"the {name} scores have no {ROW_ID} column")
    columns = score_columns(scores, classes)
    want = window[ROW_ID]
    repeated = int(scores[ROW_ID].duplicated().sum())
    known = set(want)
    extra = int((~scores[ROW_ID].isin(known)).sum())
    joined = window[[ROW_ID]].merge(scores.drop_duplicates(ROW_ID), on=ROW_ID, how="left")
    values = joined[columns].to_numpy(float)
    missing = int(np.isnan(values).all(axis=1).sum())
    bad = int((~np.isfinite(values)).any(axis=1).sum()) - missing
    if missing or extra or repeated or bad:
        scored = len(want) - missing
        parts = [f"scored {scored:,} of {len(want):,} {name} rows"]
        if extra:
            parts.append(f"{extra:,} scores name no {name} row")
        if repeated:
            parts.append(f"{repeated:,} rows scored twice")
        if bad:
            parts.append(f"{bad:,} scores are not finite numbers")
        raise CandidateError("; ".join(parts))
    out = joined[[ROW_ID, *columns]].set_index(window.index)
    out.columns = [ROW_ID, *(list(classes) if len(classes) > 2 else [RAW])]
    return out


GapFn = Callable[[dict[str, Any], dict[str, Any]], dict[str, float]]


def pick_winner(judged: list[dict[str, Any]], gap: GapFn) -> str:
    """Among passed candidates, simplest first, a more complex one takes over only when its gap
    over the one it challenges has a 95% lower bound above 0 on the same resamples."""
    best: dict[str, Any] | None = None
    for c in ordered(judged):
        if c["status"] != PASSED:
            continue
        if best is None:
            best = c
            continue
        g = gap(c, best)
        mine = next(x for x in judged if x["id"] == c["id"])
        mine["gapLow"] = float(g["low"])
        mine["pairwise"] = {"over": best["id"], **{k: float(v) for k, v in g.items()}}
        if g["low"] > 0:
            loser = next(x for x in judged if x["id"] == best["id"])
            loser["reason"] = (
                f"{c['learner']} on {c['backend']} beat it by a gap whose lower bound is "
                f"{g['low']:+.4f}"
            )
            best = c
        else:
            mine["reason"] = (
                f"it passed, but its gap over {best['learner']} on {best['backend']} has a lower "
                f"bound of {g['low']:+.4f}, not above 0, so the simpler one stays"
            )
    for x in judged:
        if x["status"] == PASSED:
            x["status"] = WON if best is not None and x["id"] == best["id"] else LOST
    return "" if best is None else str(best["id"])
