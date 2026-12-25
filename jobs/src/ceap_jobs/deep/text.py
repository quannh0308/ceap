from __future__ import annotations

import io
import json
import shutil
import time
from pathlib import Path
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray

from ceap_jobs.deep import infer
from ceap_jobs.deep.common import CALIBRATION, TEST, TRAIN, fit_isotonic, to_json

INPUT = Path("/opt/ml/input")
MODEL = Path("/opt/ml/model")
CHECKPOINTS = Path("/opt/ml/checkpoints")
SAVES = 10
SEP = "\n"


def read_window(name: str, root: Path = INPUT / "data") -> pd.DataFrame:
    files = sorted(
        f for f in (root / name).rglob("*") if f.is_file() and not f.name.startswith("_")
    )
    return pd.concat([pd.read_parquet(f) for f in files], ignore_index=True)


def text_columns(manifest: dict[str, Any]) -> list[str]:
    cols = [m["column"] for m in manifest.get("media", []) if m.get("inputKind") == "text"]
    if not cols:
        raise ValueError("the export has no text column to fine-tune on")
    return cols


def texts_of(frame: pd.DataFrame, cols: list[str]) -> list[str]:
    return frame[cols].fillna("").astype(str).agg(SEP.join, axis=1).tolist()


def label_index(frame: pd.DataFrame, classes: list[Any]) -> NDArray[Any]:
    index = {c: i for i, c in enumerate(classes)}
    return frame["label"].map(index).to_numpy(dtype=int)


def read_state(folder: Path) -> dict[str, Any]:
    path = folder / "state.json"
    return json.loads(path.read_text()) if path.exists() else {"step": 0, "done": False}


def save_state(
    folder: Path, model: Any, opt: Any, sched: Any, scaler: Any, state: dict[str, Any]
) -> None:
    import torch

    model.save_pretrained(folder / "model")
    torch.save(
        {"opt": opt.state_dict(), "sched": sched.state_dict(), "scaler": scaler.state_dict()},
        folder / "train.pt",
    )
    (folder / "state.json").write_text(json.dumps(state))


