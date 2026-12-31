import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer, type Socket } from "node:net";
import { type TestContext, test } from "node:test";
import { setTimeout as wait } from "node:timers/promises";
import {
  ApiKeyRefused,
  NoAnswer,
  NotFoundOnPage,
  Tamago,
  UpdateTheSdk,
  type Visit,
  type VisitFields,
} from "tamagoapi";
import { betweenTwoAsks } from "../dist/rules.js";
import { type Asked, refusal, startStandIn, theRules, until } from "./stand-in.ts";

const script = (src: string, type = "application/made-up") =>
  `<script type="${type}" src="${src}"></script>`;
const SCRIPT = script("/made-up/script.js");
const PAGE_URL = "https://www.example.com/";
const COOKIES = { made_up_abck: "made-up-abck", made_up_bm_sz: "made-up-bm-sz" };
const fields: VisitFields = {
  protection: "sensor",
  pageUrl: PAGE_URL,
  page: SCRIPT,
  userAgent: "made-up browser",
  ip: "203.0.113.7",
};

const start = (tamago: Tamago, more: Partial<VisitFields> = {}) =>
  tamago.startVisit({ ...fields, ...more });

const memberSent = async (visit: Visit) => {
  const step = await visit.scriptFetched("1;", COOKIES);
  assert.equal(step.kind, "send_payload");
  return Object.keys(JSON.parse(step.body))[0];
};

const changed = (place: string, to: unknown) => {
  const rules = structuredClone(theRules);
  const names = place.split("/");
  const last = names.pop() ?? "";
  names.reduce((inner, name) => inner[name], rules)[last] = to;
  return { status: 200, body: rules };
};

const often = (t: TestContext) => {
  const usual = betweenTwoAsks.seconds;
  betweenTwoAsks.seconds = 0.1;
  t.after(() => {
    betweenTwoAsks.seconds = usual;
  });
};

async function begin(t: TestContext, rules?: { status: number; body: unknown }) {
  const calls: Asked[] = [];
  const standIn = await startStandIn(t, (asked) => {
    calls.push(asked);
    if (asked.path !== "/v1/usage") {
      return { status: 200, body: { payload: "made-up payload", context: "made-up context" } };
    }
    return { status: 200, body: { remaining: 999, used: { akamai: 1, incapsula: 0 } } };
  });
  if (rules) standIn.rules.answer = rules;
  const tamago = new Tamago("made-up API key", { address: standIn.address });
  t.after(() => tamago.close());
  return { ...standIn, tamago, calls };
}

test("a visit keeps the rules it started with, and the next one uses the new rules", async (t) => {
  often(t);
  const { tamago, rules, rulesAsked } = await begin(t);
  const before = await start(tamago);
  rules.answer = changed("protections/sensor/payload_post/body/json_member", "changed_member");
  const asked = rulesAsked.length;
  await until(() => rulesAsked.length >= asked + 3);
  const after = await start(tamago);
  assert.equal(await memberSent(before.visit), "made_up_member");
  assert.equal(await memberSent(after.visit), "changed_member");
});

test("the rules are asked for once in five minutes", async (t) => {
  assert.equal(betweenTwoAsks.seconds, 5 * 60);
  const { tamago, rulesAsked } = await begin(t);
  for (let time = 0; time < 3; time++) {
    await start(tamago);
    await tamago.pageParsingRules();
  }
  assert.equal(rulesAsked.length, 1);
});

