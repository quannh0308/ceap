"""What a text, image or video column holds, from its embeddings: groups, their stability, text
facts and drift.
"""

import random
from collections import Counter
from collections.abc import Callable, Mapping, Sequence
from typing import Any

import numpy as np

from ceap_jobs.embed.models import Vec
from ceap_jobs.monitor.drift import judge_feature
from ceap_jobs.monitor.stats import measure_psi

SAMPLE = 5000
MAX_GROUPS = 8
MIN_GROUPS = 2
MIN_GROUP_VALUES = 40
STABLE_ARI = 0.8
NEAR_DUPLICATE = 0.02
EXAMPLES = 5
TOP_LANGUAGES = 3
NULL_DRAWS = 200
SEED = 7
KIND = "embedding_share"
LANGUAGE_DETECTOR = "lingua-language-detector==2.1.1"
Detect = Callable[[Sequence[str]], list[str | None]]


def normalise(x: Vec) -> Vec:
    n = np.linalg.norm(x, axis=1, keepdims=True)
    out: Vec = x / np.where(n == 0, 1, n)
    return out


def fit_groups(x: Vec, seed: int = SEED) -> Any:
    """k-means on unit vectors with k from 2 to 8 picked by silhouette; fewer when the sample is
    small.
    """
    from sklearn.cluster import KMeans  # type: ignore[import-untyped]
    from sklearn.metrics import silhouette_score  # type: ignore[import-untyped]

    top = min(MAX_GROUPS, max(MIN_GROUPS, len(x) // MIN_GROUP_VALUES))
    best, best_score = None, -2.0
    for k in range(MIN_GROUPS, top + 1):
        km = KMeans(n_clusters=k, n_init=4, random_state=seed).fit(x)
        score = silhouette_score(x, km.labels_, sample_size=min(len(x), 2000), random_state=seed)
        if score > best_score:
            best, best_score = km, score
    return best


def stability(a: Vec, b: Vec, k: int) -> float:
    """ARI between two fits of k groups, one per half of the sample, on the whole sample."""
    from sklearn.cluster import KMeans
    from sklearn.metrics import adjusted_rand_score

    both = np.vstack([a, b])
    one = KMeans(n_clusters=k, n_init=4, random_state=SEED).fit(a).predict(both)
    two = KMeans(n_clusters=k, n_init=4, random_state=SEED + 1).fit(b).predict(both)
    return float(adjusted_rand_score(one, two))


def near_duplicate_share(x: Vec) -> float:
    """The share of values whose nearest other value is within cosine distance 0.02."""
    if len(x) < 2:
        return 0.0
    close = 0
    for i in range(0, len(x), 512):
        sims = x[i : i + 512] @ x.T
        for j in range(sims.shape[0]):
            sims[j, i + j] = -1.0
        close += int(np.sum(sims.max(axis=1) >= 1 - NEAR_DUPLICATE))
    return close / len(x)


def text_facts(texts: Sequence[str], detect: Detect | None) -> dict[str, Any]:
    lengths = np.asarray([len(t) for t in texts]) if texts else np.zeros(1)
    facts: dict[str, Any] = {
        "lengthP10": int(np.percentile(lengths, 10)),
        "lengthP50": int(np.percentile(lengths, 50)),
        "lengthP90": int(np.percentile(lengths, 90)),
        "emptyShare": round(sum(1 for t in texts if not t.strip()) / max(len(texts), 1), 4),
        "languageDetector": LANGUAGE_DETECTOR,
    }
    if detect is None:
        facts["languages"] = None
        return facts
    found = [lang for lang in detect([t for t in texts if t.strip()]) if lang]
    counts = Counter(found).most_common(TOP_LANGUAGES)
    facts["languages"] = [
        {"language": lang, "share": round(n / max(len(found), 1), 4)} for lang, n in counts
    ]
    return facts


def lingua_detector() -> Detect:
    from lingua import LanguageDetectorBuilder  # type: ignore[import-not-found]

    d = LanguageDetectorBuilder.from_all_languages().with_low_accuracy_mode().build()

    def detect(texts: Sequence[str]) -> list[str | None]:
        out = d.detect_languages_in_parallel_of(list(texts))
        return [lang.iso_code_639_1.name.lower() if lang else None for lang in out]

    return detect


def understand_column(
    column: str,
    kind: str,
    vectors: Vec,
    shown: Sequence[str],
    detect: Detect | None = None,
    name: Callable[[list[str]], str | None] | None = None,
) -> dict[str, Any]:
    """Facts of one column: count, groups with sizes and up to 5 examples, stability, and text
    facts for text.
    """
    rng = random.Random(SEED)
    pick = rng.sample(range(len(vectors)), min(SAMPLE, len(vectors)))
    x = normalise(vectors[pick])
    out: dict[str, Any] = {
        "column": column,
        "kind": kind,
        "values": len(vectors),
        "sample": len(pick),
    }
    out["nearDuplicateShare"] = round(near_duplicate_share(x), 4)
    if kind == "text":
        out |= text_facts([shown[i] for i in pick], detect)
    if len(x) < MIN_GROUPS * MIN_GROUP_VALUES:
        out |= {"groups": [], "stable": False, "why": f"{len(x)} values are too few to group"}
        return out
    km = fit_groups(x)
    half = len(x) // 2
    ari = stability(x[:half], x[half:], km.n_clusters)
    stable = ari >= STABLE_ARI
    groups = []
    for g in range(km.n_clusters):
        members = np.flatnonzero(km.labels_ == g)
        near = members[np.argsort(-(x[members] @ km.cluster_centers_[g]))[:EXAMPLES]]
        examples = [shown[pick[i]] for i in near]
        groups.append(
            {
                "group": g,
                "share": round(len(members) / len(x), 4),
                "examples": examples,
                "name": name(examples) if (stable and name) else None,
            }
        )
    out |= {
        "groups": groups,
        "ari": round(ari, 4),
        "stable": stable,
        "centroids": [[round(float(v), 6) for v in c] for c in km.cluster_centers_],
        "why": f"two samples agree on {ari:.0%} of groups"
        + ("" if stable else f", under {STABLE_ARI:.0%}, so the brief names none"),
    }
    return out


def assign(vectors: Vec, centroids: Vec) -> Any:
    return np.argmax(normalise(vectors) @ normalise(centroids).T, axis=1)


def embedding_share(
    column: str, ref: Mapping[str, Any], vectors: Vec, draws: int = NULL_DRAWS
) -> dict[str, Any]:
    """A Drift.Features item of kind embedding_share: the reference run's groups as bins, shares
    then and now.
    """
    centroids = np.asarray(ref["centroids"], dtype=np.float32)
    ref_shares = [float(g["share"]) for g in ref["groups"]]
    k = len(ref_shares)
    labels = assign(vectors, centroids) if len(vectors) else np.zeros(0, dtype=int)
    now_shares = [float(np.sum(labels == g)) / max(len(labels), 1) for g in range(k)]
    psi = measure_psi(ref_shares, now_shares)
    rng = np.random.default_rng(SEED)
    p = np.asarray(ref_shares) / max(sum(ref_shares), 1e-12)
    null = [
        measure_psi(ref_shares, list(rng.multinomial(max(len(labels), 1), p) / max(len(labels), 1)))
        for _ in range(draws)
    ]
    null_psi = float(np.percentile(null, 95))
    bins = [g.get("name") or f"group {g['group'] + 1}" for g in ref["groups"]]
    return {
        "feature": column,
        "kind": KIND,
        "psi": round(psi, 4),
        "nullPsi": round(null_psi, 4),
        "ks": None,
        "nullKs": None,
        "missingRef": 0.0,
        "missingNow": 0.0,
        "state": judge_feature(psi, None, {"psi": null_psi, "ks": 0.0}, 0.0),
        "bins": bins,
        "refShares": [round(s, 6) for s in ref_shares],
        "nowShares": [round(s, 6) for s in now_shares],
    }
