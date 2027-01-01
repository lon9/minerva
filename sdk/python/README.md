# minerva-sdk (Python, asyncio)

Minerva SDK for Python 3.12+ ([ADR-0152](../../docs/adr/0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md)). Not published yet. **asyncio only** (decided 2026-12-06); a sync API is added when there is demand.

- `src/paas/` is produced by `buf generate` from `proto/paas/**` (messages, `.pyi` stubs and `connect-python` clients). Do not edit it. It is checked in so CI and users need no codegen toolchain.
- `src/minerva_sdk/` is the hand-written layer. Shared behavior with the other SDKs: [sdk-common-behavior.md](../../docs/design/sdk-common-behavior.md); golden fixtures: `../testdata/`.
- The SDK must not import this repository's `pkg/` or `services/` (`tests/test_importconstraint.py`).
- `connect-python` is pre-1.0, so its version is pinned in `pyproject.toml`.

```python
from minerva_sdk import Client
from paas.project.v1.project_connect import ProjectServiceClient
from paas.project.v1.project_pb2 import GetProjectRequest

async with Client("https://gateway.example.com", token="...") as client:
    projects = client.service(ProjectServiceClient)
    project = await projects.get_project(GetProjectRequest(project_id="..."))
```

```sh
uv sync                                   # also installs the codegen plugins
uv run ruff check . && uv run ruff format --check .
uv run mypy src/minerva_sdk tests
uv run pytest --cov=minerva_sdk --cov-branch
MINERVA_SDK_IT=1 uv run pytest tests/integration   # against the Kind stack (stack.sh forward, `minerva auth login --profile kind`)
buf generate                              # from the repository root, after `uv sync`
```
