from minerva_paas.gen.paas.secret.v1 import secret_pb2 as _secret_pb2
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional

DESCRIPTOR: _descriptor.FileDescriptor

class AccessSecretVersionOnBehalfRequest(_message.Message):
    __slots__ = ("project_id", "secret_name", "version")
    PROJECT_ID_FIELD_NUMBER: _ClassVar[int]
    SECRET_NAME_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    project_id: str
    secret_name: str
    version: int
    def __init__(self, project_id: _Optional[str] = ..., secret_name: _Optional[str] = ..., version: _Optional[int] = ...) -> None: ...
