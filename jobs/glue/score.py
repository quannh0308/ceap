import sys

import boto3

from ceap_jobs.score.job import run

run(sys.argv[1:], boto3.client("dynamodb"), boto3.client("s3"), boto3.client("events"))
