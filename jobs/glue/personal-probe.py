import sys

import boto3

from ceap_jobs.personal.probe import run

run(sys.argv[1:], boto3.client("sts"), boto3.client("secretsmanager"))
