import json
from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Any, Protocol

S3TABLES_SIGNING_NAME = "s3tables"
RUN_SECRET_KEYS = ("AccessKeyId", "SecretAccessKey", "SessionToken", "Dataset")
RUN_TAG = "dataset"
RUN_SESSION_SECONDS = 3600
RUN_SECRET_MAX_AGE = timedelta(hours=2)


class RunSecrets(Protocol):
    def create_secret(self, **kwargs: Any) -> Any: ...

    def get_secret_value(self, **kwargs: Any) -> Any: ...

    def delete_secret(self, **kwargs: Any) -> Any: ...

    def get_paginator(self, name: str) -> Any: ...


class RunSecretError(Exception):
    pass


@dataclass(frozen=True)
class RunCredentials:
    access_key_id: str
    secret_access_key: str
    session_token: str
    dataset: str


class Sts(Protocol):
    def assume_role(self, **kwargs: Any) -> Any: ...


def write_run_secret(sts: Sts, secrets: RunSecrets, role_arn: str, name: str, dataset: str) -> None:
    creds = sts.assume_role(
        RoleArn=role_arn,
        RoleSessionName=f"personal-{dataset}"[:64],
        Tags=[{"Key": RUN_TAG, "Value": dataset}],
        DurationSeconds=RUN_SESSION_SECONDS,
    )["Credentials"]
    value = {k: creds[k] for k in RUN_SECRET_KEYS if k != "Dataset"} | {"Dataset": dataset}
    secrets.create_secret(Name=name, SecretString=json.dumps(value))


def read_run_credentials(secrets: RunSecrets, name: str) -> RunCredentials:
    raw = json.loads(str(secrets.get_secret_value(SecretId=name)["SecretString"]))
    missing = [k for k in RUN_SECRET_KEYS if not raw.get(k)]
    if missing:
        raise RunSecretError(f"run secret {name} lacks {', '.join(missing)}")
    return RunCredentials(
        raw["AccessKeyId"], raw["SecretAccessKey"], raw["SessionToken"], raw["Dataset"]
    )


def delete_run_secret(secrets: RunSecrets, name: str) -> None:
    secrets.delete_secret(SecretId=name, ForceDeleteWithoutRecovery=True)


def sweep_run_secrets(
    secrets: RunSecrets, prefix: str, now: datetime, max_age: timedelta = RUN_SECRET_MAX_AGE
) -> list[str]:
    swept: list[str] = []
    for page in secrets.get_paginator("list_secrets").paginate(
        Filters=[{"Key": "name", "Values": [prefix]}]
    ):
        for secret in page["SecretList"]:
            name = str(secret["Name"])
            if name.startswith(prefix) and now - secret["CreatedDate"] > max_age:
                delete_run_secret(secrets, name)
                swept.append(name)
    return swept


def build_personal_catalog_conf(
    name: str, region: str, bucket_arn: str, creds: RunCredentials
) -> dict[str, str]:
    prefix = f"spark.sql.catalog.{name}"
    return {
        prefix: "org.apache.iceberg.spark.SparkCatalog",
        f"{prefix}.type": "rest",
        f"{prefix}.uri": f"https://s3tables.{region}.amazonaws.com/iceberg",
        f"{prefix}.warehouse": bucket_arn,
        f"{prefix}.rest.sigv4-enabled": "true",
        f"{prefix}.rest.signing-name": S3TABLES_SIGNING_NAME,
        f"{prefix}.rest.signing-region": region,
        f"{prefix}.rest.access-key-id": creds.access_key_id,
        f"{prefix}.rest.secret-access-key": creds.secret_access_key,
        f"{prefix}.rest.session-token": creds.session_token,
        f"{prefix}.io-impl": "org.apache.iceberg.aws.s3.S3FileIO",
        f"{prefix}.client.region": region,
        f"{prefix}.s3.access-key-id": creds.access_key_id,
        f"{prefix}.s3.secret-access-key": creds.secret_access_key,
        f"{prefix}.s3.session-token": creds.session_token,
    }
