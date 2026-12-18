import sys

import boto3

from ceap_jobs.brain import outcome
from ceap_jobs.brain.job import run

if "--step" in sys.argv:
    outcome.main(sys.argv[1:], boto3.client("dynamodb"), boto3.client("s3"))
else:
    run(sys.argv[1:], boto3.client("dynamodb"), s3=boto3.client("s3"))
