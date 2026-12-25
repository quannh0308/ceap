"""What each input kind is embedded with, how a request is built and read, what a value costs."""

import base64
import hashlib
import json
from dataclasses import dataclass, field
from typing import Any

import numpy as np
from numpy.typing import NDArray

Vec = NDArray[np.float32]
TEXT = "text"
IMAGE = "image"
VIDEO = "video"
KINDS = (TEXT, IMAGE, VIDEO)
TEXT_MODEL = "amazon.titan-embed-text-v2:0"
MEDIA_MODEL = "amazon.nova-2-multimodal-embeddings-v1:0"
DIMS = 1024
SYNC_SECONDS = 30.0
SEGMENT_SECONDS = 10
TEXT_CHARS = 8000
CHARS_PER_TOKEN = 4
BATCH_SHARE = 0.5
USD = {
    "text_per_1k_tokens": 0.00002,
    "media_text_per_1k_tokens": 0.000135,
    "image": 0.00006,
    "video_second": 0.0007,
}
FORMATS = {
    "png": "png",
    "jpg": "jpeg",
    "jpeg": "jpeg",
    "gif": "gif",
    "webp": "webp",
    "mp4": "mp4",
    "mov": "mov",
    "mkv": "mkv",
    "webm": "webm",
    "mpeg": "mpeg",
    "mpg": "mpg",
}


@dataclass
class Value:
    """One value to embed: a text, an image, or a span of a video object."""

    key: str
    column: str
    kind: str
    text: str = ""
    uri: str = ""
    start_s: float | None = None
    end_s: float | None = None
    duration_s: float | None = None
    tag: str = ""
    masked: bool = False
    hash: str = field(default="")

    @property
    def model(self) -> str:
        return TEXT_MODEL if self.kind == TEXT else MEDIA_MODEL

    @property
    def span(self) -> float:
        if self.start_s is not None and self.end_s is not None:
            return self.end_s - self.start_s
        return self.duration_s if self.duration_s is not None else float("inf")

    @property
    def needs_async(self) -> bool:
        """A video over the sync limit, or a span cut from one, goes to async segmentation."""
        if self.kind != VIDEO:
            return False
        whole = self.duration_s if self.duration_s is not None else float("inf")
        return whole > SYNC_SECONDS


def content_hash(v: Value) -> str:
    """The cache key: the model, the kind and what is embedded (masked text, or object, version and
    span).
    """
    what = v.text if v.kind == TEXT else json.dumps([v.uri, v.tag, v.start_s, v.end_s])
    return hashlib.sha256(f"{v.model}\n{v.kind}\n{what}".encode()).hexdigest()


def format_of(uri: str) -> str:
    ext = uri.rsplit(".", 1)[-1].lower() if "." in uri else ""
    if ext not in FORMATS:
        raise ValueError(f"cannot embed {uri}: the file type .{ext} is not one Bedrock reads")
    return FORMATS[ext]


def build_body(v: Value) -> dict[str, Any]:
    """The InvokeModel body, which is also a batch record's modelInput."""
    if v.kind == TEXT:
        return {"inputText": v.text[:TEXT_CHARS] or " ", "dimensions": DIMS, "normalize": True}
    source = {"s3Location": {"uri": v.uri}}
    media: dict[str, Any] = {"format": format_of(v.uri), "source": source}
    if v.kind == VIDEO:
        media["embeddingMode"] = "AUDIO_VIDEO_COMBINED"
    return {
        "taskType": "SINGLE_EMBEDDING",
        "singleEmbeddingParams": {
            "embeddingPurpose": "GENERIC_INDEX",
            "embeddingDimension": DIMS,
            v.kind: media,
        },
    }


def build_async_input(uri: str) -> dict[str, Any]:
    return {
        "taskType": "SEGMENTED_EMBEDDING",
        "segmentedEmbeddingParams": {
            "embeddingPurpose": "GENERIC_INDEX",
            "embeddingDimension": DIMS,
            "video": {
                "format": format_of(uri),
                "source": {"s3Location": {"uri": uri}},
                "embeddingMode": "AUDIO_VIDEO_COMBINED",
                "segmentationConfig": {"durationSeconds": SEGMENT_SECONDS},
            },
        },
    }


def read_vector(v: Value, out: dict[str, Any]) -> tuple[Vec, int]:
    """The vector and the tokens of one InvokeModel reply or batch modelOutput."""
    if v.kind == TEXT:
        return np.asarray(out["embedding"], dtype=np.float32), int(
            out.get("inputTextTokenCount", 0)
        )
    return np.asarray(out["embeddings"][0]["embedding"], dtype=np.float32), 0


def price(v: Value, tokens: int, batch: bool = False) -> float:
    if v.kind == TEXT:
        usd = USD["text_per_1k_tokens"] * max(tokens, len(v.text) // CHARS_PER_TOKEN) / 1000
    elif v.kind == IMAGE:
        usd = USD["image"]
    else:
        seconds = v.span if v.span != float("inf") else SYNC_SECONDS
        usd = USD["video_second"] * seconds
    return usd * (BATCH_SHARE if batch else 1.0)


def pack(vector: Vec) -> str:
    return base64.b64encode(np.asarray(vector, dtype="<f4").tobytes()).decode()


def unpack(text: str) -> Vec:
    return np.frombuffer(base64.b64decode(text), dtype="<f4")


def average_span(segments: list[dict[str, Any]], start: float | None, end: float | None) -> Vec:
    """The mean of the segment vectors that overlap the span; the whole object when no span is
    named.
    """
    lo = start if start is not None else float("-inf")
    hi = end if end is not None else float("inf")
    picked = [
        s["embedding"]
        for s in segments
        if s.get("status", "SUCCESS") == "SUCCESS"
        and float(s["segmentMetadata"]["segmentStartSeconds"]) < hi
        and float(s["segmentMetadata"]["segmentEndSeconds"]) > lo
    ]
    if not picked:
        raise ValueError(f"no embedded segment overlaps {lo}-{hi} s")
    mean = np.mean(np.asarray(picked, dtype=np.float32), axis=0)
    norm = float(np.linalg.norm(mean))
    out: Vec = mean / norm if norm else mean
    return out
