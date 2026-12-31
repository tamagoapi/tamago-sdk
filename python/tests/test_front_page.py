import functools
import json
import re
import runpy
import sys
import time
from pathlib import Path

import httpx
import pytest
from conftest import API_KEY

import tamagoapi

PYTHON = Path(__file__).parents[1]
EXAMPLES = PYTHON.parent / "examples/python"
PAGE = '<script type="application/made-up" src="/made-up/script.js"></script>'
FRONT_PAGE = (PYTHON / "README.md").read_text()


def test_the_example_gets_a_payload(stand_in, monkeypatch, capsys):
    monkeypatch.setenv("TAMAGO_API_KEY", API_KEY)
    here = functools.partial(tamagoapi.Tamago, address=stand_in.address)
    monkeypatch.setattr(tamagoapi, "Tamago", here)
    runpy.run_path(str(EXAMPLES / "payload.py"))
    assert capsys.readouterr().out == "payload for https://www.example.com/\n"


class Site:
    """Asks for as many payloads as it is told, and keeps what it was asked."""

    def __init__(self, asks_for):
        self.asks_for = asks_for
        self.requests = []

    def __call__(self, request):
        sent = request.content.decode()
        self.requests.append((request.method, str(request.url), sent))
        assert request.headers["user-agent"] == "the user agent you send to the site"
        payloads = [method for method, _, _ in self.requests].count("POST")
        done = "made-up-done" if payloads == self.asks_for else f"made-up-{payloads}"
        cookies = (f"made_up_abck={done}; Path=/", "made_up_bm_sz=made-up; Path=/")
        kept = [("set-cookie", cookie) for cookie in cookies]
        return httpx.Response(200, headers=kept, text=PAGE if request.url.path == "/" else "1;")


def run_an_example(name, stand_in, monkeypatch, site):
    monkeypatch.setenv("TAMAGO_API_KEY", API_KEY)
    here = functools.partial(tamagoapi.Tamago, address=stand_in.address)
    monkeypatch.setattr(tamagoapi, "Tamago", here)
    client = functools.partial(httpx.Client, transport=httpx.MockTransport(site))
    monkeypatch.setattr(httpx, "Client", client)
    runpy.run_path(str(EXAMPLES / name))


def walk_a_visit(stand_in, monkeypatch, site):
    run_an_example("walk_a_visit.py", stand_in, monkeypatch, site)


def test_the_second_example_walks_a_visit(stand_in, made_up_rules, monkeypatch, capsys):
    stand_in.serves_the_rules(made_up_rules)
    site = Site(asks_for=2)
    walk_a_visit(stand_in, monkeypatch, site)
    assert capsys.readouterr().out == "The visit is done after 2 payloads.\n"
    page = "https://www.example.com/"
    script = page + "made-up/script.js"
    sent = json.dumps({"made_up_member": f"payload for {page}"}, separators=(",", ":"))
    assert site.requests == [
        ("GET", page, ""),
        ("GET", script, ""),
        ("POST", script, sent),
        ("POST", script, sent),
    ]
    assert [request.body["abck"] for request in stand_in.calls()] == ["made-up-0", "made-up-1"]


def test_the_second_example_stops_at_its_own_limit(stand_in, made_up_rules, monkeypatch):
    stand_in.serves_the_rules(made_up_rules)
    site = Site(asks_for=100)
    with pytest.raises(SystemExit, match="more payloads"):
        walk_a_visit(stand_in, monkeypatch, site)
    assert len(site.requests) == 2 + 5
    assert len(stand_in.calls()) == 5


def test_a_visit_that_ends_with_its_last_allowed_payload_is_done(
    stand_in, made_up_rules, monkeypatch, capsys
):
    stand_in.serves_the_rules(made_up_rules)
    walk_a_visit(stand_in, monkeypatch, Site(asks_for=5))
    assert capsys.readouterr().out == "The visit is done after 5 payloads.\n"
    assert len(stand_in.calls()) == 5


