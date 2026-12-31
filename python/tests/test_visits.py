import copy
import json
import os
import signal
import socket
import threading
import time
from concurrent.futures import ThreadPoolExecutor

import pytest
from conftest import API_KEY, RULES, wait_until

from tamagoapi import (
    ApiKeyRefused,
    Done,
    FetchScript,
    NoAnswer,
    NotFoundOnPage,
    SendPayload,
    Tamago,
    UpdateTheSdk,
    _rules,
)

PAGE_URL = "https://www.example.com/"
SCRIPT = '<script type="application/made-up" src="/made-up/script.js"></script>'
COOKIES = {"made_up_abck": "made-up-abck", "made_up_bm_sz": "made-up-bm-sz"}


def start(tamago, page=SCRIPT, page_url=PAGE_URL):
    return tamago.start_visit(
        protection="sensor", page_url=page_url, page=page, user_agent="made-up browser"
    )


def changed(rules, *place, to):
    rules = copy.deepcopy(rules)
    *before, last = place
    inner = rules
    for name in before:
        inner = inner[name]
    inner[last] = to
    return rules


def member_sent(visit):
    return next(iter(json.loads(visit.script_fetched("1;", COOKIES).body)))


@pytest.fixture
def often(monkeypatch):
    monkeypatch.setattr(_rules, "BETWEEN_TWO_ASKS", 0.1)


@pytest.fixture
def every_second(monkeypatch):
    monkeypatch.setattr(_rules, "BETWEEN_TWO_ASKS", 1)


def test_a_visit_keeps_the_rules_it_started_with(every_second, served, tamago, made_up_rules):
    before, _ = start(tamago)
    member = ("protections", "sensor", "payload_post", "body", "json_member")
    newer = changed(made_up_rules, *member, to="changed_member")
    served.serves_the_rules(newer)
    wait_until(lambda: tamago.page_parsing_rules() == newer)
    after, _ = start(tamago)
    assert member_sent(before) == "made_up_member"
    assert member_sent(after) == "changed_member"


def test_the_rules_are_asked_for_once_in_five_minutes(served, tamago):
    assert _rules.BETWEEN_TWO_ASKS == 5 * 60
    for _ in range(3):
        start(tamago)
        tamago.page_parsing_rules()
    assert served.asked_for_the_rules() == 1


@pytest.mark.parametrize("answers", [True, False])
def test_closing_ends_the_asking_and_the_thread(often, served, answers):
    before = set(threading.enumerate())
    with Tamago(API_KEY, address=served.address) as tamago:
        visit, _ = start(tamago)
        (thread,) = {t for t in threading.enumerate() if t.name == "tamagoapi"} - before
        if not answers:
            served.slow.add(RULES)
        asked = served.asked_for_the_rules()
        wait_until(lambda: served.asked_for_the_rules() > asked)
    thread.join(30)
    assert not thread.is_alive()
    asked = served.asked_for_the_rules()
    time.sleep(0.5)
    still_on_its_way = 1
    assert served.asked_for_the_rules() <= asked + still_on_its_way
    tamago.close()
    for call in (tamago.usage, lambda: start(tamago), lambda: visit.script_fetched("1;", COOKIES)):
        with pytest.raises(RuntimeError, match="closed"):
            call()


@pytest.mark.parametrize("ends_by", ["close", "time limit"])
def test_a_connection_that_is_still_being_opened_is_closed(ends_by):
    with socket.create_server(("127.0.0.1", 0)) as never_answers:
        never_answers.settimeout(5)
        address = f"https://127.0.0.1:{never_answers.getsockname()[1]}"
        tamago = Tamago(API_KEY, address=address, time_limit=1 if ends_by == "time limit" else 30)
        opened, _ = never_answers.accept()
        opened.settimeout(5)
        assert opened.recv(65536)
        if ends_by == "close":
            tamago.close()
        with opened:
            assert opened.recv(65536) == b""


def test_a_request_under_way_when_tamago_closes_still_gets_its_answer(served, tamago):
    served.waits["/v1/usage"] = 1
    with ThreadPoolExecutor(1) as other:
        usage = other.submit(tamago.usage)
        wait_until(served.calls)
        tamago.close()
        assert usage.result().remaining == 999


def test_start_visit_asks_when_there_are_no_rules_yet_and_hands_that_failure_on(
    stand_in, made_up_rules
):
    refused = {"error": {"code": "api_key_refused", "message": "A made-up sentence."}}
    stand_in.answers[RULES] = (401, json.dumps(refused).encode())
    tamago = Tamago(API_KEY, address=stand_in.address)
    wait_until(stand_in.asked_for_the_rules)
    with pytest.raises(ApiKeyRefused):
        start(tamago)
    stand_in.serves_the_rules(made_up_rules)
    start(tamago)
    start(tamago)
    assert stand_in.asked_for_the_rules() == 3


