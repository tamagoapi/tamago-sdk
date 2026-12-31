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
