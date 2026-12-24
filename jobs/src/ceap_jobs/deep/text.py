import io
import json
import shutil
import time
import urllib.request
import zipfile
from pathlib import Path
from typing import Any

import numpy as np
import pandas as pd

from ceap_jobs.deep import infer
from ceap_jobs.deep.common import (
    CALIBRATION,
    TEST,
    TRAIN,
    calibrate,
    fit_isotonic,
    judge,
    make_row_id,
    split_windows,
    to_json,
)
from ceap_jobs.trust.stats import score_auc_fast

INPUT = Path("/opt/ml/input")
MODEL = Path("/opt/ml/model")
CHECKPOINTS = Path("/opt/ml/checkpoints")
FIELDS = {1: "odino", 3: "make", 6: "crash", 11: "component", 13: "state", 16: "received"}
TEXT_FIELD, TYPE_FIELD = 19, 20
TRANSFORM_ROWS = 20_000
ENDPOINT_ROWS = 200


def fetch(s3: Any, bucket: str, key: str, url: str) -> bytes:
    try:
        return bytes(s3.get_object(Bucket=bucket, Key=key)["Body"].read())
    except s3.exceptions.NoSuchKey:
        with urllib.request.urlopen(url, timeout=600) as r:
            raw = bytes(r.read())
        s3.put_object(Bucket=bucket, Key=key, Body=raw)
        return raw


def fetch_base(s3: Any, bucket: str, prefix: str, hp: dict[str, Any]) -> None:
    base = Path("/tmp/base")
    base.mkdir(exist_ok=True)
    listed = s3.list_objects_v2(Bucket=bucket, Prefix=f"{prefix}/").get("Contents", [])
    if listed:
        for item in listed:
            s3.download_file(bucket, item["Key"], str(base / Path(item["Key"]).name))
        return
    from huggingface_hub import snapshot_download

    snapshot_download(
        hp["base"],
        revision=hp["revision"],
        local_dir=base,
        allow_patterns=["*.json", "*.txt", "*.safetensors"],
    )
    for f in base.iterdir():
        if f.is_file():
            s3.upload_file(str(f), bucket, f"{prefix}/{f.name}")


