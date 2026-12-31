import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { once } from "node:events";
import { copyFile, mkdir, mkdtemp, readFile, rm, symlink } from "node:fs/promises";
import { createServer } from "node:https";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { text } from "node:stream/consumers";
import { type TestContext, test } from "node:test";
import { promisify } from "node:util";
import {
  type Asked,
  aPayload,
  certificate,
  certificateFile,
  refusal,
  startStandIn,
} from "./stand-in.ts";

const PAGE = '<script type="application/made-up" src="/made-up/script.js"></script>';

const here = import.meta.dirname;
const examples = join(here, "../../examples/typescript");

async function runAsACustomer(test: TestContext, example: string, port: number, sitePort = 0) {
  const folder = await mkdtemp(join(tmpdir(), "a-customer-"));
  test.after(() => rm(folder, { recursive: true }));
  await mkdir(join(folder, "node_modules"));
  await symlink(join(here, ".."), join(folder, "node_modules/tamagoapi"));
  await copyFile(join(examples, example), join(folder, example));
  return promisify(execFile)(
    process.execPath,
    ["--import", join(here, "to-the-stand-in.ts"), join(folder, example)],
    {
      env: {
        ...process.env,
        NODE_EXTRA_CA_CERTS: certificateFile,
        STAND_IN_PORT: String(port),
        SITE_PORT: String(sitePort),
        TAMAGO_API_KEY: "made-up API key",
      },
    },
  );
}

test("the example goes from an API key to a payload", async (t) => {
  const asked: Asked[] = [];
  const { port } = await startStandIn(t, (request) => {
    asked.push(request);
    return aPayload;
  });
  const { stdout } = await runAsACustomer(t, "payload.mts", port);
  assert.equal(stdout, "made-up payload\n");
  assert.deepEqual(
    asked.map(({ path }) => path),
    ["/v1/sensor"],
  );
});

test("the example names a failure and ends with 1", async (t) => {
  const { port } = await startStandIn(t, () => refusal(402, "out_of_requests"));
  await assert.rejects(runAsACustomer(t, "payload.mts", port), {
    code: 1,
    stderr: /out_of_requests A made-up sentence\./,
  });
});

interface AskedOfTheSite {
  asks: string;
  userAgent: string | undefined;
  cookie: string | undefined;
  type: string | undefined;
  body: string;
}

async function startSite(test: TestContext, doneAfter: number) {
  const asked: AskedOfTheSite[] = [];
  let payloads = 0;
  const site = createServer(certificate, async (request, response) => {
    const { "user-agent": userAgent, cookie, "content-type": type } = request.headers;
    const asks = `${request.method} ${request.url}`;
    asked.push({ asks, userAgent, cookie, type, body: await text(request) });
    if (request.method === "POST") payloads += 1;
    const abck = payloads === doneAfter ? "made-up-done" : `made-up-abck-${payloads}`;
    response.setHeader("set-cookie", [
      `made_up_abck=${abck}; Path=/; Secure`,
      "made_up_bm_sz=made-up-bm-sz; Path=/",
    ]);
    response.end(request.url === "/" ? PAGE : "var madeUpSensorScript = 1;");
  });
  site.listen(0, "127.0.0.1");
  await once(site, "listening");
  test.after(() => site.close());
  return { asked, sitePort: (site.address() as AddressInfo).port };
}

test("the second example walks a visit, and the site hears only from the caller", async (t) => {
  const asked: Asked[] = [];
  const { port } = await startStandIn(t, (request) => {
    asked.push(request);
    return aPayload;
  });
  const site = await startSite(t, 2);
  const { stdout } = await runAsACustomer(t, "walk-a-visit.mts", port, site.sitePort);
  assert.equal(stdout, "The visit is done after 2 payloads.\n");
  assert.deepEqual(
    asked.map(({ path, fields }) => [path, fields.abck, fields.context]),
    [
      ["/v1/sensor", "made-up-abck-0", undefined],
      ["/v1/sensor", "made-up-abck-1", "context"],
    ],
  );
  const userAgent = "the user agent you send to the site";
  const cookies = (abck: string) => `made_up_abck=${abck}; made_up_bm_sz=made-up-bm-sz`;
  const payload = { type: "text/made-up", body: '{"made_up_member":"made-up payload"}' };
  const nothing = { type: undefined, body: "" };
  const address = "/made-up/script.js";
  assert.deepEqual(site.asked, [
    { asks: "GET /", userAgent, cookie: "", ...nothing },
    { asks: `GET ${address}`, userAgent, cookie: cookies("made-up-abck-0"), ...nothing },
    { asks: `POST ${address}`, userAgent, cookie: cookies("made-up-abck-0"), ...payload },
    { asks: `POST ${address}`, userAgent, cookie: cookies("made-up-abck-1"), ...payload },
  ]);
});

test("the second example stops at its own limit", async (t) => {
  let counted = 0;
  const { port } = await startStandIn(t, () => {
    counted += 1;
    return aPayload;
  });
  const site = await startSite(t, Number.POSITIVE_INFINITY);
  await assert.rejects(runAsACustomer(t, "walk-a-visit.mts", port, site.sitePort), {
    code: 1,
    stderr: /The site still asks for more payloads\./,
  });
  assert.equal(site.asked.filter(({ asks }) => asks.startsWith("POST")).length, 5);
  assert.equal(counted, 5);
});

test("a visit that ends with its last allowed payload is done", async (t) => {
  let counted = 0;
  const { port } = await startStandIn(t, () => {
    counted += 1;
    return aPayload;
  });
  const site = await startSite(t, 5);
  const { stdout } = await runAsACustomer(t, "walk-a-visit.mts", port, site.sitePort);
  assert.equal(stdout, "The visit is done after 5 payloads.\n");
  assert.equal(counted, 5);
});

test("the front page shows both examples as they are", async () => {
  const page = await readFile(join(here, "../README.md"), "utf8");
  const shown = [...page.matchAll(/```ts\n(.*?)```/gs)].map(([, example]) => example);
  const files = ["walk-a-visit.mts", "payload.mts"].map((name) => join(examples, name));
  assert.deepEqual(shown, await Promise.all(files.map((file) => readFile(file, "utf8"))));
});
