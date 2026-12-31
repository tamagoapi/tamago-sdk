import asyncio
import re
import threading
import time
from collections.abc import Awaitable, Callable
from contextlib import suppress
from dataclasses import dataclass

import httpx

from ._connection import read
from ._failures import UpdateTheSdk

ADDRESS = "/v1/page-parsing-rules?form=1"
BETWEEN_TWO_ASKS = 5 * 60


class HeldRules:
    """The page-parsing rules Tamago served last, as they are."""

    def __init__(self, url: str, time_limit: float, held: dict | None = None) -> None:
        self.held = held
        self._url = url
        self._every = BETWEEN_TWO_ASKS
        self._time_limit = min(time_limit, self._every)
        self._due = time.monotonic()
        self._first_ask_ended = threading.Event()

    async def keep_new(self, ask: Callable[..., Awaitable[httpx.Response]]) -> None:
        while True:
            wait = self._due - time.monotonic()
            if wait > 0:
                await asyncio.sleep(wait)
                continue
            self.are_asked_for_now()
            try:
                with suppress(Exception):
                    deadline = time.monotonic() + self._time_limit
                    self.keep(read(await ask(deadline, method="GET", url=self._url), ("form",)))
            finally:
                self._first_ask_ended.set()

    def are_asked_for_now(self) -> None:
        self._due = time.monotonic() + self._every

    def keep(self, served: dict) -> None:
        self.held = served

    def held_by(self, deadline: float) -> dict | None:
        if self.held is None:
            wait = max(0, deadline - time.monotonic())
            self._first_ask_ended.wait(min(wait, threading.TIMEOUT_MAX))
        return self.held


@dataclass(frozen=True, slots=True)
class _AnyNames:
    each: object


@dataclass(frozen=True, slots=True)
class _OneOf:
    shapes: tuple[object, ...]


_KINDS = {
    "script_src",
    "cookie",
    "cookie_contains",
    "page_inputs",
    "post",
    "cookies_with_name_prefix",
    "set_cookie",
    "get",
    "no_sign",
}
_SCRIPT_URL = {
    "find": "script_src",
    "type": str,
    "src_matches": str,
    "take": "last",
    "resolve_against": "page_url",
}
_SENSOR = {
    "script_url": _SCRIPT_URL,
    "abck": {"find": "cookie", "name": str},
    "bm_sz": {"find": "cookie", "name": str},
    "page_inputs": {
        "find": "page_inputs",
        "omit_types": [str],
        "type_values": _AnyNames(int),
        "missing_type": int,
        "other_types": "omit",
        "autocomplete_values": _AnyNames(int),
        "other_autocomplete": int,
        "missing_autocomplete": int,
        "typed": int,
        "required_present": int,
        "required_absent": int,
        "character_code_units": "utf-16",
        "missing_id": int,
        "missing_name": int,
        "default_present": int,
        "default_absent": int,
        "number_separator": str,
        "entry_terminator": str,
        "later_additions": [{"page_url": str, "prepend": str}],
    },
    "payload_post": {
        "find": "post",
        "url": {"rule": "script_url"},
        "method": str,
        "content_type": str,
        "body": {"json_member": str},
    },
    "visit_done": {"find": "cookie_contains", "name": str, "text": str},
}
_UTMVC = {
    "script_url": _SCRIPT_URL,
    "session_ids": {
        "find": "cookies_with_name_prefix",
        "name_prefix": str,
        "order": "cookie_jar",
        "at_least": int,
        "at_most": int,
    },
    "payload_cookie": {
        "find": "set_cookie",
        "name": str,
        "value": {"from": "payload"},
        "host_of": "page_url",
    },
    "payload_request": {
        "find": "get",
        "after": {"rule": "payload_cookie"},
        "method": str,
        "url": {
            "resolve_against": "page_url",
            "path": str,
            "query": [
                _OneOf(
                    (
                        {"name": str, "value": str},
                        {"name": str, "make": "javascript_math_random"},
                    )
                )
            ],
        },
    },
    "visit_done": {"find": "no_sign"},
}


def sensor_rules(served: dict, protection: str) -> dict:
    return _rules_of(served, protection, _SENSOR)


def utmvc_rules(served: dict, protection: str) -> dict:
    return _rules_of(served, protection, _UTMVC)


def _rules_of(served: dict, protection: str, shape: dict) -> dict:
    """Gives the rules of a protection, once this version can read every one of them."""
    if _fits(served, {"form": 1, "protections": {protection: shape}}):
        rules = served["protections"][protection]
        with suppress(re.error):
            pattern(rules["script_url"]["src_matches"])
            if _knows_every_kind(rules):
                return rules
    raise UpdateTheSdk


def pattern(rule: str) -> re.Pattern[str]:
    """Reads a pattern as the other languages do: `$` is the very end, and `\\w` plain English."""
    parts = r"\\.|\[\^?(?:\\.|[^\]\\])*\]|\$"
    same = re.sub(parts, lambda part: r"\Z" if part[0] == "$" else part[0], rule, flags=re.DOTALL)
    return re.compile(same, re.ASCII)


def _fits(rule: object, shape: object) -> bool:
    match shape:
        case dict():
            return isinstance(rule, dict) and all(
                name in rule and _fits(rule[name], inner) for name, inner in shape.items()
            )
        case [each]:
            return isinstance(rule, list) and all(_fits(inner, each) for inner in rule)
        case _AnyNames(each):
            return isinstance(rule, dict) and all(_fits(inner, each) for inner in rule.values())
        case _OneOf(shapes):
            return any(_fits(rule, each) for each in shapes)
        case type():
            return type(rule) is shape
    return type(rule) is type(shape) and rule == shape


def _knows_every_kind(rules: object) -> bool:
    match rules:
        case dict():
            kind = rules.get("find")
            known = not isinstance(kind, str) or kind in _KINDS
            return known and all(map(_knows_every_kind, rules.values()))
        case list():
            return all(map(_knows_every_kind, rules))
    return True
