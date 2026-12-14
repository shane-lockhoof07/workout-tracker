ARG PYTHON_IMAGE=python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016

FROM ${PYTHON_IMAGE}
WORKDIR /app
COPY requirements.lock .
# Every package pinned by hash: a tampered or substituted wheel fails here.
RUN pip install --no-cache-dir --require-hashes -r requirements.lock
COPY app ./app
# Non-root, read-only root filesystem in Kubernetes: no bytecode files.
USER 65532:65532
ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 HOME=/tmp
ARG VERSION=dev
ENV APP_VERSION=${VERSION}
EXPOSE 8000
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000", "--no-server-header"]
