import json
import signal
import threading
import time
import traceback
from concurrent.futures import ThreadPoolExecutor

import pytest
from conftest import API_KEY, RULES, changed, wait_until

from tamagoapi import (
    Busy,
    FetchScript,
    NotFoundOnPage,
    Reese84Payload,
    Reese84SetCookie,
    ScriptNotHandled,
    SendPayload,
    SendTheWholeScript,
    Tamago,
    UpdateTheSdk,
    _tamago,
)

PAGE_URL = "https://www.example.com/"
SCRIPT = "var madeUpReese84Script = 1;"
FOUND = "https://www.example.com/made-up/one?made=up"
REESE84 = ("protections", "reese84")
SCRIPT_URL = (*REESE84, "script_url")
BETWEEN = (*SCRIPT_URL, "alternatives", 0)
WITHOUT_TYPE = (*SCRIPT_URL, "alternatives", 1)
POST = (*REESE84, "payload_post")
COOKIE = (*REESE84, "token_cookie")
QUERY = (*POST, "url", "replace_query")


def says(place):
    return f"madeUpAddress = '{place}'"


PAGE = f"<script>{says('/made-up/one?made=up')}</script>"
ANSWER = {
    "made_up_value": "made-up-token",
    "made_up_domain": "example.com",
    "made_up_seconds": 60,
}


@pytest.fixture
def served(stand_in, made_up_reese84_rules):
    stand_in.serves_the_rules(made_up_reese84_rules)
    return stand_in


def start(tamago, page=PAGE, page_url=PAGE_URL):
    return tamago.start_visit(
        protection="reese84", page_url=page_url, page=page, user_agent="made-up browser"
    )


def ask(tamago, **script):
    return tamago.reese84(
        page_url=PAGE_URL, user_agent="made-up browser", script_url=FOUND, **script
    )


def refuses(stand_in, code, status=422, path="/v1/reese84"):
    said = {"error": {"code": code, "message": "A made-up sentence."}}
    stand_in.answers[path] = (status, json.dumps(said).encode())


@pytest.mark.parametrize("answers", [True, False])
def test_the_one_call_and_preloading_work_while_the_rules_address_fails(stand_in, answers):
    if answers:
        stand_in.answers[RULES] = (502, b"<h1>Bad gateway</h1>")
    else:
        stand_in.slow.add(RULES)
    with Tamago(API_KEY, address=stand_in.address, time_limit=2) as tamago:
        tamago.preload(protection="reese84", page_url=PAGE_URL, script=SCRIPT)
        assert ask(tamago, script_hash="made-up hash") == Reese84Payload("made-up reese84 payload")
    preload, payload = stand_in.calls()
    assert (preload.path, payload.path) == ("/v1/preload", "/v1/reese84")
    assert preload.body == {"protection": "reese84", "page_url": PAGE_URL, "script": SCRIPT}
    assert payload.body == {
        "page_url": PAGE_URL,
        "user_agent": "made-up browser",
        "script_url": FOUND,
        "script_hash": "made-up hash",
    }


def test_a_script_hash_alone_hears_that_tamago_wants_the_script(stand_in, tamago):
    refuses(stand_in, "send_the_whole_script")
    with pytest.raises(SendTheWholeScript):
        ask(tamago, script_hash="made-up hash")
    assert len(stand_in.calls()) == 1


CALLS = {
    "/v1/reese84": lambda tamago: ask(tamago, script=SCRIPT),
    "/v1/preload": lambda tamago: preload(tamago, "reese84"),
    "/v1/usage": lambda tamago: tamago.usage(),
}


def preload(tamago, protection):
    tamago.preload(protection=protection, page_url=PAGE_URL, script=SCRIPT)


@pytest.fixture
def busy_for_45_seconds(stand_in, monkeypatch):
    slept = []

    def sleep(seconds):
        slept.append(seconds)
        stand_in.answers.clear()

    stand_in.retry_after = "45"
    for path in CALLS:
        refuses(stand_in, "busy", 503, path)
    monkeypatch.setattr(_tamago.time, "sleep", sleep)
    return slept


