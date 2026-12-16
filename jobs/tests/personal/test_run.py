import json
from datetime import UTC, datetime, timedelta
from typing import Any

import pytest

from ceap_jobs.personal.run import (
    RunCredentials,
    RunSecretError,
    build_personal_catalog_conf,
    delete_run_secret,
    read_run_credentials,
    sweep_run_secrets,
    write_run_secret,
)

CREDS = {"AccessKeyId": "AKIA", "SecretAccessKey": "s", "SessionToken": "t", "Dataset": "paysim"}


class FakeSecrets:
    def __init__(self, value: dict[str, str]) -> None:
        self.value = value
        self.deleted: list[dict[str, Any]] = []

    def create_secret(self, **kwargs: Any) -> Any:
        return None

    def get_secret_value(self, **kwargs: Any) -> Any:
        return {"SecretString": json.dumps(self.value)}

    def delete_secret(self, **kwargs: Any) -> Any:
        self.deleted.append(kwargs)

    def get_paginator(self, name: str) -> Any:
        raise AssertionError(name)


def test_read_run_credentials_names_the_dataset() -> None:
    creds = read_run_credentials(FakeSecrets(CREDS), "ceap/dev/personal-run/r1")
    assert creds == RunCredentials("AKIA", "s", "t", "paysim")


def test_a_run_secret_without_a_token_fails() -> None:
    with pytest.raises(RunSecretError, match="SessionToken"):
        read_run_credentials(FakeSecrets({**CREDS, "SessionToken": ""}), "r")


def test_delete_run_secret_skips_recovery() -> None:
    secrets = FakeSecrets(CREDS)
    delete_run_secret(secrets, "r")
    assert secrets.deleted == [{"SecretId": "r", "ForceDeleteWithoutRecovery": True}]


def test_the_personal_catalog_signs_and_reads_with_the_run_credentials_only() -> None:
    conf = build_personal_catalog_conf(
        "personal", "us-east-1", "arn:b", RunCredentials("AKIA", "s", "t", "paysim")
    )
    p = "spark.sql.catalog.personal"
    assert conf[f"{p}.type"] == "rest"
    assert conf[f"{p}.uri"] == "https://s3tables.us-east-1.amazonaws.com/iceberg"
    assert conf[f"{p}.rest.signing-name"] == "s3tables"
    assert conf[f"{p}.rest.session-token"] == conf[f"{p}.s3.session-token"] == "t"
    assert all(k.startswith(p) for k in conf)


class FakeSts:
    def __init__(self) -> None:
        self.calls: list[dict[str, Any]] = []

    def assume_role(self, **kwargs: Any) -> Any:
        self.calls.append(kwargs)
        return {
            "Credentials": {
                "AccessKeyId": "AKIA",
                "SecretAccessKey": "s",
                "SessionToken": "t",
                "Expiration": "x",
            }
        }


class WritableSecrets(FakeSecrets):
    def __init__(self) -> None:
        super().__init__({})
        self.created: dict[str, str] = {}

    def create_secret(self, **kwargs: Any) -> Any:
        self.created[kwargs["Name"]] = kwargs["SecretString"]
        self.value = json.loads(kwargs["SecretString"])


def test_write_run_secret_tags_the_session_with_the_dataset_only() -> None:
    sts, secrets = FakeSts(), WritableSecrets()
    write_run_secret(sts, secrets, "arn:role", "ceap/dev/personal-run/r1", "paysim")
    assert sts.calls[0]["Tags"] == [{"Key": "dataset", "Value": "paysim"}]
    assert sts.calls[0]["DurationSeconds"] == 3600
    assert read_run_credentials(secrets, "ceap/dev/personal-run/r1") == RunCredentials(
        "AKIA", "s", "t", "paysim"
    )
    assert "Expiration" not in secrets.created["ceap/dev/personal-run/r1"]


class ListedSecrets(FakeSecrets):
    def __init__(self, listed: list[dict[str, Any]]) -> None:
        super().__init__({})
        self.listed = listed

    def get_paginator(self, name: str) -> Any:
        assert name == "list_secrets"
        listed = self.listed

        class Pages:
            def paginate(self, **kwargs: Any) -> Any:
                assert kwargs["Filters"] == [{"Key": "name", "Values": ["ceap/dev/personal-run/"]}]
                return [{"SecretList": listed}]

        return Pages()


def test_sweep_deletes_only_old_run_secrets_under_the_prefix() -> None:
    now = datetime(2026, 12, 16, 4, 0, tzinfo=UTC)
    secrets = ListedSecrets(
        [
            {"Name": "ceap/dev/personal-run/old", "CreatedDate": now - timedelta(hours=3)},
            {"Name": "ceap/dev/personal-run/new", "CreatedDate": now - timedelta(minutes=5)},
            {"Name": "ceap/dev/personal-key-run/old", "CreatedDate": now - timedelta(hours=3)},
        ]
    )
    assert sweep_run_secrets(secrets, "ceap/dev/personal-run/", now) == [
        "ceap/dev/personal-run/old"
    ]
    assert secrets.deleted == [
        {"SecretId": "ceap/dev/personal-run/old", "ForceDeleteWithoutRecovery": True}
    ]