def test_rules_that_never_come_are_no_answer_and_hold_no_other_call(stand_in):
    stand_in.slow.add(RULES)
    tamago = Tamago(API_KEY, address=stand_in.address, time_limit=1)
    assert tamago.usage().remaining == 999
    started = time.monotonic()
    with pytest.raises(NoAnswer):
        start(tamago)
    assert time.monotonic() - started < 3


def test_no_call_waits_for_newer_rules(often, served, tamago):
    start(tamago)
    served.slow.add(RULES)
    asked = served.asked_for_the_rules()
    wait_until(lambda: served.asked_for_the_rules() > asked)
    with ThreadPoolExecutor(1) as other:
        visit, _ = other.submit(start, tamago).result(1)
        assert other.submit(member_sent, visit).result(1) == "made_up_member"


@pytest.mark.parametrize("answer", [{"status": "ok"}, {"form": None}, ["form"], "form"])
def test_an_answer_that_holds_no_rules_does_not_replace_them(
    often, served, tamago, made_up_rules, answer
):
    start(tamago)
    served.serves_the_rules(answer)
    asked = served.asked_for_the_rules()
    wait_until(lambda: served.asked_for_the_rules() >= asked + 3)
    assert tamago.page_parsing_rules() == made_up_rules


def test_changing_the_rules_handed_over_changes_no_visit(served, tamago):
    tamago.page_parsing_rules()["protections"].clear()
    start(tamago)


@pytest.mark.filterwarnings("ignore:.*fork.*:DeprecationWarning")
def test_a_forked_process_keeps_the_rules(served, tamago):
    start(tamago)
    served.slow.add(RULES)
    child = os.fork()
    if not child:
        signal.alarm(5)
        try:
            os._exit(0 if member_sent(start(tamago)[0]) == "made_up_member" else 1)
        finally:
            os._exit(2)
    _, ended = os.waitpid(child, 0)
    assert ended == 0


SENSOR = ("protections", "sensor")
INPUTS = (*SENSOR, "page_inputs")


@pytest.mark.parametrize(
    ("place", "to"),
    [
        (("form",), 2),
        (("form",), "1"),
        (("form",), True),
        (("form",), 1.0),
        (("protections",), {}),
        (("protections",), None),
        ((*SENSOR, "script_url"), {"find": "script_src"}),
        ((*SENSOR, "script_url", "take"), "first"),
        ((*SENSOR, "script_url", "src_matches"), "("),
        ((*SENSOR, "abck"), {"find": "cookie_contains", "name": "a", "text": "b"}),
        ((*SENSOR, "made_up"), [{"find": "made_up_kind"}]),
        ((*INPUTS, "character_code_units"), "utf-8"),
        ((*INPUTS, "omit_types"), [1]),
        ((*INPUTS, "type_values"), {"color": None}),
        ((*INPUTS, "typed"), 1.5),
        ((*INPUTS, "typed"), "7"),
        ((*INPUTS, "typed"), True),
        ((*INPUTS, "later_additions"), [{"page_url": PAGE_URL}]),
        ((*SENSOR, "payload_post", "url", "rule"), "another_rule"),
        ((*SENSOR, "visit_done"), {"find": "no_sign"}),
    ],
)
def test_rules_this_version_cannot_read_say_to_update_it(stand_in, made_up_rules, place, to):
    stand_in.serves_the_rules(changed(made_up_rules, *place, to=to))
    tamago = Tamago(API_KEY, address=stand_in.address)
    with pytest.raises(UpdateTheSdk):
        start(tamago)
    assert tamago.usage().remaining == 999


def test_a_protection_the_rules_do_not_hold_says_to_update_the_sdk(served, tamago):
    with pytest.raises(UpdateTheSdk):
        tamago.start_visit(
            protection="made-up", page_url=PAGE_URL, page=SCRIPT, user_agent="made-up browser"
        )


def script(src, kind="application/made-up"):
    return f'<script type="{kind}" src="{src}"></script>'


@pytest.mark.parametrize(
    ("page", "found"),
    [
        (script("/made-up/first.js") + script("/made-up/last.js"), "last"),
        (SCRIPT + script("/made-up/other.js", "application/other"), "script"),
        (SCRIPT + "<script>1;</script><script type='application/made-up'>1;</script>", "script"),
        (SCRIPT + f"<!--{script('/made-up/comment.js')}-->", "script"),
        (SCRIPT + f"<textarea>{script('/made-up/text.js')}</textarea>", "script"),
        (SCRIPT + f"<title>{script('/made-up/title.js')}</title>", "script"),
        (f"<textarea>{script('/made-up/text.js')}</textarea>" + SCRIPT, "script"),
        (SCRIPT + "<script>'<script type=application/made-up src=/made-up/a.js>'", "script"),
        ("<SCRIPT TYPE=application/made-up SRC=/made-up/capitals.js></SCRIPT>", "capitals"),
        ("<script type='application/made-up' src='/made&#45;up/a.js' src='/b.js'>", "a"),
    ],
)
def test_the_last_script_that_fits_the_rule_counts(served, tamago, page, found):
    _, step = start(tamago, page)
    assert step == FetchScript(f"https://www.example.com/made-up/{found}.js")


