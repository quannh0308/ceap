from ceap_jobs.blocks.contract import TRAIN_GATES, load_gates
from ceap_jobs.brain import outcome
from ceap_jobs.deep import common, split
from ceap_jobs.trust import multiclass


def test_the_frozen_glue_train_step_holds_the_gates_the_go_filer_reads() -> None:
    """The Glue path is frozen for milestone 51; this test keeps its own constants equal."""
    assert load_gates() == TRAIN_GATES
    assert tuple(TRAIN_GATES["windowCuts"]) == outcome.CUTS
    assert TRAIN_GATES["minTrainPositives"] == outcome.MIN_TRAIN
    assert TRAIN_GATES["minTrainNegatives"] == outcome.MIN_TRAIN
    assert TRAIN_GATES["minTestPositives"] == outcome.MIN_TEST_POSITIVES
    assert TRAIN_GATES["minTrainPositives"] == multiclass.MIN_TRAIN
    assert TRAIN_GATES["minTestPositives"] == multiclass.MIN_TEST


def test_the_sagemaker_window_cuts_match_the_gates() -> None:
    assert tuple(TRAIN_GATES["windowCuts"]) == common.CUTS
    assert tuple(TRAIN_GATES["windowCuts"]) == split.CUTS


def test_a_train_window_under_the_gate_is_refused_with_its_counts() -> None:
    counts = {
        "train": {"positives": 248, "negatives": 2748},
        "calibration": {"positives": 80, "negatives": 900},
        "test": {"positives": 72, "negatives": 920},
    }
    assert outcome.check_counts(counts) == (
        "the train window has 248 positives and 2,748 negatives; it needs 500 of each"
    )
