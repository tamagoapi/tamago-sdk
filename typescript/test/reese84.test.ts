import assert from "node:assert/strict";
import { type TestContext, test } from "node:test";
import { setTimeout as wait } from "node:timers/promises";
import { type CallOptions, type Settings, Tamago, UpdateTheSdk } from "tamagoapi";
import {
  type Answer,
  type Asked,
  changedRules,
  made,
  printed,
  refusal,
  rulesOf,
  startStandIn,
  until,
} from "./stand-in.ts";

const PAGE_URL = "https://www.example.com/";
const SCRIPT = "var madeUpReese84Script = 1;";
const says = (place: string) => `madeUpAddress = '${place}'`;
const PAGE = `<script>${says("/made-up/one?made=up")}</script>`;
const ANSWER = {
  made_up_value: "secret-token",
  made_up_domain: "example.com",
  made_up_seconds: 60,
};
const theRules = rulesOf("reese84");
const fields = {
  protection: "reese84",
  pageUrl: PAGE_URL,
  page: PAGE,
  userAgent: "made-up browser",
} as const;
const asked = {
  pageUrl: PAGE_URL,
  userAgent: "made-up browser",
  scriptUrl: `${PAGE_URL}made-up/one?made=up`,
};
const toPreload = { protection: "reese84", pageUrl: PAGE_URL, script: SCRIPT } as const;

const changed = (place: string, to: unknown, rules: unknown = theRules) =>
  changedRules(rules, `protections/reese84/${place}`, to);

const busyFor = (seconds: number): Answer => ({
  ...refusal(503, "busy"),
  headers: { "retry-after": String(seconds) },
});

async function begin(t: TestContext, rules: unknown = theRules, settings: Settings = {}) {
  const calls: Asked[] = [];
  const answers: Record<string, Answer | undefined> = {
    "/v1/reese84": { status: 200, body: { payload: "secret-payload" } },
    "/v1/preload": { status: 200, body: { ready: true } },
    "/v1/usage": { status: 200, body: { remaining: 999, used: { akamai: 1, incapsula: 0 } } },
  };
  const standIn = await startStandIn(t, (request) => {
    calls.push(request);
    return answers[request.path];
  });
  standIn.rules.answer = { status: 200, body: rules };
  const tamago = new Tamago("secret-api-key", { address: standIn.address, ...settings });
  t.after(() => tamago.close());
  return { ...standIn, tamago, calls, answers };
}

const failing: [string, Answer | undefined][] = [
  ["refuses", { status: 502, body: "<html></html>" }],
  ["never answers", undefined],
];
for (const [how, answer] of failing) {
  test(`the one call and preloading work while the rules address ${how}`, async (t) => {
    const { tamago, rules, calls } = await begin(t, theRules, { timeLimit: 2 });
    rules.answer = answer;
    await tamago.preload(toPreload);
    const got = await tamago.reese84({ ...asked, scriptHash: "made-up hash" });
    assert.deepEqual(got, { payload: "secret-payload" });
    assert.deepEqual(
      calls.map(({ path, fields }) => [path, fields]),
      [
        ["/v1/preload", { protection: "reese84", page_url: PAGE_URL, script: SCRIPT }],
        [
          "/v1/reese84",
          {
            page_url: PAGE_URL,
            user_agent: "made-up browser",
            script_url: asked.scriptUrl,
            script_hash: "made-up hash",
          },
        ],
      ],
    );
  });
}

test("a script hash alone hears that Tamago wants the script", async (t) => {
  const { tamago, calls, answers } = await begin(t);
  answers["/v1/reese84"] = refusal(422, "send_the_whole_script");
  const call = tamago.reese84({ ...asked, scriptHash: "made-up hash" });
  await assert.rejects(call, { name: "SendTheWholeScript" });
  assert.equal(calls.length, 1);
});

test("an answer without a payload is not Tamago's", async (t) => {
  const { tamago, answers } = await begin(t);
  answers["/v1/reese84"] = { status: 200, body: {} };
  await assert.rejects(tamago.reese84({ ...asked, script: SCRIPT }), { name: "NoAnswer" });
});

type Call = (tamago: Tamago, options?: CallOptions) => Promise<unknown>;
const reese84Calls: [string, Call][] = [
  ["/v1/reese84", (tamago, options) => tamago.reese84({ ...asked, script: SCRIPT }, options)],
  ["/v1/preload", (tamago, options) => tamago.preload(toPreload, options)],
];