for (const answers of [true, false]) {
  test(`closing ends the asking and the connection, ${answers ? "between two asks" : "in the middle of one"}`, async (t) => {
    often(t);
    const { tamago, rules, rulesAsked, connections } = await begin(t);
    const { visit } = await start(tamago);
    if (!answers) rules.answer = undefined;
    const before = rulesAsked.length;
    await until(() => rulesAsked.length > before);
    const started = performance.now();
    await tamago.close();
    assert.ok(performance.now() - started < 5000);
    await until(() => connections.every((connection) => connection.destroyed));
    const asked = rulesAsked.length;
    await wait(500);
    assert.equal(rulesAsked.length, asked);
    await tamago.close();
    for (const call of [
      () => tamago.usage(),
      () => start(tamago),
      () => tamago.pageParsingRules(),
      () => visit.scriptFetched("1;", COOKIES),
    ]) {
      await assert.rejects(call, /closed/);
    }
  });
}

test("closing ends a connection that is still being opened", async (t) => {
  const opened: Socket[] = [];
  const silent = createServer((socket) => opened.push(socket.on("error", () => {}).resume()));
  silent.listen(0, "127.0.0.1");
  await once(silent, "listening");
  t.after(() => silent.close());
  const { port } = silent.address() as { port: number };
  const tamago = new Tamago("made-up API key", { address: `https://127.0.0.1:${port}` });
  await until(() => opened.length === 1);
  const started = performance.now();
  await tamago.close();
  await until(() => opened.every((socket) => socket.destroyed));
  assert.ok(performance.now() - started < 5000);
});

test("a request under way when Tamago closes still gets its answer", async (t) => {
  let asked = false;
  const { address } = await startStandIn(t, async () => {
    asked = true;
    await wait(500);
    return { status: 200, body: { remaining: 999, used: { akamai: 1, incapsula: 0 } } };
  });
  const tamago = new Tamago("made-up API key", { address });
  const usage = tamago.usage();
  await until(() => asked);
  await tamago.close();
  assert.equal((await usage).remaining, 999);
});

test("startVisit asks when there are no rules yet, and hands that failure on", async (t) => {
  const { tamago, rules, rulesAsked } = await begin(t, refusal(401, "api_key_refused"));
  await assert.rejects(start(tamago), ApiKeyRefused);
  assert.equal(rulesAsked.length, 2);
  rules.answer = { status: 200, body: theRules };
  await start(tamago);
  await start(tamago);
  assert.equal(rulesAsked.length, 3);
});

test("rules that never come are no answer, and hold no other call", async (t) => {
  const { address, rules } = await startStandIn(t);
  rules.answer = undefined;
  const tamago = new Tamago("made-up API key", { address, timeLimit: 1 });
  t.after(() => tamago.close());
  const started = performance.now();
  await tamago.preload({ protection: "sensor", pageUrl: PAGE_URL, script: "1;" });
  assert.ok(performance.now() - started < 900);
  await assert.rejects(start(tamago), NoAnswer);
  assert.ok(performance.now() - started < 5000);
});

test("no call waits for newer rules", async (t) => {
  often(t);
  const { tamago, rules, rulesAsked } = await begin(t);
  await start(tamago);
  betweenTwoAsks.seconds = 5 * 60;
  rules.answer = undefined;
  const asked = rulesAsked.length;
  await until(() => rulesAsked.length > asked);
  const started = performance.now();
  const { visit } = await start(tamago);
  assert.equal(await memberSent(visit), "made_up_member");
  assert.ok(performance.now() - started < 2000);
});

for (const body of [{ status: "ok" }, { form: null }, ["form"], '"form"']) {
  test(`an answer that holds no rules does not replace them: ${JSON.stringify(body)}`, async (t) => {
    often(t);
    const { tamago, rules, rulesAsked } = await begin(t);
    await start(tamago);
    rules.answer = { status: 200, body };
    const asked = rulesAsked.length;
    await until(() => rulesAsked.length >= asked + 3);
    assert.deepEqual(await tamago.pageParsingRules(), theRules);
  });
}

test("changing the rules handed over changes no visit", async (t) => {
  const { tamago } = await begin(t);
  const handed = (await tamago.pageParsingRules()) as { protections: { sensor?: unknown } };
  delete handed.protections.sensor;
  await start(tamago);
});

