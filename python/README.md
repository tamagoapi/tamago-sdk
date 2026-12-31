# Tamago for Python

The Python package of the [Tamago API](https://tamagoapi.com), `tamagoapi`.

```sh
pip install tamagoapi
```

The code in this folder covers sensor, utmvc and reese84. The published version may
be older: 0.1.1 covers sensor only.

Tested on Python 3.11, 3.12, 3.13, 3.14 and 3.15.

## Walk a sensor visit

You fetch the page and hand it over. Each step then says what to do next, until
`Done`. You make every request to the site yourself, with the HTTP client you
like, and hand over the cookies you hold. The SDK reads the page and talks only
to Tamago. This is [an example](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/python/walk_a_visit.py) the tests run.

```python
import os

import httpx

from tamagoapi import Done, FetchScript, SendPayload, Tamago

PAGE_URL = "https://www.example.com/"
USER_AGENT = "the user agent you send to the site"
MOST_PAYLOADS = 5

with (
    Tamago(os.environ["TAMAGO_API_KEY"]) as tamago,
    httpx.Client(headers={"user-agent": USER_AGENT}) as site,
):
    page = site.get(PAGE_URL).raise_for_status()
    visit, step = tamago.start_visit(
        protection="sensor",
        page_url=PAGE_URL,
        page=page.text,
        user_agent=USER_AGENT,
        ip="203.0.113.7",
    )
    payloads = 0
    while step != Done():
        match step:
            case FetchScript(url):
                script = site.get(url).raise_for_status()
                step = visit.script_fetched(script.text, site.cookies)
            case SendPayload(url, method, content_type, body):
                headers = {"content-type": content_type}
                site.request(method, url, content=body, headers=headers).raise_for_status()
                payloads += 1
                if payloads >= MOST_PAYLOADS and not visit.is_done(site.cookies):
                    raise SystemExit("The site still asks for more payloads.")
                step = visit.payload_sent(site.cookies)
            case _:
                raise SystemExit("This caller does not know the step.")

print(f"The visit is done after {payloads} payloads.")
```

- Sensor needs `ip`, even though Python lets you leave it out: without it Tamago
  answers `bad_request`. It is the public address the site sees you at, the
  proxy's when you use one. The one here is made up: make yours a setting of your
  program.
- Each payload uses one of your requests, and the SDK never ends a visit by
  itself. Set your own limit, as `MOST_PAYLOADS` does here.
- `payload_sent` asks for the next payload unless the visit is done. At your limit,
  ask `is_done` first: it uses none of your requests. Version 0.1.0 does not
  have it.
- `cookies` is any mapping from a name to a value, such as a `dict`.
- After a failure, you can make the same call on the visit again.
- The SDK asks Tamago for the page-parsing rules when you make `Tamago`, and
  every five minutes after that. The next visit uses the new rules, with no
  restart. No call waits for newer ones. `page_parsing_rules` hands them to you.
- That asking ends, and the connection closes, when you leave the `with` block
  or call `close`. Do that after your last call. A program can also end without it.

## Walk a utmvc visit

A utmvc visit has two steps, and ends with the second. `script_fetched` gives
`SetCookie`: set that cookie, then at once make the request of its `then_fetch`,
which carries the cookie. This is [an example](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/python/walk_a_utmvc_visit.py) the
tests run. Start it with the address of your page.

```python
import os
import sys

import httpx

from tamagoapi import Tamago

PAGE_URL = sys.argv[1]
USER_AGENT = "the user agent you send to the site"

with (
    Tamago(os.environ["TAMAGO_API_KEY"]) as tamago,
    httpx.Client(headers={"user-agent": USER_AGENT}) as site,
):
    page = site.get(PAGE_URL).raise_for_status()
    visit, fetch_script = tamago.start_visit(
        protection="utmvc", page_url=PAGE_URL, page=page.text, user_agent=USER_AGENT
    )
    script = site.get(fetch_script.url).raise_for_status()
    set_cookie = visit.script_fetched(script.text, site.cookies)
    site.cookies.set(set_cookie.name, set_cookie.value, domain=page.url.host)
    then_fetch = set_cookie.then_fetch
    site.request(then_fetch.method, then_fetch.url)

print("The cookie is set, and the site got the request that carries it.")
```

- Hand over all the cookies you hold for the site, in the order you hold them.
  The SDK sends the values of those the page-parsing rules name.
- One script gives one payload, which uses one of your requests. A later page
  with a utmvc script is a visit of its own.
- The SDK cannot tell you whether the site accepted the payload.
- utmvc needs no `ip`, and the whole script is sent each time: `preload` does
  not take it.

## Walk a reese84 visit

A reese84 visit has three steps, and ends with the third. `script_fetched` gives
`SendPayload`, and `payload_sent` takes the body of the site's answer and gives
`Reese84SetCookie`: the cookie, its `domain` and the seconds until it has to be
renewed. This is [an example](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/python/walk_a_reese84_visit.py) the tests
run. It preloads the script, walks a visit and renews the cookie once. Start it with
the address of your page.

```python
import os
import sys
import time

import httpx

from tamagoapi import Reese84SetCookie, Tamago

PAGE_URL = sys.argv[1]
USER_AGENT = "the user agent you send to the site"


def walk_a_visit(tamago: Tamago, site: httpx.Client, *, preload: bool) -> Reese84SetCookie:
    page = site.get(PAGE_URL).raise_for_status()
    visit, fetch_script = tamago.start_visit(
        protection="reese84", page_url=PAGE_URL, page=page.text, user_agent=USER_AGENT
    )
    script = site.get(fetch_script.url).raise_for_status().text
    if preload:
        tamago.preload(protection="reese84", page_url=PAGE_URL, script=script)
    send = visit.script_fetched(script)
    answer = site.request(send.method, send.url, content=send.body).raise_for_status()
    set_cookie = visit.payload_sent(answer.text)
    site.cookies.set(set_cookie.name, set_cookie.value, domain=set_cookie.domain or "")
    return set_cookie


with (
    Tamago(os.environ["TAMAGO_API_KEY"]) as tamago,
    httpx.Client(headers={"user-agent": USER_AGENT}) as site,
):
    set_cookie = walk_a_visit(tamago, site, preload=True)
    if set_cookie.renew_in_seconds is None:
        raise SystemExit("The cookie is set. The site does not say when to renew it.")
    print(f"The cookie is set. It is renewed in {set_cookie.renew_in_seconds} seconds.")
    time.sleep(set_cookie.renew_in_seconds)
    walk_a_visit(tamago, site, preload=False)

print("The cookie is renewed.")
```

- `page_url` must be, letter for letter, the address of a page Tamago has recorded.
  For any other you hear `PageNotProfiled`.
- To renew the cookie, walk the same visit again. That uses one more of your
  requests. The SDK starts nothing by itself.
- `SendPayload` has an empty `content_type` here: send the request without that header.
- When the site's answer holds no cookie, you hear `NotFoundOnPage` with `missing`
  `token_cookie`. The SDK asks for no other payload.
- `domain` and `renew_in_seconds` are `None` when the site's answer does not say them.
- Tamago has to read a script version it has not met, which can take some seconds.
  Preloading a new script takes that wait out of the visit, and uses none of your
  requests.
- reese84 needs no `ip` and none of your cookies.

## Get one payload

For a caller that reads the site's pages itself. Every value below is made up.
Yours come from the site's page, its cookies and your own caller. This is
[an example](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/python/payload.py) the tests run.

```python
import os

from tamagoapi import Tamago

script = "var madeUpSensorScript = 1;"

tamago = Tamago(os.environ["TAMAGO_API_KEY"])
answer = tamago.sensor(
    page_url="https://www.example.com/",
    user_agent="Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) "
    "Chrome/155.0.0.0 Safari/537.36",
    abck="made-up-abck",
    bm_sz="made-up-bm-sz",
    ip="203.0.113.7",
    script_url="https://www.example.com/made-up/script.js",
    script=script,
    page_inputs="11,-17,18,20,97,197,24;",
    page_inputs_later="11,-17,18,20,97,197,24;",
)
print(answer.payload)
```

- `ip` is needed here too: the public address the site sees you at.
- Make one `Tamago` and keep it. It opens one connection at once, keeps it for
  every call, and any number of threads may call it at the same moment.
- Give the whole `script` each time. The SDK sends its script hash, and the
  script itself only when Tamago asks for it.
- For each later payload of the visit, give the `context` of the answer before
  in place of `script_url`, `script`, `page_inputs` and `page_inputs_later`.
- `preload` hands Tamago a script before you need its first payload, and `usage`
  gives your remaining and used requests.

For utmvc, call `utmvc` with `user_agent`, `script`, always the whole text, and
`session_ids`, a list of 1 to 8 cookie values. The answer has `payload`.

For reese84, call `reese84` with `page_url`, `user_agent`, `script_url` and `script`,
the whole text. The answer has `payload`, which is the whole body you send to the site.

## Failures

Each failure is an exception of its own, all under `Failure`. Their names are
those of [the list of failures](https://github.com/tamagoapi/tamago-sdk/blob/main/NAMES.md#failures) with capital letters:
`out_of_requests` is `OutOfRequests`. Each has `message`, and those Tamago
answered with also have `status` and `code`. `NotFoundOnPage` names in `missing`
the rule that finds nothing on the page, in your cookies or in the site's answer.
`UpdateTheSdk` means that this version cannot read the rules of the protection you
asked for; the other calls go on working.

```python
from tamagoapi import Busy, Failure

try:
    remaining = tamago.usage().remaining
except Busy as busy:
    print("Tamago stayed busy, and names these seconds:", busy.retry_after)
except Failure as failure:
    print("No remaining requests to show:", failure)
```

The SDK tries again on `busy` alone, within `time_limit`, which is 30 seconds
for one call, and 60 for `reese84` and for preloading a reese84 script. To change it
for every call, write `Tamago(api_key, time_limit=10)`.

A call that waits holds up no call of another thread. An exception raised in the
waiting thread, such as the `KeyboardInterrupt` of Ctrl+C, ends the call, and the SDK
sends nothing more for it.