def test_a_script_without_an_address_never_counts(stand_in, made_up_rules):
    place = (*SENSOR, "script_url", "src_matches")
    stand_in.serves_the_rules(changed(made_up_rules, *place, to="^"))
    tamago = Tamago(API_KEY, address=stand_in.address)
    without = "<script type='application/made-up'>1;</script>"
    _, step = start(tamago, SCRIPT + without)
    assert step == FetchScript("https://www.example.com/made-up/script.js")
    with pytest.raises(NotFoundOnPage):
        start(tamago, without)


def test_spaces_around_a_script_address_are_left_out(stand_in, made_up_rules):
    place = (*SENSOR, "script_url", "src_matches")
    stand_in.serves_the_rules(changed(made_up_rules, *place, to="made-up"))
    tamago = Tamago(API_KEY, address=stand_in.address)
    _, step = start(tamago, script(" \t\n/made-up/script.js\r\f "))
    assert step == FetchScript("https://www.example.com/made-up/script.js")


@pytest.mark.parametrize(
    ("pattern", "fits", "does_not_fit"),
    [
        (r"a$", "/a", "/a\n"),
        (r"^/[$]$", "/$", "/$\n"),
        (r"^/[^\]$]$", "/a", "/$"),
        (r"^/\$$", "/$", "/a"),
        (r"^/\\$", "/\\", "/\\\n"),
        (r"^/\w$", "/e", "/é"),
        (r"^/\d$", "/3", "/٣"),
        (r"b", "/abc", "/ac"),
    ],
)
def test_a_pattern_means_the_same_as_in_the_other_languages(pattern, fits, does_not_fit):
    assert _rules.pattern(pattern).search(fits)
    assert not _rules.pattern(pattern).search(does_not_fit)


@pytest.mark.parametrize("page_url", ["", "www.example.com", "mailto:made-up", "https://"])
def test_a_page_address_that_is_no_address_finds_no_script(served, tamago, page_url):
    with pytest.raises(NotFoundOnPage) as caught:
        start(tamago, page_url=page_url)
    assert caught.value.missing == "script_url"
    assert not served.calls()


@pytest.mark.parametrize(
    ("page", "entry"),
    [
        ("<input>", "-13,-17,18,20,-21,-22,24;"),
        ("<INPUT TYPE=color ID=a NAME=b/>", "11,-17,18,20,97,145,24;"),
        ("<input type=color id=a id=b name value required=no>", "11,-17,18,19,97,0,24;"),
        ("<input type=color autocomplete value=' '>", "11,16,18,20,-21,-22,23;"),
        ("<input type><input type=COLOR><input type=image><textarea><input></textarea>", ""),
        ("<input type=color name='&amp;'>", "11,-17,18,20,-21,38,24;"),
    ],
)
def test_an_input_is_read_as_a_browser_reads_it(served, tamago, page, entry):
    visit, _ = start(tamago, SCRIPT + page)
    visit.script_fetched("1;", COOKIES)
    (request,) = served.calls()
    assert request.body["page_inputs"] == request.body["page_inputs_later"] == entry


def test_after_a_failure_the_same_call_can_be_made_again(served, tamago):
    visit, _ = start(tamago)
    with pytest.raises(NotFoundOnPage) as caught:
        visit.script_fetched("1;", {"made_up_abck": "made-up-abck"})
    assert caught.value.missing == "bm_sz"
    assert not served.calls()
    visit.script_fetched("1;", COOKIES)
    with pytest.raises(NotFoundOnPage):
        visit.payload_sent({})
    assert isinstance(visit.payload_sent(COOKIES), SendPayload)
    assert served.calls()[-1].body["context"] == PAGE_URL
    assert visit.payload_sent({"made_up_abck": "a made-up-done cookie"}) == Done()


def test_asking_whether_a_visit_is_done_asks_tamago_for_nothing(served, tamago):
    visit, _ = start(tamago)
    visit.script_fetched("1;", COOKIES)
    assert not visit.is_done(COOKIES)
    assert not visit.is_done({})
    assert visit.is_done({"made_up_abck": "a made-up-done cookie"})
    assert len(served.calls()) == 1
    assert isinstance(visit.payload_sent(COOKIES), SendPayload)


def test_a_payload_is_sent_as_a_browser_writes_it(served, tamago):
    answer = {"payload": '</é"\u2028😀>', "context": "made-up"}
    served.answers["/v1/sensor"] = (200, json.dumps(answer).encode())
    visit, _ = start(tamago)
    step = visit.script_fetched("1;", COOKIES)
    assert step.body == '{"made_up_member":"</é\\"\u2028😀>"}'