def test_the_utmvc_example_walks_a_visit(stand_in, made_up_utmvc_rules, monkeypatch, capsys):
    stand_in.serves_the_rules(made_up_utmvc_rules)
    asked = []

    def site(request):
        asked.append((request.method, request.url, request.headers.get("cookie")))
        if request.url.path == "/made-up-page":
            kept = [("set-cookie", f"made_up_session_{each}=value-{each}; Path=/") for each in "21"]
            page = '<script type="application/made-up" src="/made-up?made=one"></script>'
            return httpx.Response(200, headers=kept, text=page)
        return httpx.Response(200, text="var madeUpUtmvcScript = 1;")

    page = "https://www.example.com/made-up-page"
    monkeypatch.setattr(sys, "argv", ["walk_a_utmvc_visit.py", page])
    run_an_example("walk_a_utmvc_visit.py", stand_in, monkeypatch, site)
    assert capsys.readouterr().out.startswith("The cookie is set")
    (request,) = stand_in.calls()
    assert request.body["script"] == "var madeUpUtmvcScript = 1;"
    assert request.body["session_ids"] == ["value-2", "value-1"]
    before = "made_up_session_2=value-2; made_up_session_1=value-1"
    assert asked[:2] == [
        ("GET", page, None),
        ("GET", "https://www.example.com/made-up?made=one", before),
    ]
    ((method, address, cookies),) = asked[2:]
    assert (method, address.path) == ("GET", "/made-up/resource")
    assert cookies == before + "; made_up_payload=made-up utmvc payload"


def test_the_reese84_example_preloads_walks_a_visit_and_renews_the_cookie(
    stand_in, made_up_reese84_rules, monkeypatch, capsys
):
    stand_in.serves_the_rules(made_up_reese84_rules)
    asked = []

    def site(request):
        asked.append((request.method, str(request.url), request.headers.get("cookie")))
        if request.method == "POST":
            assert request.content == b"made-up reese84 payload"
            assert "content-type" not in request.headers
            held = {
                "made_up_value": f"token-{len(asked)}",
                "made_up_domain": "example.com",
                "made_up_seconds": 60,
            }
            return httpx.Response(200, json=held)
        if request.url.path == "/made-up-page":
            page = "<script>madeUpAddress = '/made-up/one?made=up'</script>"
            return httpx.Response(200, text=page)
        return httpx.Response(200, text="var madeUpReese84Script = 1;")

    slept = []
    monkeypatch.setattr(time, "sleep", slept.append)
    page = "https://www.example.com/made-up-page"
    monkeypatch.setattr(sys, "argv", ["walk_a_reese84_visit.py", page])
    run_an_example("walk_a_reese84_visit.py", stand_in, monkeypatch, site)
    assert capsys.readouterr().out == (
        "The cookie is set. It is renewed in 60 seconds.\nThe cookie is renewed.\n"
    )
    assert slept == [60]
    paths = [request.path for request in stand_in.calls()]
    assert paths == ["/v1/preload", "/v1/reese84", "/v1/reese84"]
    script = "https://www.example.com/made-up/one"
    visit = [
        ("GET", page),
        ("GET", script + "?made=up"),
        ("POST", script + "?made=www.example.com"),
    ]
    assert [(method, url) for method, url, _ in asked] == visit * 2
    assert [cookie for _, _, cookie in asked] == [None] * 3 + ["made_up_cookie=token-3"] * 3


@pytest.mark.parametrize(
    "example",
    ["payload.py", "walk_a_visit.py", "walk_a_utmvc_visit.py", "walk_a_reese84_visit.py"],
)
def test_the_front_page_shows_the_example(example):
    assert f"```python\n{(EXAMPLES / example).read_text()}```\n" in FRONT_PAGE


def test_the_front_page_names_the_versions_tested():
    named = re.search(r"^Tested on Python (.*)\.$", FRONT_PAGE, re.MULTILINE)[1]
    tested = re.findall(r'"Programming Language :: Python :: (.*)"', project())
    assert re.findall(r"[\d.]+", named) == tested


def project():
    return (PYTHON / "pyproject.toml").read_text()
