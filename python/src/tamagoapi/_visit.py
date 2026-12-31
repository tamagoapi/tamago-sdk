import json
import math
import random
from collections.abc import Mapping
from dataclasses import dataclass, field
from decimal import Decimal
from typing import TYPE_CHECKING

from ._failures import NotFoundOnPage
from ._page import Page
from ._rules import reese84_rules, sensor_rules, utmvc_rules

if TYPE_CHECKING:
    from ._tamago import Tamago


@dataclass(frozen=True, slots=True)
class FetchScript:
    """Fetch the script at `url`, then call `script_fetched`."""

    url: str


@dataclass(frozen=True, slots=True)
class SendPayload:
    """Send this to the site, then call `payload_sent`."""

    url: str
    method: str
    content_type: str
    body: str = field(repr=False)


@dataclass(frozen=True, slots=True)
class Done:
    """The visit needs no more payloads."""


@dataclass(frozen=True, slots=True)
class ThenFetch:
    """A request to the site that carries the cookie you have just set."""

    url: str
    method: str


@dataclass(frozen=True, slots=True)
class SetCookie:
    """Set this cookie for the site, then at once make the request of `then_fetch`."""

    name: str
    value: str = field(repr=False)
    then_fetch: ThenFetch


@dataclass(frozen=True, slots=True)
class Reese84SetCookie:
    """Set this cookie for `domain`. After `renew_in_seconds`, the site wants a new one.

    Either is `None` when the site's answer does not say it.
    """

    name: str
    value: str = field(repr=False)
    domain: str | None
    renew_in_seconds: float | None


Step = FetchScript | SendPayload | SetCookie | Reese84SetCookie | Done


class Visit:
    """Tells you each next step. You make every request to the site yourself."""

    def __init__(
        self,
        tamago: "Tamago",
        served: dict,
        *,
        protection: str,
        page_url: str,
        page: str,
        user_agent: str,
        ip: str | None,
    ) -> None:
        self._tamago = tamago
        self._rules = sensor_rules(served, protection)
        read = Page(page_url, page)
        script_url = read.script_url(self._rules["script_url"])
        if script_url is None:
            raise NotFoundOnPage("script_url")
        now, later = read.input_lists(self._rules["page_inputs"])
        self.script_url = script_url
        self._each_time = {"page_url": page_url, "user_agent": user_agent, "ip": ip}
        self._first_time = {
            "script_url": script_url,
            "page_inputs": now,
            "page_inputs_later": later,
        }
        self._context = None

    def script_fetched(self, script: str, cookies: Mapping[str, str]) -> Step:
        """Hand over the script, and the cookies you hold for the site."""
        return self._payload(cookies, script=script, **self._first_time)

    def payload_sent(self, cookies: Mapping[str, str]) -> Step:
        """Hand over the cookies you hold after the site's answer."""
        if self.is_done(cookies):
            return Done()
        return self._payload(cookies, context=self._context)

    def is_done(self, cookies: Mapping[str, str]) -> bool:
        """Whether the visit needs no more payloads. This uses none of your requests."""
        done = self._rules["visit_done"]
        value = cookies.get(done["name"])
        return value is not None and done["text"] in value

    def _payload(self, cookies: Mapping[str, str], **fields: str | None) -> SendPayload:
        for rule in ("abck", "bm_sz"):
            fields[rule] = cookies.get(self._rules[rule]["name"])
            if fields[rule] is None:
                raise NotFoundOnPage(rule)
        answer = self._tamago.sensor(**self._each_time, **fields)
        self._context = answer.context
        post = self._rules["payload_post"]
        sent = {post["body"]["json_member"]: answer.payload}
        body = json.dumps(sent, ensure_ascii=False, separators=(",", ":"))
        return SendPayload(self.script_url, post["method"], post["content_type"], body)


