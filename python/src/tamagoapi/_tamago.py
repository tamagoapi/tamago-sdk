import copy
import hashlib
import json
import os
import time
from dataclasses import dataclass
from typing import Literal, Self, overload

import httpx
import zstandard

from ._connection import Connection, read
from ._failures import Busy, SendTheWholeScript
from ._rules import ADDRESS, HeldRules
from ._visit import FetchScript, Reese84Visit, UtmvcVisit, Visit

_TIME_LIMIT = 30
_REESE84_TIME_LIMIT = 60
_WAIT_WHEN_BUSY_NAMES_NONE = 1


@dataclass(frozen=True, slots=True, repr=False)
class _Request:
    method: str
    path: str
    answer_holds: tuple[str, ...]
    body: bytes | None = None


@dataclass(frozen=True, slots=True)
class SensorPayload:
    payload: str
    context: str


@dataclass(frozen=True, slots=True)
class UtmvcPayload:
    payload: str


@dataclass(frozen=True, slots=True)
class Reese84Payload:
    payload: str


@dataclass(frozen=True, slots=True)
class Usage:
    remaining: int
    used: dict[str, int]


class Tamago:
    """What every call is made on. Make one and keep it: many threads may call it at once."""

    def __init__(
        self,
        api_key: str,
        *,
        address: str = "https://api.tamagoapi.com",
        time_limit: float | None = None,
    ) -> None:
        """`time_limit` is in seconds, for one call, waiting for `busy` included.

        Without one it is 30, and 60 for `reese84` and for preloading a reese84 script.
        """
        sendable = api_key.isascii() and api_key.isprintable() and api_key == api_key.strip()
        if not api_key or not sendable:
            raise ValueError(
                "The API key is empty, starts or ends with a space, "
                "or holds a line break or an unusual letter."
            )
        if not address.startswith(("https://", "http://")):
            raise ValueError("The address does not start with https or http.")
        self._address = address.rstrip("/")
        self._time_limit = time_limit
        self._headers = {"x-api-key": api_key, "user-agent": "tamagoapi-python"}
        self._connection = self._connect()

    def __enter__(self) -> Self:
        return self

    def __exit__(self, *_: object) -> None:
        self.close()

    def close(self) -> None:
        """Stops asking for the page-parsing rules, and closes the connection when it is free."""
        self._connection.close()

    def sensor(
        self,
        *,
        page_url: str,
        user_agent: str,
        abck: str,
        bm_sz: str,
        ip: str | None = None,
        script_url: str | None = None,
        script: str | None = None,
        script_hash: str | None = None,
        page_inputs: str | None = None,
        page_inputs_later: str | None = None,
        context: str | None = None,
    ) -> SensorPayload:
        """Gets a payload. Give the whole `script`: it is sent only when Tamago asks for it."""
        fields = {
            "page_url": page_url,
            "user_agent": user_agent,
            "abck": abck,
            "bm_sz": bm_sz,
            "ip": ip,
            "script_url": script_url,
            "script_hash": script_hash if script is None else _script_hash(script),
            "page_inputs": page_inputs,
            "page_inputs_later": page_inputs_later,
            "context": context,
        }
        answer = self._ask_by_hash_first(
            self._deadline(), "/v1/sensor", ("payload", "context"), fields, script
        )
        return SensorPayload(answer["payload"], answer["context"])

    def reese84(
        self,
        *,
        page_url: str,
        user_agent: str,
        script_url: str,
        script: str | None = None,
        script_hash: str | None = None,
    ) -> Reese84Payload:
        """Gets a payload. Give the whole `script`: it is sent only when Tamago asks for it."""
        fields = {
            "page_url": page_url,
            "user_agent": user_agent,
            "script_url": script_url,
            "script_hash": script_hash if script is None else _script_hash(script),
        }
        deadline = self._deadline(_REESE84_TIME_LIMIT)
        answer = self._ask_by_hash_first(deadline, "/v1/reese84", ("payload",), fields, script)
        return Reese84Payload(answer["payload"])

    def _ask_by_hash_first(
        self,
        deadline: float,
        path: str,
        answer_holds: tuple[str, ...],
        fields: dict[str, str | None],
        script: str | None,
    ) -> dict:
        by_hash = _Request("POST", path, answer_holds, _squeezed(fields))
        try:
            return self._ask(deadline, by_hash, by_hash)
        except SendTheWholeScript:
            if script is None:
                raise
        body = _squeezed({**fields, "script_hash": None, "script": script})
        return self._ask(deadline, _Request("POST", path, answer_holds, body), by_hash)

    def utmvc(self, *, user_agent: str, script: str, session_ids: list[str]) -> UtmvcPayload:
        """Gets a payload. Give the whole `script`, and the values of 1 to 8 cookies."""
        fields = {"user_agent": user_agent, "script": script, "session_ids": session_ids}
        request = _Request("POST", "/v1/utmvc", ("payload",), _squeezed(fields))
        answer = self._ask(self._deadline(), request, request)
        return UtmvcPayload(answer["payload"])

    def preload(self, *, protection: str, page_url: str, script: str) -> None:
        """Hands Tamago a script. When this returns, the script is ready."""
        body = _squeezed({"protection": protection, "page_url": page_url, "script": script})
        request = _Request("POST", "/v1/preload", ("ready",), body)
        usual = _REESE84_TIME_LIMIT if protection == "reese84" else _TIME_LIMIT
        self._ask(self._deadline(usual), request, request)

    def usage(self) -> Usage:
        """Gets the remaining requests, and the used ones for each vendor."""
        request = _Request("GET", "/v1/usage", ("remaining", "used"))
        answer = self._ask(self._deadline(), request, request)
        return Usage(answer["remaining"], answer["used"])

    def page_parsing_rules(self) -> dict:
        """Gets the page-parsing rules as Tamago served them."""
        return copy.deepcopy(self._rules())

    @overload
    def start_visit(
        self, *, protection: Literal["utmvc"], page_url: str, page: str, user_agent: str
    ) -> tuple[UtmvcVisit, FetchScript]: ...

    @overload
    def start_visit(
        self, *, protection: Literal["reese84"], page_url: str, page: str, user_agent: str
    ) -> tuple[Reese84Visit, FetchScript]: ...

    @overload
    def start_visit(
        self,
        *,
        protection: str,
        page_url: str,
        page: str,
        user_agent: str,
        ip: str | None = None,
    ) -> tuple[Visit, FetchScript]: ...

    def start_visit(
        self,
        *,
        protection: str,
        page_url: str,
        page: str,
        user_agent: str,
        ip: str | None = None,
    ) -> tuple[Visit | UtmvcVisit | Reese84Visit, FetchScript]:
        """Reads the page you fetched, and gives a visit with its first step."""
        fields = {
            "protection": protection,
            "page_url": page_url,
            "page": page,
            "user_agent": user_agent,
        }
        if protection == "utmvc":
            visit = UtmvcVisit(self, self._rules(), **fields)
        elif protection == "reese84":
            visit = Reese84Visit(self, self._rules(), **fields)
        else:
            visit = Visit(self, self._rules(), **fields, ip=ip)
        return visit, FetchScript(visit.script_url)

    def _rules(self) -> dict:
        deadline = self._deadline()
        rules = self._open_connection().rules
        held = rules.held_by(deadline)
        if held is None:
            rules.are_asked_for_now()
            request = _Request("GET", ADDRESS, ("form",))
            held = self._ask(deadline, request, request)
            rules.keep(held)
        return held

    def _deadline(self, usual: float = _TIME_LIMIT) -> float:
        return time.monotonic() + (usual if self._time_limit is None else self._time_limit)

    def _ask(self, deadline: float, request: _Request, after_a_named_wait: _Request) -> dict:
        while True:
            try:
                return read(self._send(deadline, request), request.answer_holds)
            except Busy as busy:
                wait = busy.retry_after
                if wait is None:
                    wait = _WAIT_WHEN_BUSY_NAMES_NONE
                else:
                    request = after_a_named_wait
                if time.monotonic() + wait > deadline:
                    raise
            time.sleep(wait)

    def _connect(self, held: dict | None = None) -> Connection:
        time_limit = _TIME_LIMIT if self._time_limit is None else self._time_limit
        rules = HeldRules(self._address + ADDRESS, time_limit, held)
        return Connection(self._headers, rules)

    def _open_connection(self) -> Connection:
        self._connection.fail_if_closed()
        if self._connection.process != os.getpid():
            self._connection = self._connect(self._connection.rules.held)
        return self._connection

    def _send(self, deadline: float, request: _Request) -> httpx.Response:
        connection = self._open_connection()
        sent = {}
        if request.body is not None:
            headers = {"content-type": "application/json", "content-encoding": "zstd"}
            sent = {"content": request.body, "headers": headers}
        url = self._address + request.path
        answer = connection.ask(request.method, url, deadline, **sent)
        try:
            return answer.result()
        except BaseException:
            answer.cancel()
            raise


def _squeezed(fields: dict[str, str | list[str] | None]) -> bytes:
    given = {name: value for name, value in fields.items() if value is not None}
    return zstandard.compress(_utf8(json.dumps(given, ensure_ascii=False)))


def _script_hash(script: str) -> str:
    return hashlib.sha256(_utf8(script)).hexdigest()


def _utf8(text: str) -> bytes:
    try:
        return text.encode()
    except UnicodeEncodeError:
        pass
    raise ValueError("A value holds a character that UTF-8 cannot write.")
