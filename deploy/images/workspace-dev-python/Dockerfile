# Python development image for a minerva workspace (agent-platform Phase 5b), the counterpart of
# deploy/images/workspace-dev for sdk/python. Run by a workspace: gVisor, uid 65532, HOME=/workspace,
# no network unless the workspace was created with --internet.
#
# The virtualenv for sdk/python/uv.lock (runtime and dev groups, not the project itself) is baked in
# at /opt/venv and first on PATH, so `ruff`, `mypy` and `pytest` run offline. The project is not
# installed: run from sdk/python with PYTHONPATH=src. Build and register it with
# scripts/workspace-dev/build-image.sh --python, which stages the context this file expects
# (pyproject.toml and uv.lock, no sources). Python 3.12 is what `uv` picks on the CI runner and the
# host (mypy reports hundreds of generated-code errors on 3.14). Browsers (Playwright/Chromium) are not included.

FROM python:3.12-slim
ARG UV_VERSION=0.12.3
# git is what `ws.sh up` uses to commit the baseline and `ws.sh pull` to take the diff back.
RUN apt-get update && apt-get install -y --no-install-recommends git \
 && rm -rf /var/lib/apt/lists/* \
 && pip install --no-cache-dir uv==${UV_VERSION}
WORKDIR /src
COPY sdk/python/pyproject.toml sdk/python/uv.lock ./
RUN UV_PROJECT_ENVIRONMENT=/opt/venv uv sync --frozen --no-install-project --group dev \
 && chmod -R a+rX /opt/venv
ENV PATH=/opt/venv/bin:$PATH \
    HOME=/workspace \
    PYTHONDONTWRITEBYTECODE=1 \
    UV_NO_SYNC=1
WORKDIR /workspace
