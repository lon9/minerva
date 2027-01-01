"""Golden fixture shared with the other SDK languages (sdk/testdata/workloadidentity.json)."""

import json
from pathlib import Path
from typing import Any

import httpx
import pytest

from minerva_paas.auth import WorkloadIdentity

FIXTURE = Path(__file__).resolve().parents[2] / "testdata" / "workloadidentity.json"
CASES = [pytest.param(c, id=c["name"]) for c in json.loads(FIXTURE.read_text())["cases"]]


@pytest.mark.parametrize("tc", CASES)
async def test_workload_identity(tc: dict[str, Any], tmp_path: Path) -> None:
    # Arrange
    path = tmp_path / "token"
    clock = 1_000_000.0
    exchanged: list[str] = []
    response: dict[str, Any] = {}

    def handler(request: httpx.Request) -> httpx.Response:
        exchanged.append(json.loads(request.content)["projectedToken"])
        content = b"" if "json" not in response else json.dumps(response["json"]).encode()
        return httpx.Response(response.get("status", 200), content=content)

    async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as http:
        wi = WorkloadIdentity("http://gateway.test", path, http=http, now=lambda: clock)

        for i, step in enumerate(tc["steps"]):
            clock += step.get("advanceSeconds", 0)
            if "tokenFile" in step:
                if step["tokenFile"] is None:
                    path.unlink(missing_ok=True)
                else:
                    path.write_text(step["tokenFile"])
            exchanged.clear()
            response = step.get("response", {})
            expect = step["expect"]

            # Act
            try:
                result: str | Exception = await wi.token()
            except Exception as e:  # noqa: BLE001 - the fixture asserts on any failure
                result = e

            # Assert
            if expect.get("error"):
                assert isinstance(result, Exception), f"step {i}: expected an error, got {result!r}"
                assert expect["errorContains"] in str(result), f"step {i}: {result}"
            else:
                assert result == expect["token"], f"step {i}"
            assert exchanged == expect["exchanged"], f"step {i} exchanged"
