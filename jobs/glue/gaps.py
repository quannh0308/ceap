import sys

import boto3

from ceap_jobs.gaps.job import run

run(sys.argv[1:], boto3.client("dynamodb"), boto3.client("events"))
