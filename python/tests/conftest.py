import asyncio
import contextlib
import copy
import json
import ssl
import threading
import time
from dataclasses import dataclass, field
from pathlib import Path

import hypercorn.asyncio
import pytest
import trustme
import zstandard
from hypercorn.config import Config

from tamagoapi import Tamago

API_KEY = "made-up-API-key"
RULES = "/v1/page-parsing-rules"


@dataclass
class Request:
    path: str
    protocol: str
    connection: tuple
    headers: dict
    body: dict | None


@dataclass
class StandIn:
    address: str = ""
    requests: list[Request] = field(default_factory=list)
    slow: set[str] = field(default_factory=set)
    waits: dict[str, float] = field(default_factory=dict)
    answers: dict[str, tuple[int, bytes]] = field(default_factory=dict)
    retry_after: str = "60"

    def calls(self):
        return [request for request in self.requests if "rules" not in request.path]

    def serves_the_rules(self, rules):
        self.answers[RULES] = (200, json.dumps(rules).encode())

    def asked_for_the_rules(self):
        return len([request for request in self.requests if request.path == RULES])

    async def __call__(self, scope, receive, send):
        if scope["type"] != "http":
            return
        body = b""
        while (part := await receive())["type"] == "http.request":
            body += part.get("body", b"")
            if not part.get("more_body"):
                break
        headers = {name.decode(): value.decode() for name, value in scope["headers"]}
        fields = json.loads(zstandard.decompress(body)) if body else None
        self.requests.append(
            Request(scope["path"], scope["http_version"], scope["client"], headers, fields)
        )
        if {scope["path"], (fields or {}).get("page_url")} & self.slow:
            await asyncio.sleep(30)
        await asyncio.sleep(self.waits.get(scope["path"], 0))
        status, answer = self.answers.get(scope["path"]) or self.answer(scope["path"], fields)
        kept = [
            (b"content-type", b"application/json"),
            (b"set-cookie", b"made-up=1; Path=/"),
            (b"retry-after", self.retry_after.encode()),
            (b"location", b"/v1/usage"),
        ]
        await send({"type": "http.response.start", "status": status, "headers": kept})
        await send({"type": "http.response.body", "body": answer})

    def answer(self, path, fields):
        if path == "/v1/usage":
            return 200, b'{"remaining": 999, "used": {"akamai": 1, "incapsula": 0}}'
        if path == "/v1/sensor":
            page = fields["page_url"]
            return 200, json.dumps({"payload": f"payload for {page}", "context": page}).encode()
        if path == "/v1/utmvc":
            return 200, b'{"payload": "made-up utmvc payload"}'
        if path == "/v1/reese84":
            return 200, b'{"payload": "made-up reese84 payload"}'
        if path == "/v1/preload":
            return 200, b'{"ready": true}'
        return 200, b'{"form": 1, "protections": {}}'


@pytest.fixture(params=["h2", "http/1.1"])
def stand_in(request, tmp_path, monkeypatch):
    authority = trustme.CA()
    authority.cert_pem.write_to_path(tmp_path / "trusted")
    monkeypatch.setenv("SSL_CERT_FILE", str(tmp_path / "trusted"))
    monkeypatch.setenv("NO_PROXY", "127.0.0.1")
    monkeypatch.setattr(asyncio.constants, "SSL_SHUTDOWN_TIMEOUT", 0.1)
    certificate = authority.issue_cert("127.0.0.1")
    certificate.private_key_pem.write_to_path(tmp_path / "key")
    certificate.cert_chain_pems[0].write_to_path(tmp_path / "certificate")
    config = Config()
    config.certfile = str(tmp_path / "certificate")
    config.keyfile = str(tmp_path / "key")
    config.alpn_protocols = [request.param]
    config.graceful_timeout = 0
    config.errorlog = None
    config.bind = ["127.0.0.1:0"]
    sockets = config.create_sockets()
    config.create_sockets = lambda: sockets
    listener = sockets.secure_sockets[0]
    listener.listen()
    port = listener.getsockname()[1]
    served = StandIn(address=f"https://127.0.0.1:{port}")

    loop = asyncio.new_event_loop()
    stop = asyncio.Event()

    async def serve():
        with contextlib.suppress(ssl.SSLError):
            await hypercorn.asyncio.serve(served, config, shutdown_trigger=stop.wait)

    thread = threading.Thread(target=loop.run_until_complete, args=(serve(),))
    thread.start()
    yield served
    loop.call_soon_threadsafe(stop.set)
    thread.join()
    loop.close()


@pytest.fixture
def tamago(stand_in):
    with Tamago(API_KEY, address=stand_in.address, time_limit=10) as tamago:
        yield tamago


def made_up_rules_of(protection):
    cases = Path(__file__).parents[2] / "cases" / protection
    return json.loads((cases / "rules/made-up.json").read_text())


@pytest.fixture
def made_up_rules():
    return made_up_rules_of("sensor")


@pytest.fixture
def made_up_utmvc_rules():
    return made_up_rules_of("utmvc")


@pytest.fixture
def made_up_reese84_rules():
    return made_up_rules_of("reese84")


@pytest.fixture
def served(stand_in, made_up_rules):
    stand_in.serves_the_rules(made_up_rules)
    return stand_in


@pytest.fixture
def names():
    return (Path(__file__).parents[2] / "NAMES.md").read_text()


def changed(rules, *place, to):
    rules = copy.deepcopy(rules)
    *before, last = place
    inner = rules
    for name in before:
        inner = inner[name]
    inner[last] = to
    return rules


def wait_until(holds):
    end = time.monotonic() + 30
    while not holds():
        assert time.monotonic() < end
        time.sleep(0.01)
