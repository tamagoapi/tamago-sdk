# Names and failures

The SDK has the same names in Rust, Go, Python and TypeScript, each with its
language's own capital letters: `start_visit` in Rust and Python is
`StartVisit` in Go and `startVisit` in TypeScript.

Version 0.1.1 has what sensor needs. What this page says about reese84 and utmvc
is not in a published version yet. `is_done` is not in 0.1.0.

## What you call

| Name | Takes | Gives |
|---|---|---|
| `Tamago` | the API key. If you want: `address` (else `https://api.tamagoapi.com`) and `time_limit` (else 30 seconds for one call, waiting for `busy` included, and 60 seconds for a reese84 call) | what every call is made on |
| `sensor` | the fields of `/v1/sensor`. If you give only `script_hash`, you hear `send_the_whole_script` as a failure | `payload` and `context` |
| `reese84` | the fields of `/v1/reese84`. If you give only `script_hash`, you hear `send_the_whole_script` as a failure | `payload` |
| `utmvc` | the fields of `/v1/utmvc` | `payload` |
| `preload` | `protection`, `page_url`, `script` | nothing: when it returns, the script is ready |
| `usage` | nothing | `remaining`, and `used` for each vendor |
| `page_parsing_rules` | nothing | the page-parsing rules as Tamago served them |
| `start_visit` | `protection`, `page_url`, `page`, `user_agent`, and for sensor `ip` | a visit, and its first step |
| `script_fetched`, on a visit | `script`, and for sensor and utmvc `cookies` in the order you hold them | the next step |
| `payload_sent`, on a sensor visit | `cookies`, as they are after the site's answer | the next step |
| `is_done`, on a sensor visit | `cookies`, as they are after the site's answer | whether the visit needs no more payloads. It asks Tamago for nothing and counts nothing |
| `payload_sent`, on a reese84 visit | the site's answer | the next step |

The fields of `/v1/sensor` are `page_url`, `user_agent`, `abck`, `bm_sz` and
`ip`. The first request of a visit also has `script_url`, `script` or
`script_hash`, and `page_inputs` with `page_inputs_later`. Each later one has
`context` instead.

The fields of `/v1/reese84` are `page_url`, `user_agent`, `script_url`, and
`script` or `script_hash`.

The fields of `/v1/utmvc` are `user_agent`, `script`, always the whole text, and
`session_ids`, a list of 1 to 8 cookie values.

In Go, `script_fetched` takes the cookies by name, in a map that has no order. Its
`ScriptFetchedInOrder` takes them as a list, and a utmvc visit needs that one.
Go's `PayloadSent` takes cookies too, so a reese84 visit hands the site's answer
to `PayloadSentWithAnswer`.

A visit's steps. A sensor visit goes from `fetch_script` to `send_payload`, again
until `done`. A utmvc visit goes from `fetch_script` to `set_cookie`, its last step.
A reese84 visit goes from `fetch_script` to `send_payload` to `set_cookie`, its last
step:

| Step | Holds | What you do |
|---|---|---|
| `fetch_script` | `url` | fetch that script, then call `script_fetched` |
| `send_payload` | `url`, `method`, `content_type`, `body` | send that to the site, then call `payload_sent` |
| `set_cookie` | `name`, `value`, and for utmvc `then_fetch` with `url` and `method`; for reese84 `domain` and `renew_in_seconds` | set that cookie for the site, then at once make the request of `then_fetch`, which carries it. Without a `then_fetch` there is no such request |
| `done` | nothing | the visit needs no more payloads |

One utmvc script gives one payload. A later page with a utmvc script is a visit of
its own, and its payload counts too. The SDK cannot tell you whether the site
accepted a utmvc payload.

Renewing a reese84 cookie is your call: start the same visit again. That counts
one payload. The SDK starts nothing by itself. An answer with no cookie in it is
`not_found_on_page`, which names what is missing, and the SDK asks for no other
payload.

You make every request to the site yourself. The SDK talks only to Tamago.

## Failures

Each code Tamago answers with is a kind of its own. It has its code, one
sentence (`message`) and its `status`.

| Kind | Status | When |
|---|---|---|
| `api_key_refused` | 401 | The API key is missing, unknown, paused or deleted, or its customer is paused or banned |
| `out_of_requests` | 402 | No remaining requests, or a usage limit is reached |
| `site_not_on_allow_list` | 403 | The site is not on your allow list |
| `not_found` | 404 | Tamago has no such address |
| `bad_request` | 400 | The request is not as Tamago takes it. The sentence says what to change |
| `script_not_handled` | 422 | Tamago does not handle this script |
| `send_the_whole_script` | 422 | Tamago does not know this script hash |
| `page_not_profiled` | 422 | Tamago does not know this page. For sensor, that is also when you sent no `page_inputs` |
| `busy` | 503 | Try again later. `retry_after` has the seconds to wait, when Tamago names them. 0 seconds count as none named |

The SDK adds four:

| Kind | When |
|---|---|
| `no_answer` | No answer arrived, or what arrived is not Tamago's, such as an error page of a server in between. Tamago may have counted a payload, so the SDK does not ask again |
| `not_found_on_page` | A page-parsing rule finds nothing on the page or in the cookies, or fewer or more cookies than it takes, or a reese84 site's answer holds no cookie. `missing` names what is missing |
| `update_the_sdk` | The page-parsing rules have a form this version does not know, or the rules of the protection you asked for have a kind it does not know. Every other protection goes on |
| `other` | A `code` this version does not know, handed on with its sentence and its status, so a new code never breaks your caller |

The SDK tries again by itself on `busy` only, and only within your time limit.
It waits the seconds Tamago names, or 1 second when Tamago names none or 0.
