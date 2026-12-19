import sys

import boto3

from ceap_jobs.find.hypotheses import run

run(sys.argv[1:], boto3.client("dynamodb"), boto3.client("s3"))
