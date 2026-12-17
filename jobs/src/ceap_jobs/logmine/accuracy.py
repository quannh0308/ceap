from collections import defaultdict
from collections.abc import Hashable, Sequence

from ceap_jobs.logmine.formats import detect_format, parse_line
from ceap_jobs.logmine.masks import mask_line
from ceap_jobs.logmine.state import load_miner, template_id


def group_lines(files: dict[str, list[str]], year: int = 2026) -> dict[tuple[str, int], str]:
    masked: dict[tuple[str, int], str] = {}
    for name, lines in files.items():
        fmt = detect_format(lines)
        for i, line in enumerate(lines, start=1):
            if line.strip():
                masked[(name, i)] = mask_line(parse_line(line, fmt, year).content)[0]
    miner = load_miner(None)
    for text in masked.values():
        miner.add_log_message(text)
    return {at: template_id(miner.match(text, "fallback")) for at, text in masked.items()}


def grouping_accuracy(predicted: Sequence[Hashable], truth: Sequence[Hashable]) -> float:
    if len(predicted) != len(truth) or not truth:
        raise ValueError("predicted and truth need the same lines, at least one")
    by_pred: dict[Hashable, set[int]] = defaultdict(set)
    by_truth: dict[Hashable, set[int]] = defaultdict(set)
    for i, (p, t) in enumerate(zip(predicted, truth, strict=True)):
        by_pred[p].add(i)
        by_truth[t].add(i)
    correct = sum(len(lines) for lines in by_pred.values() if lines == by_truth[truth[min(lines)]])
    return correct / len(truth)
