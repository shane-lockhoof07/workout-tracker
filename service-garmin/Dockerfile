ARG PYTHON_IMAGE=python:3.12-slim@sha256:83a3d520b9b3bb2e3e81f8fec33f263e4f51c64f08673e16aba0830a2d4a5a4b

FROM ${PYTHON_IMAGE}
# Security fixes released after the pinned base image: Debian packages, and
# pip (hash-pinned, like every other Python package).
RUN apt-get update && apt-get upgrade -y --no-install-recommends \
    && rm -rf /var/lib/apt/lists/* \
    && echo "pip==26.2 --hash=sha256:931c303696af6fa3417112103b1cad26890e5a07eccb5b99783700e33f2b8aad" > /tmp/pip.lock \
    && pip install --no-cache-dir --require-hashes -r /tmp/pip.lock && rm /tmp/pip.lock
WORKDIR /app
COPY requirements.lock .
# Every package pinned by hash: a tampered or substituted wheel fails here.
# Then pip goes (with the spare copy in ensurepip): nothing installs at run
# time, and its old bundled libraries are what scanners flag.
RUN pip install --no-cache-dir --require-hashes -r requirements.lock \
    && python -m pip uninstall -y -q pip && rm -rf /usr/local/lib/python3*/ensurepip
COPY app ./app
# Tokens live in a mounted volume, one directory per user (0700), owned by
# the runtime uid. No VOLUME declaration: without a mount the service must
# fail to persist visibly rather than write into an anonymous volume.
ENV GARTH_HOME=/data/garth
# Owned by the runtime uid, so a fresh Docker volume mounted here starts out
# writable (Kubernetes uses fsGroup instead).
RUN mkdir -p /data/garth && chown 65532:65532 /data/garth && chmod 700 /data/garth
# Non-root, read-only root filesystem in Kubernetes: no bytecode files.
USER 65532:65532
ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 HOME=/tmp
ARG VERSION=dev
ENV APP_VERSION=${VERSION}
EXPOSE 8000
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000", "--no-server-header"]
