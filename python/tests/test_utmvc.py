import json
import re
import traceback

import httpx
import pytest
from conftest import API_KEY, RULES, changed

from tamagoapi import (
    FetchScript,
    NotFoundOnPage,
    ScriptNotHandled,
    Tamago,
    UpdateTheSdk,
    UtmvcPayload,
    _visit,
)

PAGE_URL = "https://www.example.com/"
SCRIPT = '<script type="application/made-up" src="/made-up?made=one"></script>'
COOKIES = {"made_up_session_2": "second", "made_up_visitor": "v", "made_up_session_1": "first"}
UTMVC = ("protections", "utmvc")
QUERY = (*UTMVC, "payload_request", "url", "query")


@pytest.fixture
def served(stand_in, made_up_utmvc_rules):
    stand_in.serves_the_rules(made_up_utmvc_rules)
    return stand_in


def start(tamago, page=SCRIPT, page_url=PAGE_URL):
    return tamago.start_visit(
        protection="utmvc", page_url=page_url, page=page, user_agent="made-up browser"
    )


def fetched_after_the_cookie(tamago):
    visit, _ = start(tamago)
    return visit.script_fetched("1;", COOKIES).then_fetch.url


@pytest.mark.parametrize("answers", [True, False])
def test_the_one_call_works_while_the_rules_address_fails(stand_in, answers):
    if answers:
        stand_in.answers[RULES] = (502, b"<h1>Bad gateway</h1>")
    else:
        stand_in.slow.add(RULES)
    with Tamago(API_KEY, address=stand_in.address, time_limit=2) as tamago:
        got = tamago.utmvc(user_agent="made-up browser", script="1;", session_ids=["a", "b"])
    assert got == UtmvcPayload("made-up utmvc payload")
    (request,) = stand_in.calls()
    assert request.path == "/v1/utmvc"
    assert request.body == {
        "user_agent": "made-up browser",
        "script": "1;",
        "session_ids": ["a", "b"],
    }


def test_a_visit_goes_on_after_a_failure_with_the_same_call(served, tamago):
    visit, step = start(tamago)
    assert step == FetchScript("https://www.example.com/made-up?made=one")
    with pytest.raises(NotFoundOnPage) as caught:
        visit.script_fetched("1;", {"made_up_session_1": "first"})
    assert caught.value.missing == "session_ids"
    assert not served.calls()
    step = visit.script_fetched("1;", COOKIES)
    assert (step.name, step.value) == ("made_up_payload", "made-up utmvc payload")
    (request,) = served.calls()
    assert request.body["session_ids"] == ["second", "first"]


def test_a_cookie_jar_is_asked_only_for_the_cookies_the_rules_name(served, tamago):
    jar = httpx.Cookies(COOKIES)
    for path in ("/", "/made-up"):
        jar.set("twice", "made-up", path=path)
    visit, _ = start(tamago)
    visit.script_fetched("1;", jar)
    assert served.calls()[0].body["session_ids"] == ["second", "first"]


def test_a_page_address_that_is_no_address_costs_no_payload(stand_in, made_up_utmvc_rules):
    place = (*UTMVC, "script_url", "src_matches")
    stand_in.serves_the_rules(changed(made_up_utmvc_rules, *place, to="made-up"))
    page = SCRIPT.replace("/made-up?", PAGE_URL + "made-up?")
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        visit, _ = start(tamago, page=page, page_url="www.example.com")
        with pytest.raises(NotFoundOnPage) as caught:
            visit.script_fetched("1;", COOKIES)
    assert caught.value.missing == "payload_request"
    assert not stand_in.calls()


@pytest.mark.parametrize(
    ("drawn", "written"),
    [
        ([0.5], "0.5"),
        ([0.0, 0.0000009, 0.25], "0.25"),
        ([0.000001], "0.000001"),
        ([0.000015], "0.000015"),
        ([0.1 + 0.2], "0.30000000000000004"),
    ],
)
def test_the_number_is_written_as_javascript_writes_it(served, tamago, monkeypatch, drawn, written):
    draws = iter(drawn)

    class Draws:
        def random(self):
            return next(draws)

    monkeypatch.setattr(_visit.random, "SystemRandom", Draws)
    address = "https://www.example.com/made-up/resource?made=up&chance="
    assert fetched_after_the_cookie(tamago) == address + written


def test_each_visit_has_a_number_of_its_own(served, tamago):
    numbers = {fetched_after_the_cookie(tamago).partition("chance=")[2] for _ in range(20)}
    assert len(numbers) == 20
    assert all(re.fullmatch(r"0\.\d+", number) for number in numbers)


@pytest.mark.parametrize(
    ("place", "to"),
    [
        ((*UTMVC, "session_ids", "order"), "name"),
        ((*UTMVC, "session_ids", "at_least"), "1"),
        ((*UTMVC, "session_ids", "at_most"), None),
        ((*UTMVC, "payload_cookie", "value"), {"from": "script"}),
        ((*UTMVC, "payload_cookie", "host_of"), "script_url"),
        ((*UTMVC, "payload_request"), None),
        ((*UTMVC, "payload_request", "after", "rule"), "session_ids"),
        ((*UTMVC, "payload_request", "url", "resolve_against"), "script_url"),
        (QUERY, [{"name": "chance", "make": "made_up_way"}]),
        (QUERY, [{"name": "chance"}]),
        ((*UTMVC, "visit_done"), {"find": "cookie_contains", "name": "a", "text": "b"}),
        ((*UTMVC, "made_up"), [{"find": "made_up_kind"}]),
    ],
)
def test_rules_this_version_cannot_read_say_to_update_it(stand_in, made_up_utmvc_rules, place, to):
    stand_in.serves_the_rules(changed(made_up_utmvc_rules, *place, to=to))
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        with pytest.raises(UpdateTheSdk):
            start(tamago)
        assert tamago.usage().remaining == 999


def test_printing_a_visit_a_step_or_a_failure_shows_no_secret(served, tamago):
    script = "var madeUpUtmvcScript = 1;"
    too_few = {"made_up_session_1": "secret-cookie-1"}
    cookies = {**too_few, "made_up_session_2": "secret-cookie-2"}
    visit, fetch = start(tamago, page=f"<!--{script}-->{SCRIPT}")
    step = visit.script_fetched(script, cookies)
    with pytest.raises(NotFoundOnPage) as missing:
        visit.script_fetched(script, too_few)
    refused = {"error": {"code": "script_not_handled", "message": "A made-up sentence."}}
    served.answers["/v1/utmvc"] = (422, json.dumps(refused).encode())
    with pytest.raises(ScriptNotHandled) as not_handled:
        visit.script_fetched(script, cookies)
    printed = [text for shown in (visit, fetch, step) for text in (str(shown), repr(shown))]
    for failure in (missing.value, not_handled.value):
        printed += [str(failure), repr(failure), *traceback.format_exception(failure)]
    for secret in (API_KEY, "secret-cookie", script, step.value):
        assert secret not in "".join(printed)
