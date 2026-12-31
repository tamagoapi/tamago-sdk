# Tamago for TypeScript and JavaScript

Walk a visit from the site's page to the last payload, or get one payload with
one call.
The package `tamagoapi` holds JavaScript and its types, so it works from both.

```sh
npm install tamagoapi
```

The code in this folder covers sensor, utmvc and reese84. The published version may
be older: 0.1.1 covers sensor only.

It is tested on Node 22, 24 and 26, the versions with long-term support on
29 December 2026. It needs Node 22.19 or newer. Bun, Deno and browsers are not
tested.

## Walk a sensor visit

You fetch the page and hand it over. Each step then says what to do next, until
`done`. You make every request to the site yourself, with the HTTP client you
like, and hand over the cookies you hold. The SDK reads the page and talks only
to Tamago.

Put your API key in `TAMAGO_API_KEY`. This is
[walk-a-visit.mts](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/typescript/walk-a-visit.mts), which the tests run:

```ts
import { Tamago } from "tamagoapi";

const PAGE_URL = "https://www.example.com/";
const USER_AGENT = "the user agent you send to the site";
const MOST_PAYLOADS = 5;

const cookies: Record<string, string> = {};

async function askTheSite(url: string, request: RequestInit = {}): Promise<string> {
  const headers = new Headers(request.headers);
  headers.set("user-agent", USER_AGENT);
  headers.set(
    "cookie",
    Object.entries(cookies)
      .map((cookie) => cookie.join("="))
      .join("; "),
  );
  const answer = await fetch(url, { ...request, headers });
  for (const line of answer.headers.getSetCookie()) {
    const [, name, value] = /^([^=;]+)=([^;]*)/.exec(line) ?? [];
    if (name !== undefined && value !== undefined) cookies[name.trim()] = value.trim();
  }
  if (!answer.ok) throw new Error(`The site answered with ${answer.status}.`);
  return answer.text();
}

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");
let { visit, step } = await tamago.startVisit({
  protection: "sensor",
  pageUrl: PAGE_URL,
  page: await askTheSite(PAGE_URL),
  userAgent: USER_AGENT,
  ip: "203.0.113.7",
});

let payloads = 0;
while (step.kind !== "done") {
  if (step.kind === "fetch_script") {
    step = await visit.scriptFetched(await askTheSite(step.url), cookies);
  } else {
    const { url, method, contentType, body } = step;
    await askTheSite(url, { method, headers: { "content-type": contentType }, body });
    payloads += 1;
    if (payloads >= MOST_PAYLOADS && !visit.isDone(cookies)) {
      throw new Error("The site still asks for more payloads.");
    }
    step = await visit.payloadSent(cookies);
  }
}
await tamago.close();
console.log(`The visit is done after ${payloads} payloads.`);
```

- Sensor needs `ip`, also from JavaScript: without it Tamago answers
  `bad_request`. It is the public address the site sees you at, the proxy's when
  you use one. The one here is made up: make yours a setting of your program.
- Each payload uses one of your requests, and the SDK never ends a visit by
  itself. Set your own limit, as `MOST_PAYLOADS` does here.
- `payloadSent` asks for the next payload unless the visit is done. At your limit,
  ask `isDone` first: it uses none of your requests. Version 0.1.0 does not
  have it.
- `cookies` is a plain object with the value of each cookie under its name.
- After a failure, you can make the same call on the visit again.
- The SDK asks Tamago for the page-parsing rules when you make `Tamago`, and
  every five minutes after that. The next visit uses the new rules, with no
  restart. No call waits for newer ones.
- That asking ends, and the connection closes, when you call `close`. Do that
  after your last call. A program can also end without it.

## Walk a utmvc visit

A utmvc visit has two steps, and ends with the second. `scriptFetched` gives
`set_cookie`: set that cookie, then at once make the request of its `thenFetch`,
which carries the cookie. This is
[walk-a-utmvc-visit.mts](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/typescript/walk-a-utmvc-visit.mts), which the tests run.
Start it with the address of your page:

```ts
import { Tamago } from "tamagoapi";

const PAGE_URL = process.argv[2] ?? "";
const USER_AGENT = "the user agent you send to the site";

const cookies: Record<string, string> = {};

async function askTheSite(url: string, method = "GET"): Promise<Response> {
  const cookie = Object.entries(cookies)
    .map((held) => held.join("="))
    .join("; ");
  const answer = await fetch(url, { method, headers: { "user-agent": USER_AGENT, cookie } });
  for (const line of answer.headers.getSetCookie()) {
    const [, name, value] = /^([^=;]+)=([^;]*)/.exec(line) ?? [];
    if (name !== undefined && value !== undefined) cookies[name.trim()] = value.trim();
  }
  return answer;
}

async function textFrom(url: string): Promise<string> {
  const answer = await askTheSite(url);
  if (!answer.ok) throw new Error(`The site answered with ${answer.status}.`);
  return answer.text();
}

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");
const { visit, step } = await tamago.startVisit({
  protection: "utmvc",
  pageUrl: PAGE_URL,
  page: await textFrom(PAGE_URL),
  userAgent: USER_AGENT,
});

const script = await textFrom(step.url);
const { name, value, thenFetch } = await visit.scriptFetched(script, cookies);
cookies[name] = value;
await askTheSite(thenFetch.url, thenFetch.method);

await tamago.close();
console.log("The cookie is set, and the site got the request that carries it.");
```

