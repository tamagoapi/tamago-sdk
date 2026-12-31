import asyncio
import logging
import os
import ssl
import threading
import time
import weakref
from collections.abc import Awaitable, Callable
from concurrent.futures import Future
from http.cookiejar import CookieJar, DefaultCookiePolicy
from typing import TYPE_CHECKING

import anyio
import httpx
from hpack import hpack, table

from ._failures import NoAnswer, refusal

if TYPE_CHECKING:
    from ._rules import HeldRules


class Connection:
    """Keeps one connection to Tamago, on a thread of its own.

    httpx cannot share an HTTP/2 connection between threads, so this thread makes
    every request, whichever thread asks.
    """

    def __init__(self, headers: dict[str, str], rules: "HeldRules") -> None:
        self.process = os.getpid()
        self.rules = rules
        self._lock = threading.Lock()
        self._loop = asyncio.new_event_loop()
        self._lines = _Lines(headers, rules.keep_new)
        _Thread(self._loop, self._lines).start()
        self._lines.loaded.wait()
        self._stop = weakref.finalize(self, self._loop.call_soon_threadsafe, self._lines.stop.set)
        self._stop.atexit = False

    def fail_if_closed(self) -> None:
        if not self._stop.alive:
            raise RuntimeError("This Tamago is closed.")

    def close(self) -> None:
        with self._lock:
            self._stop()

    def ask(self, method: str, url: str, deadline: float, **sent) -> Future[httpx.Response]:
        with self._lock:
            self.fail_if_closed()
            asking = self._lines.ask(deadline, method=method, url=url, **sent)
            return asyncio.run_coroutine_threadsafe(asking, self._loop)


def read(response: httpx.Response, holds: tuple[str, ...]) -> dict:
    try:
        answer = response.json()
        if response.status_code == httpx.codes.OK:
            if isinstance(answer, dict) and all(answer.get(name) is not None for name in holds):
                return answer
        else:
            code, message = answer["error"]["code"], answer["error"]["message"]
            waits = response.headers.get("retry-after")
            raise refusal(code, message, response.status_code, waits)
    except (KeyError, TypeError, ValueError):
        pass
    raise NoAnswer(f"Something other than Tamago answered, with status {response.status_code}.")


class _Thread(threading.Thread):
    def __init__(self, loop: asyncio.AbstractEventLoop, lines: "_Lines") -> None:
        super().__init__(name="tamagoapi", daemon=True)
        self._loop = loop
        self._lines = lines

    def run(self) -> None:
        with asyncio.Runner(loop_factory=lambda: self._loop) as runner:
            runner.run(self._lines.stay_open())


class _KeepsOurHeadersOut(logging.Filter):
    def filter(self, record: logging.LogRecord) -> bool:
        return not isinstance(threading.current_thread(), _Thread)


for _module in (hpack, table):
    logging.getLogger(_module.__name__).addFilter(_KeepsOurHeadersOut())


class _Lines:
    """Asks on one line, and on a new one after that has closed or left a call without an answer."""

    def __init__(
        self,
        headers: dict[str, str],
        in_the_background: Callable[[Callable[..., Awaitable[httpx.Response]]], Awaitable[None]],
    ) -> None:
        self.loaded = threading.Event()
        self.stop = asyncio.Event()
        self._in_the_background = in_the_background
        self._headers = headers
        self._trust = httpx.create_ssl_context()
        self._line = _Line(headers, self._trust)

    async def stay_open(self) -> None:
        """httpx loads anyio's part for asyncio at its first use, so that is made here."""
        try:
            await anyio.sleep(0)
        finally:
            self.loaded.set()
        background = asyncio.ensure_future(self._in_the_background(self.ask))
        await self.stop.wait()
        background.cancel()
        under_way = asyncio.all_tasks() - {asyncio.current_task()}
        if under_way:
            await asyncio.wait(under_way)
        await self._line.close_when_free()

    async def ask(self, deadline: float, **request) -> httpx.Response:
        if self._line.has_closed():
            await self._replace(self._line)
        line = self._line
        try:
            async with asyncio.timeout(deadline - time.monotonic()):
                return await line.ask(request)
        except TimeoutError as late:
            await self._replace(line)
            raise NoAnswer("No answer arrived within the time limit.") from late
        except asyncio.CancelledError:
            await self._replace(line)
            raise
        except httpx.HTTPError as lost:
            raise NoAnswer("No answer arrived.") from lost

    async def _replace(self, line: "_Line") -> None:
        if self._line is line:
            self._line = _Line(self._headers, self._trust)
        await line.close_when_free()


class _Line:
    """Ends a request whose caller gave up only once it is sent, or when no other caller waits here.

    httpx breaks an HTTP/2 connection for every request on it when it cancels one of them while
    that one sets the connection up. One that is sent has to end: it holds up the other answers.
    """

    def __init__(self, headers: dict[str, str], trust: ssl.SSLContext) -> None:
        self._client = httpx.AsyncClient(
            http2=True,
            verify=trust,
            headers=headers,
            cookies=CookieJar(DefaultCookiePolicy(allowed_domains=[])),
            timeout=None,
            limits=httpx.Limits(
                max_connections=None, max_keepalive_connections=None, keepalive_expiry=None
            ),
        )
        self._asking = 0
        self._sent = set()
        self._given_up = set()
        self._closes_when_free = False
        self._last_http2_stream = None

    async def ask(self, request: dict) -> httpx.Response:
        self._asking += 1
        steps = {"trace": _follows(self._is_sent)}
        asked = asyncio.ensure_future(self._client.request(**request, extensions=steps))
        try:
            await asyncio.wait([asked])
        except asyncio.CancelledError:
            self._given_up.add(asked)
            if asked in self._sent:
                asked.cancel()
            raise
        finally:
            self._asking -= 1
            self._sent.discard(asked)
            await self._close_if_free()
        response = asked.result()
        if response.http_version == "HTTP/2":
            self._last_http2_stream = response.extensions["network_stream"]
        return response

    def _is_sent(self) -> None:
        asked = asyncio.current_task()
        self._sent.add(asked)
        if asked in self._given_up:
            asked.cancel()

    def has_closed(self) -> bool:
        """An idle HTTP/2 connection has something to read once Tamago has closed it."""
        stream = self._last_http2_stream
        return not self._asking and stream is not None and stream.get_extra_info("is_readable")

    async def close_when_free(self) -> None:
        self._closes_when_free = True
        await self._close_if_free()

    async def _close_if_free(self) -> None:
        if self._closes_when_free and not self._asking:
            for asked in self._given_up:
                asked.cancel()
            await asyncio.gather(*self._given_up, return_exceptions=True)
            await self._client.aclose()


def _follows(is_sent: Callable[[], None]) -> Callable[[str, dict], Awaitable[None]]:
    """Says when a request is sent, and closes a connection cancelled during its TLS handshake.

    httpx leaves that connection open.
    """
    opened = []

    async def trace(event: str, info: dict) -> None:
        step = event.split(".")[-2:]
        if step == ["connect_tcp", "complete"]:
            opened.append(info["return_value"])
        if step == ["start_tls", "failed"]:
            for stream in opened:
                await stream.aclose()
        if step == ["receive_response_headers", "started"]:
            is_sent()

    return trace
