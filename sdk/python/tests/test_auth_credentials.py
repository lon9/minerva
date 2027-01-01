"""credentials.json store (docs/design/sdk-common-behavior.md section 4)."""

import json
import os
import stat
from pathlib import Path

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas.auth import Credentials, Store, default_credentials_path


def test_default_path_honours_xdg_config_home() -> None:
    assert default_credentials_path({"XDG_CONFIG_HOME": "/x"}) == Path("/x/minerva/credentials.json")
    assert default_credentials_path({}) == Path.home() / ".config" / "minerva" / "credentials.json"


def test_save_then_load_round_trips_and_keeps_other_profiles(tmp_path: Path) -> None:
    store = Store(tmp_path / "d" / "credentials.json")
    store.save("a", Credentials(refresh_token="r", access_token="t", expiry="2026-12-06T12:00:00Z"))
    store.save("b", Credentials(service_account_client_id="id", service_account_client_secret="s"))
    assert store.load("a") == Credentials(refresh_token="r", access_token="t", expiry="2026-12-06T12:00:00Z")
    assert store.load("b").service_account_client_id == "id"
    assert stat.S_IMODE(os.stat(store.path).st_mode) == 0o600
    assert stat.S_IMODE(os.stat(store.path.parent).st_mode) == 0o700


def test_unknown_expiry_is_written_as_the_zero_time_and_read_back_as_none(tmp_path: Path) -> None:
    store = Store(tmp_path / "c.json")
    store.save("a", Credentials(refresh_token="r"))
    assert json.loads(store.path.read_text())["a"]["expiry"] == "0001-01-01T00:00:00Z"
    assert store.load("a").expiry is None


def test_load_rejects_group_or_other_readable_file(tmp_path: Path) -> None:
    p = tmp_path / "c.json"
    p.write_text("{}")
    p.chmod(0o644)
    with pytest.raises(ConnectError) as e:
        Store(p).load("a")
    assert e.value.code == Code.UNAUTHENTICATED
    assert "chmod 600" in e.value.message


def test_load_errors(tmp_path: Path) -> None:
    p = tmp_path / "c.json"
    with pytest.raises(FileNotFoundError):
        Store(p).load("a")
    p.write_text("{}")
    p.chmod(0o600)
    with pytest.raises(ConnectError, match="no saved credentials for profile"):
        Store(p).load("a")
    p.write_text("not json")
    with pytest.raises(ConnectError, match="parse credentials file"):
        Store(p).load("a")
    p.write_text("[]")
    with pytest.raises(ConnectError, match="not an object"):
        Store(p).load("a")


def test_delete_removes_only_that_profile(tmp_path: Path) -> None:
    store = Store(tmp_path / "c.json")
    store.save("a", Credentials(refresh_token="r"))
    store.save("b", Credentials(refresh_token="s"))
    store.delete("a")
    assert list(json.loads(store.path.read_text())) == ["b"]
