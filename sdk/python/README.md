# minerva-paas-sdk (Python)

Python SDK for the minerva PaaS control plane, for Python 3.12 and later. It is **asyncio only**.

**Pre-release (0.x): any release may contain breaking changes.** Pin a version.

```sh
pip install minerva-paas-sdk
```

The import name is `minerva_paas`.

```python
import asyncio
import os

from minerva_paas import Client
from minerva_paas.services import ProjectClient


async def main() -> None:
    async with Client("https://gateway.example.com", token=os.environ["MINERVA_TOKEN"]) as client:
        async for project in ProjectClient(client).list_projects():
            print(project.name)


asyncio.run(main())
```

Requests and responses are protobuf messages from `minerva_paas.gen.paas.<service>.v1`:

```python
from minerva_paas.gen.paas.project.v1.project_pb2 import GetProjectRequest
```

To use stored credentials, a ServiceAccount or Workload Identity instead of a fixed token, see the
[Python SDK guide](https://github.com/lon9/minerva/blob/main/web/packages/docs-content/content/sdk-python.md).

## Developing

- `src/minerva_paas/gen/` is produced by `buf generate` from `proto/paas/**`. Do not edit it. It is checked in so CI and users need no codegen toolchain. The wrappers in `scripts/` move its imports under `minerva_paas.gen` ([ADR-0192](https://github.com/lon9/minerva/blob/main/docs/adr/0192-publish-the-sdks-as-v0.md)).
- The rest of `src/minerva_paas/` is hand-written. Behaviour shared with the other SDKs is in [sdk-common-behavior.md](https://github.com/lon9/minerva/blob/main/docs/design/sdk-common-behavior.md); golden fixtures are in `../testdata/`.
- The SDK must not import this repository's `pkg/` or `services/` (`tests/test_importconstraint.py`).
- `connect-python` is pre-1.0, so its version is pinned in `pyproject.toml`.

```sh
uv sync                                   # also installs the codegen plugins
uv run ruff check . && uv run ruff format --check .
uv run mypy src/minerva_paas tests
uv run pytest --cov=minerva_paas --cov-branch
MINERVA_SDK_IT=1 uv run pytest tests/integration   # against the Kind stack (stack.sh forward, `minerva auth login --profile kind`)
buf generate                              # from the repository root, after `uv sync`
```