@pytest.mark.parametrize(
    ("path", "given"),
    [("/v1/reese84", {}), ("/v1/preload", {}), ("/v1/usage", {"time_limit": 50})],
)
def test_a_reese84_call_waits_up_to_60_seconds(stand_in, busy_for_45_seconds, path, given):
    with Tamago(API_KEY, address=stand_in.address, **given) as tamago:
        CALLS[path](tamago)
    assert busy_for_45_seconds == [45]


def test_any_other_call_waits_up_to_30_seconds(stand_in, busy_for_45_seconds):
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        for call in (Tamago.usage, lambda tamago: preload(tamago, "sensor")):
            with pytest.raises(Busy):
                call(tamago)
    assert busy_for_45_seconds == []


def test_a_time_limit_of_the_caller_counts_for_reese84_too(stand_in, busy_for_45_seconds):
    with Tamago(API_KEY, address=stand_in.address, time_limit=40) as tamago:
        for path in ("/v1/reese84", "/v1/preload"):
            with pytest.raises(Busy):
                CALLS[path](tamago)
    assert busy_for_45_seconds == []


@pytest.fixture
def ctrl_c_interrupts():
    before = signal.signal(signal.SIGINT, signal.default_int_handler)
    yield
    signal.signal(signal.SIGINT, before)


@pytest.mark.usefixtures("ctrl_c_interrupts")
def test_a_call_that_waits_holds_no_other_and_sends_nothing_once_interrupted(served, tamago):
    visit, _ = start(tamago)
    served.retry_after = "2"
    refuses(served, "busy", 503)
    waiting = threading.get_ident()

    def ask_beside_it():
        wait_until(served.calls)
        time.sleep(0.3)
        answers = [tamago.usage().remaining for _ in range(3)]
        signal.pthread_kill(waiting, signal.SIGINT)
        return answers

    started = time.monotonic()
    with ThreadPoolExecutor(1) as other:
        beside = other.submit(ask_beside_it)
        with pytest.raises(KeyboardInterrupt):
            visit.script_fetched(SCRIPT)
        assert time.monotonic() - started < 2
        assert beside.result() == [999] * 3
    time.sleep(2.2)
    assert [call.path for call in served.calls()].count("/v1/reese84") == 1
    del served.answers["/v1/reese84"]
    assert visit.script_fetched(SCRIPT).body == "made-up reese84 payload"


@pytest.mark.parametrize(
    ("page", "found"),
    [
        (PAGE + f"<script>{says('/made-up/last?made=up')}</script>", "/made-up/last?made=up"),
        (
            f"<script>{says('/made-up/a?made=up')};{says('/made-up/b?made=up')}</script>",
            "/made-up/b?made=up",
        ),
        (PAGE + f"<script>{says('/another')}</script>", "/made-up/one?made=up"),
        (PAGE + "<script>madeUpAddress = '/made-up/open?made=up</script>", "/made-up/one?made=up"),
        (
            PAGE + f"<script src='/a.js'>{says('/made-up/src?made=up')}</script>",
            "/made-up/one?made=up",
        ),
        (PAGE + says("/made-up/text?made=up"), "/made-up/one?made=up"),
        (PAGE + f"<!--{says('/made-up/comment?made=up')}-->", "/made-up/one?made=up"),
        (
            f"<SCRIPT>if (1 < 2 && 3) {says('/made-up/one?made=up')}</SCRIPT>",
            "/made-up/one?made=up",
        ),
        (PAGE + "<script src='/made-up-address'></script>", "/made-up/one?made=up"),
        (
            "<script src='/made-up-address'></script><script src='/made-up-another'></script>",
            "/made-up-another",
        ),
        (
            "<script src='/made-up-address'></script><script src='/made-up-scripting'></script>",
            "/made-up-address",
        ),
        (
            "<script src='/made-up-address'></script><script src='/made-up-ADDRESS'></script>",
            "/made-up-address",
        ),
        (
            "<script src='/made-up-address'></script><script type src='/made-up-another'></script>",
            "/made-up-address",
        ),
    ],
)
def test_the_script_is_found_as_the_rules_say(served, tamago, page, found):
    _, step = start(tamago, page)
    assert step == FetchScript("https://www.example.com" + found)


