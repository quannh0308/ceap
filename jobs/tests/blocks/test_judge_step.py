import json
from typing import Any

import numpy as np
import pandas as pd
import pytest
from numpy.typing import NDArray
from pyspark.sql import SparkSession

from ceap_jobs.blocks import candidates as cands
from ceap_jobs.blocks import card, contract, judge_step
from ceap_jobs.deep import split
from ceap_jobs.trust import multiclass

DRAWS = 60


def objects(sizes: dict[str, int], seed: int = 5) -> pd.DataFrame:
    rng = np.random.default_rng(seed)
    rows = []
    for label, n in sizes.items():
        for i in range(n):
            rows.append(
                {
                    "key": f"obj/{label}/{i:05d}.png",
                    "label": label,
                    "k_shape": str(rng.integers(0, 4)),
                    "bytes": float(rng.integers(1_000, 90_000)),
                    "format": str(rng.choice(["png", "jpg"])),
                }
            )
    df = pd.DataFrame(rows)
    df["row_id"] = [contract.row_id(k, "", "") for k in df["key"]]
    df["window"], _ = split.split_frame(df, key="key")
    return df


class Store:
    """An export and candidate scores in memory, read by key as the judge step reads S3."""

    def __init__(self) -> None:
        self.files: dict[str, pd.DataFrame] = {}

    def read(self, key: str) -> pd.DataFrame:
        return self.files[key.rstrip("/")].reset_index(drop=True)

    def add_export(self, df: pd.DataFrame, prefix: str = "exp") -> None:
        for w in split.TRAIN, split.CALIBRATION, split.TEST:
            self.files[f"{prefix}/window={w}"] = df[df["window"] == w].drop(columns="window")

    def add_scores(self, name: str, df: pd.DataFrame, scores: pd.DataFrame) -> str:
        for w in split.CALIBRATION, split.TEST:
            keep = df["window"] == w
            self.files[f"sc/{name}/{w}.parquet"] = scores[keep.to_numpy()].assign(
                row_id=df.loc[keep, "row_id"].to_numpy()
            )
        return f"sc/{name}"


def inputs_of(store: Store, spark: SparkSession, **manifest: Any) -> judge_step.Inputs:
    base = {
        "kinds": ["image"],
        "split": {"kind": "hash", "seed": split.SEED},
        "metadata": ["bytes", "format"],
        "key": "key",
    }
    return judge_step.Inputs(base | manifest, store.read, "exp", spark)


def binary_scores(y: NDArray[Any], strength: float, seed: int) -> pd.DataFrame:
    rng = np.random.default_rng(seed)
    return pd.DataFrame({"raw": y * strength + rng.normal(0, 1, len(y))})


def binary_table(seed: int = 5) -> pd.DataFrame:
    df = objects({"yes": 4000, "no": 6000}, seed)
    df["label"] = (df["label"] == "yes").astype(int)
    return df


def cand(name: str, learner: str, key: str) -> dict[str, Any]:
    return {
        "id": name,
        "learner": learner,
        "backend": "sagemaker",
        "status": "fit",
        "scoresKey": key,
        "costUsd": 0.1,
    }


