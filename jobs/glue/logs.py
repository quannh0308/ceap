import sys

import boto3

from ceap_jobs.logmine.job import main

main(sys.argv[1:], boto3.client("secretsmanager"), boto3.client("s3"))
