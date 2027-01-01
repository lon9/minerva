"""1:1 wrapper over Ai.

Written once from sdk/typescript/src/services/ai.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncIterator

from connectrpc.code import Code
from connectrpc.errors import ConnectError

import minerva_paas.gen.paas.ai.v1.ai_connect as ai_connect
import minerva_paas.gen.paas.ai.v1.ai_pb2 as ai_pb2
from minerva_paas.gen.paas.common.v1.status_pb2 import ResourcePhase

from ..client import Client
from ..poll import poll_until
from ..status import is_settled


class AiClient:
    """1:1 wrapper over Ai (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(ai_connect.AiServiceClient)

    async def create_ai_credential(self, req: ai_pb2.CreateAiCredentialRequest) -> ai_pb2.AiCredential:
        return await self._svc.create_ai_credential(req)

    async def update_ai_credential(self, req: ai_pb2.UpdateAiCredentialRequest) -> ai_pb2.AiCredential:
        return await self._svc.update_ai_credential(req)

    async def delete_ai_credential(self, req: ai_pb2.DeleteAiCredentialRequest) -> None:
        await self._svc.delete_ai_credential(req)

    async def set_ai_credential_enabled(
        self, req: ai_pb2.SetAiCredentialEnabledRequest
    ) -> ai_pb2.AiCredential:
        return await self._svc.set_ai_credential_enabled(req)

    async def get_ai_credential(self, req: ai_pb2.GetAiCredentialRequest) -> ai_pb2.AiCredential:
        return await self._svc.get_ai_credential(req)

    async def list_ai_credentials(self, req: ai_pb2.ListAiCredentialsRequest) -> list[ai_pb2.AiCredential]:
        res = await self._svc.list_ai_credentials(req)
        return list(res.credentials)

    async def verify_ai_credential(self, req: ai_pb2.VerifyAiCredentialRequest) -> ai_pb2.AiCredential:
        return await self._svc.verify_ai_credential(req)

    async def get_effective_ai_credential(
        self, req: ai_pb2.GetEffectiveAiCredentialRequest
    ) -> ai_pb2.GetEffectiveAiCredentialResponse:
        return await self._svc.get_effective_ai_credential(req)

    async def get_ai_usage(self, req: ai_pb2.GetAiUsageRequest) -> ai_pb2.GetAiUsageResponse:
        return await self._svc.get_ai_usage(req)

    async def analyze_failure(
        self, req: ai_pb2.AnalyzeFailureRequest, *, interval: float | None = None
    ) -> ai_pb2.AnalyzeFailureResult:
        """Starts an analysis and waits for its result, which can take minutes."""
        started = await self._svc.analyze_failure(req)
        return (await self._wait(req.project_id, started, interval)).analysis

    def chat(self, req: ai_pb2.ChatRequest) -> AsyncIterator[ai_pb2.ChatEvent]:
        return self._svc.chat(req)

    async def design_architecture(
        self, req: ai_pb2.DesignArchitectureRequest, *, interval: float | None = None
    ) -> ai_pb2.DesignArchitectureResult:
        """Starts a design and waits for its result, which can take minutes."""
        started = await self._svc.design_architecture(req)
        return (await self._wait(req.project_id, started, interval)).design

    async def _wait(self, project_id: str, run: ai_pb2.AiRun, interval: float | None) -> ai_pb2.AiRun:
        """Reads a started run until it settles. A failed run raises the ConnectError its reason names."""
        if not is_settled(run.status):
            req = ai_pb2.GetAiRunRequest(project_id=project_id, ai_run_id=run.ai_run_id)
            run = await poll_until(
                lambda: self._svc.get_ai_run(req), lambda r: is_settled(r.status), interval=interval
            )
        if run.status.phase == ResourcePhase.RESOURCE_PHASE_FAILED or run.WhichOneof("result") is None:
            raise ConnectError(_code_of(run.status.reason), run.status.message)
        return run


def _code_of(reason: str) -> Code:
    """The code a failed run's reason names (ResourceExhausted), UNKNOWN for any other reason."""
    name = "".join(f"_{c}" if c.isupper() else c.upper() for c in reason).lstrip("_")
    return Code[name] if name in Code.__members__ else Code.UNKNOWN
