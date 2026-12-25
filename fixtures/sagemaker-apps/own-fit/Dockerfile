# The base is SageMaker's XGBoost image; pass its digest as BASE so the build is pinned.
ARG BASE
FROM ${BASE}
COPY train.py /opt/app/train.py
ENTRYPOINT ["python3", "/opt/app/train.py"]
