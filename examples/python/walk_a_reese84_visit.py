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
