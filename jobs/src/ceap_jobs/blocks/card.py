import json
from collections.abc import Mapping, Sequence
from typing import Any

from ceap_jobs.blocks import contract
from ceap_jobs.deep import split as splits

KINDS = ("tabular", "text", "image", "video")
WON = "won"

BASELINE_WORDS = {
    "category": "the outcome rate of the category column that best separates the outcome in the "
    "train window",
    "flag": "the source's own rule flag",
    "given": "the rule the owner gave",
    "none": "no baseline: the table has no category column to rate, so the baseline ranks every "
    "row the same",
    "classes": "the share of each class within the category column that fits the train window "
    "best, or the train window's class shares when there is none",
    "rank": "the order the baseline rule gives, at the same daily budget",
    "segment": "groups found from the tabular columns alone",
    "forecast": "the baseline forecast the export carries for each row",
}


def baseline_words(purpose: str, multi: bool, rule: Mapping[str, Any], rule_words: str) -> str:
    """Words for the baseline built from column roles only, so no domain word reaches the card."""
    if purpose in ("segment", "forecast"):
        return BASELINE_WORDS[purpose]
    if multi:
        return BASELINE_WORDS["classes"]
    kind = str(rule.get("kind") or "")
    if kind in ("flag", "given", "card"):
        words = BASELINE_WORDS["flag" if kind == "flag" else "given"]
    elif rule_words.startswith("no rule"):
        words = BASELINE_WORDS["none"]
    else:
        words = BASELINE_WORDS["category"]
    return f"{BASELINE_WORDS['rank']}: {words}" if purpose == "rank" else words


def input_kind(kinds: Sequence[str]) -> str:
    found = [k for k in KINDS if k in kinds] or ["tabular"]
    return found[0] if len(found) == 1 else "mixed"


def verdict_of(purpose: str, m: Mapping[str, Any], passed: bool, base: str) -> dict[str, Any]:
    if not m:
        return {"state": "not_trained", "text": "No candidate was judged."}
    if purpose == "segment":
        ari = float(m.get("ari", 0.0))
        state = "beats" if passed else "loses"
        return {
            "state": state,
            "measure": "ARI",
            "model": ari,
            "baseline": splits_bar(),
            "baselineName": "the bar",
            "higherIsBetter": True,
            "text": f"Groups agree in {ari:.0%} of rows across split seeds.",
        }
    if purpose == "forecast":
        gain = float(m.get("wapeGain", 0.0))
        return {
            "state": "beats" if passed else "loses",
            "measure": "WAPE gain",
            "model": gain,
            "low": float(m.get("wapeGain_low", gain)),
            "baselineName": base,
            "higherIsBetter": True,
            "text": f"Off by {gain:.0%} less than the baseline.",
        }
    if "macro_auc" in m:
        measure, model, rule = "macro AUC", m["macro_auc"], m["rule_macro_auc"]
        low, high = m["auc_low"], m["auc_high"]
    elif m.get("rare"):
        measure, model, rule = "PR-AUC", m["pr_auc"], m["rule_pr_auc"]
        low, high = m["pr_auc_low"], m["pr_auc_high"]
    else:
        measure, model, rule = "AUC", m["auc"], m["rule_auc"]
        low, high = m["auc_low"], m["auc_high"]
    state = "beats" if passed and low > 0 else "loses" if high < 0 else "even"
    if base == BASELINE_WORDS["none"]:
        state = "no_baseline" if not passed else state
    text = (
        f"{measure} {model:.3f} against the baseline's {rule:.3f} (gap {low:+.3f} to {high:+.3f})."
    )
    return {
        "state": state,
        "measure": measure,
        "model": float(model),
        "baseline": float(rule),
        "baselineName": base,
        "low": float(low),
        "high": float(high),
        "higherIsBetter": True,
        "text": text,
    }


def splits_bar() -> float:
    return 0.8


