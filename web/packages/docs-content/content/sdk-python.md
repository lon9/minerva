# Python SDK guide

[`minerva-paas-sdk`](https://pypi.org/project/minerva-paas-sdk/) (`sdk/python`, import name `minerva_paas`) for Python 3.12 and later: `pip install minerva-paas-sdk`. It is asyncio only. Credential resolution order, paging and waiting behave the same as in the Go and TypeScript SDKs.

## Authentication

`Resolver` looks for credentials in this order: an explicitly specified ServiceAccount, environment variables (`MINERVA_SERVICE_ACCOUNT_CLIENT_ID`/`_SECRET`), Workload Identity (inside an Application, a Job or a Function, and only when `gateway_url` is set), a stored ServiceAccount, and a stored User `refresh_token`. Credentials are stored in `~/.config/minerva/credentials.json`, shared with the CLI (it must have mode `0600`).

```python
from minerva_paas import Client
from minerva_paas.auth import Resolver, Store
from minerva_paas.services import ProjectClient

endpoint = "https://gateway.example.com"
resolver = Resolver(
    store=Store(),
    profile="default",
    token_url="https://hydra.example.com/oauth2/token",
    device_flow_client_id="minerva-cli",
    gateway_url=endpoint,
)

async with Client(endpoint, token_source=resolver) as client:
    async for p in ProjectClient(client).list_projects():
        print(p.project_id)
```

In code that only ever runs on Minerva, use Workload Identity directly. The platform sets `MINERVA_API_URL`:

```python
import asyncio
import os

import functions_framework
from minerva_paas import Client
from minerva_paas.auth import WorkloadIdentity
from minerva_paas.gen.paas.project.v1.project_pb2 import GetProjectRequest
from minerva_paas.services import ProjectClient

endpoint = os.environ["MINERVA_API_URL"]
projects = ProjectClient(Client(endpoint, token_source=WorkloadIdentity(endpoint)))


@functions_framework.http
def hello(request):
    req = GetProjectRequest(project_id=os.environ["MINERVA_PROJECT_ID"])
    return {"name": asyncio.run(projects.get_project(req)).name}
```

- Make one client per process and share it, at the top of the module as above: the token the platform mounts can be exchanged only once. Threads may share it and each call `asyncio.run`. An `async` handler (`functions_framework.aio`) awaits the call instead.
- Do not call the API while the module is imported. The Functions Framework and gunicorn can fork the serving process after the import, and the connections, threads and event loops made before that do not work in it.
- 0.1.0 does not support this: a client made at the top of the module gets no answer there, and concurrent first requests through `asyncio.run` fail. Use 0.1.1 or later.
- Requests and responses are the generated protobuf messages as they are. Each service's `XxxClient(client)` is a thin 1:1 wrapper.
- List methods return an `AsyncGenerator`, and the SDK advances `page_token`. If you `break`, no further pages are fetched.
- A 401 becomes a `ConnectError` with `Code.UNAUTHENTICATED` (`connectrpc.errors.ConnectError`).
- Each unary call has a 30-second deadline (change it with `call_timeout`; streams have no deadline).
- `wait_*` methods wait until the condition is met (`poll_until`). Create methods retry on UNAVAILABLE.
