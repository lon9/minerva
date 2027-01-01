from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional

DESCRIPTOR: _descriptor.FileDescriptor

class VerifyFunctionOwnershipRequest(_message.Message):
    __slots__ = ("project_id", "environment_id", "function_id")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    ENVIRONMENT_ID_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_ID_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    environment_id: str
    function_id: str
    def __init__(self, project_id: _Optional[str] = ..., environment_id: _Optional[str] = ..., function_id: _Optional[str] = ...) -> None: ...

class VerifyFunctionOwnershipResponse(_message.Message):
    __slots__ = ("cluster_id",)
    CLUSTER_ID_FIELD_NUMBER: _ClassVar[int]
    cluster_id: str
    def __init__(self, cluster_id: _Optional[str] = ...) -> None: ...