def gate_of(purpose: str, m: Mapping[str, Any]) -> list[dict[str, Any]]:
    if not m:
        return []
    failed = " ".join(str(f) for f in m.get("failed") or [])
    if purpose == "segment":
        return [
            {
                "check": "ARI between split seeds",
                "number": float(m["ari"]),
                "bar": ">= 0.8",
                "passed": float(m["ari"]) >= 0.8,
            }
        ]
    if purpose == "forecast":
        return [
            {
                "check": "WAPE gain over the baseline",
                "number": float(m["wapeGain"]),
                "bar": ">= 0.10",
                "passed": float(m["wapeGain"]) >= 0.10,
            }
        ]
    if "rank" in m:
        r = m["rank"]
        return [
            {
                "check": "value at budget gain",
                "number": float(r["gainAtBudget"]),
                "bar": ">= 0.02",
                "passed": float(r["gainAtBudget"]) >= 0.02,
            },
            {
                "check": "calibration error",
                "number": float(r["calibration"]),
                "bar": "<= 0.05",
                "passed": float(r["calibration"]) <= 0.05,
            },
        ]
    if "macro_auc" in m:
        return [
            {
                "check": "macro one-vs-rest AUC gap, lower bound",
                "number": float(m["auc_low"]),
                "bar": "> 0",
                "passed": float(m["auc_low"]) > 0,
            },
            {
                "check": "log-loss skill, lower bound",
                "number": float(m["skill_low"]),
                "bar": "> 0",
                "passed": float(m["skill_low"]) > 0,
            },
            {
                "check": "top-label calibration error",
                "number": float(m["calibration"]),
                "bar": "<= 0.05",
                "passed": float(m["calibration"]) <= 0.05,
            },
            {
                "check": "too good to be true",
                "number": float(m["macro_auc"]),
                "bar": "< 0.99 or no leak",
                "passed": "leak" not in failed and "too good" not in failed.lower(),
            },
        ]
    if m.get("rare"):
        rows = [
            ("PR-AUC gap, lower bound", "pr_auc_low", "> 0"),
            ("recall at 0.5% gap, lower bound", "recall_low", "> 0"),
            ("Brier skill, lower bound", "brier_skill_low", "> 0"),
        ]
        out = [
            {"check": c, "number": float(m[k]), "bar": b, "passed": float(m[k]) > 0}
            for c, k, b in rows
        ]
        bar = float(m["base_rate"]) / 5
        out.append(
            {
                "check": "calibration error",
                "number": float(m["calibration"]),
                "bar": f"<= {bar:.4f}",
                "passed": float(m["calibration"]) <= bar,
            }
        )
    else:
        out = [
            {
                "check": "AUC gap, lower bound",
                "number": float(m["auc_low"]),
                "bar": "> 0",
                "passed": float(m["auc_low"]) > 0,
            },
            {
                "check": "top-10% gain",
                "number": float(m["gain_at_top"]),
                "bar": ">= 0.10",
                "passed": float(m["gain_at_top"]) >= 0.10,
            },
            {
                "check": "calibration error",
                "number": float(m["calibration"]),
                "bar": "<= 0.05",
                "passed": float(m["calibration"]) <= 0.05,
            },
        ]
    out.append(
        {
            "check": "too good to be true",
            "number": float(m.get("auc", 0.0)),
            "bar": "< 0.99 or no leak",
            "passed": not m.get("tooGood"),
        }
    )
    return out


def chart_of(purpose: str, m: Mapping[str, Any]) -> tuple[dict[str, Any], list[dict[str, Any]]]:
    if purpose == "segment":
        return {"kind": "segments", "measure": "ARI", "source": "measured"}, []
    if purpose == "forecast":
        return {"kind": "forecast", "measure": "WAPE gain", "source": "measured"}, []
    if "macro_auc" in m:
        charts = [
            {"kind": "confusion", "classes": m.get("classes", []), "matrix": m.get("confusion", [])}
        ]
        return {"kind": "roc_gains", "measure": "macro AUC", "source": "measured.curves"}, charts
    if not m:
        return {"kind": "none"}, []
    kind = "gains" if "rank" in m else "roc_gains"
    return {"kind": kind, "measure": "AUC", "source": "measured.curves"}, []


def costs(found: Sequence[Mapping[str, Any]]) -> dict[str, float]:
    out = {"glueUsd": 0.0, "sagemakerUsd": 0.0, "bedrockUsd": 0.0}
    for c in found:
        key = "glueUsd" if c.get("backend") == "glue" else "sagemakerUsd"
        out[key] += float(c.get("costUsd") or 0.0)
        out["bedrockUsd"] += float(c.get("bedrockUsd") or 0.0)
    return {k: round(v, 4) for k, v in out.items()}


