import sys

import boto3

from ceap_jobs.blocks.run import main

main(sys.argv[1:], boto3.client("s3"), boto3.client("dynamodb"))
