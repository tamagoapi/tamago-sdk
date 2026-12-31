import assert from "node:assert/strict";
import { type TestContext, test } from "node:test";
import { type Cookies, NotFoundOnPage, Tamago, UpdateTheSdk } from "tamagoapi";
import {
  type Answer,
  type Asked,
  changedRules,
  printed,
  refusal,
  rulesOf,
  startStandIn,
} from "./stand-in.ts";

const PAGE_URL = "https://www.example.com/";
const PAGE = '<script type="application/made-up" src="/made-up?made=one"></script>';
const COOKIES = {
  made_up_session_b: "second",
  made_up_visitor: "visitor",
  made_up_session_a: "first",
};
const theRules = rulesOf("utmvc");
const fields = {
  protection: "utmvc",
  pageUrl: PAGE_URL,
  page: PAGE,
  userAgent: "made-up browser",
} as const;

async function begin(t: TestContext, rules: unknown = theRules) {
  const calls: Asked[] = [];
  const payload: { answer: Answer } = {
    answer: { status: 200, body: { payload: "secret-payload" } },
  };
  const standIn = await startStandIn(t, (asked) => {
    calls.push(asked);
    return payload.answer;
  });
  standIn.rules.answer = { status: 200, body: rules };
  const tamago = new Tamago("secret-api-key", { address: standIn.address, timeLimit: 2 });
  t.after(() => tamago.close());
  return { ...standIn, tamago, calls, payload };
}

const addressAfterTheCookie = async (tamago: Tamago) => {
  const { visit } = await tamago.startVisit(fields);
  return (await visit.scriptFetched("1;", COOKIES)).thenFetch.url;
};

const failing: [string, Answer | undefined][] = [
  ["refuses", { status: 502, body: "<html></html>" }],
  ["never answers", undefined],
];
for (const [how, answer] of failing) {
  test(`the one call works while the rules address ${how}`, async (t) => {
    const { tamago, rules, calls } = await begin(t);
    rules.answer = answer;
    const got = await tamago.utmvc({
      userAgent: "made-up browser",
      script: "1;",
      sessionIds: ["b", "a"],
    });
    assert.deepEqual(got, { payload: "secret-payload" });
    assert.deepEqual(
      calls.map(({ path, fields }) => [path, fields]),
      [["/v1/utmvc", { user_agent: "made-up browser", script: "1;", session_ids: ["b", "a"] }]],
    );
  });
}

test("an answer without a payload is not Tamago's", async (t) => {
  const { tamago, payload } = await begin(t);
  payload.answer = { status: 200, body: {} };
  const asked = tamago.utmvc({ userAgent: "made-up browser", script: "1;", sessionIds: ["a"] });
  await assert.rejects(asked, { name: "NoAnswer" });
});

test("after a failure the same call can be made again", async (t) => {
  const { tamago, calls } = await begin(t);
  const { visit, step } = await tamago.startVisit(fields);
  assert.deepEqual(step, { kind: "fetch_script", url: `${PAGE_URL}made-up?made=one` });
  await assert.rejects(visit.scriptFetched("1;", { made_up_session_a: "first" }), {
    name: "NotFoundOnPage",
    missing: "session_ids",
  });
  assert.equal(calls.length, 0);
  const { kind, name, value } = await visit.scriptFetched("1;", COOKIES);
  assert.deepEqual([kind, name, value], ["set_cookie", "made_up_payload", "secret-payload"]);
  assert.deepEqual(calls[0]?.fields.session_ids, ["second", "first"]);
});

test("as many cookies as the rules take are sent, and one more is too many", async (t) => {
  const { tamago, calls } = await begin(t);
  const { visit } = await tamago.startVisit(fields);
  const five = ["e", "d", "c", "b", "a"];
  const held = (names: string[]) =>
    Object.fromEntries(names.map((name) => [`made_up_session_${name}`, name]));
  await visit.scriptFetched("1;", held(five));
  assert.deepEqual(calls[0]?.fields.session_ids, five);
  await assert.rejects(visit.scriptFetched("1;", held([...five, "f"])), {
    missing: "session_ids",
  });
  assert.equal(calls.length, 1);
});