def build(
    manifest: Mapping[str, Any], backend: Mapping[str, Any], out: Mapping[str, Any]
) -> dict[str, Any]:
    """The card of one judged run: AX's ModelView parts plus the milestone 51 fields."""
    found = list(out["candidates"])
    purpose = str(manifest.get("purpose") or "classify")
    kinds = [str(k) for k in manifest.get("kinds") or ["tabular"]]
    winner = next((c for c in found if c["id"] == out.get("winner")), None)
    shown = winner or (found[0] if found else {})
    m = dict(shown.get("measured") or {})
    multi = len(manifest.get("classes") or []) > 2
    base = baseline_words(purpose, multi, manifest.get("rule") or {}, str(out.get("ruleWords", "")))
    split = dict(manifest.get("split") or splits.choose(bool(manifest.get("time"))))
    split.pop("cuts", None)
    chart, charts = chart_of(purpose, m)
    card: dict[str, Any] = {
        "purpose": purpose,
        "inputKind": input_kind(kinds),
        "inputKinds": [k for k in KINDS if k in kinds],
        "learner": str(shown.get("learner") or ""),
        "backend": str(shown.get("backend") or "sagemaker"),
        "verdict": verdict_of(purpose, m, winner is not None, base),
        "chart": chart,
        "charts": charts,
        "drivers": list(m.get("drivers") or []),
        "examples": {"unit": str(manifest.get("unit") or "row"), "top": [], "bottom": []},
        "lineage": {"split": splits.describe(split), "job": str(backend.get("rule") or "")},
        "split": split,
        "candidates": [
            {
                k: c[k]
                for k in (
                    "id",
                    "learner",
                    "backend",
                    "status",
                    "reason",
                    "logUrl",
                    "gapLow",
                    "costUsd",
                )
                if k in c
            }
            for c in found
        ],
        "winner": str(out.get("winner") or ""),
        "baselineWords": base,
        "gate": gate_of(purpose, m),
        "cost": costs(found),
    }
    if out.get("refused"):
        card["verdict"] = {"state": "not_trained", "text": str(out["refused"])}
    made: dict[str, Any] = json.loads(json.dumps(card, default=float))
    return made


def from_glue(purpose: str, train: Mapping[str, Any], cost: float = 0.0) -> dict[str, Any]:
    """The card of a Glue version, built from the train output it already has; the Glue jobs
    write nothing new."""
    measured = dict(train.get("measured") or {})
    m = dict(measured.get("judge") or {})
    if measured.get("kind") == "segment":
        m = {"ari": float(measured.get("ari") or 0.0)}
    if measured.get("kind") == "rank":
        m = {
            "rank": dict(measured.get("rank") or {}),
            "auc": float((measured.get("rank") or {}).get("auc", 0.0)),
        }
    passed = bool(m.get("passed", True)) if m else False
    if "rank" in m:
        r = m["rank"]
        passed = r.get("gainAtBudget", 0) >= 0.02 and r.get("calibration", 1) <= 0.05
    if "ari" in m:
        passed = m["ari"] >= 0.8
    words = baseline_words(purpose, False, {}, str(measured.get("rule") or ""))
    learner = "kmeans" if purpose == "segment" else "xgboost"
    chart, charts = (
        chart_of(purpose, m) if "rank" in m or "ari" in m or "auc" in m else ({"kind": "none"}, [])
    )
    card = {
        "purpose": purpose,
        "inputKind": "tabular",
        "inputKinds": ["tabular"],
        "learner": learner,
        "backend": "glue",
        "verdict": verdict_of(purpose, m, passed, words)
        if "auc_low" in m or "ari" in m
        else {"state": "beats" if passed else "loses", "text": str(measured.get("words") or "")},
        "chart": chart,
        "charts": charts,
        "drivers": list(m.get("drivers") or []),
        "lineage": {"split": splits.describe({"kind": "time"})},
        "split": {"kind": "time"},
        "candidates": [
            {
                "id": f"{learner}-glue",
                "learner": learner,
                "backend": "glue",
                "status": "won" if passed else "failed",
            }
        ],
        "winner": f"{learner}-glue" if passed else "",
        "baselineWords": words,
        "gate": gate_of(purpose, m) if ("auc_low" in m or "ari" in m or "rank" in m) else [],
        "cost": {"glueUsd": round(cost, 4), "sagemakerUsd": 0.0, "bedrockUsd": 0.0},
    }
    made: dict[str, Any] = json.loads(json.dumps(card, default=float))
    return made


def write(card: Mapping[str, Any]) -> bytes:
    return contract.write_file("card", card)


def sentence(out: Mapping[str, Any]) -> str:
    found = out["candidates"]
    if out.get("refused"):
        return f"Judged no candidate: {out['refused']}."
    winner = next((c for c in found if c["id"] == out.get("winner")), None)
    if winner is None:
        why = "; ".join(
            f"{c['learner']} on {c['backend']}: {c.get('reason') or c['status']}" for c in found
        )
        return f"No candidate of {len(found)} passed. {why}."
    return (
        f"Judged {len(found)} candidates on the same test rows; {winner['learner']} on "
        f"{winner['backend']} won."
    )