- Hand over all the cookies you hold for the site, in the order you hold them.
  The SDK sends the values of those the page-parsing rules name.
- One script gives one payload, which uses one of your requests. A later page
  with a utmvc script is a visit of its own.
- The SDK cannot tell you whether the site accepted the payload.
- utmvc takes no `ip`, and the whole script is sent each time: `preload` does not
  take it.
- `value` is the payload, so it is left out when you print the step, copy it with
  a spread or write it as JSON. Read `value` itself.

## Walk a reese84 visit

A reese84 visit has three steps, and ends with the third. `scriptFetched` gives
`send_payload`, and `payloadSent` takes the body of the site's answer and gives
`set_cookie`: the cookie, its `domain` and the seconds until it has to be renewed.
This is
[walk-a-reese84-visit.mts](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/typescript/walk-a-reese84-visit.mts), which the tests
run. It preloads the script, walks a visit and renews the cookie once. Start it with
the address of your page:

```ts
import { setTimeout as wait } from "node:timers/promises";
import { Tamago } from "tamagoapi";

const PAGE_URL = process.argv[2] ?? "";
const USER_AGENT = "the user agent you send to the site";

const cookies: Record<string, string> = {};

async function askTheSite(url: string, method = "GET", body?: string): Promise<string> {
  const cookie = Object.entries(cookies)
    .map((held) => held.join("="))
    .join("; ");
  const answer = await fetch(url, {
    method,
    headers: { "user-agent": USER_AGENT, cookie },
    body: body === undefined ? null : new TextEncoder().encode(body),
  });
  for (const line of answer.headers.getSetCookie()) {
    const [, name, value] = /^([^=;]+)=([^;]*)/.exec(line) ?? [];
    if (name !== undefined && value !== undefined) cookies[name.trim()] = value.trim();
  }
  if (!answer.ok) throw new Error(`The site answered with ${answer.status}.`);
  return answer.text();
}

async function walkAVisit(tamago: Tamago, preload: boolean): Promise<number | undefined> {
  const { visit, step } = await tamago.startVisit({
    protection: "reese84",
    pageUrl: PAGE_URL,
    page: await askTheSite(PAGE_URL),
    userAgent: USER_AGENT,
  });
  const script = await askTheSite(step.url);
  if (preload) await tamago.preload({ protection: "reese84", pageUrl: PAGE_URL, script });
  const { url, method, body } = await visit.scriptFetched(script);
  const { name, value, renewInSeconds } = await visit.payloadSent(
    await askTheSite(url, method, body),
  );
  cookies[name] = value;
  return renewInSeconds;
}

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");
const renewInSeconds = await walkAVisit(tamago, true);
if (renewInSeconds === undefined) {
  throw new Error("The cookie is set. The site does not say when to renew it.");
}
console.log(`The cookie is set. It is renewed in ${renewInSeconds} seconds.`);
await wait(renewInSeconds * 1000);
await walkAVisit(tamago, false);

await tamago.close();
console.log("The cookie is renewed.");
```

- `pageUrl` must be, letter for letter, the address of a page Tamago has recorded.
  For any other you hear `PageNotProfiled`.
- To renew the cookie, walk the same visit again. That uses one more of your
  requests. The SDK starts nothing by itself.
- `send_payload` has an empty `contentType` here: send the request without that
  header. `fetch` adds one of its own to a text, so the example sends bytes.
- When the site's answer holds no cookie, you hear `NotFoundOnPage` with `missing`
  `token_cookie`. The SDK asks for no other payload.
- `domain` and `renewInSeconds` are `undefined` when the site's answer does not say them.
- Tamago has to read a script version it has not met, which can take some seconds.
  Preloading a new script takes that wait out of the visit, and uses none of your
  requests.
- reese84 takes no `ip` and none of your cookies.
- `body` and `value` are left out when you print the step, copy it with a spread or
  write it as JSON. Read them themselves.

## Get one payload

For a caller that reads the site's pages itself. This is
[payload.mts](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/typescript/payload.mts).
`ip` is needed here too: the public address the site sees you at.