const INPUTS = "protections/sensor/page_inputs";
const unreadable: [string, unknown][] = [
  ["form", 2],
  ["protections", {}],
  ["protections", null],
  ["protections/sensor/script_url", { find: "script_src" }],
  ["protections/sensor/script_url/take", "first"],
  ["protections/sensor/script_url/src_matches", "("],
  ["protections/sensor/script_url/src_matches", "\\z"],
  ["protections/sensor/abck", { find: "cookie_contains", name: "a", text: "b" }],
  ["protections/sensor/made_up", [{ find: "made_up_kind" }]],
  [`${INPUTS}/character_code_units`, "utf-8"],
  [`${INPUTS}/omit_types`, [1]],
  [`${INPUTS}/type_values`, { color: null }],
  [`${INPUTS}/typed`, 1.5],
  [`${INPUTS}/typed`, "7"],
  [`${INPUTS}/typed`, true],
  [`${INPUTS}/later_additions`, [{ page_url: PAGE_URL }]],
  ["protections/sensor/payload_post/url/rule", "another_rule"],
  ["protections/sensor/visit_done", { find: "no_sign" }],
];

for (const [place, to] of unreadable) {
  test(`rules this version cannot read say to update it: ${place} ${JSON.stringify(to)}`, async (t) => {
    const { tamago } = await begin(t, changed(place, to));
    await assert.rejects(start(tamago), UpdateTheSdk);
    assert.equal((await tamago.usage()).remaining, 999);
  });
}

test("a protection the rules do not hold says to update the SDK", async (t) => {
  const { tamago } = await begin(t);
  for (const protection of ["made-up", "constructor"]) {
    await assert.rejects(start(tamago, { protection: protection as "sensor" }), UpdateTheSdk);
  }
});

const pages: [string, string][] = [
  [script("/made-up/first.js") + script("/made-up/last.js"), "last"],
  [`<div>${script("/made-up/first.js")}</div>${script("/made-up/last.js")}`, "last"],
  [SCRIPT + script("/made-up/other.js", "application/other"), "script"],
  [`${SCRIPT}<script>1;</script><script type='application/made-up'>1;</script>`, "script"],
  [`${SCRIPT}<!--${script("/made-up/comment.js")}-->`, "script"],
  [`${SCRIPT}<textarea>${script("/made-up/text.js")}</textarea>`, "script"],
  [`${SCRIPT}<script>'<script type=application/made-up src=/made-up/a.js>'`, "script"],
  ["<SCRIPT TYPE=application/made-up SRC=/made-up/capitals.js></SCRIPT>", "capitals"],
  ["<script type='application/made-up' src='/made&#45;up/a.js' src='/b.js'>", "a"],
];

test("the last script that fits the rule counts, as a browser reads the page", async (t) => {
  const { tamago } = await begin(t);
  for (const [page, found] of pages) {
    const { step } = await start(tamago, { page });
    assert.deepEqual(
      step,
      { kind: "fetch_script", url: `https://www.example.com/made-up/${found}.js` },
      page,
    );
  }
});

test("a script without an address never counts", async (t) => {
  const { tamago } = await begin(t, changed("protections/sensor/script_url/src_matches", "^"));
  const without = "<script type='application/made-up'>1;</script>";
  const { step } = await start(tamago, { page: SCRIPT + without });
  assert.deepEqual(step, { kind: "fetch_script", url: `${PAGE_URL}made-up/script.js` });
  await assert.rejects(start(tamago, { page: without }), NotFoundOnPage);
});

test("a page address that is no address finds no script", async (t) => {
  const { tamago, calls } = await begin(t);
  for (const pageUrl of ["", "www.example.com", "mailto:made-up", "https://"]) {
    await assert.rejects(start(tamago, { pageUrl }), {
      name: "NotFoundOnPage",
      code: "not_found_on_page",
      missing: "script_url",
    });
  }
  assert.equal(calls.length, 0);
});

