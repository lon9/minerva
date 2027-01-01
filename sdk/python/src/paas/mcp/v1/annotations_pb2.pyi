from google.protobuf import descriptor_pb2 as _descriptor_pb2
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional

DESCRIPTOR: _descriptor.FileDescriptor
TOOL_FIELD_NUMBER: _ClassVar[int]
tool: _descriptor.FieldDescriptor
FIELD_FIELD_NUMBER: _ClassVar[int]
field: _descriptor.FieldDescriptor

class ToolOptions(_message.Message):
    __slots__ = ("destructive", "confirm_field", "exclude", "name_override", "description", "operator_only", "recoverable", "requires_write", "call_timeout_seconds")
    DESTRUCTIVE_FIELD_NUMBER: _ClassVar[int]
    CONFIRM_FIELD_FIELD_NUMBER: _ClassVar[int]
    EXCLUDE_FIELD_NUMBER: _ClassVar[int]
    NAME_OVERRIDE_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    OPERATOR_ONLY_FIELD_NUMBER: _ClassVar[int]
    RECOVERABLE_FIELD_NUMBER: _ClassVar[int]
    REQUIRES_WRITE_FIELD_NUMBER: _ClassVar[int]
    CALL_TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    destructive: bool
    confirm_field: str
    exclude: bool
    name_override: str
    description: str
    operator_only: bool
    recoverable: bool
    requires_write: bool
    call_timeout_seconds: int
    def __init__(self, destructive: _Optional[bool] = ..., confirm_field: _Optional[str] = ..., exclude: _Optional[bool] = ..., name_override: _Optional[str] = ..., description: _Optional[str] = ..., operator_only: _Optional[bool] = ..., recoverable: _Optional[bool] = ..., requires_write: _Optional[bool] = ..., call_timeout_seconds: _Optional[int] = ...) -> None: ...

class FieldOptions(_message.Message):
    __slots__ = ("description", "required", "hidden")
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    REQUIRED_FIELD_NUMBER: _ClassVar[int]
    HIDDEN_FIELD_NUMBER: _ClassVar[int]
    description: str
    required: bool
    hidden: bool
    def __init__(self, description: _Optional[str] = ..., required: _Optional[bool] = ..., hidden: _Optional[bool] = ...) -> None: ...
