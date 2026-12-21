import sys

import boto3

from ceap_jobs.recipelists.job import run

run(sys.argv[1:], boto3.client("s3"), boto3.client("dynamodb"))
