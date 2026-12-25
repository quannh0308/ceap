import sys

import boto3

from ceap_jobs.ingest.objects import main

main(sys.argv[1:], boto3.client("s3"))
