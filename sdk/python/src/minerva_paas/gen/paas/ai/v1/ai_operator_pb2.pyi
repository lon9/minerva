from minerva_paas.gen.paas.ai.v1 import ai_pb2 as _ai_pb2
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class CreateOperatorAiCredentialRequest(_message.Message):
    __slots__ = ("provider", "base_url", "api_key", "fast_model", "smart_model")
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    BASE_URL_FIELD_NUMBER: _ClassVar[int]
    API_KEY_FIELD_NUMBER: _ClassVar[int]
    FAST_MODEL_FIELD_NUMBER: _ClassVar[int]
    SMART_MODEL_FIELD_NUMBER: _ClassVar[int]
    provider: _ai_pb2.AiProvider
    base_url: str
    api_key: str
    fast_model: str
    smart_model: str
    def __init__(self, provider: _Optional[_Union[_ai_pb2.AiProvider, str]] = ..., base_url: _Optional[str] = ..., api_key: _Optional[str] = ..., fast_model: _Optional[str] = ..., smart_model: _Optional[str] = ...) -> None: ...

class GetOperatorAiCredentialRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class DeleteOperatorAiCredentialResponse(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...
