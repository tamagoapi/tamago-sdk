import base64
import email
import email.policy
import hashlib
import json
import re
import socket
import ssl
import subprocess
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
RELEASES = "/github/repos/tamagoapi/tamago-sdk/releases"
API_KEY = "made-up API key"


class StandIn(ThreadingHTTPServer):
    def __init__(self, answers):
        super().__init__(("127.0.0.1", 0), answers)
        self.port = self.server_address[1]
        self.address = f"http://127.0.0.1:{self.port}"
        threading.Thread(target=self.serve_forever, daemon=True).start()

    def stop(self):
        self.shutdown()
        self.server_close()


class Registries(StandIn):
    def __init__(self, repository):
        super().__init__(RegistryAnswers)
        self.repository = repository
        self.published = []
        self.crates, self.npm, self.releases, self.files = {}, {}, {}, {}
        self.takes_only = None


class RegistryAnswers(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def answers(self, status, body=b"", **headers):
        content = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(status)
        for name, value in {"cache-control": "no-store", "content-length": str(len(content)), **headers}.items():
            self.send_header(name, value)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(content)

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        registries, path = self.server, self.path
        if registries.takes_only == 0:
            self.answers(500)
        elif path == "/crates/config.json":
            self.answers(200, {"dl": registries.address + "/crates/files", "api": registries.address + "/crates"})
        elif path == "/crates/ta/ma/tamagoapi" and registries.crates:
            self.answers(200, "\n".join(json.dumps(line) for line, _ in registries.crates.values()).encode())
        elif found := re.fullmatch("/crates/files/tamagoapi/(.*)/download", path):
            self.answers(200, registries.crates[found[1]][1])
        elif path == "/npm/tamagoapi" and registries.npm:
            versions = {version: about for version, (about, _) in registries.npm.items()}
            self.answers(200, {"name": "tamagoapi", "dist-tags": {"latest": list(versions)[-1]}, "versions": versions})
        elif found := re.fullmatch(r"/npm/tamagoapi/-/tamagoapi-(.*)\.tgz", path):
            self.answers(200, registries.npm[found[1]][1])
        elif (found := re.fullmatch("/npm/tamagoapi/([0-9.]+)", path)) and found[1] in registries.npm:
            self.answers(200, registries.npm[found[1]][0])
        elif path.startswith("/npm/") and not path.startswith("/npm/tamagoapi"):
            self.answers(302, location="https://registry.npmjs.org" + path.removeprefix("/npm"))
        elif path == "/pypi/simple/tamagoapi/" and registries.files:
            links = (f'<a href="/pypi/files/{name}#sha256={hashlib.sha256(file).hexdigest()}">{name}</a>'
                     for name, file in registries.files.items())
            self.answers(200, "\n".join(links).encode(), **{"content-type": "text/html"})
        elif path.startswith("/pypi/files/"):
            self.answers(200, registries.files[path.removeprefix("/pypi/files/")])
        elif (found := re.fullmatch(RELEASES + "/tags/(.*)", path)) and found[1] in registries.releases:
            self.answers(200, registries.releases[found[1]])
        else:
            self.answers(404, {"error": "not found"})

    def do_PUT(self):
        self.takes()

    def do_POST(self):
        self.takes()

    def takes(self):
        registries = self.server
        body = self.body()
        if not self.headers["authorization"]:
            return self.answers(401)
        if registries.takes_only == 0:
            return self.answers(500)
        take = {"/crates/api/v1/crates/new": self.takes_a_crate, "/npm/tamagoapi": self.takes_an_npm_package,
                "/pypi/legacy/": self.takes_a_python_file, RELEASES: self.takes_a_release}[self.path]
        what = take(body)
        if what is None:
            return self.answers(409, {"error": "already published"})
        registries.published.append(what)
        if registries.takes_only:
            registries.takes_only -= 1
            return self.answers(500)
        self.answers(201 if self.path == RELEASES else 200, {})

    def body(self):
        if self.headers["transfer-encoding"] != "chunked":
            return self.rfile.read(int(self.headers["content-length"]))
        body = b""
        while size := int(self.rfile.readline(), 16):
            body += self.rfile.read(size)
            self.rfile.readline()
        self.rfile.readline()
        return body

    def takes_a_crate(self, body):
        end = 4 + int.from_bytes(body[:4], "little")
        about, crate = json.loads(body[4:end]), body[end + 4:]
        if about["vers"] in self.server.crates:
            return None
        needs = [{"name": need.get("explicit_name_in_toml") or need["name"], "package": need["name"],
                  "req": need["version_req"]}
                 | {name: need[name] for name in ("features", "optional", "default_features", "target", "kind", "registry")}
                 for need in about["deps"]]
        line = {"name": about["name"], "vers": about["vers"], "deps": needs, "features": about["features"],
                "cksum": hashlib.sha256(crate).hexdigest(), "yanked": False, "authors": about["authors"]}
        self.server.crates[about["vers"]] = line, crate
        return f"crate {about['vers']}"

    def takes_an_npm_package(self, body):
        about = json.loads(body)
        (version, package), = about["versions"].items()
        (attachment,) = about["_attachments"].values()
        if version in self.server.npm:
            return None
        package["dist"]["tarball"] = f"{self.server.address}/npm/tamagoapi/-/tamagoapi-{version}.tgz"
        self.server.npm[version] = package, base64.b64decode(attachment["data"])
        return f"npm {version}"

    def takes_a_python_file(self, body):
        head = f"content-type: {self.headers['content-type']}\r\n\r\n".encode()
        form = email.message_from_bytes(head + body, policy=email.policy.HTTP)
        (file,) = (part for part in form.iter_parts() if part.get_filename())
        name = file.get_filename()
        if name in self.server.files:
            return None
        self.server.files[name] = file.get_payload(decode=True)
        return name

    def takes_a_release(self, body):
        about = json.loads(body)
        mark = about["tag_name"]
        if mark in self.server.releases:
            return None
        git = ["git", "-C", self.server.repository]
        if subprocess.run([*git, "tag", mark, about["target_commitish"]], capture_output=True).returncode:
            return None
        self.server.releases[mark] = about
        return f"release {mark}"


class Tamago(StandIn):
    def __init__(self, folder):
        self.trusted = folder / "trusted"
        authority, key, certificate = (folder / name for name in ("authority", "key", "certificate"))
        makes = ["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes",
                 "-days", "2"]
        for more in (["-subj", "/CN=authority", "-addext", "keyUsage=critical,keyCertSign", "-keyout", authority, "-out", self.trusted],
                     ["-subj", "/CN=stand-in", "-addext", "subjectAltName=DNS:api.tamagoapi.com",
                      "-addext", "basicConstraints=critical,CA:FALSE", "-CA", self.trusted, "-CAkey", authority,
                      "-keyout", key, "-out", certificate]):
            subprocess.run(makes + more, check=True, capture_output=True)
        self.tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        self.tls.load_cert_chain(certificate, key)
        super().__init__(TamagoAnswers)

    def finish_request(self, request, client_address):
        if request.recv(1, socket.MSG_PEEK) == b"C":
            asked = b""
            while not asked.endswith(b"\r\n\r\n"):
                asked += request.recv(1)
            if not asked.startswith(b"CONNECT api.tamagoapi.com:443 "):
                return request.sendall(b"HTTP/1.1 403 Forbidden\r\n\r\n")
            request.sendall(b"HTTP/1.1 200 OK\r\n\r\n")
        with self.tls.wrap_socket(request, server_side=True) as opened:
            super().finish_request(opened, client_address)

    def handle_error(self, *_):
        pass


class TamagoAnswers(RegistryAnswers):
    def do_GET(self):
        self.answer({"/v1/page-parsing-rules": (ROOT / "cases/sensor/rules/made-up.json").read_bytes()})

    def do_POST(self):
        self.body()
        self.answer({"/v1/sensor": {"payload": "made-up payload", "context": "made-up context"}})

    def answer(self, known):
        path = self.path.partition("?")[0]
        if self.headers["x-api-key"] != API_KEY or path not in known:
            return self.answers(404, {"error": {"code": "not_found", "message": "A made-up sentence."}})
        self.answers(200, known[path], **{"content-type": "application/json"})
