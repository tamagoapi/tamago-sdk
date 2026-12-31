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
