import functools
import json
import re
import runpy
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


def walk_a_visit(stand_in, monkeypatch, site):
    monkeypatch.setenv("TAMAGO_API_KEY", API_KEY)
    here = functools.partial(tamagoapi.Tamago, address=stand_in.address)
    monkeypatch.setattr(tamagoapi, "Tamago", here)
    client = functools.partial(httpx.Client, transport=httpx.MockTransport(site))
    monkeypatch.setattr(httpx, "Client", client)
    runpy.run_path(str(EXAMPLES / "walk_a_visit.py"))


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


@pytest.mark.parametrize("example", ["payload.py", "walk_a_visit.py"])
def test_the_front_page_shows_the_example(example):
    assert f"```python\n{(EXAMPLES / example).read_text()}```\n" in FRONT_PAGE


def test_the_front_page_names_the_versions_tested():
    named = re.search(r"^Tested on Python (.*)\.$", FRONT_PAGE, re.MULTILINE)[1]
    tested = re.findall(r'"Programming Language :: Python :: (.*)"', project())
    assert re.findall(r"[\d.]+", named) == tested


def project():
    return (PYTHON / "pyproject.toml").read_text()
