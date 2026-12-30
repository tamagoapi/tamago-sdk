import json
import logging
import pickle
import re
import traceback

import pytest
from conftest import API_KEY

import tamagoapi
from tamagoapi import Failure, NoAnswer, Tamago

COOKIE = "made-up-cookie-value"
SCRIPT = "var madeUpSensorScript = 1;"
SECRETS = (API_KEY, COOKIE, SCRIPT)
KINDS = {
    "api_key_refused": tamagoapi.ApiKeyRefused,
    "out_of_requests": tamagoapi.OutOfRequests,
    "site_not_on_allow_list": tamagoapi.SiteNotOnAllowList,
    "not_found": tamagoapi.NotFound,
    "bad_request": tamagoapi.BadRequest,
    "script_not_handled": tamagoapi.ScriptNotHandled,
    "send_the_whole_script": tamagoapi.SendTheWholeScript,
    "page_not_profiled": tamagoapi.PageNotProfiled,
    "busy": tamagoapi.Busy,
    "made_up_code": tamagoapi.Other,
}


def ask(tamago):
    return tamago.sensor(
        page_url="https://www.example.com/",
        user_agent="made-up browser",
        abck=COOKIE,
        bm_sz=COOKIE,
        script=SCRIPT,
    )


def shows_no_secret(text):
    return not any(secret in text for secret in SECRETS)


def test_printing_tamago_shows_no_secret(tamago):
    assert shows_no_secret(f"{tamago} {tamago!r}")


@pytest.mark.parametrize("code", KINDS)
def test_printing_a_failure_shows_its_message_and_no_secret(stand_in, tamago, code):
    said = {"error": {"code": code, "message": "A made-up sentence."}}
    stand_in.answers["/v1/sensor"] = (422, json.dumps(said).encode())
    with pytest.raises(KINDS[code]) as caught:
        ask(tamago)
    failure = caught.value
    assert str(failure) == failure.message == "A made-up sentence."
    assert (failure.status, failure.code) == (422, code)
    assert shows_no_secret(repr(failure) + "".join(traceback.format_exception(failure)))
    copied = pickle.loads(pickle.dumps(failure))
    assert (type(copied), vars(copied)) == (type(failure), vars(failure))


@pytest.mark.parametrize("answer", [b"<h1>Bad gateway</h1>", b"[]", b'{"error": "made up"}'])
@pytest.mark.parametrize("status", [200, 307, 502])
def test_an_answer_that_is_not_tamagos_is_no_answer(stand_in, tamago, status, answer):
    stand_in.answers["/v1/sensor"] = (status, answer)
    with pytest.raises(NoAnswer, match=str(status)) as caught:
        ask(tamago)
    assert shows_no_secret("".join(traceback.format_exception(caught.value)))
    assert len(stand_in.calls()) == 1


def test_nobody_at_the_address_is_no_answer():
    with pytest.raises(Failure) as caught:
        ask(Tamago(API_KEY, address="https://127.0.0.1:1"))
    assert type(caught.value) is NoAnswer
    assert shows_no_secret("".join(traceback.format_exception(caught.value)))


def test_no_log_holds_a_secret(stand_in, caplog):
    caplog.set_level(logging.DEBUG)
    tamago = Tamago(API_KEY, address=stand_in.address)
    ask(tamago)
    ask(tamago)
    ours = [record for record in caplog.records if record.threadName == "tamagoapi"]
    assert ours
    assert not [record for record in ours if record.name.startswith("hpack")]
    assert all(shows_no_secret(record.getMessage()) for record in ours)


@pytest.mark.parametrize(
    "api_key", ["", " ", "made-up-API-key ", " made-up-API-key", "made-up-API-key\n", "made-up-ké"]
)
def test_an_api_key_that_cannot_be_sent_is_refused_without_showing_it(api_key):
    with pytest.raises(ValueError, match="API key") as caught:
        Tamago(api_key)
    assert "made-up" not in str(caught.value)


def test_a_script_that_cannot_be_sent_is_refused_without_showing_it(tamago):
    with pytest.raises(ValueError, match="UTF-8") as caught:
        tamago.preload(
            protection="sensor", page_url="https://www.example.com/", script=SCRIPT + "\ud800"
        )
    assert shows_no_secret(repr(caught.value))


def test_printing_a_visit_shows_no_secret_and_no_page(served, tamago):
    visit, fetch = tamago.start_visit(
        protection="sensor",
        page_url="https://www.example.com/",
        page=f'<!--{SCRIPT}--><script type="application/made-up" src="/made-up/a.js"></script>',
        user_agent="made-up browser",
    )
    send = visit.script_fetched(SCRIPT, {"made_up_abck": COOKIE, "made_up_bm_sz": COOKIE})
    with pytest.raises(tamagoapi.NotFoundOnPage) as missing:
        visit.payload_sent({"made_up_bm_sz": COOKIE})
    shown = f"{visit!r} {fetch!r} {send!r} {missing.value!r}"
    assert shows_no_secret(shown + "".join(traceback.format_exception(missing.value)))
    assert send.body not in shown


@pytest.mark.parametrize(
    "failure", [tamagoapi.NotFoundOnPage("script_url"), tamagoapi.UpdateTheSdk()]
)
def test_a_failure_of_a_rule_can_be_copied_and_says_what_is_wrong(failure):
    copied = pickle.loads(pickle.dumps(failure))
    assert (type(copied), vars(copied)) == (type(failure), vars(failure))
    assert str(copied) == failure.message
    assert "script_url" in str(copied) or str(copied).endswith("Update the SDK.")


def test_every_failure_of_the_list_is_here(names):
    listed = re.findall(r"^\| `(\w+)` \| \d{3} \|", names, re.MULTILINE)
    assert sorted([*listed, "made_up_code"]) == sorted(KINDS)
