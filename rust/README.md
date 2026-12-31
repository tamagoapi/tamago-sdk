# Tamago SDK for Rust

Walk a visit with the [Tamago API](https://tamagoapi.com), from the page to its
last step, or get one payload with one call.

```sh
cargo add tamagoapi
```

The code in this folder covers sensor and utmvc. The published version may be
older: 0.1.1 covers sensor only. The other protections follow in later versions.
Tested on Rust 1.101.0, the newest stable version, and used with `tokio`.
The examples also need `cargo add tokio --features macros,rt-multi-thread`, and
the first one `cargo add reqwest`.

## Walk a visit

You fetch the page and hand it over. Each `Step` then says what to do next,
until `Done`, or for utmvc until `SetCookie`. You make every request to the site yourself, with the HTTP client
you like, and hand over the cookies you hold. The SDK reads the page and talks
only to Tamago.

This is [an example the tests run](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/rust/walk_a_visit.rs).
It reads your API key from `TAMAGO_API_KEY`.

```rust,no_run
use std::collections::HashMap;

use reqwest::header::{CONTENT_TYPE, COOKIE, SET_COOKIE};
use reqwest::{Client, RequestBuilder};
use tamagoapi::{Step, Tamago, VisitRequest};

type Problem = Box<dyn std::error::Error>;

const PAGE_URL: &str = "https://www.example.com/";
const USER_AGENT: &str = "the user agent you send to the site";
const MOST_PAYLOADS: usize = 5;

#[tokio::main]
async fn main() -> Result<(), Problem> {
    let tamago = Tamago::new(std::env::var("TAMAGO_API_KEY")?);
    let site = Client::builder().user_agent(USER_AGENT).build()?;
    let mut cookies = HashMap::new();

    let page = ask_the_site(site.get(PAGE_URL), &mut cookies).await?;
    let (mut visit, mut step) = tamago
        .start_visit(VisitRequest {
            protection: "sensor",
            page_url: PAGE_URL,
            page: &page,
            user_agent: USER_AGENT,
            ip: Some("203.0.113.7"),
        })
        .await?;

    let mut payloads = 0;
    loop {
        step = match step {
            Step::FetchScript { url, .. } => {
                let script = ask_the_site(site.get(url), &mut cookies).await?;
                visit.script_fetched(&script, &cookies).await?
            }
            Step::SendPayload {
                url,
                method,
                content_type,
                body,
                ..
            } => {
                let request = site.request(method.parse()?, url);
                let request = request.header(CONTENT_TYPE, content_type).body(body);
                ask_the_site(request, &mut cookies).await?;
                payloads += 1;
                if payloads >= MOST_PAYLOADS && !visit.is_done(&cookies) {
                    return Err("The site still asks for more payloads.".into());
                }
                visit.payload_sent(&cookies).await?
            }
            Step::Done => break,
            _ => return Err("This caller does not know the step.".into()),
        };
    }
    println!("The visit is done after {payloads} payloads.");
    Ok(())
}

async fn ask_the_site(
    request: RequestBuilder,
    cookies: &mut HashMap<String, String>,
) -> Result<String, Problem> {
    let sent: Vec<String> = cookies.iter().map(|(n, v)| format!("{n}={v}")).collect();
    let answer = request.header(COOKIE, sent.join("; ")).send().await?;
    for cookie in answer.headers().get_all(SET_COOKIE) {
        let cookie = cookie.to_str()?.split(';').next().unwrap_or_default();
        if let Some((name, value)) = cookie.split_once('=') {
            cookies.insert(name.trim().to_owned(), value.trim().to_owned());
        }
    }
    Ok(answer.error_for_status()?.text().await?)
}
```

- Sensor needs `ip`, though its type is an `Option`: without it Tamago answers
  `bad_request`. It is the public address the site sees you at, the proxy's when
  you use one. The one here is made up: make yours a setting of your program.
- Each payload uses one of your requests, and the SDK never ends a visit by
  itself. Set your own limit, as `MOST_PAYLOADS` does here.
- `payload_sent` asks for the next payload unless the visit is done. At your limit,
  ask `is_done` first: it uses none of your requests. Version 0.1.0 does not
  have it.
- After a failure, you can make the same call on the visit again.
- Keep a `_` arm in your `match`, because a later version can add a step.

## Walk a utmvc visit

A utmvc visit takes one payload, and you set it as a cookie. This is
[an example the tests run](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/rust/walk_a_utmvc_visit.rs).
It reads your API key from `TAMAGO_API_KEY`.

```rust,no_run
use reqwest::header::{COOKIE, SET_COOKIE};
use reqwest::{Client, RequestBuilder};
use tamagoapi::{Step, Tamago, VisitRequest};

type Problem = Box<dyn std::error::Error>;
type Cookies = Vec<(String, String)>;

const PAGE_URL: &str = "https://www.example.com/";
const USER_AGENT: &str = "the user agent you send to the site";

#[tokio::main]
async fn main() -> Result<(), Problem> {
    let tamago = Tamago::new(std::env::var("TAMAGO_API_KEY")?);
    let site = Client::builder().user_agent(USER_AGENT).build()?;
    let mut cookies = Cookies::new();

    let page = ask_the_site(site.get(PAGE_URL), &mut cookies).await?;
    let (mut visit, mut step) = tamago
        .start_visit(VisitRequest {
            protection: "utmvc",
            page_url: PAGE_URL,
            page: &page,
            user_agent: USER_AGENT,
            ..VisitRequest::default()
        })
        .await?;

    loop {
        step = match step {
            Step::FetchScript { url, .. } => {
                let script = ask_the_site(site.get(url), &mut cookies).await?;
                let held = cookies.iter().map(|(name, value)| (name, value));
                visit.script_fetched(&script, held).await?
            }
            Step::SetCookie {
                name,
                value,
                then_fetch,
                ..
            } => {
                set_cookie(&mut cookies, &name, &value);
                if let Some(next) = then_fetch {
                    let request = site.request(next.method.parse()?, next.url);
                    ask_the_site(request, &mut cookies).await?;
                }
                break;
            }
            _ => return Err("This caller does not know the step.".into()),
        };
    }
    println!("The cookie is set.");
    Ok(())
}

async fn ask_the_site(request: RequestBuilder, cookies: &mut Cookies) -> Result<String, Problem> {
    let sent: Vec<String> = cookies.iter().map(|(n, v)| format!("{n}={v}")).collect();
    let answer = request.header(COOKIE, sent.join("; ")).send().await?;
    for cookie in answer.headers().get_all(SET_COOKIE) {
        let cookie = cookie.to_str()?.split(';').next().unwrap_or_default();
        if let Some((name, value)) = cookie.split_once('=') {
            set_cookie(cookies, name.trim(), value.trim());
        }
    }
    Ok(answer.error_for_status()?.text().await?)
}

fn set_cookie(cookies: &mut Cookies, name: &str, value: &str) {
    match cookies.iter_mut().find(|(held, _)| held == name) {
        Some((_, held)) => *held = value.to_owned(),
        None => cookies.push((name.to_owned(), value.to_owned())),
    }
}
```

- Hand over all the cookies you hold for the site, in the order the site set them.
  A `HashMap` keeps no order, so keep them in a list, as `set_cookie` does here.
- `SetCookie` is the visit's last step. Set the cookie for the host of your page,
  then at once make the request of `then_fetch`, which carries it.
- The SDK cannot tell you whether the site accepted the payload: the site gives no
  sign.
- Each script uses one of your requests. A later page with a utmvc script is a visit
  of its own.

## Get a payload

For a caller that reads the site's pages itself.
This is [an example the tests run](https://github.com/tamagoapi/tamago-sdk/blob/main/examples/rust/get_a_payload.rs).
It reads your API key from `TAMAGO_API_KEY` and the site's script from
`script.js`. You fetch the page and the script yourself. `ip` is needed here too:
the public address the site sees you at.

```rust,no_run
use tamagoapi::{Failure, SensorRequest, Tamago};

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let tamago = Tamago::new(std::env::var("TAMAGO_API_KEY")?);
    let script = std::fs::read_to_string("script.js")?;

    let asked = tamago
        .sensor(SensorRequest {
            page_url: "https://www.example.com/",
            user_agent: "the user agent you fetched the page with",
            abck: "the _abck cookie the site set",
            bm_sz: "the bm_sz cookie the site set",
            ip: Some("203.0.113.7"),
            script_url: Some("https://www.example.com/made-up/script.js"),
            script: Some(&script),
            page_inputs: Some("11,-17,18,20,97,197,24;"),
            page_inputs_later: Some("11,-17,18,20,97,197,24;"),
            ..SensorRequest::default()
        })
        .await;

    match asked {
        Ok(answer) => println!("{}", answer.payload),
        Err(Failure::OutOfRequests { .. }) => println!("Buy more requests first."),
        Err(failure) => return Err(failure.into()),
    }
    Ok(())
}
```

For utmvc, call `utmvc` with a `UtmvcRequest`: `user_agent`, `script` and
`session_ids`, the values of the site's session cookies in the order you hold them.

## What it does for you

- Make one `Tamago` and keep it: it opens one connection and uses it for every
  call. A clone shares that connection.
- For sensor it sends the script hash first, and the whole script only when Tamago
  asks. For utmvc it always sends the whole script.
- On `busy` it waits and asks again, within your time limit of 30 seconds.
  `Tamago::with_settings` takes another limit or address.
- It asks Tamago for the page-parsing rules when you make `Tamago`, and every
  five minutes after that until you drop the last clone. The next visit uses the
  new rules, with no restart. No call waits for newer ones.
  `page_parsing_rules` hands them to you.
- `preload` gets a script ready before you need a payload, and `usage` shows
  your remaining requests.

## When a call fails

You get a `Failure`, an enum with one kind for each
[failure the SDK names](https://github.com/tamagoapi/tamago-sdk/blob/main/NAMES.md).
Keep a `_` arm in your `match`, because a later version can add a kind. For
`NoAnswer`, `source` says why no answer came. An answer that is not Tamago's,
such as an error page of a server in between, is `NoAnswer` too.

`NotFoundOnPage` names in `missing` the rule that finds nothing on the page or
in your cookies. `UpdateTheSdk` means that this version cannot read the rules
for the protection you asked for. `sensor`, `utmvc`, `preload` and `usage` go on
working.

Printing a `Tamago`, a visit, a step, a request, an answer or a failure shows
no API key, cookie, page or script.
