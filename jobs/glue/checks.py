import sys

import boto3

from ceap_jobs.checks.job import run

run(sys.argv[1:], boto3.client("dynamodb"))
