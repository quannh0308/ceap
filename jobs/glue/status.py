import sys

import boto3

from ceap_jobs.status.job import run

run(sys.argv[1:], boto3.client("dynamodb"))
