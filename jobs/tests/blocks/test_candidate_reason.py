import json

from ceap_jobs.blocks import candidates as cands

JOB = {
    "SdkResponseMetadata": None,
    "SdkHttpMetadata": None,
    "TrainingJobName": "ceap-dev-r-01MAQ0RK4QNNQAJ63XX5PDQ5G4-xgboost-sagemaker",
    "TrainingJobArn": "arn:aws:sagemaker:us-east-1:592791080864:training-job/"
    "ceap-dev-r-01MAQ0RK4QNNQAJ63XX5PDQ5G4-xgboost-sagemaker",
    "TrainingStartTime": 1798224850879,
    "HyperParameters": {"memoryGb": "10.46", "machineGb": "16"},
    "ResourceConfig": {"InstanceType": "ml.m5.xlarge", "InstanceCount": 1, "VolumeSizeInGB": 50},
    "TrainingJobStatus": "Failed",
    "FailureReason": "ClientError: Please use an instance type with more memory, or reduce the size"
    " of job data processed on an instance.",
}


def test_a_job_that_ran_out_of_memory_says_the_machine_was_too_small_with_both_sizes() -> None:
    found = cands.parse(
        json.dumps([{"id": "xgboost-sagemaker", "status": "failed", "reason": json.dumps(JOB)}])
    )
    words = found[0]["reason"]
    assert words == (
        f"the machine was too small: the SageMaker training job {JOB['TrainingJobName']} ran on"
        " ml.m5.xlarge, which has 16 GB, and CEAP had estimated it needs about 10.5 GB, but the"
        " data it read needed more memory than that machine has"
    )
    assert "{" not in words and "Please use" not in words and "ClientError" not in words


def test_a_failed_job_links_its_own_log_stream_in_its_region() -> None:
    found = cands.parse(json.dumps([{"id": "x", "status": "failed", "reason": json.dumps(JOB)}]))
    assert found[0]["logUrl"] == (
        "https://us-east-1.console.aws.amazon.com/cloudwatch/home?region=us-east-1"
        "#logsV2:log-groups/log-group/$252Faws$252Fsagemaker$252FTrainingJobs/log-events/"
        "ceap-dev-r-01MAQ0RK4QNNQAJ63XX5PDQ5G4-xgboost-sagemaker$252Falgo-1-1798224850"
    )
    unstarted = {k: v for k, v in JOB.items() if k != "TrainingStartTime"}
    assert cands.log_url(unstarted).endswith(
        "TrainingJobs$3FlogStreamNameFilter$3Dceap-dev-r-01MAQ0RK4QNNQAJ63XX5PDQ5G4-xgboost-sagemaker"
    )
    assert cands.started_at("2026-12-25T18:54:10.879000+00:00") == 1798224850


def test_a_job_that_failed_otherwise_gives_its_reason_without_the_service_wrapping() -> None:
    why = "AlgorithmError: the training data needs about 900 GB of memory, exit code: 1"
    job = {**JOB, "FailureReason": why}
    assert cands.plain_reason(json.dumps(job)) == (
        f"the SageMaker training job {JOB['TrainingJobName']} failed:"
        " the training data needs about 900 GB of memory"
    )


def test_a_stopped_job_says_it_was_stopped_or_ran_past_its_limit() -> None:
    stopped = {k: v for k, v in JOB.items() if k != "FailureReason"} | {
        "TrainingJobStatus": "Stopped"
    }
    assert cands.plain_reason(json.dumps(stopped)).endswith(
        "was stopped before it ended, so it made no model"
    )
    late = stopped | {
        "SecondaryStatus": "MaxRuntimeExceeded",
        "StoppingCondition": {"MaxRuntimeInSeconds": 144},
    }
    assert cands.plain_reason(json.dumps(late)).endswith(
        "ran past its time limit of 2 minutes, so SageMaker stopped it"
    )


def test_a_reason_in_words_is_left_as_it_is() -> None:
    slot = "waited for a SageMaker slot for 30 minutes"
    assert cands.plain_reason(slot) == slot
    assert cands.plain_reason("MemoryError in the scorer").startswith(
        "the machine was too small: the training job ran on its machine"
    )