for (const [path, call] of reese84Calls) {
  test(`${path} for reese84 waits up to 60 seconds, or up to the caller's limit`, async (t) => {
    const { address, tamago, calls, answers } = await begin(t);
    answers[path] = busyFor(45);
    const stop = new AbortController();
    const ended = call(tamago, stop).catch((error) => error);
    await until(() => calls.length === 1);
    assert.equal(await Promise.race([ended, wait(300, "it waits")]), "it waits");
    stop.abort("stopped");
    assert.equal(await ended, "stopped");
    answers[path] = busyFor(61);
    await assert.rejects(call(tamago), { name: "Busy" });
    answers[path] = busyFor(45);
    const limited = new Tamago("made-up API key", { address, timeLimit: 40 });
    t.after(() => limited.close());
    await assert.rejects(call(limited), { name: "Busy" });
  });
}

test("a call that is not for reese84 waits up to 30 seconds", async (t) => {
  const { tamago, answers } = await begin(t);
  for (const path of ["/v1/preload", "/v1/sensor", "/v1/utmvc", "/v1/usage"]) {
    answers[path] = busyFor(45);
  }
  const userAgent = "made-up browser";
  const waiting = [
    tamago.preload({ ...toPreload, protection: "sensor" }),
    tamago.sensor(made),
    tamago.utmvc({ userAgent, script: SCRIPT, sessionIds: ["a"] }),
    tamago.usage(),
  ];
  const ended = await Promise.race([Promise.allSettled(waiting), wait(5000, [], { ref: false })]);
  assert.deepEqual(
    ended.map((call) => call.status === "rejected" && call.reason.name),
    ["Busy", "Busy", "Busy", "Busy"],
  );
});

test("a call that waits holds no other, and sends nothing once it is stopped", async (t) => {
  const { tamago, calls, answers } = await begin(t);
  const { visit } = await tamago.startVisit(fields);
  const payload = answers["/v1/reese84"];
  answers["/v1/reese84"] = busyFor(1);
  const stop = new AbortController();
  const started = performance.now();
  const waiting = visit.scriptFetched(SCRIPT, { signal: stop.signal });
  const ended = assert.rejects(waiting, { name: "AbortError" });
  await until(() => calls.length === 1);
  for (let time = 0; time < 3; time++) assert.equal((await tamago.usage()).remaining, 999);
  stop.abort();
  await ended;
  assert.ok(performance.now() - started < 1000);
  await wait(1300);
  assert.equal(calls.filter(({ path }) => path === "/v1/reese84").length, 1);
  answers["/v1/reese84"] = payload;
  assert.equal((await visit.scriptFetched(SCRIPT)).body, "secret-payload");
});

test("a call can be stopped while Tamago works on it, and before it is sent", async (t) => {
  const { tamago, calls, answers } = await begin(t);
  answers["/v1/reese84"] = undefined;
  const stop = new AbortController();
  const call = () => tamago.reese84({ ...asked, script: SCRIPT }, { signal: stop.signal });
  const ended = assert.rejects(call(), { message: "made-up reason" });
  await until(() => calls.length === 1);
  const stopped = performance.now();
  stop.abort(new Error("made-up reason"));
  await ended;
  assert.ok(performance.now() - stopped < 5000);
  await assert.rejects(call(), { message: "made-up reason" });
  assert.equal((await tamago.usage()).remaining, 999);
  assert.equal(calls.length, 2);
});

const src = (place: string, more = "") => `<script ${more} src='${place}'></script>`;
const pages: [string, string][] = [
  [`${PAGE}<script>${says("/made-up/last?made=up")}</script>`, "/made-up/last?made=up"],
  [
    `<script>${says("/made-up/a?made=up")};${says("/made-up/b?made=up")}</script>`,
    "/made-up/b?made=up",
  ],
  [`${PAGE}<script>${says("/another")}</script>`, "/made-up/one?made=up"],
  [`${PAGE}<script>madeUpAddress = '/made-up/open?made=up</script>`, "/made-up/one?made=up"],
  [`${PAGE}<script src='/a.js'>${says("/made-up/src?made=up")}</script>`, "/made-up/one?made=up"],
  [PAGE + says("/made-up/text?made=up"), "/made-up/one?made=up"],
  [`${PAGE}<!--${says("/made-up/comment?made=up")}-->`, "/made-up/one?made=up"],
  [`<SCRIPT>if (1 < 2 && 3) ${says("/made-up/one?made=up")}</SCRIPT>`, "/made-up/one?made=up"],
  [PAGE + src("/made-up-address"), "/made-up/one?made=up"],
  [src("/made-up-address") + src("/made-up-another"), "/made-up-another"],
  [src("/made-up-address") + src("/made-up-scripting"), "/made-up-address"],
  [src("/made-up-address") + src("/made-up-ADDRESS"), "/made-up-address"],
  [src("/made-up-address") + src("/made-up-another", "type"), "/made-up-address"],
];

