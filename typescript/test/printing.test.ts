import assert from "node:assert/strict";
import { test } from "node:test";
import { inspect } from "node:util";
import { Failure, Tamago } from "tamagoapi";
import { type Answer, aPayload, made, refusal, startStandIn } from "./stand-in.ts";

const secrets = {
  abck: "secret-abck",
  bmSz: "secret-bm-sz",
  script: "secret-script",
  context: "secret-context",
};
const apiKey = "secret-api-key";

const printed = (value: object) =>
  [
    String(value),
    JSON.stringify(value),
    inspect(value, { depth: Infinity, showHidden: true, getters: true }),
    value instanceof Error ? value.stack : "",
  ].join("\n");

const answers: Record<string, [Answer | undefined, string]> = {
  "API key refused": [refusal(401, "api_key_refused"), "ApiKeyRefused"],
  "out of requests": [refusal(402, "out_of_requests"), "OutOfRequests"],
  "site not on the allow list": [refusal(403, "site_not_on_allow_list"), "SiteNotOnAllowList"],
  "not found": [refusal(404, "not_found"), "NotFound"],
  "bad request": [refusal(400, "bad_request"), "BadRequest"],
  "script not handled": [refusal(422, "script_not_handled"), "ScriptNotHandled"],
  "send the whole script": [refusal(422, "send_the_whole_script"), "SendTheWholeScript"],
  "page not profiled": [refusal(422, "page_not_profiled"), "PageNotProfiled"],
  busy: [{ ...refusal(503, "busy"), headers: { "retry-after": "60" } }, "Busy"],
  "a code no version knows": [refusal(422, "made_up_code"), "Other"],
  "an error page of a server in between": [{ status: 502, body: "<html></html>" }, "NoAnswer"],
  "an answer without a payload": [{ status: 200, body: {} }, "NoAnswer"],
  "an answer that is not Tamago's": [{ status: 200, body: "null" }, "NoAnswer"],
  "no answer in time": [undefined, "NoAnswer"],
};

for (const [name, [answer, kind]] of Object.entries(answers)) {
  test(`printing the failure shows no secret: ${name}`, async (t) => {
    const { address } = await startStandIn(t, () => answer);
    const tamago = new Tamago(apiKey, { address, timeLimit: answer ? 30 : 1 });
    const failure = await tamago.sensor({ ...made, ...secrets }).catch((error) => error);
    assert.ok(failure instanceof Failure);
    assert.equal(failure.name, kind);
    assert.doesNotMatch(printed(failure), /secret/);
  });
}

test("printing the failure shows no secret: the connection cannot be opened", async (t) => {
  const { address, server } = await startStandIn(t);
  server.close();
  const failure = await new Tamago(apiKey, { address })
    .sensor({ ...made, ...secrets })
    .catch((error) => error);
  assert.equal(failure.name, "NoAnswer");
  assert.match(failure.message, /ECONNREFUSED/);
  assert.doesNotMatch(printed(failure), /secret/);
});

test("printing Tamago shows no secret", async (t) => {
  const { address } = await startStandIn(t, () => aPayload);
  const tamago = new Tamago(apiKey, { address });
  await tamago.sensor({ ...made, ...secrets });
  assert.doesNotMatch(printed(tamago), /secret/);
});

test("printing a visit or a failure of one shows no secret", async (t) => {
  const { address, rules } = await startStandIn(t, () => aPayload);
  const tamago = new Tamago(apiKey, { address });
  t.after(() => tamago.close());
  const src = "/made-up/script.js";
  const page = `<!--secret-page--><script type="application/made-up" src="${src}"></script>`;
  const fields = { ...made, protection: "sensor", page } as const;
  const { visit, step } = await tamago.startVisit(fields);
  const cookies = { made_up_abck: secrets.abck, made_up_bm_sz: secrets.bmSz };
  const next = await visit.scriptFetched(secrets.script, cookies);
  const missing = await visit.payloadSent({ made_up_abck: secrets.abck }).catch((error) => error);
  assert.equal(missing.name, "NotFoundOnPage");
  rules.answer = { status: 200, body: { form: 2 } };
  const later = new Tamago(apiKey, { address });
  t.after(() => later.close());
  const update = await later.startVisit(fields).catch((error) => error);
  assert.equal(update.name, "UpdateTheSdk");
  for (const value of [visit, step, next, missing, update]) {
    assert.doesNotMatch(printed(value), /secret/);
  }
});

test("Tamago refuses what it cannot work with, and shows no secret", () => {
  for (const wrong of ["", "secret-api-key\n", undefined as unknown as string]) {
    assert.throws(
      () => new Tamago(wrong),
      (error: Error) => error instanceof TypeError && !/secret/.test(printed(error)),
    );
  }
  assert.throws(() => new Tamago(apiKey, { address: "api.tamagoapi.com" }), TypeError);
  for (const timeLimit of [0, -1, Number.NaN, Number.POSITIVE_INFINITY]) {
    assert.throws(() => new Tamago(apiKey, { timeLimit }), RangeError);
  }
});

test("usage without the used requests is not Tamago's answer", async (t) => {
  for (const body of [{ remaining: 1, used: null }, { remaining: 1 }, { used: {} }]) {
    const { address } = await startStandIn(t, () => ({ status: 200, body }));
    await assert.rejects(new Tamago(apiKey, { address }).usage(), { name: "NoAnswer" });
  }
});
