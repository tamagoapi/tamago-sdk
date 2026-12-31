---
name: tamago-caller
description: Write or fix the part of a program that calls the Tamago API (api.tamagoapi.com) for payloads, in any language. Use when code must get a payload from Tamago for sensor, reese84 or utmvc, or when a call to Tamago fails, is slow or gets a failure code.
---

# Write or fix a caller of Tamago

Tamago generates the **payload** that a protection's script would have produced in a browser. The **caller** is the customer's program. The caller makes every request to the site itself; Tamago never contacts the site.

- **Three protections are covered here, each in a file of its own.** Read the file of the one the caller needs, and leave the others:

  | Protection | File | What stands out |
  |---|---|---|
  | sensor | [sensor.md](sensor.md) | A visit takes several payloads, tied together by a visit context |
  | reese84, of Incapsula | [reese84.md](reese84.md) | A new script version can take a wait. The cookie runs out and is renewed |
  | utmvc, of Incapsula | [utmvc.md](utmvc.md) | The whole script every time, no site, and no sign that the payload was accepted |

  SBSD is not covered yet, and neither is any other protection. Tell the customer so.
- **For sensor in Rust, Go, Python, TypeScript or JavaScript, use the SDK:** follow [sdk.md](sdk.md) instead of the steps below. For reese84, utmvc or another language, call Tamago by hand, over HTTPS: the SDK does not cover them yet, so a package that says it does is not Tamago's.
- **Keep the API key secret.** Read it from the environment or the customer's secret store. Mask it, the cookies and the script wherever the program logs or prints a request.
- **A payload costs the customer one request.** Rules, preloads, usage and failures cost none. Test against a small server of your own that plays Tamago, and use the real address last.

