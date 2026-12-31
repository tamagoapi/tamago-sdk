import asyncio
import gc
import os
import signal
import subprocess
import sys
import threading
import time
import weakref
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import pytest
from conftest import API_KEY, wait_until
from httpcore._backends.anyio import AnyIOStream

from tamagoapi import NoAnswer, SensorPayload, Tamago, _rules


def ask(tamago, page):
    return tamago.sensor(
        page_url=page, user_agent="made-up browser", abck="made-up", bm_sz="made-up"
    )


def test_many_callers_at_once_each_get_their_own_answer(stand_in, tamago):
    tamago.usage()
    pages = [f"https://www.example.com/{number}" for number in range(200)]
    with ThreadPoolExecutor(40) as callers:
        answers = list(callers.map(lambda page: ask(tamago, page), pages))
    assert answers == [SensorPayload(f"payload for {page}", page) for page in pages]
    if stand_in.requests[0].protocol == "2":
        assert len({request.connection for request in stand_in.requests}) == 1


def test_the_connection_is_opened_before_the_first_call_and_kept(stand_in, tamago):
    wait_until(lambda: stand_in.requests)
    assert not stand_in.calls()
    tamago.usage()
    tamago.usage()
    allowed = 1 if stand_in.requests[0].protocol == "2" else 2
    assert len({request.connection for request in stand_in.requests}) <= allowed


def test_the_first_call_loads_nothing_more(stand_in):
    program = [sys.executable, Path(__file__).with_name("first_call.py"), stand_in.address]
    assert subprocess.check_output(program, text=True) == "[]\n"


def test_a_call_ends_at_its_time_limit_and_takes_no_other_call_with_it(stand_in):
    slow_page = "https://www.example.com/slow"
    stand_in.slow.add(slow_page)
    tamago = Tamago(API_KEY, address=stand_in.address, time_limit=2)
    tamago.usage()
    with ThreadPoolExecutor(1) as other:
        started = time.monotonic()
        slow = other.submit(ask, tamago, slow_page)
        wait_until(lambda: len(stand_in.calls()) == 2)
        while not slow.done():
            assert ask(tamago, "https://www.example.com/").context == "https://www.example.com/"
        with pytest.raises(NoAnswer):
            slow.result()
    assert 1.9 < time.monotonic() - started < 8
    before = stand_in.calls()[0].connection
    tamago.usage()
    assert stand_in.calls()[-1].connection != before


def test_many_calls_given_up_hold_no_answer_back_from_the_call_beside_them(stand_in):
    slow_page = "https://www.example.com/slow"
    stand_in.slow.add(slow_page)
    with (
        Tamago(API_KEY, address=stand_in.address, time_limit=3) as tamago,
        ThreadPoolExecutor(10) as others,
    ):
        tamago.usage()
        slow = [others.submit(ask, tamago, slow_page) for _ in range(10)]
        wait_until(lambda: len(stand_in.calls()) == 11)
        time.sleep(1.5)
        assert tamago.usage().remaining == 999
        assert {type(call.exception()) for call in slow} == {NoAnswer}


@pytest.fixture
def slow_set_up(monkeypatch):
    write = AnyIOStream.write
    started = threading.Event()
    set_up = weakref.WeakSet()

    async def slow_at_first(stream, buffer, timeout=None):
        if stream not in set_up:
            set_up.add(stream)
            started.set()
            await asyncio.sleep(0.5)
        await write(stream, buffer, timeout)

    monkeypatch.setattr(AnyIOStream, "write", slow_at_first)
    return started


def test_a_call_given_up_while_the_connection_is_set_up_takes_no_other_call_with_it(
    slow_set_up, stand_in, monkeypatch
):
    monkeypatch.setattr(_rules, "BETWEEN_TWO_ASKS", 0.3)
    with Tamago(API_KEY, address=stand_in.address) as tamago:
        assert slow_set_up.wait(5)
        assert tamago.usage().remaining == 999


def test_closing_while_the_connection_is_set_up_takes_no_call_under_way_with_it(
    slow_set_up, stand_in
):
    tamago = Tamago(API_KEY, address=stand_in.address)
    assert slow_set_up.wait(5)
    with ThreadPoolExecutor(1) as other:
        usage = other.submit(tamago.usage)
        time.sleep(0.1)
        tamago.close()
        assert usage.result().remaining == 999


def test_a_cookie_from_tamago_is_not_sent_back(stand_in, tamago):
    tamago.usage()
    tamago.usage()
    assert all("cookie" not in request.headers for request in stand_in.requests)


@pytest.mark.filterwarnings("ignore:.*fork.*:DeprecationWarning")
def test_a_forked_process_can_go_on_calling(stand_in, tamago):
    tamago.usage()
    child = os.fork()
    if not child:
        signal.alarm(20)
        try:
            os._exit(0 if tamago.usage().remaining == 999 else 1)
        finally:
            os._exit(2)
    _, ended = os.waitpid(child, 0)
    assert ended == 0
    assert tamago.usage().remaining == 999


def test_a_tamago_nobody_holds_ends_its_thread(stand_in):
    before = set(threading.enumerate())
    tamago = Tamago(API_KEY, address=stand_in.address)
    tamago.usage()
    (thread,) = {t for t in threading.enumerate() if t.name == "tamagoapi"} - before
    del tamago
    gc.collect()
    thread.join(5)
    assert not thread.is_alive()
