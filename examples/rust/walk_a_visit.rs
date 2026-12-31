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
