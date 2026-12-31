# Tamago for Python

The Python package of the [Tamago API](https://tamagoapi.com), `tamagoapi`.

```sh
pip install tamagoapi
```

Version 0.1.0 covers sensor only. The other protections follow in later versions.

Tested on Python 3.11, 3.12, 3.13, 3.14 and 3.15.

## Walk a visit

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

## Failures

Each failure is an exception of its own, all under `Failure`. Their names are
those of [the list of failures](https://github.com/tamagoapi/tamago-sdk/blob/main/NAMES.md#failures) with capital letters:
`out_of_requests` is `OutOfRequests`. Each has `message`, and those Tamago
answered with also have `status` and `code`. `NotFoundOnPage` names in `missing`
the rule that finds nothing on the page or in your cookies. `UpdateTheSdk` means
that this version cannot read the rules of the protection you asked for; the
other calls go on working.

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
for one call. To change it, write `Tamago(api_key, time_limit=10)`.
