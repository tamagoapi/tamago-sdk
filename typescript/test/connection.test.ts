import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { once } from "node:events";
import { join } from "node:path";
import { test } from "node:test";
import { setTimeout as wait } from "node:timers/promises";
import { promisify } from "node:util";
import { NoAnswer, Tamago } from "tamagoapi";
import {
  type Asked,
  aPayload,
  certificateFile,
  made,
  refusal,
  startStandIn,
  until,
} from "./stand-in.ts";

const theAnswerToItsOwnCaller = async ({ fields, version }: Asked) => {
  await wait(Math.random() * 30);
  return { status: 200, body: { payload: `for ${fields.abck}`, context: version } };
};

for (const [offersHttp2, version] of [
  [true, "2.0"],
  [false, "1.1"],
] as const) {
  test(`many callers at the same moment each get their own answer over HTTP/${version}`, async (t) => {
    const { address, connections } = await startStandIn(t, theAnswerToItsOwnCaller, offersHttp2);
    const tamago = new Tamago("made-up API key", { address });
    const callers = Array.from({ length: 150 }, (_, number) => `caller-${number}`);
    const answers = await Promise.all(callers.map((abck) => tamago.sensor({ ...made, abck })));
    assert.deepEqual(
      answers,
      callers.map((abck) => ({ payload: `for ${abck}`, context: version })),
    );
    if (version === "2.0") assert.equal(connections.length, 1);
  });
}

test("the connection opens when Tamago is made, by asking once for the rules", async (t) => {
  const { address, connections, rulesAsked } = await startStandIn(t);
  const tamago = new Tamago("made-up API key", { address });
  await until(() => rulesAsked.length === 1);
  await tamago.sensor(made);
  await tamago.sensor(made);
  assert.deepEqual(rulesAsked, ["/v1/page-parsing-rules?form=1"]);
  assert.equal(connections.length, 1);
});

test("a call works after the first connection could not be opened", async (t) => {
  const { address, server, port } = await startStandIn(t);
  server.close();
  await once(server, "close");
  const tamago = new Tamago("made-up API key", { address });
  await wait(200);
  server.listen(port, "127.0.0.1");
  await once(server, "listening");
  assert.equal((await tamago.sensor(made)).payload, "made-up payload");
});

test("a call works after Tamago closed the connection before the first call", async (t) => {
  const { address, connections, rulesAsked } = await startStandIn(t);
  const tamago = new Tamago("made-up API key", { address });
  await until(() => rulesAsked.length === 1);
  await wait(200);
  connections[0]?.destroy();
  await wait(200);
  assert.equal((await tamago.sensor(made)).payload, "made-up payload");
});

test("a redirect is not followed, here or to another address", async (t) => {
  const elsewhere = await startStandIn(t);
  for (const location of ["/v1/elsewhere", `${elsewhere.address}/v1/sensor`]) {
    const asked: string[] = [];
    const { address } = await startStandIn(t, ({ path }) => {
      asked.push(path);
      return { status: 307, body: "", headers: { location } };
    });
    await assert.rejects(new Tamago("made-up API key", { address }).sensor(made), NoAnswer);
    assert.deepEqual(asked, ["/v1/sensor"]);
  }
  assert.equal(elsewhere.connections.length, 0);
});

test("a busy Tamago that names 0 seconds is asked again after 1 second", async (t) => {
  const askedAt: number[] = [];
  const { address } = await startStandIn(t, () => {
    askedAt.push(performance.now());
    return askedAt.length > 1
      ? aPayload
      : { ...refusal(503, "busy"), headers: { "retry-after": "0" } };
  });
  await new Tamago("made-up API key", { address }).sensor(made);
  const [first = 0, second = 0] = askedAt;
  assert.equal(askedAt.length, 2);
  assert.ok(second - first > 900, `it waited ${second - first} ms`);
});

test("a call ends at the time limit when no answer comes", async (t) => {
  const { address } = await startStandIn(t, () => undefined);
  const tamago = new Tamago("made-up API key", { address, timeLimit: 0.5 });
  const started = performance.now();
  await assert.rejects(tamago.sensor(made), NoAnswer);
  const took = performance.now() - started;
  assert.ok(took > 400 && took < 10_000, `it took ${took} ms`);
});

const program = (address: string, ...more: string[]) => [
  join(import.meta.dirname, "makes-tamago.ts"),
  address,
  ...more,
];
const environment = { ...process.env, NODE_EXTRA_CA_CERTS: certificateFile };

const run = async (address: string, ...more: string[]) => {
  const { stdout } = await promisify(execFile)(process.execPath, program(address, ...more), {
    env: environment,
    timeout: 30_000,
  });
  return stdout;
};

const runUntilTheRulesAreAsked = async (address: string, asked: () => boolean) => {
  const child = spawn(process.execPath, program(address, "waits"), {
    env: environment,
    stdio: ["pipe", "pipe", "inherit"],
  });
  let stdout = "";
  child.stdout.setEncoding("utf8");
  child.stdout.on("data", (chunk: string) => {
    stdout += chunk;
  });
  const timeout = setTimeout(() => child.kill("SIGKILL"), 30_000);
  try {
    await until(asked);
    child.stdin.end();
    const [code, signal] = await once(child, "close");
    return { stdout, code, signal };
  } finally {
    clearTimeout(timeout);
    if (child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
  }
};

test("Tamago lets the program end, before a call and after one", async (t) => {
  const { address } = await startStandIn(t, () => ({
    status: 200,
    body: { remaining: 999, usage_limit: null, used: { akamai: 1, incapsula: 0 } },
  }));
  assert.deepEqual(await Promise.all([run(address), run(address, "usage")]), ["", "999\n"]);
});

for (const offersHttp2 of [true, false]) {
  const over = offersHttp2 ? "HTTP/2" : "HTTP/1.1";

  test(`rules that never come hold no program open over ${over}`, async (t) => {
    const { address, rules, rulesAsked } = await startStandIn(t, undefined, offersHttp2);
    rules.answer = undefined;
    const started = performance.now();
    const { stdout, code, signal } = await runUntilTheRulesAreAsked(
      address,
      () => rulesAsked.length === 1,
    );
    const took = performance.now() - started;
    assert.equal(stdout, "");
    assert.equal(code, 0);
    assert.equal(signal, null);
    assert.equal(rulesAsked.length, 1);
    assert.ok(took < 15_000, `it took ${took} ms`);
  });

  test(`a program stays open until its call ends over ${over}`, async (t) => {
    const { address, rules } = await startStandIn(t, () => undefined, offersHttp2);
    rules.answer = undefined;
    const ends = ["usage", "visit"].map((call) => run(address, call, "0.5"));
    assert.deepEqual(await Promise.all(ends), ["NoAnswer\n", "NoAnswer\n"]);
  });
}
