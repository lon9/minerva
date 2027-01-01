"""List pagination (docs/design/sdk-common-behavior.md section 7)."""

from __future__ import annotations

from collections.abc import AsyncGenerator, Awaitable, Callable, Sequence
from dataclasses import dataclass


@dataclass(frozen=True)
class Page[T]:
    """One page of a List RPC: the items and the token of the next page ("" when last)."""

    items: Sequence[T]
    next_page_token: str


async def paginate[T](fetch_page: Callable[[str], Awaitable[Page[T]]]) -> AsyncGenerator[T, None]:
    """Turns a `page_token`/`next_page_token` List RPC into a lazy async iterator.

    The first call gets an empty token. A fetch error ends the iteration; closing the generator
    (``break`` out of ``async for`` then ``aclose()``) stops further fetches.
    """
    page_token = ""
    while True:
        page = await fetch_page(page_token)
        for item in page.items:
            yield item
        if page.next_page_token == "":
            return
        page_token = page.next_page_token