test("the cookie's name and the request after it are those of the rules", async (t) => {
  const named = changedRules(theRules, "protections/utmvc/payload_cookie/name", "another_name");
  const rules = changedRules(named, "protections/utmvc/payload_request/method", "HEAD");
  const { tamago } = await begin(t, rules);
  const { visit } = await tamago.startVisit(fields);
  const { name, thenFetch } = await visit.scriptFetched("1;", COOKIES);
  assert.deepEqual([name, thenFetch.method], ["another_name", "HEAD"]);
});

test("a page address that is no address costs no payload", async (t) => {
  const rules = changedRules(theRules, "protections/utmvc/script_url/src_matches", "made-up");
  const { tamago, calls } = await begin(t, rules);
  const page = PAGE.replace("/made-up?", `${PAGE_URL}made-up?`);
  const { visit } = await tamago.startVisit({ ...fields, page, pageUrl: "mailto:made-up" });
  await assert.rejects(visit.scriptFetched("1;", COOKIES), { missing: "payload_request" });
  assert.equal(calls.length, 0);
});

test("a number JavaScript writes with an exponent is drawn again", async (t) => {
  const { tamago } = await begin(t);
  const drawn = [0.0000009, 0, 0.000001];
  t.mock.method(Math, "random", () => drawn.shift());
  const address = `${PAGE_URL}made-up/resource?made=up&chance=0.000001`;
  assert.equal(await addressAfterTheCookie(tamago), address);
});

test("each visit has a number of its own", async (t) => {
  const { tamago } = await begin(t);
  const addresses = new Set<string>();
  for (let time = 0; time < 20; time++) addresses.add(await addressAfterTheCookie(tamago));
  assert.equal(addresses.size, 20);
});

const QUERY = "payload_request/url/query";
const unreadable: [string, unknown][] = [
  ["session_ids/find", "cookie"],
  ["session_ids/name_prefix", null],
  ["session_ids/order", "name"],
  ["session_ids/at_least", "1"],
  ["session_ids/at_most", null],
  ["payload_cookie/find", "cookie"],
  ["payload_cookie/name", null],
  ["payload_cookie/value", { from: "script" }],
  ["payload_cookie/host_of", "script_url"],
  ["payload_request", null],
  ["payload_request/find", "post"],
  ["payload_request/method", null],
  ["payload_request/url/path", null],
  ["payload_request/after/rule", "session_ids"],
  ["payload_request/url/resolve_against", "script_url"],
  [QUERY, [{ name: "chance", make: "made_up_way" }]],
  [QUERY, [{ name: "chance" }]],
  [QUERY, [{ value: "up" }]],
  [QUERY, [{ make: "javascript_math_random" }]],
  ["visit_done", { find: "cookie_contains", name: "a", text: "b" }],
  ["made_up", [{ find: "made_up_kind" }]],
];
for (const [place, to] of unreadable) {
  test(`rules this version cannot read say to update it: ${place} ${JSON.stringify(to)}`, async (t) => {
    const { tamago } = await begin(t, changedRules(theRules, `protections/utmvc/${place}`, to));
    await assert.rejects(tamago.startVisit(fields), UpdateTheSdk);
  });
}

test("printing a visit, a step or a failure shows no secret", async (t) => {
  const { tamago, payload } = await begin(t);
  const { visit, step } = await tamago.startVisit({
    ...fields,
    page: `<!--secret-page-->${PAGE}`,
  });
  const cookies: Cookies = {
    made_up_session_a: "secret-cookie-a",
    made_up_session_b: "secret-cookie-b",
  };
  const setCookie = await visit.scriptFetched("secret-script", cookies);
  assert.equal(setCookie.value, "secret-payload");
  const failed = (held: Cookies) =>
    visit.scriptFetched("secret-script", held).catch((error) => error);
  const missing = await failed({ made_up_session_a: "secret-cookie-a" });
  assert.ok(missing instanceof NotFoundOnPage);
  payload.answer = refusal(422, "script_not_handled");
  const notHandled = await failed(cookies);
  assert.equal(notHandled.name, "ScriptNotHandled");
  for (const value of [tamago, visit, step, setCookie, missing, notHandled]) {
    assert.doesNotMatch(printed(value), /secret/);
  }
  assert.match(printed(setCookie), /made_up_payload/);
});
