import sys

import boto3

from ceap_jobs.monitor.job import run

run(sys.argv[1:], boto3.client("dynamodb"), s3=boto3.client("s3"), events=boto3.client("events"))