test("the script is found as the rules say", async (t) => {
  const { tamago } = await begin(t);
  for (const [page, found] of pages) {
    const { step } = await tamago.startVisit({ ...fields, page });
    assert.deepEqual(step, { kind: "fetch_script", url: `https://www.example.com${found}` }, page);
  }
});

test("the length of an address counts letters, not UTF-16 code units", async (t) => {
  const place = "script_url/alternatives/1/src_matches";
  const { tamago } = await begin(t, changed(place, "^/made-up-.+$"));
  const { step } = await tamago.startVisit({ ...fields, page: src("/made-up-addres😀") });
  assert.equal(step.url, `${PAGE_URL}made-up-addres%F0%9F%98%80`);
});

test("a page that begins many addresses and ends none holds up no caller", async (t) => {
  const { tamago } = await begin(t, changed("script_url/alternatives/0/after", "';"));
  const page = `<script>${"madeUpAddress = '".repeat(100_000)}</script>`;
  const started = performance.now();
  await assert.rejects(tamago.startVisit({ ...fields, page }), { missing: "script_url" });
  assert.ok(performance.now() - started < 5000);
});

for (const [which, found] of [asked.scriptUrl, `${PAGE_URL}made-up-address`].entries()) {
  test(`a rule for the script can stand alone: ${found}`, async (t) => {
    const alone = theRules.protections.reese84.script_url.alternatives[which];
    const { tamago } = await begin(t, changed("script_url", alone));
    const page = PAGE + src("/made-up-address");
    assert.equal((await tamago.startVisit({ ...fields, page })).step.url, found);
  });
}

const payloadAddresses: [string, string[], string][] = [
  [`${PAGE_URL}a?b=c`, ["made"], `${PAGE_URL}made-up/one?made=www.example.com`],
  [
    "https://www.example.com:8443/",
    ["made"],
    "https://www.example.com:8443/made-up/one?made=www.example.com:8443",
  ],
  [PAGE_URL, ["a", "b"], `${PAGE_URL}made-up/one?a=www.example.com&b=www.example.com`],
  [PAGE_URL, [], `${PAGE_URL}made-up/one`],
];
for (const [pageUrl, names, address] of payloadAddresses) {
  test(`the payload goes to the script with the query of the rules: ${address}`, async (t) => {
    const query = names.map((name) => ({ name, host_of: "page_url" }));
    const rules = changed("payload_post/url/replace_query", query);
    const { tamago } = await begin(t, changed("payload_post/method", "PUT", rules));
    const { visit } = await tamago.startVisit({ ...fields, pageUrl });
    const { kind, url, method, contentType, body } = await visit.scriptFetched(SCRIPT);
    assert.deepEqual(
      [kind, url, method, contentType, body],
      ["send_payload", address, "PUT", "", "secret-payload"],
    );
  });
}

test("a page address without a host costs no payload", async (t) => {
  const rules = changed("script_url/alternatives/0/value_matches", "made-up");
  const { tamago, calls } = await begin(t, rules);
  const page = `<script>${says(asked.scriptUrl)}</script>`;
  const starting = (pageUrl: string) => tamago.startVisit({ ...fields, page, pageUrl });
  await assert.rejects(starting("www.example.com"), { missing: "script_url" });
  await assert.rejects(starting("mailto:made-up"), { missing: "payload_post" });
  assert.equal(calls.length, 0);
});

const withoutACookie = [
  "",
  "<h1>Made up</h1>",
  "null",
  "[]",
  "[".repeat(100_000),
  JSON.stringify({ ...ANSWER, made_up_value: "" }),
  JSON.stringify({ ...ANSWER, made_up_value: 1 }),
];