def test_an_unseparated_complex_winner_loses_and_the_simpler_one_wins(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    y = df["label"].to_numpy()
    base = binary_scores(y, 1.5, 1)
    near = base + np.random.default_rng(9).normal(0, 0.02, (len(y), 1))
    found = [
        cand("finetune-sagemaker", "finetune", store.add_scores("ft", df, near)),
        cand("embed_xgboost-sagemaker", "embed_xgboost", store.add_scores("ex", df, base)),
    ]
    out = judge_step.judge_all(inputs_of(store, spark), found, DRAWS)
    by = {c["id"]: c for c in out["candidates"]}
    assert out["winner"] == "embed_xgboost-sagemaker"
    assert by["finetune-sagemaker"]["status"] == "lost"
    assert "simpler one stays" in by["finetune-sagemaker"]["reason"]
    assert by["finetune-sagemaker"]["gapLow"] <= 0
    assert [c["learner"] for c in out["candidates"]] == ["embed_xgboost", "finetune"]


def test_a_separated_complex_candidate_wins(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    y = df["label"].to_numpy()
    found = [
        cand(
            "embed_xgboost-sagemaker",
            "embed_xgboost",
            store.add_scores("ex", df, binary_scores(y, 1.2, 1)),
        ),
        cand(
            "finetune-sagemaker", "finetune", store.add_scores("ft", df, binary_scores(y, 2.5, 2))
        ),
    ]
    out = judge_step.judge_all(inputs_of(store, spark), found, DRAWS)
    by = {c["id"]: c for c in out["candidates"]}
    assert out["winner"] == "finetune-sagemaker", by
    simple = by["embed_xgboost-sagemaker"]
    assert simple["status"] == "lost", simple["reason"]


def test_a_metadata_leak_fails_and_a_clean_perfect_score_passes(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    perfect = pd.DataFrame({"raw": df["label"].to_numpy(float) * 10})
    leaky = df.assign(bytes=df["label"] * 50_000.0 + df["bytes"] / 100)
    store.add_export(leaky)
    found = [
        cand("embed_xgboost-sagemaker", "embed_xgboost", store.add_scores("ex", leaky, perfect))
    ]
    out = judge_step.judge_all(inputs_of(store, spark), found, DRAWS)
    c = out["candidates"][0]
    assert c["status"] == "failed" and "leak" in c["reason"] and out["winner"] == ""
    store = Store()
    store.add_export(df)
    found = [cand("embed_xgboost-sagemaker", "embed_xgboost", store.add_scores("ex", df, perfect))]
    out = judge_step.judge_all(inputs_of(store, spark), found, DRAWS)
    assert "leak" not in out["candidates"][0]["reason"]
    tabular = inputs_of(store, spark, kinds=["tabular"])
    out = judge_step.judge_all(tabular, [cand("x", "xgboost", "sc/ex")], DRAWS)
    assert "too good" in out["candidates"][0]["reason"].lower()


def test_missing_and_non_finite_scores_fail_with_the_counts(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    key = store.add_scores("ex", df, binary_scores(df["label"].to_numpy(), 1.5, 1))
    test = store.files[f"{key}/test.parquet"]
    store.files[f"{key}/test.parquet"] = test.iloc[5:].assign(
        raw=lambda d: d["raw"].where(d.index % 50 != 0, np.inf)
    )
    out = judge_step.judge_all(inputs_of(store, spark), [cand("e", "embed_xgboost", key)], DRAWS)
    reason = out["candidates"][0]["reason"]
    assert (
        reason.startswith(f"scored {len(test) - 5:,} of {len(test):,} test rows")
        and "not finite" in reason
    )


def multi_table(sizes: dict[str, int]) -> tuple[pd.DataFrame, list[str]]:
    df = objects(sizes)
    return df, sorted(sizes)


def multi_scores(df: pd.DataFrame, classes: list[str], strength: float) -> pd.DataFrame:
    rng = np.random.default_rng(4)
    raw = rng.normal(0, 1, (len(df), len(classes)))
    for i, c in enumerate(classes):
        raw[:, i] += strength * (df["label"] == c).to_numpy()
    return pd.DataFrame(np.exp(raw), columns=classes)


def test_a_multi_class_label_folds_small_classes_into_other_and_passes(spark: SparkSession) -> None:
    df, classes = multi_table({"a": 1300, "b": 1300, "c": 1300, "d": 520, "e": 520})
    store = Store()
    store.add_export(df)
    key = store.add_scores("ft", df, multi_scores(df, classes, 2.5))
    inputs = inputs_of(store, spark, classes=classes)
    out = judge_step.judge_all(inputs, [cand("finetune-sagemaker", "finetune", key)], DRAWS)
    c = out["candidates"][0]
    assert inputs.manifest["folding"]["folded"] == ["d", "e"]
    assert c["measured"]["classes"] == ["a", "b", "c", "other"]
    assert c["status"] == "won", c["reason"]
    made = card.build(inputs.manifest, {}, out)
    assert made["chart"]["kind"] == "roc_gains" and made["charts"][0]["kind"] == "confusion"
    contract.validate_file("card", made)


def test_a_multi_class_label_with_one_class_left_is_refused_with_counts(
    spark: SparkSession,
) -> None:
    df, classes = multi_table({"a": 1300, "b": 120, "c": 120})
    store = Store()
    store.add_export(df)
    key = store.add_scores("ft", df, multi_scores(df, classes, 2.5))
    inputs = inputs_of(store, spark, classes=classes)
    out = judge_step.judge_all(inputs, [cand("finetune-sagemaker", "finetune", key)], DRAWS)
    assert out["refused"].startswith("only 1 class meets 500 train and 100 test rows")
    assert "b " in out["refused"] and out["candidates"][0]["status"] == "failed"
    made = card.build(inputs.manifest, {}, out)
    assert made["verdict"]["state"] == "not_trained"
    contract.validate_file("card", made)


def test_fold_classes_rules() -> None:
    got = multiclass.fold_classes({"a": 600, "b": 600, "c": 10}, {"a": 200, "b": 200, "c": 5})
    assert got["classes"] == ["a", "b"] and got["dropped"] == ["c"] and "refused" not in got
    assert multiclass.fold_classes({"a": 600, "b": 600}, {"a": 200, "b": 200})[
        "refused"
    ].startswith("a multi-class")
    noise = np.random.default_rng(1).random((900, 3))
    y = np.random.default_rng(2).integers(0, 3, 900)
    j = multiclass.judge(noise, np.full((900, 3), 1 / 3), y, ["a", "b", "c"], draws=40)
    assert not j["passed"] and multiclass.confusion(noise, y)[0][0] >= 0


def test_a_renamed_copy_judges_the_same(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    key = store.add_scores("ex", df, binary_scores(df["label"].to_numpy(), 1.5, 1))
    a = judge_step.judge_all(inputs_of(store, spark), [cand("e", "embed_xgboost", key)], DRAWS)
    renamed = df.rename(columns={"k_shape": "k_zz", "bytes": "q1", "format": "q2", "key": "id9"})
    other = Store()
    other.add_export(renamed)
    key = other.add_scores("ex", renamed, binary_scores(df["label"].to_numpy(), 1.5, 1))
    b = judge_step.judge_all(
        inputs_of(other, spark, metadata=["q1", "q2"], key="id9"),
        [cand("e", "embed_xgboost", key)],
        DRAWS,
    )
    ma, mb = a["candidates"][0]["measured"], b["candidates"][0]["measured"]
    assert (
        ma["auc"] == mb["auc"] and ma["rule_auc"] == mb["rule_auc"] and ma["passed"] == mb["passed"]
    )
    ca, cb = (
        card.build({"purpose": "classify", "kinds": ["image"]}, {}, a),
        card.build({"purpose": "classify", "kinds": ["image"]}, {}, b),
    )
    assert ca["baselineWords"] == cb["baselineWords"] and "zz" not in cb["baselineWords"]


def test_each_purpose_card_validates(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    store.add_export(df)
    key = store.add_scores("ex", df, binary_scores(df["label"].to_numpy(), 1.5, 1))
    for purpose in ("classify", "rank"):
        inputs = inputs_of(store, spark, purpose=purpose, k=50)
        out = judge_step.judge_all(inputs, [cand("e", "embed_xgboost", key)], DRAWS)
        made = card.build(inputs.manifest, {"rule": "candidates"}, out)
        contract.validate_file("card", made)
        assert made["purpose"] == purpose and made["gate"] and made["inputKind"] == "image"
        assert made["split"] == {"kind": "hash", "seed": 51}
    seg = [
        {
            "id": "kmeans-glue",
            "learner": "kmeans",
            "backend": "glue",
            "status": "fit",
            "ari": [0.85] * 20,
        },
        {
            "id": "embed_kmeans-sagemaker",
            "learner": "embed_kmeans",
            "backend": "sagemaker",
            "status": "fit",
            "ari": [0.86 + 0.001 * i for i in range(20)],
        },
    ]
    inputs = inputs_of(store, spark, purpose="segment", kinds=["image", "tabular"])
    out = judge_step.judge_all(inputs, seg, DRAWS)
    assert out["winner"] == "embed_kmeans-sagemaker"
    contract.validate_file("card", card.build(inputs.manifest, {}, out))
    fc = df.assign(label=df["bytes"], baseline=df["bytes"] * 1.3)
    store = Store()
    store.add_export(fc)
    key = store.add_scores("f", fc, pd.DataFrame({"raw": fc["bytes"].to_numpy() * 1.02}))
    inputs = inputs_of(store, spark, purpose="forecast", kinds=["text"])
    out = judge_step.judge_all(
        inputs, [cand("embed_xgboost-sagemaker", "embed_xgboost", key)], DRAWS
    )
    assert out["winner"] == "embed_xgboost-sagemaker"
    contract.validate_file("card", card.build(inputs.manifest, {}, out))


def test_a_glue_version_gets_a_card_from_its_existing_outputs() -> None:
    judged = {
        "auc": 0.81,
        "rule_auc": 0.7,
        "auc_low": 0.08,
        "auc_high": 0.12,
        "gain_at_top": 0.3,
        "calibration": 0.01,
        "rare": False,
        "passed": True,
        "failed": [],
        "drivers": [{"feature": "r_x"}],
    }
    train = {
        "measured": {
            "kind": "classify",
            "judge": judged,
            "rule": "the label rate by plan in the train window",
        }
    }
    made = card.from_glue("classify", train, 0.12)
    contract.validate_file("card", made)
    assert (
        made["backend"] == "glue"
        and made["verdict"]["state"] == "beats"
        and "plan" not in made["baselineWords"]
    )
    seg = card.from_glue("segment", {"measured": {"kind": "segment", "ari": 0.9}})
    contract.validate_file("card", seg)
    rank = card.from_glue(
        "rank",
        {
            "measured": {
                "kind": "rank",
                "rank": {"gainAtBudget": 0.1, "calibration": 0.01, "auc": 0.7},
            }
        },
    )
    contract.validate_file("card", rank)


def test_pick_winner_keeps_order_and_reasons() -> None:
    judged = [
        {"id": "f", "learner": "finetune", "backend": "sagemaker", "status": cands.PASSED},
        {"id": "x", "learner": "xgboost", "backend": "glue", "status": cands.FAILED, "reason": "r"},
        {"id": "e", "learner": "embed_xgboost", "backend": "sagemaker", "status": cands.PASSED},
    ]
    assert cands.pick_winner(judged, lambda a, b: {"gap": 0.1, "low": 0.01, "high": 0.2}) == "f"
    assert {c["id"]: c["status"] for c in judged} == {"f": "won", "x": "failed", "e": "lost"}
    with pytest.raises(cands.CandidateError):
        cands.score_columns(pd.DataFrame({"row_id": [], "a": [], "b": []}), [])


def test_an_export_off_the_split_rule_is_refused(spark: SparkSession) -> None:
    df, store = binary_table(), Store()
    moved = df.copy()
    moved.loc[moved.index[:40], "window"] = "test"
    store.add_export(moved)
    key = store.add_scores("ex", moved, binary_scores(moved["label"].to_numpy(), 1.5, 1))
    inputs = inputs_of(store, spark)
    out = judge_step.judge_all(inputs, [cand("e", "embed_xgboost", key)], DRAWS)
    assert out["refused"].startswith("the export does not follow the split rule")
    assert inputs.manifest["splitCheck"]["rowsOffRule"] > 0


class NoSuchKeyError(Exception):
    pass


class MissingS3:
    def get_object(self, **_: Any) -> Any:
        raise NoSuchKeyError("NoSuchKey: no manifest")

    def put_object(self, **_: Any) -> Any:
        return {}


def test_a_fixture_run_with_no_export_records_every_candidate_not_judged() -> None:
    import argparse

    from ceap_jobs.blocks.run import Context

    fit = [
        {"id": "xgboost-sagemaker", "learner": "xgboost", "backend": "sagemaker", "status": "fit"},
        {"id": "finetune-sagemaker", "learner": "finetune", "backend": "sagemaker"}
        | {"status": "failed", "reason": "quota 0"},
    ]
    args = argparse.Namespace(candidates=json.dumps(fit), backend='{"rule": "candidates"}')
    ctx = Context({"recipeId": "r", "runId": "run1"}, "train", {}, "b", MissingS3(), None, args)
    out = judge_step.run_judge(ctx)
    c = out.data["candidates"][0]
    assert c["status"] == "not_judged" and "sagemaker/r/run1/target" in c["reason"]
    assert out.data["candidates"][1] == fit[1]
    assert out.data["measured"]["winner"] == "" and out.counts == (2, 0, 2)


def test_scores_in_the_training_job_shape_are_read() -> None:
    window = pd.DataFrame({"row_id": ["a", "b"], "label": [0, 1]})
    s = pd.DataFrame({"row_id": ["b", "a"], "label": [1, 0], "score": [0.9, 0.1]})
    got = cands.check_scores(window, s, ["0", "1"])
    assert list(got.columns) == ["row_id", "raw"] and got["raw"].tolist() == [0.1, 0.9]
    multi = pd.DataFrame(
        {
            "row_id": ["a", "b"],
            "label": ["x", "y"],
            "score_0": [1.0, 2.0],
            "score_1": [3.0, 4.0],
            "score_2": [5.0, 6.0],
        }
    )
    got = cands.check_scores(window, multi, ["x", "y", "z"])
    assert list(got.columns) == ["row_id", "x", "y", "z"] and got["z"].tolist() == [5.0, 6.0]


def test_a_media_key_gives_the_metadata_model_its_columns(spark: SparkSession) -> None:
    df = binary_table().rename(columns={"key": "photo"})
    df["photo"] = np.where(df["label"] == 1, "a/b/" + df["photo"], "c/" + df["photo"])
    store = Store()
    store.add_export(df)
    perfect = pd.DataFrame({"raw": df["label"].to_numpy(float) * 10})
    key = store.add_scores("ex", df, perfect)
    manifest = {
        "kinds": [],
        "media": [{"column": "photo", "inputKind": "image"}],
        "split": {"kind": "hash", "seed": 51},
    }
    inputs = judge_step.Inputs(manifest, store.read, "exp", spark)
    out = judge_step.judge_all(inputs, [cand("e", "embed_xgboost", key)], DRAWS)
    assert "leak" in out["candidates"][0]["reason"]


def test_a_failed_candidates_raw_cause_reads_in_words_and_ceap_words_pass() -> None:
    from ceap_jobs.blocks.judge_step import failure_words

    dump = json.dumps(
        {
            "SdkResponseMetadata": None,
            "TrainingJobArn": "arn:aws:sagemaker:us-east-1:592791080864:training-job/x",
            "TrainingJobStatus": "Failed",
            "FailureReason": "AlgorithmError: , exit code: 1",
        }
    )
    words = failure_words(dump)
    assert words.startswith("its training job stopped with exit code 1")
    for raw in ("arn:", "592791080864", "Sdk", "AlgorithmError"):
        assert raw not in words
    lam = json.dumps(
        {
            "errorType": "Runtime.ExitError",
            "errorMessage": "RequestId: 9f2 Error: Runtime exited with error: signal: killed",
        }
    )
    assert failure_words(lam).startswith("its job stopped on an error CEAP did not expect")
    assert (
        failure_words(json.dumps({"errorMessage": "permanent: the budget is used up"}))
        == "the budget is used up"
    )
    assert (
        failure_words("the gap's lower bound is not above 0")
        == "the gap's lower bound is not above 0"
    )


def test_a_candidates_sagemaker_text_reads_by_its_kind_with_no_arn() -> None:
    from ceap_jobs.blocks.judge_step import failure_words

    raw = (
        "Could not assume role "
        "arn:aws:iam::592791080864:role/ceap/dev/app/a2c-own-fit-f8a33b2e4d93. "
        "Please ensure that the role exists. (Service: AmazonSageMaker; Status Code: 400; "
        "Error Code: ValidationException; Request ID: 4980cd47-11; Proxy: null)"
    )
    words = failure_words(raw)
    assert words.startswith(
        "SageMaker could not use the app's install role a2c-own-fit after 7 tries"
    )
    for leak in ("arn:", "592791080864", "Request ID", "ValidationException"):
        assert leak not in words
    assert (
        failure_words("the export does not follow the split rule")
        == "the export does not follow the split rule"
    )
