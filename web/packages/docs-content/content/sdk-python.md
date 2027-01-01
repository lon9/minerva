# Python SDK guide

`minerva-paas-sdk` (`sdk/python`, import name `minerva_paas`) for Python 3.12 and later. It is asyncio only and not on PyPI yet. Credential resolution order, paging and waiting behave the same as in the Go and TypeScript SDKs.

## Authentication

`Resolver` looks for credentials in this order: an explicitly specified ServiceAccount, environment variables (`MINERVA_SERVICE_ACCOUNT_CLIENT_ID`/`_SECRET`), Workload Identity (inside a Function), a stored ServiceAccount, and a stored User `refresh_token`. Credentials are stored in `~/.config/minerva/credentials.json`, shared with the CLI (it must have mode `0600`).

```python
from minerva_paas import Client
from minerva_paas.auth import Resolver, Store
from minerva_paas.services import ProjectClient

resolver = Resolver(
    store=Store(),
    profile="default",
    token_url="https://hydra.example.com/oauth2/token",
    device_flow_client_id="minerva-cli",
)

async with Client("https://gateway.example.com", token_source=resolver) as client:
    async for p in ProjectClient(client).list_projects():
        print(p.project_id)
```

- Requests and responses are the generated protobuf messages as they are. Each service's `XxxClient(client)` is a thin 1:1 wrapper.
- List methods return an `AsyncGenerator`, and the SDK advances `page_token`. If you `break`, no further pages are fetched.
- A 401 becomes a `ConnectError` with `Code.UNAUTHENTICATED` (`connectrpc.errors.ConnectError`).
- Each unary call has a 30-second deadline (change it with `call_timeout`; streams have no deadline).
- `wait_*` methods wait until the condition is met (`poll_until`). Create methods retry on UNAVAILABLE.