def fine_tune(
    hp: dict[str, Any], texts: list[str], labels: NDArray[Any], classes: int, base: Path
) -> dict[str, Any]:
    import torch
    from transformers import AutoModelForSequenceClassification, AutoTokenizer

    tokenizer = AutoTokenizer.from_pretrained(base)
    state = read_state(CHECKPOINTS)
    source = CHECKPOINTS / "model" if state["step"] else base
    model = AutoModelForSequenceClassification.from_pretrained(source, num_labels=classes).cuda()
    if state["done"]:
        return {"model": model.eval(), "tokenizer": tokenizer, "resumedAt": state["step"]}
    torch.manual_seed(int(hp["seed"]))
    opt = torch.optim.AdamW(model.parameters(), lr=float(hp["lr"]))
    batch = int(hp["batch"])
    order = np.random.default_rng(int(hp["seed"])).permutation(len(texts))
    steps = len(order) // batch
    sched = torch.optim.lr_scheduler.LambdaLR(opt, lambda s: max(0.0, 1 - s / max(steps, 1)))
    scaler = torch.amp.GradScaler()
    resumed = int(state["step"])
    if resumed:
        saved = torch.load(CHECKPOINTS / "train.pt", weights_only=False)
        opt.load_state_dict(saved["opt"])
        sched.load_state_dict(saved["sched"])
        scaler.load_state_dict(saved["scaler"])
    every = max(steps // SAVES, 1)
    y = torch.tensor(labels, dtype=torch.long)
    model.train()
    for step in range(resumed, steps):
        idx = order[step * batch : (step + 1) * batch]
        enc = tokenizer(
            [texts[i] for i in idx],
            truncation=True,
            max_length=infer.MAX_LENGTH,
            padding=True,
            return_tensors="pt",
        ).to("cuda")
        with torch.autocast("cuda", dtype=torch.float16):
            loss = model(**enc, labels=y[idx].cuda()).loss
        opt.zero_grad()
        scaler.scale(loss).backward()
        scaler.step(opt)
        scaler.update()
        sched.step()
        if (step + 1) % every == 0 and step + 1 < steps:
            save_state(CHECKPOINTS, model, opt, sched, scaler, {"step": step + 1, "done": False})
            print(json.dumps({"step": step + 1, "of": steps, "loss": float(loss)}), flush=True)
    save_state(CHECKPOINTS, model, opt, sched, scaler, {"step": steps, "done": True})
    return {"model": model.eval(), "tokenizer": tokenizer, "resumedAt": resumed}


def scores_of(frame: pd.DataFrame, raw: NDArray[Any]) -> pd.DataFrame:
    out = frame[["row_id", "label"]].copy()
    if raw.shape[1] == 2:
        out["score"] = raw[:, 1]
        return out
    for i in range(raw.shape[1]):
        out[f"score_{i}"] = raw[:, i]
    return out


def save_model(
    loaded: dict[str, Any], calibrator: dict[str, Any], manifest: dict[str, Any], cols: list[str]
) -> None:
    loaded["model"].save_pretrained(MODEL)
    loaded["tokenizer"].save_pretrained(MODEL)
    (MODEL / "calibrator.json").write_text(to_json(calibrator))
    (MODEL / "manifest.json").write_text(to_json({**manifest, "textColumns": cols}))
    code = MODEL / "code"
    code.mkdir(exist_ok=True)
    shutil.copy(Path(infer.__file__), code / "inference.py")


def to_parquet(frame: pd.DataFrame) -> bytes:
    out = io.BytesIO()
    frame.to_parquet(out, index=False)
    return out.getvalue()


def main() -> None:
    import boto3

    hp = json.loads((INPUT / "config" / "hyperparameters.json").read_text())
    bucket, out = hp["bucket"], hp["out"].rstrip("/")
    manifest = json.loads((INPUT / "data" / "manifest" / "manifest.json").read_text())
    classes, cols = list(manifest["classes"]), text_columns(manifest)
    started = time.time()
    frames = {w: read_window(w) for w in (TRAIN, CALIBRATION, TEST)}
    tuned = fine_tune(
        hp,
        texts_of(frames[TRAIN], cols),
        label_index(frames[TRAIN], classes),
        max(len(classes), 2),
        INPUT / "data" / "base",
    )
    trained = time.time()
    loaded = {"model": tuned["model"], "tokenizer": tuned["tokenizer"], "device": "cuda"}
    cal = np.asarray(infer.score_probabilities(loaded, texts_of(frames[CALIBRATION], cols)))
    test = np.asarray(infer.score_probabilities(loaded, texts_of(frames[TEST], cols)))
    calibrator: dict[str, Any] = {}
    if cal.shape[1] == 2:
        calibrator = fit_isotonic(
            cal[:, 1], label_index(frames[CALIBRATION], classes).astype(float), np.ones(len(cal))
        )
    save_model(loaded, calibrator, manifest, cols)
    metrics = {
        "rows": {w: len(f) for w, f in frames.items()},
        "scored": int(np.isfinite(test).all(axis=1).sum()),
        "classes": len(classes),
        "resumedAt": tuned["resumedAt"],
        "seconds": {"train": trained - started, "total": time.time() - started},
    }
    s3 = boto3.client("s3")
    puts = {
        "scores/calibration.parquet": to_parquet(scores_of(frames[CALIBRATION], cal)),
        "scores/test.parquet": to_parquet(scores_of(frames[TEST], test)),
        "metrics.json": to_json(metrics).encode(),
    }
    for key, body in puts.items():
        s3.put_object(Bucket=bucket, Key=f"{out}/{key}", Body=body)


if __name__ == "__main__":
    main()
