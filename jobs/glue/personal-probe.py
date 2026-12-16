import sys

import boto3

from ceap_jobs.personal.probe import run


def athena_for(creds):
    return boto3.client(
        "athena",
        aws_access_key_id=creds.access_key_id,
        aws_secret_access_key=creds.secret_access_key,
        aws_session_token=creds.session_token,
    )


run(sys.argv[1:], boto3.client("sts"), boto3.client("secretsmanager"), athena_for)
