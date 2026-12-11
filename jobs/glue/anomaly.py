import sys

import boto3

from ceap_jobs.anomaly.job import run

run(sys.argv[1:], boto3.client("dynamodb"))
