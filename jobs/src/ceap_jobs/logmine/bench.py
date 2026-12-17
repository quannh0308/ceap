import csv
import io
import sys
import urllib.request
from pathlib import Path

from ceap_jobs.logmine.accuracy import grouping_accuracy
from ceap_jobs.logmine.masks import mask_line
from ceap_jobs.logmine.state import load_miner, template_id

LOGHUB = "https://raw.githubusercontent.com/logpai/loghub/dd61d0952749ee7963bde24220d1be5ede023033"
PUBLISHED = {
    "HDFS": 0.9975,
    "Hadoop": 0.9475,
    "Spark": 0.92,
    "Zookeeper": 0.9665,
    "BGL": 0.9625,
    "HPC": 0.887,
    "Thunderbird": 0.955,
    "Windows": 0.997,
    "Linux": 0.69,
    "Android": 0.911,
    "HealthApp": 0.78,
    "Apache": 1.0,
    "Proxifier": 0.5265,
    "OpenSSH": 0.7875,
    "OpenStack": 0.7325,
    "Mac": 0.7865,
}
CITATION = (
    'Zhu et al., "Tools and Benchmarks for Automated Log Parsing", ICSE-SEIP 2019; '
    "Loghub 2k samples, research or academic use only"
)


def score(contents: list[str], events: list[str]) -> float:
    masked = [mask_line(c)[0] for c in contents]
    miner = load_miner(None)
    for text in masked:
        miner.add_log_message(text)
    predicted = [template_id(miner.match(text, "fallback")) for text in masked]
    return grouping_accuracy(predicted, events)


def read_sample(system: str, folder: Path) -> tuple[list[str], list[str]]:
    path = folder / f"{system}_2k.log_structured.csv"
    if not path.exists():
        folder.mkdir(parents=True, exist_ok=True)
        url = f"{LOGHUB}/{system}/{system}_2k.log_structured.csv"
        with urllib.request.urlopen(url, timeout=60) as resp:  # noqa: S310
            path.write_bytes(resp.read())
    rows = list(csv.DictReader(io.StringIO(path.read_text(encoding="utf-8", errors="replace"))))
    return [r["Content"] for r in rows], [r["EventId"] for r in rows]


def main(folder: str) -> int:
    print(f"{'system':<12} {'ceap':>6} {'drain':>6} {'diff':>6}")
    scores = []
    for system, published in PUBLISHED.items():
        got = score(*read_sample(system, Path(folder)))
        scores.append(got)
        print(f"{system:<12} {got:6.3f} {published:6.3f} {got - published:+6.3f}")
    mean, target = sum(scores) / len(scores), sum(PUBLISHED.values()) / len(PUBLISHED)
    print(f"{'mean':<12} {mean:6.3f} {target:6.3f} {mean - target:+6.3f}")
    print(f"Source: {CITATION}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1] if len(sys.argv) > 1 else "../data/raw/loghub"))
