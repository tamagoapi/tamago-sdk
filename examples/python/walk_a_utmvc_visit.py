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