def read_complaints(raw: bytes) -> pd.DataFrame:
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        name = next(n for n in z.namelist() if n.lower().endswith(".txt"))
        with z.open(name) as f:
            df = pd.read_csv(
                f,
                sep="\t",
                header=None,
                dtype=str,
                quoting=3,
                encoding="latin-1",
                on_bad_lines="skip",
                usecols=[*FIELDS, TEXT_FIELD, TYPE_FIELD],
            )
    df = df.rename(columns=FIELDS | {TEXT_FIELD: "text", TYPE_FIELD: "kind"})
    df = df.drop_duplicates("odino").dropna(subset=["text", "received"])
    df = df[df["crash"].isin(["Y", "N"])]
    at = pd.to_datetime(df["received"], format="%Y%m%d", errors="coerce")
    df = df.assign(label=(df["crash"] == "Y").astype(int), label_time=at.astype("int64") // 10**9)
    return df[at.notna()].reset_index(drop=True)


def pick_rule(train: pd.DataFrame, categories: list[str]) -> tuple[str, "pd.Series[float]"]:
    best, best_auc, rates = "", 0.0, pd.Series(dtype=float)
    for c in categories:
        rate = train.groupby(train[c].fillna(""))["label"].mean()
        seen = train[c].fillna("").map(rate).to_numpy(float)
        auc = score_auc_fast(seen, train["label"].to_numpy(int))
        if auc > best_auc:
            best, best_auc, rates = c, auc, rate
    return best, rates


def fine_tune(hp: dict[str, Any], train: pd.DataFrame) -> dict[str, Any]:
    import torch
    from transformers import AutoModelForSequenceClassification, AutoTokenizer

    base = Path("/tmp/base")
    tokenizer = AutoTokenizer.from_pretrained(base)
    if (CHECKPOINTS / "done").exists():
        model = AutoModelForSequenceClassification.from_pretrained(CHECKPOINTS / "model")
        return {"model": model, "tokenizer": tokenizer, "resumed": True}
    torch.manual_seed(int(hp["seed"]))
    model = AutoModelForSequenceClassification.from_pretrained(base, num_labels=2).cuda()
    opt = torch.optim.AdamW(model.parameters(), lr=float(hp["lr"]))
    batch, texts = int(hp["batch"]), train["text"].tolist()
    labels = torch.tensor(train["label"].to_numpy(), dtype=torch.long)
    order = np.random.default_rng(int(hp["seed"])).permutation(len(texts))
    steps = len(order) // batch
    sched = torch.optim.lr_scheduler.LambdaLR(opt, lambda s: max(0.0, 1 - s / max(steps, 1)))
    scaler = torch.amp.GradScaler()
    model.train()
    for step in range(steps):
        idx = order[step * batch : (step + 1) * batch]
        enc = tokenizer(
            [texts[i] for i in idx],
            truncation=True,
            max_length=infer.MAX_LENGTH,
            padding=True,
            return_tensors="pt",
        ).to("cuda")
        with torch.autocast("cuda", dtype=torch.float16):
            loss = model(**enc, labels=labels[idx].cuda()).loss
        opt.zero_grad()
        scaler.scale(loss).backward()
        scaler.step(opt)
        scaler.update()
        sched.step()
        if step % 500 == 0:
            print(json.dumps({"step": step, "of": steps, "loss": float(loss)}), flush=True)
    model.save_pretrained(CHECKPOINTS / "model")
    (CHECKPOINTS / "done").write_text("1")
    return {"model": model.eval(), "tokenizer": tokenizer, "resumed": False}


def save_model(loaded: dict[str, Any], calibrator: dict[str, Any], hp: dict[str, Any]) -> None:
    loaded["model"].save_pretrained(MODEL)
    loaded["tokenizer"].save_pretrained(MODEL)
    (MODEL / "calibrator.json").write_text(to_json(calibrator))
    code = MODEL / "code"
    code.mkdir(exist_ok=True)
    shutil.copy(Path(infer.__file__), code / "inference.py")
    (code / "requirements.txt").write_text(f"transformers=={hp['transformers']}\n")


def lines_of(frame: pd.DataFrame, cols: list[str]) -> bytes:
    return ("\n".join(json.dumps(r) for r in frame[cols].to_dict(orient="records")) + "\n").encode()


def to_parquet(frame: pd.DataFrame) -> bytes:
    out = io.BytesIO()
    frame.to_parquet(out, index=False)
    return out.getvalue()


def main() -> None:
    import boto3

    hp = json.loads((INPUT / "config" / "hyperparameters.json").read_text())
    bucket, out, cache = hp["bucket"], hp["out"].rstrip("/"), hp["cache"].rstrip("/")
    s3, started = boto3.client("s3"), time.time()
    df = read_complaints(fetch(s3, bucket, f"{cache}/complaints.zip", hp["url"]))
    df["row_id"] = [
        make_row_id(k, float(t)) for k, t in zip(df["odino"], df["label_time"], strict=True)
    ]
    df["window"] = split_windows(df["label_time"].to_numpy(float))
    loaded_at = time.time()
    frames = {w: df[df["window"] == w].reset_index(drop=True) for w in (TRAIN, CALIBRATION, TEST)}
    fetch_base(s3, bucket, f"{cache}/base/{hp['revision']}", hp)
    best, rates = pick_rule(frames[TRAIN], json.loads(hp["categories"]))
    tuned = fine_tune(hp, frames[TRAIN])
    trained_at = time.time()
    loaded = {"model": tuned["model"].eval(), "tokenizer": tuned["tokenizer"], "device": "cuda"}
    cal_raw = np.asarray(infer.score_texts(loaded, frames[CALIBRATION]["text"].tolist()))
    calibrator = fit_isotonic(
        cal_raw, frames[CALIBRATION]["label"].to_numpy(float), np.ones(len(cal_raw))
    )
    test = frames[TEST]
    raw = np.asarray(infer.score_texts(loaded, test["text"].tolist()))
    test = test.assign(
        score=raw,
        chance=calibrate(calibrator, raw),
        rule=test[best].fillna("").map(rates).fillna(0.0).to_numpy(float),
    )
    scored_at = time.time()
    judged = judge(test)
    save_model(loaded, calibrator, hp)
    rng = np.random.default_rng(7)
    sample = test.iloc[rng.choice(len(test), min(TRANSFORM_ROWS, len(test)), replace=False)]
    metrics = {
        "rows": {w: len(f) for w, f in frames.items()},
        "positives": {w: int(f["label"].sum()) for w, f in frames.items()},
        "scored": int(np.isfinite(raw).sum()),
        "auc": score_auc_fast(raw, test["label"].to_numpy(int)),
        "rule": f"the label rate by {best} in the train window",
        "judge": judged,
        "resumed": tuned["resumed"],
        "seconds": {
            "load": loaded_at - started,
            "train": trained_at - loaded_at,
            "score": scored_at - trained_at,
            "total": time.time() - started,
        },
    }
    puts = {
        "scores/test.parquet": to_parquet(test[["row_id", "label", "score", "chance", "rule"]]),
        "scores/calibration.parquet": to_parquet(
            frames[CALIBRATION][["row_id", "label"]].assign(score=cal_raw)
        ),
        "transform/in/rows.jsonl": lines_of(sample, ["row_id", "text"]),
        "transform/expected.jsonl": lines_of(sample, ["row_id", "score", "chance"]),
        "endpoint/rows.jsonl": lines_of(sample.iloc[:ENDPOINT_ROWS], ["row_id", "text", "score"]),
        "metrics.json": to_json(metrics).encode(),
    }
    for key, body in puts.items():
        s3.put_object(Bucket=bucket, Key=f"{out}/{key}", Body=body)


if __name__ == "__main__":
    main()
