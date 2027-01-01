import pytest

from minerva_paas.endpoint import ParsedEndpoint, parse_endpoint


@pytest.mark.parametrize(
    ("given", "base_url", "tls"),
    [
        ("https://api.example.com", "https://api.example.com:443", True),
        ("https://api.example.com:8443", "https://api.example.com:8443", True),
        ("http://127.0.0.1:8000", "http://127.0.0.1:8000", False),
        ("http://127.0.0.1:8000/", "http://127.0.0.1:8000", False),
        ("localhost:8000", "http://localhost:8000", False),
    ],
)
def test_parses_endpoint(given: str, base_url: str, tls: bool) -> None:
    assert parse_endpoint(given) == ParsedEndpoint(base_url, tls)


@pytest.mark.parametrize(
    "bad", ["https://user@host", "https://host/path", "https://host?x=1", "https://host#frag", "https://", ""]
)
def test_rejects_invalid_endpoint(bad: str) -> None:
    with pytest.raises(ValueError):
        parse_endpoint(bad)
