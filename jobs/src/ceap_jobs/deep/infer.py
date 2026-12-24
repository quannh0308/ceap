import json
from pathlib import Path
from typing import Any

import numpy as np

MAX_LENGTH = 256
BATCH = 64


def load_model(model_dir: str) -> dict[str, Any]:
    import torch
    from transformers import AutoModelForSequenceClassification, AutoTokenizer

    torch.backends.cuda.matmul.allow_tf32 = False
    torch.backends.cudnn.allow_tf32 = False
    device = "cuda" if torch.cuda.is_available() else "cpu"
    model = AutoModelForSequenceClassification.from_pretrained(model_dir).to(device).eval()
    tokenizer = AutoTokenizer.from_pretrained(model_dir)
    calibrator = json.loads((Path(model_dir) / "calibrator.json").read_text())
    return {"model": model, "tokenizer": tokenizer, "calibrator": calibrator, "device": device}


def score_texts(loaded: dict[str, Any], texts: list[str]) -> list[float]:
    import torch

    out: list[float] = []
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
            out.extend(torch.softmax(logits, dim=-1)[:, 1].cpu().tolist())
    return out


def score_records(loaded: dict[str, Any], records: list[dict[str, Any]]) -> list[dict[str, Any]]:
    raw = score_texts(loaded, [str(r["text"]) for r in records])
    cal = loaded["calibrator"]
    chances = np.interp(raw, cal["x"], cal["y"])
    return [
        {"row_id": r["row_id"], "score": s, "chance": float(c)}
        for r, s, c in zip(records, raw, chances, strict=True)
    ]


def model_fn(model_dir: str) -> dict[str, Any]:
    return load_model(model_dir)


def input_fn(body: Any, content_type: str) -> list[dict[str, Any]]:
    text = body.decode() if isinstance(body, bytes | bytearray) else str(body)
    if content_type == "application/json":
        parsed = json.loads(text)
        return parsed if isinstance(parsed, list) else [parsed]
    return [json.loads(line) for line in text.splitlines() if line.strip()]


def predict_fn(records: list[dict[str, Any]], loaded: dict[str, Any]) -> list[dict[str, Any]]:
    return score_records(loaded, records)


def output_fn(scored: list[dict[str, Any]], accept: str) -> str:
    return "\n".join(json.dumps(s) for s in scored) + "\n"