const inputs: [string, string][] = [
  ["<input>", "-13,-17,18,20,-21,-22,24;"],
  ["<INPUT TYPE=color ID=a NAME=b/>", "11,-17,18,20,97,145,24;"],
  ["<input type=color id=a id=b name value required=no>", "11,-17,18,19,97,0,24;"],
  ["<input type=color autocomplete value=' '>", "11,16,18,20,-21,-22,23;"],
  ["<input type=color autocomplete=constructor>", "11,16,18,20,-21,-22,24;"],
  ["<input type=color id=😀>", "11,-17,18,20,112189,-22,24;"],
  ["<input type><input type=COLOR><input type=image><input type=constructor>", ""],
  ["<textarea><input></textarea>", ""],
  ["<input type=color name='&amp;'>", "11,-17,18,20,-21,38,24;"],
  [
    "<p><input type=color></p><input type=date>",
    "11,-17,18,20,-21,-22,24;12,-17,18,20,-21,-22,24;",
  ],
];

test("an input is read as a browser reads it", async (t) => {
  const { tamago, calls } = await begin(t);
  for (const [page, entries] of inputs) {
    const { visit } = await start(tamago, { page: SCRIPT + page });
    await visit.scriptFetched("1;", COOKIES);
    const sent = calls.at(-1)?.fields;
    assert.deepEqual([sent?.page_inputs, sent?.page_inputs_later], [entries, entries], page);
  }
});

test("a page that reopens many tags does not hold the caller", async (t) => {
  const { tamago, calls } = await begin(t);
  const different = Array.from({ length: 240 }, (_, id) => `<b id=${id}>`).join("");
  const page = `<p>${different}${"<p>x".repeat(32_000)}${SCRIPT}<input type=color>`;
  const started = performance.now();
  const { visit } = await start(tamago, { page });
  const held = performance.now() - started;
  assert.ok(held < 5000, `held for ${held} ms`);
  await visit.scriptFetched("1;", COOKIES);
  assert.equal(calls[0]?.fields.page_inputs, "11,-17,18,20,-21,-22,24;");
});

test("a type the rules leave out counts for nothing, also when it has a number", async (t) => {
  const { tamago, calls } = await begin(t, changed(`${INPUTS}/omit_types`, ["color"]));
  const { visit } = await start(tamago, { page: `${SCRIPT}<input type=color>` });
  await visit.scriptFetched("1;", COOKIES);
  assert.equal(calls[0]?.fields.page_inputs, "");
});

test("after a failure the same call can be made again", async (t) => {
  const { tamago, calls } = await begin(t);
  const { visit } = await start(tamago);
  await assert.rejects(visit.scriptFetched("1;", { made_up_abck: "made-up-abck" }), {
    missing: "bm_sz",
  });
  await assert.rejects(visit.scriptFetched("1;", {}), { missing: "abck" });
  assert.equal(calls.length, 0);
  await visit.scriptFetched("1;", COOKIES);
  await assert.rejects(visit.payloadSent({}), NotFoundOnPage);
  assert.equal((await visit.payloadSent(COOKIES)).kind, "send_payload");
  assert.equal(calls.at(-1)?.fields.context, "made-up context");
  const done = await visit.payloadSent({ made_up_abck: "a made-up-done cookie" });
  assert.deepEqual(done, { kind: "done" });
});

test("asking whether a visit is done asks Tamago for nothing", async (t) => {
  const { tamago, calls } = await begin(t);
  const { visit } = await start(tamago);
  await visit.scriptFetched("1;", COOKIES);
  assert.equal(visit.isDone(COOKIES), false);
  assert.equal(visit.isDone({}), false);
  assert.equal(visit.isDone({ made_up_abck: "a made-up-done cookie" }), true);
  assert.equal(calls.length, 1);
  assert.equal((await visit.payloadSent(COOKIES)).kind, "send_payload");
});
