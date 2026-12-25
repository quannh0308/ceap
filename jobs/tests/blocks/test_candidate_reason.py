import json

from ceap_jobs.blocks import candidates as cands

JOB = {
    "SdkResponseMetadata": None,
    "SdkHttpMetadata": None,
    "TrainingJobName": "ceap-dev-r-01MAQ0RK4QNNQAJ63XX5PDQ5G4-xgboost-sagemaker",
    "ResourceConfig": {"InstanceType": "ml.m5.xlarge", "InstanceCount": 1, "VolumeSizeInGB": 50},
    "TrainingJobStatus": "Failed",
    "FailureReason": "ClientError: Please use an instance type with more memory, or reduce the size"
    " of job data processed on an instance.",
}


def test_a_job_that_ran_out_of_memory_reads_in_words_on_the_candidate() -> None:
    found = cands.parse(
        json.dumps([{"id": "xgboost-sagemaker", "status": "failed", "reason": json.dumps(JOB)}])
    )
    words = found[0]["reason"]
    assert words.startswith(
        f"the SageMaker training job {JOB['TrainingJobName']} ran out of memory on ml.m5.xlarge"
    )
    assert "{" not in words and "Please use" not in words and "ClientError" not in words


def test_a_job_that_failed_otherwise_gives_its_reason_without_the_service_wrapping() -> None:
    why = "AlgorithmError: the training data needs about 900 GB of memory, exit code: 1"
    job = {**JOB, "FailureReason": why}
    assert cands.plain_reason(json.dumps(job)) == (
        f"the SageMaker training job {JOB['TrainingJobName']} failed:"
        " the training data needs about 900 GB of memory"
    )


def test_a_reason_in_words_is_left_as_it_is() -> None:
    slot = "waited for a SageMaker slot for 30 minutes"
    assert cands.plain_reason(slot) == slot
    assert cands.plain_reason("MemoryError in the scorer").startswith(
        "the training job ran out of memory"
    )