test("an answer without a cookie names it, and asks Tamago for nothing", async (t) => {
  const { tamago, calls } = await begin(t);
  const { visit } = await tamago.startVisit(fields);
  for (const answer of withoutACookie) {
    await assert.rejects(visit.payloadSent(answer), { missing: "token_cookie" }, answer);
  }
  const step = await visit.payloadSent(JSON.stringify({ ...ANSWER, made_up_seconds: 1.5 }));
  assert.deepEqual(
    [step.kind, step.name, step.value, step.domain, step.renewInSeconds],
    ["set_cookie", "made_up_cookie", "secret-token", "example.com", 1.5],
  );
  assert.equal(calls.length, 0);
});

test("a cookie is handed on when the site does not say the rest", async (t) => {
  const { tamago } = await begin(t);
  const { visit } = await tamago.startVisit(fields);
  const answered = async (member: string, said: string) => {
    const { [member]: _, ...rest } = ANSWER as Record<string, unknown>;
    const answer = JSON.stringify(rest).replace("{", `{"${member}":${said},`);
    const { value, domain, renewInSeconds } = await visit.payloadSent(answer);
    return [value, domain, renewInSeconds];
  };
  for (const said of ["null", '""', "1"]) {
    assert.deepEqual(await answered("made_up_domain", said), ["secret-token", undefined, 60]);
  }
  for (const said of ["null", '"60"', "true", "-1", "1e999"]) {
    const expected = ["secret-token", "example.com", undefined];
    assert.deepEqual(await answered("made_up_seconds", said), expected, said);
  }
});

const BETWEEN = "script_url/alternatives/0";
const WITHOUT_TYPE = "script_url/alternatives/1";
const QUERY = "payload_post/url/replace_query";
const unreadable: [string, unknown][] = [
  ["script_url", { find: "first_of" }],
  [BETWEEN, { find: "made_up_kind" }],
  [`${BETWEEN}/before`, ""],
  [`${BETWEEN}/after`, ""],
  [`${BETWEEN}/value_matches`, "("],
  [`${BETWEEN}/take`, "first"],
  [`${BETWEEN}/resolve_against`, "script_url"],
  [`${WITHOUT_TYPE}/src_matches`, "("],
  [`${WITHOUT_TYPE}/src_length`, "16"],
  [`${WITHOUT_TYPE}/take`, "first"],
  [`${WITHOUT_TYPE}/resolve_against`, "script_url"],
  ["payload_post/find", "post"],
  ["payload_post/url/rule", "another_rule"],
  [QUERY, [{ name: "made", host_of: "script_url" }]],
  [QUERY, [{ host_of: "page_url" }]],
  ["payload_post/method", null],
  ["payload_post/body", { json_member: "made_up" }],
  ["token_cookie/find", "set_cookie"],
  ["token_cookie/answer_to/rule", "script_url"],
  ["token_cookie/name", null],
  ["token_cookie/value", { from: "payload" }],
  ["token_cookie/domain", { host_of: "page_url" }],
  ["token_cookie/path", null],
  ["token_cookie/renew_after_seconds", 60],
  ["visit_done", { find: "no_sign" }],
  ["made_up", [{ find: "made_up_kind" }]],
];
for (const [place, to] of unreadable) {
  test(`rules this version cannot read say to update it: ${place} ${JSON.stringify(to)}`, async (t) => {
    const { tamago } = await begin(t, changed(place, to));
    await assert.rejects(tamago.startVisit(fields), UpdateTheSdk);
  });
}

test("printing a visit, a step or a failure shows no secret", async (t) => {
  const { tamago, answers } = await begin(t);
  const { visit, step } = await tamago.startVisit({ ...fields, page: `<!--secret-page-->${PAGE}` });
  const send = await visit.scriptFetched("secret-script");
  const cookie = await visit.payloadSent(JSON.stringify(ANSWER));
  assert.deepEqual([send.body, cookie.value], ["secret-payload", "secret-token"]);
  const missing = await visit.payloadSent("secret-token").catch((error) => error);
  assert.equal(missing.name, "NotFoundOnPage");
  answers["/v1/reese84"] = refusal(422, "script_not_handled");
  const notHandled = await visit.scriptFetched("secret-script").catch((error) => error);
  assert.equal(notHandled.name, "ScriptNotHandled");
  for (const value of [tamago, visit, step, send, cookie, missing, notHandled]) {
    assert.doesNotMatch(printed(value), /secret/);
  }
  assert.match(printed(cookie), /made_up_cookie/);
});