def test_a_page_that_begins_many_addresses_and_ends_none_holds_up_no_caller(
    stand_in, made_up_reese84_rules
):
    stand_in.serves_the_rules(changed(made_up_reese84_rules, *BETWEEN, "after", to="';"))
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        started = time.monotonic()
        with pytest.raises(NotFoundOnPage):
            start(tamago, "<script>" + "madeUpAddress = '" * 100_000 + "</script>")
        assert time.monotonic() - started < 5


@pytest.mark.parametrize("which", [0, 1])
def test_a_rule_for_the_script_can_stand_alone(stand_in, made_up_reese84_rules, which):
    alone = made_up_reese84_rules["protections"]["reese84"]["script_url"]["alternatives"][which]
    stand_in.serves_the_rules(changed(made_up_reese84_rules, *SCRIPT_URL, to=alone))
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        _, step = start(tamago, PAGE + "<script src='/made-up-address'></script>")
    assert step.url == [FOUND, "https://www.example.com/made-up-address"][which]


@pytest.mark.parametrize(
    ("page_url", "names", "sent_to"),
    [
        ("https://www.example.com/a?b=c", ["made"], "?made=www.example.com"),
        ("https://www.example.com:8443/", ["made"], ":8443?made=www.example.com:8443"),
        ("https://www.example.com/", ["a", "b"], "?a=www.example.com&b=www.example.com"),
        ("https://www.example.com/", [], ""),
    ],
)
def test_the_payload_goes_to_the_script_with_the_query_of_the_rules(
    stand_in, made_up_reese84_rules, page_url, names, sent_to
):
    query = [{"name": name, "host_of": "page_url"} for name in names]
    rules = changed(made_up_reese84_rules, *QUERY, to=query)
    stand_in.serves_the_rules(changed(rules, *POST, "method", to="PUT"))
    port, mark, asked = sent_to.partition("?")
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        visit, _ = start(tamago, page_url=page_url)
        step = visit.script_fetched(SCRIPT)
    address = f"https://www.example.com{port}/made-up/one{mark}{asked}"
    assert step == SendPayload(address, "PUT", "", "made-up reese84 payload")


@pytest.mark.parametrize(
    ("matches", "page_url", "missing"),
    [("^/made-up", "www.example.com", "script_url"), ("made-up", "mailto:a", "payload_post")],
)
def test_a_page_address_without_a_host_costs_no_payload(
    stand_in, made_up_reese84_rules, matches, page_url, missing
):
    rules = changed(made_up_reese84_rules, *BETWEEN, "value_matches", to=matches)
    stand_in.serves_the_rules(rules)
    page = PAGE if matches.startswith("^") else f"<script>{says(FOUND)}</script>"
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        with pytest.raises(NotFoundOnPage) as caught:
            start(tamago, page, page_url)
    assert caught.value.missing == missing
    assert not stand_in.calls()


@pytest.mark.parametrize(
    "answer",
    [
        "",
        "<h1>Made up</h1>",
        "null",
        "[]",
        "[" * 100_000,
        *(
            json.dumps({**ANSWER, **other})
            for other in (
                {"made_up_value": ""},
                {"made_up_value": 1},
            )
        ),
    ],
)
def test_an_answer_without_a_cookie_names_it_and_asks_for_nothing(served, tamago, answer):
    visit, _ = start(tamago)
    with pytest.raises(NotFoundOnPage) as caught:
        visit.payload_sent(answer)
    assert caught.value.missing == "token_cookie"
    assert not served.calls()
    seconds = visit.payload_sent(json.dumps({**ANSWER, "made_up_seconds": 1.5}))
    assert seconds == Reese84SetCookie("made_up_cookie", "made-up-token", "example.com", 1.5)


