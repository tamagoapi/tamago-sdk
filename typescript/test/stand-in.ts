import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import type { IncomingMessage, ServerResponse } from "node:http";
import { createSecureServer, type Http2ServerRequest, type Http2ServerResponse } from "node:http2";
import { createServer } from "node:https";
import type { AddressInfo, Socket } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { text } from "node:stream/consumers";
import type { TestContext } from "node:test";
import { setTimeout as wait } from "node:timers/promises";
import tls from "node:tls";
import { inspect } from "node:util";
import { createZstdDecompress } from "node:zlib";

export const made = {
  pageUrl: "https://www.example.com/",
  userAgent: "made-up user agent",
  abck: "made-up-abck",
  bmSz: "made-up-bm-sz",
  ip: "203.0.113.7",
  scriptUrl: "https://www.example.com/made-up/script.js",
  script: "var madeUpSensorScript = 1;",
};

export interface Asked {
  path: string;
  version: string;
  fields: Record<string, unknown>;
}

export interface Answer {
  status: number;
  body: unknown;
  headers?: Record<string, string>;
}

type Answers = (asked: Asked) => Answer | undefined | Promise<Answer | undefined>;

export const aPayload = { status: 200, body: { payload: "made-up payload", context: "context" } };

const cases = join(import.meta.dirname, "../../cases");

export const rulesOf = (protection: string) =>
  JSON.parse(readFileSync(join(cases, protection, "rules/made-up.json"), "utf8"));

export const theRules = rulesOf("sensor");

export const changedRules = (rules: typeof theRules, place: string, to: unknown) => {
  const changed = structuredClone(rules);
  const names = place.split("/");
  const last = names.pop() ?? "";
  names.reduce((inner, name) => inner[name], changed)[last] = to;
  return changed;
};

export const printed = (value: object) =>
  [
    String(value),
    JSON.stringify(value),
    inspect(value, { depth: Infinity, showHidden: true, getters: true }),
    value instanceof Error ? value.stack : "",
  ].join("\n");

export const refusal = (status: number, code: string): Answer => ({
  status,
  body: { error: { code, message: "A made-up sentence." } },
});

const folder = mkdtempSync(join(tmpdir(), "tamago-stand-in-"));
process.once("exit", () => rmSync(folder, { recursive: true }));
export const certificateFile = join(folder, "certificate");
const keyFile = join(folder, "key");
const asksForACertificate =
  "req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=stand-in";
execFileSync(
  "openssl",
  [
    ...asksForACertificate.split(" "),
    ...["-addext", "subjectAltName=IP:127.0.0.1,DNS:api.tamagoapi.com,DNS:www.example.com"],
    ...["-keyout", keyFile, "-out", certificateFile],
  ],
  { stdio: "pipe" },
);
const cert = readFileSync(certificateFile, "utf8");
export const certificate = { key: readFileSync(keyFile), cert };
tls.setDefaultCACertificates([...tls.getCACertificates(), cert]);

async function read(request: Http2ServerRequest | IncomingMessage): Promise<Asked> {
  const body = await text(
    request.method === "GET" ? request : request.pipe(createZstdDecompress()),
  );
  return {
    path: request.url ?? "",
    version: request.httpVersion,
    fields: body === "" ? {} : JSON.parse(body),
  };
}

export const until = async (holds: () => boolean) => {
  for (let tries = 0; !holds() && tries < 1000; tries++) await wait(20);
  assert.ok(holds(), "it did not happen in time");
};

export async function startStandIn(
  test: TestContext,
  answers: Answers = () => aPayload,
  offersHttp2 = true,
) {
  const connections: Socket[] = [];
  const rulesAsked: string[] = [];
  const rules: { answer: Answer | undefined } = { answer: { status: 200, body: theRules } };
  const answerIt = async (
    request: Http2ServerRequest | IncomingMessage,
    response: Http2ServerResponse | ServerResponse,
  ) => {
    const asked = await read(request);
    const asksForTheRules = asked.path.startsWith("/v1/page-parsing-rules");
    if (asksForTheRules) rulesAsked.push(asked.path);
    const answer = asksForTheRules ? rules.answer : await answers(asked);
    if (!answer) return;
    response.statusCode = answer.status;
    const headers = { "content-type": "application/json", ...answer.headers };
    for (const [name, value] of Object.entries(headers)) response.setHeader(name, value);
    response.end(typeof answer.body === "string" ? answer.body : JSON.stringify(answer.body));
  };
  const server = offersHttp2
    ? createSecureServer(certificate, answerIt)
    : createServer(certificate, answerIt);
  server.on("secureConnection", (socket) => connections.push(socket));
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  test.after(() => {
    for (const socket of connections) socket.destroy();
    server.close();
  });
  const { port } = server.address() as AddressInfo;
  return { address: `https://127.0.0.1:${port}`, port, server, connections, rulesAsked, rules };
}
