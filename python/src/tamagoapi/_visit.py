import json
from collections.abc import Mapping
from dataclasses import dataclass, field
from typing import TYPE_CHECKING

from ._failures import NotFoundOnPage
from ._page import Page
from ._rules import sensor_rules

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


Step = FetchScript | SendPayload | Done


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
