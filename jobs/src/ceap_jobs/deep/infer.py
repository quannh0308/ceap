import json
from pathlib import Path
from typing import Any

import numpy as np

MAX_LENGTH = 256
BATCH = 64
SEP = "\n"


def load_model(model_dir: str) -> dict[str, Any]:
    import torch
    from transformers import AutoModelForSequenceClassification, AutoTokenizer

    torch.backends.cuda.matmul.allow_tf32 = False
    torch.backends.cudnn.allow_tf32 = False
    device = "cuda" if torch.cuda.is_available() else "cpu"
    model = AutoModelForSequenceClassification.from_pretrained(model_dir).to(device).eval()
    tokenizer = AutoTokenizer.from_pretrained(model_dir)
    folder = Path(model_dir)
    calibrator = json.loads((folder / "calibrator.json").read_text())
    about = folder / "manifest.json"
    manifest = json.loads(about.read_text()) if about.exists() else {}
    return {
        "model": model,
        "tokenizer": tokenizer,
        "calibrator": calibrator,
        "device": device,
        "columns": manifest.get("textColumns", ["text"]),
    }


def score_probabilities(loaded: dict[str, Any], texts: list[str]) -> list[list[float]]:
    import torch

    out: list[list[float]] = []
    with torch.no_grad():
        for start in range(0, len(texts), BATCH):
            batch = loaded["tokenizer"](
                texts[start : start + BATCH],
                truncation=True,
                max_length=MAX_LENGTH,
                padding=True,
                return_tensors="pt",
            ).to(loaded["device"])
            logits = loaded["model"](**batch).logits.float()
            out.extend(torch.softmax(logits, dim=-1).cpu().tolist())
    return out


def score_texts(loaded: dict[str, Any], texts: list[str]) -> list[float]:
    return [p[1] for p in score_probabilities(loaded, texts)]


def text_of(record: dict[str, Any], columns: list[str]) -> str:
    return SEP.join("" if record.get(c) is None else str(record.get(c)) for c in columns)


def score_records(loaded: dict[str, Any], records: list[dict[str, Any]]) -> list[dict[str, Any]]:
    probs = score_probabilities(
        loaded, [text_of(r, loaded.get("columns", ["text"])) for r in records]
    )
    cal = loaded["calibrator"]
    out = []
    for r, p in zip(records, probs, strict=False):
        if len(p) == 2:
            chance = float(np.interp(p[1], cal["x"], cal["y"])) if cal.get("x") else p[1]
            out.append({"row_id": r.get("row_id"), "score": p[1], "chance": chance})
        else:
            out.append({"row_id": r.get("row_id"), "scores": p})
    return out


def model_fn(model_dir: str) -> dict[str, Any]:
    return load_model(model_dir)


def input_fn(body: Any, content_type: str) -> list[dict[str, Any]]:
    text = body.decode() if isinstance(body, (bytes, bytearray)) else str(body)
    if content_type == "application/json":
        parsed = json.loads(text)
        return parsed if isinstance(parsed, list) else [parsed]
    return [json.loads(line) for line in text.splitlines() if line.strip()]


def predict_fn(records: list[dict[str, Any]], loaded: dict[str, Any]) -> list[dict[str, Any]]:
    return score_records(loaded, records)


def output_fn(scored: list[dict[str, Any]], accept: str) -> str:
    return "\n".join(json.dumps(s) for s in scored) + "\n"