**Fixing a caller that fails or is slow?** One that uses the SDK: see [sdk.md](sdk.md#when-it-fails). One by hand: start with [when-a-caller-fails.md](when-a-caller-fails.md), and come back here for what is right.

## Steps, by hand

1. **The connection.** Write one client that every call shares, as [One connection](#one-connection) says.
2. **The page-parsing rules.** Fetch and apply them as [page-parsing-rules.md](page-parsing-rules.md) says. They say what to read from the page, so nothing about a site or its cookies is written in the code. Done when the worked example in the protection's file gives the same results.
3. **The fast way.** Write the one function that gets a payload, as [The fast way](#the-fast-way) says.
4. **The visit.** Join the pieces as "A visit" in the protection's file says.
5. **Failures.** Give each row of [Failures](#failures) its own outcome in the caller, a code nobody knows included.
6. **Try it** against your own server. It answers `bad_request` to a request without a needed field, as Tamago does; otherwise a trial passes that Tamago refuses. Done when each of these was seen to happen: a known script hash, `send_the_whole_script`, both kinds of `busy`, `busy` for longer than the time limit, a connection that ends before the answer, one that ends between two calls, and what the protection's file says under **Try it**. utmvc has no script hash, so its caller never sees `send_the_whole_script`.

## The addresses

At `https://api.tamagoapi.com`; make the address a setting. Every request carries the API key in the header `x-api-key`. A body is one JSON object of at most 2 MiB, with `content-type: application/json`. Tamago refuses a field that is not listed. The protection's file has the address that gives a payload. These are for all of them.

### `POST /v1/preload`, request

For sensor and reese84. Hands Tamago a script before a visit needs a payload. When the answer comes, the script is ready and its `script_hash` gets a payload.

| Field | What it is |
|---|---|
| `protection` | `sensor` or `reese84` |
| `page_url` | A page of a site on the allow list |
| `script` | The whole script |

### `POST /v1/preload`, answer

| Field | What it is |
|---|---|
| `ready` | `true` |
| `script_hash` | The script's hash |

### `GET /v1/usage`, answer

| Field | What it is |
|---|---|
| `remaining` | The customer's remaining requests, shared by all their API keys |
| `usage_limit` | This API key's limit, or `null` |
| `used` | The payloads this API key got, as one number for `akamai` and one for `incapsula` |

### `GET /v1/page-parsing-rules?form=1`, answer

[page-parsing-rules.md](page-parsing-rules.md) explains it.

## One connection

- Make one client when the program starts and share it between all calls and visits. Read each answer to its end, so the connection is free for the next call.
- Take an HTTP client that uses HTTP/2 when the server offers it, and keeps a connection open between calls. When Tamago has closed the connection, the next call opens a new one, and sends nothing of the call before again.
- Fetch the page-parsing rules first and wait for the answer. That opens the connection before a payload is needed. When that fetch fails, the program starts all the same.
- Squeeze the body of every request that has one: compress it with `zstd` and name that in `content-encoding`, or with `gzip` where the language has no zstd.
- Switch off the client's own second tries and its following of redirects. The caller alone decides what is sent twice.
- The browser's user agent belongs in the field `user_agent`. The request's own `user-agent` header names the program at most, and nothing about the computer.

## The fast way

One call gets one payload. Every call to Tamago has one time limit for everything it does, waiting included: 30 seconds, and 60 for reese84, its preload included, unless the customer wants another.

**utmvc takes no script hash.** Its request holds the whole script each time, so step 2 never comes, and after the wait of step 3 the same body goes again.

1. Send the request with `script_hash`. A later request of a sensor visit has `context` instead, and no script at all.
2. On `send_the_whole_script`, send it again at once with `script` in place of `script_hash`. This happens once for a request: the same code in answer to the whole script is handed on like step 5.
3. On `busy`, look for the header `Retry-After`, a whole number of seconds:
   - **With it,** Tamago is reading the script. Wait that many seconds, then send the request with `script_hash`.
   - **Without it, or with 0,** Tamago has not begun. Wait one second, then send the same body again, `script` included.

   A later request of a sensor visit, a preload and a call for usage go again as they were in both cases, and only on `busy`.
4. Before each wait, look at the time limit. When the wait would end after it, hand `busy` to the program at once.
5. Hand every other failure to the program at once.

**A request that got no answer is not sent again.** Tamago may have generated the payload and counted it, so a second try can cost a second request. Hand "no answer" to the program as its own failure. An answer that is not Tamago's JSON, such as a proxy's error page, is "no answer" too.

## Failures

A failure has a status other than 200 and the body `{"error":{"code":"…","message":"…"}}`. Decide by `code`, and show `message` to a person: it often names the exact reason.

| Code | Status | What it means | What to do |
|---|---|---|---|
| `bad_request` | 400 | The request is not as Tamago takes it | Change what `message` names. The same request fails again |
| `api_key_refused` | 401 | The API key is missing, unknown, paused or deleted, or its customer is paused or banned | Stop. The customer looks at the API key on the dashboard |
| `out_of_requests` | 402 | No remaining requests, or the usage limit is reached | Stop. The customer buys requests or raises the limit |
| `site_not_on_allow_list` | 403 | This API key may not be used for the site of `page_url` | Stop. The customer asks for the site on the dashboard |
| `not_found` | 404 | Tamago has no such address, or not with this method | Compare the address and the method with this skill |
| `page_not_profiled` | 422 | Tamago does not know this page. For sensor, the first request had no input lists | For sensor, send `page_inputs` and `page_inputs_later`. For reese84, see [reese84.md](reese84.md#when-a-visit-fails) |
| `script_not_handled` | 422 | Tamago cannot read this script | Check that `script` is what the site served. If it is, the customer writes to support@tamagoapi.com |
| `send_the_whole_script` | 422 | Tamago does not know this `script_hash` | Send the request again with `script`: step 2 of the fast way |
| `busy` | 503 | Tamago cannot answer now | Try again: step 3 of the fast way |

Only `send_the_whole_script` and `busy` are sent again; every other failure, a `code` that is not in this table included, is handed on with its `message` and status, and is not sent again.
