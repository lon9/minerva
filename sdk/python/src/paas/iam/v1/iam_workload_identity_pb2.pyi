from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional

DESCRIPTOR: _descriptor.FileDescriptor

class ExchangeWorkloadIdentityTokenRequest(_message.Message):
    __slots__ = ("projected_token",)
    PROJECTED_TOKEN_FIELD_NUMBER: _ClassVar[int]
    projected_token: str
    def __init__(self, projected_token: _Optional[str] = ...) -> None: ...

class ExchangeWorkloadIdentityTokenResponse(_message.Message):
    __slots__ = ("access_token", "expires_in_seconds")
    ACCESS_TOKEN_FIELD_NUMBER: _ClassVar[int]
    EXPIRES_IN_SECONDS_FIELD_NUMBER: _ClassVar[int]
    access_token: str
    expires_in_seconds: int
    def __init__(self, access_token: _Optional[str] = ..., expires_in_seconds: _Optional[int] = ...) -> None: ...