class UtmvcVisit:
    """Tells you each next step. You make every request to the site yourself."""

    def __init__(
        self,
        tamago: "Tamago",
        served: dict,
        *,
        protection: str,
        page_url: str,
        page: str,
        user_agent: str,
    ) -> None:
        self._tamago = tamago
        self._rules = utmvc_rules(served, protection)
        self._user_agent = user_agent
        self._page = Page(page_url, page)
        script_url = self._page.script_url(self._rules["script_url"])
        if script_url is None:
            raise NotFoundOnPage("script_url")
        self.script_url = script_url

    def script_fetched(self, script: str, cookies: Mapping[str, str]) -> SetCookie:
        """Hand over the script, and the cookies in the order you hold them for the site."""
        then_fetch = self._request_after_the_cookie()
        answer = self._tamago.utmvc(
            user_agent=self._user_agent, script=script, session_ids=self._session_ids(cookies)
        )
        return SetCookie(self._rules["payload_cookie"]["name"], answer.payload, then_fetch)

    def _session_ids(self, cookies: Mapping[str, str]) -> list[str]:
        rule = self._rules["session_ids"]
        names = [name for name in cookies if name.startswith(rule["name_prefix"])]
        if not rule["at_least"] <= len(names) <= rule["at_most"]:
            raise NotFoundOnPage("session_ids")
        return [cookies[name] for name in names]

    def _request_after_the_cookie(self) -> ThenFetch:
        rule = self._rules["payload_request"]
        place = rule["url"]
        query = "&".join(
            f"{part['name']}={part['value'] if 'value' in part else _javascript_math_random()}"
            for part in place["query"]
        )
        url = self._page.address_of(f"{place['path']}?{query}")
        if url is None:
            raise NotFoundOnPage("payload_request")
        return ThenFetch(url, rule["method"])


class Reese84Visit:
    """Tells you each next step. You make every request to the site yourself."""

    def __init__(
        self,
        tamago: "Tamago",
        served: dict,
        *,
        protection: str,
        page_url: str,
        page: str,
        user_agent: str,
    ) -> None:
        self._tamago = tamago
        self._rules = reese84_rules(served, protection)
        read = Page(page_url, page)
        script_url = read.script_url(self._rules["script_url"])
        if script_url is None:
            raise NotFoundOnPage("script_url")
        query = self._rules["payload_post"]["url"]["replace_query"]
        payload_url = read.script_url_with_the_query(script_url, query)
        if payload_url is None:
            raise NotFoundOnPage("payload_post")
        self.script_url = script_url
        self._payload_url = payload_url
        self._fields = {"page_url": page_url, "user_agent": user_agent, "script_url": script_url}

    def script_fetched(self, script: str) -> SendPayload:
        """Hand over the script."""
        answer = self._tamago.reese84(**self._fields, script=script)
        method = self._rules["payload_post"]["method"]
        return SendPayload(self._payload_url, method, "", answer.payload)

    def payload_sent(self, answer: str) -> Reese84SetCookie:
        """Hand over the body of the site's answer. This uses none of your requests."""
        rule = self._rules["token_cookie"]
        held = _json_object(answer)
        value, domain, seconds = (
            held.get(rule[part]["json_member"])
            for part in ("value", "domain", "renew_after_seconds")
        )
        if not isinstance(value, str) or not value:
            raise NotFoundOnPage("token_cookie")
        if not isinstance(domain, str) or not domain:
            domain = None
        if type(seconds) not in (int, float) or not 0 <= seconds < math.inf:
            seconds = None
        return Reese84SetCookie(rule["name"], value, domain, seconds)


def _json_object(text: str) -> dict:
    try:
        held = json.loads(text)
    except (ValueError, RecursionError):
        return {}
    return held if isinstance(held, dict) else {}


def _javascript_math_random() -> str:
    """JavaScript writes an exponent below 0.000001, and Python already below 0.0001."""
    number = 0.0
    while number < 0.000001:
        number = random.SystemRandom().random()
    return f"{Decimal(repr(number)):f}"