```ts
import { Busy, Failure, Tamago } from "tamagoapi";

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");

try {
  const { payload } = await tamago.sensor({
    pageUrl: "https://www.example.com/",
    userAgent:
      "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
    ip: "203.0.113.7",
    abck: "the _abck cookie the site set",
    bmSz: "the bm_sz cookie the site set",
    scriptUrl: "https://www.example.com/made-up/script.js",
    script: "the whole script, as the site served it",
  });
  console.log(payload);
} catch (failure) {
  if (failure instanceof Busy) console.error("Tamago is busy. Try again later.");
  else if (failure instanceof Failure) console.error(failure.code, failure.message);
  else throw failure;
  process.exitCode = 1;
}
```

## What you call

Make one `Tamago` and use it everywhere. It opens one connection at once, by
asking Tamago for the page-parsing rules, and keeps it. Every call returns a
promise. A redirect is never followed.

| Call                                                  | Gives                                                                                          |
| ----------------------------------------------------- | ---------------------------------------------------------------------------------------------- |
| `new Tamago(apiKey, { address, timeLimit })`          | What every call is made on. `timeLimit` is in seconds, 30 if you name none, and 60 for reese84 |
| `sensor({ pageUrl, userAgent, abck, bmSz, ip, ... })` | `payload` and `context`                                                                        |
| `reese84({ pageUrl, userAgent, scriptUrl, script })`  | `payload`                                                                                      |
| `utmvc({ userAgent, script, sessionIds })`            | `payload`                                                                                      |
| `preload({ protection, pageUrl, script })`            | Nothing: when it returns, the script is ready                                                  |
| `usage()`                                             | `remaining`, and `used` for each vendor                                                        |
| `pageParsingRules()`                                  | The page-parsing rules as Tamago served them                                                   |
| `startVisit({ protection, pageUrl, page, ... })`      | `visit`, and its first `step`                                                                  |
| `close()`                                             | Nothing: when it returns, the asking and the connection have ended                             |

A sensor visit has two calls that give a step, `scriptFetched(script, cookies)`
and `payloadSent(cookies)`. A utmvc visit has only the first. A reese84 visit has
`scriptFetched(script)` and `payloadSent(answer)`. Each gives the next step. Its `kind` says which one it is:

| Step           | Holds                                                    | What you do                                    |
| -------------- | -------------------------------------------------------- | ---------------------------------------------- |
| `fetch_script` | `url`                                                    | Fetch that script, then call `scriptFetched`   |
| `send_payload` | `url`, `method`, `contentType`, `body`                   | Send that to the site, then call `payloadSent` |
| `set_cookie`   | `name`, `value`, `thenFetch`                             | Set that cookie, then make that request        |
|                | For reese84: `name`, `value`, `domain`, `renewInSeconds` | Set that cookie, and renew it in time          |
| `done`         | Nothing                                                  | The visit needs no more payloads               |

For `sensor`:

- **The first call of a visit** also has `scriptUrl` and `script`, and
  `pageInputs` with `pageInputsLater` if you have them. The SDK sends the
  script hash, and the whole script only when Tamago asks for it.
- **Each later call of the visit** has the `context` of the answer before
  instead.
- If you give `scriptHash` and no `script`, you hear `SendTheWholeScript` as a
  failure when Tamago does not know it.

For `utmvc`, `script` is always the whole text, and `sessionIds` is a list of 1 to
8 cookie values.

For `reese84`, give the whole `script` each time, as for `sensor`. The `payload` is the
whole body you send to the site.

`reese84`, `preload` and `scriptFetched` of a reese84 visit take `{ signal }` as their
last argument, an `AbortSignal`. When you abort it, the call throws the signal's reason
at once, also while it waits, and the SDK sends nothing more for it. No other call is
held up.

## Failures

A call that fails throws one of these. Each is a `Failure`, with a `code` and
a `message`. Those Tamago answered with have the `status` too.

`ApiKeyRefused`, `OutOfRequests`, `SiteNotOnAllowList`, `NotFound`,
`BadRequest`, `ScriptNotHandled`, `SendTheWholeScript`, `PageNotProfiled`,
`Busy`, `NoAnswer`, `NotFoundOnPage`, `UpdateTheSdk`, `Other`

[NAMES.md](https://github.com/tamagoapi/tamago-sdk/blob/main/NAMES.md) says when each one comes. The SDK tries again by itself
on `Busy` only, within your time limit. `Busy` has `retryAfter`, in seconds,
when Tamago names a time. An answer that is not Tamago's own, such as an error
page of a server in between, is a `NoAnswer`. `NotFoundOnPage` names in `missing`
the rule that finds nothing on the page, in your cookies or in the site's answer.
`UpdateTheSdk` means that this version cannot read the rules of the protection you
asked for; the other calls go on working. A call after `close` throws a plain `Error`.

No failure, and nothing the SDK prints, shows your API key, a cookie or a
script.

## Working on it

`npm ci` installs and builds it, `npm run lint` checks the form and the types,
and `npm test` runs the tests, which need `openssl`. `./check typescript` in the
folder above does all of it, on every Node version named here.
