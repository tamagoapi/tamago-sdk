use std::collections::HashMap;
use std::time::Duration;

use reqwest::header::{CONTENT_TYPE, COOKIE, SET_COOKIE};
use reqwest::{Client, RequestBuilder};
use tamagoapi::{SiteAnswer, Step, Tamago, VisitRequest};
use tokio::time::sleep;

type Problem = Box<dyn std::error::Error>;
type Cookies = HashMap<String, String>;

const PAGE_URL: &str = "https://www.example.com/";
const USER_AGENT: &str = "the user agent you send to the site";

#[tokio::main]
async fn main() -> Result<(), Problem> {
    let tamago = Tamago::new(std::env::var("TAMAGO_API_KEY")?);
    let site = Client::builder().user_agent(USER_AGENT).build()?;
    let mut cookies = Cookies::new();

    preload_the_script(&tamago, &site, &mut cookies).await?;
    let seconds = walk_a_visit(&tamago, &site, &mut cookies).await?;
    println!("The cookie is set. Its renewal is due in {seconds} s.");

    sleep(Duration::from_secs(seconds)).await;
    walk_a_visit(&tamago, &site, &mut cookies).await?;
    println!("The cookie is renewed.");
    Ok(())
}

fn visit_to(page: &str) -> VisitRequest<'_> {
    VisitRequest {
        protection: "reese84",
        page_url: PAGE_URL,
        page,
        user_agent: USER_AGENT,
        ..VisitRequest::default()
    }
}

async fn preload_the_script(
    tamago: &Tamago,
    site: &Client,
    cookies: &mut Cookies,
) -> Result<(), Problem> {
    let page = ask_the_site(site.get(PAGE_URL), cookies).await?;
    let (_, step) = tamago.start_visit(visit_to(&page)).await?;
    if let Step::FetchScript { url, .. } = step {
        let script = ask_the_site(site.get(url), cookies).await?;
        tamago.preload("reese84", PAGE_URL, &script).await?;
    }
    Ok(())
}

async fn walk_a_visit(
    tamago: &Tamago,
    site: &Client,
    cookies: &mut Cookies,
) -> Result<u64, Problem> {
    let page = ask_the_site(site.get(PAGE_URL), cookies).await?;
    let (mut visit, mut step) = tamago.start_visit(visit_to(&page)).await?;
    loop {
        step = match step {
            Step::FetchScript { url, .. } => {
                let script = ask_the_site(site.get(url), cookies).await?;
                visit.script_fetched(&script, &*cookies).await?
            }
            Step::SendPayload {
                url,
                method,
                content_type,
                body,
                ..
            } => {
                let mut request = site.request(method.parse()?, url).body(body);
                if !content_type.is_empty() {
                    request = request.header(CONTENT_TYPE, content_type);
                }
                let answer = ask_the_site(request, cookies).await?;
                visit.payload_sent(SiteAnswer(&answer)).await?
            }
            Step::SetCookie {
                name,
                value,
                renew_in_seconds,
                ..
            } => {
                cookies.insert(name, value);
                return Ok(renew_in_seconds.ok_or("The site named no time to renew.")?);
            }
            _ => return Err("This caller does not know the step.".into()),
        };
    }
}

async fn ask_the_site(request: RequestBuilder, cookies: &mut Cookies) -> Result<String, Problem> {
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