@pytest.mark.parametrize(
    ("member", "said", "rest"),
    [
        *(("made_up_domain", said, (None, 60)) for said in (None, "", 1)),
        *(
            ("made_up_seconds", said, ("example.com", None))
            for said in (None, "60", True, -1, float("inf"))
        ),
    ],
)
def test_a_cookie_is_handed_on_when_the_site_does_not_say_the_rest(
    served, tamago, member, said, rest
):
    visit, _ = start(tamago)
    cookie = visit.payload_sent(json.dumps({**ANSWER, member: said}))
    assert cookie == Reese84SetCookie("made_up_cookie", "made-up-token", *rest)


@pytest.mark.parametrize(
    ("place", "to"),
    [
        (SCRIPT_URL, {"find": "first_of"}),
        (BETWEEN, {"find": "made_up_kind"}),
        ((*BETWEEN, "before"), ""),
        ((*BETWEEN, "after"), ""),
        ((*BETWEEN, "value_matches"), "("),
        ((*BETWEEN, "take"), "first"),
        ((*BETWEEN, "resolve_against"), "script_url"),
        ((*WITHOUT_TYPE, "src_matches"), "("),
        ((*WITHOUT_TYPE, "src_matches"), None),
        ((*WITHOUT_TYPE, "src_length"), "16"),
        ((*WITHOUT_TYPE, "take"), "first"),
        ((*WITHOUT_TYPE, "resolve_against"), "script_url"),
        ((*POST, "find"), "post"),
        ((*POST, "url", "rule"), "another_rule"),
        (QUERY, [{"name": "made", "host_of": "script_url"}]),
        (QUERY, [{"host_of": "page_url"}]),
        ((*POST, "method"), None),
        ((*POST, "body"), {"json_member": "made_up"}),
        ((*COOKIE, "find"), "set_cookie"),
        ((*COOKIE, "answer_to", "rule"), "script_url"),
        ((*COOKIE, "name"), None),
        ((*COOKIE, "value"), {"from": "payload"}),
        ((*COOKIE, "domain"), {"host_of": "page_url"}),
        ((*COOKIE, "path"), None),
        ((*COOKIE, "renew_after_seconds"), 60),
        ((*REESE84, "visit_done"), {"find": "no_sign"}),
        ((*REESE84, "made_up"), [{"find": "made_up_kind"}]),
    ],
)
def test_rules_this_version_cannot_read_say_to_update_it(
    stand_in, made_up_reese84_rules, place, to
):
    stand_in.serves_the_rules(changed(made_up_reese84_rules, *place, to=to))
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        with pytest.raises(UpdateTheSdk):
            start(tamago)
        assert tamago.usage().remaining == 999


def test_printing_a_visit_a_step_or_a_failure_shows_no_secret(served, tamago):
    visit, fetch = start(tamago, page=f"<!--{SCRIPT}-->{PAGE}")
    send = visit.script_fetched(SCRIPT)
    cookie = visit.payload_sent(json.dumps(ANSWER))
    with pytest.raises(NotFoundOnPage) as missing:
        visit.payload_sent(json.dumps({"made_up_domain": cookie.value}))
    with pytest.raises(NotFoundOnPage) as unreadable:
        visit.payload_sent(cookie.value)
    refuses(served, "script_not_handled")
    with pytest.raises(ScriptNotHandled) as not_handled:
        visit.script_fetched(SCRIPT)
    shown = (visit, fetch, send, cookie)
    printed = [text for each in shown for text in (str(each), repr(each))]
    for failure in (missing.value, unreadable.value, not_handled.value):
        printed += [str(failure), repr(failure), *traceback.format_exception(failure)]
    for secret in (API_KEY, SCRIPT, send.body, cookie.value):
        assert secret not in "".join(printed)
