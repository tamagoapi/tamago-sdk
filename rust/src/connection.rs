use std::error::Error;
use std::time::Duration;

use reqwest::header::{CONTENT_ENCODING, CONTENT_TYPE, HeaderMap, HeaderValue, RETRY_AFTER};
use reqwest::{Client, Method, redirect, retry};
use serde::de::DeserializeOwned;
use tokio::sync::OnceCell;
use tokio::time::{Instant, sleep_until, timeout_at};

use crate::Failure;
use crate::rules::{HeldRules, ServedRules};

pub(crate) const RULES: &str = "/v1/page-parsing-rules?form=1";
const BETWEEN_TWO_SIGNS_OF_LIFE: Duration = Duration::from_secs(30);

type Answer = (u16, Option<Duration>, Vec<u8>);

pub(crate) struct Connection {
    pub(crate) rules: HeldRules,
    client: Result<Client, String>,
    address: String,
    opened: OnceCell<()>,
}

impl Connection {
    pub(crate) fn new(api_key: &str, address: String) -> Self {
        Self {
            rules: HeldRules::none_yet(),
            client: client(api_key),
            address,
            opened: OnceCell::new(),
        }
    }

    pub(crate) async fn open(&self, deadline: Instant) {
        self.opened
            .get_or_init(|| self.ask_for_the_rules(deadline))
            .await;
    }

    pub(crate) async fn keep_the_rules_new(&self, every: Duration, time_limit: Duration) {
        self.open(Instant::now() + time_limit).await;
        loop {
            let due = self.rules.asked_at() + every;
            if Instant::now() < due {
                sleep_until(due).await;
            } else {
                let deadline = Instant::now() + time_limit.min(every);
                self.ask_for_the_rules(deadline).await;
            }
        }
    }

    async fn ask_for_the_rules(&self, deadline: Instant) {
        self.rules.are_asked_for_now();
        let asking = self.send(Method::GET, RULES, None);
        if let Ok(ServedRules(rules)) = in_time(deadline, asking).await {
            self.rules.keep(rules);
        }
    }

    pub(crate) async fn ask<A: DeserializeOwned>(
        &self,
        deadline: Instant,
        method: Method,
        path: &str,
        body: Option<Vec<u8>>,
    ) -> Result<A, Failure> {
        let asking = async {
            self.open(deadline).await;
            self.send(method, path, body).await
        };
        in_time(deadline, asking).await
    }

    async fn send(
        &self,
        method: Method,
        path: &str,
        body: Option<Vec<u8>>,
    ) -> Result<Answer, String> {
        let client = self.client.as_ref().map_err(Clone::clone)?;
        let mut request = client.request(method, format!("{}{path}", self.address));
        if let Some(body) = body {
            request = request
                .header(CONTENT_TYPE, "application/json")
                .header(CONTENT_ENCODING, "zstd")
                .body(body);
        }
        let answer = request.send().await.map_err(whole_reason)?;
        let status = answer.status().as_u16();
        let retry_after = seconds_named(answer.headers());
        let body = answer.bytes().await.map_err(whole_reason)?;
        Ok((status, retry_after, body.into()))
    }
}

async fn in_time<A: DeserializeOwned>(
    deadline: Instant,
    asking: impl Future<Output = Result<Answer, String>>,
) -> Result<A, Failure> {
    let (status, retry_after, answer) = timeout_at(deadline, asking)
        .await
        .map_err(|_| Failure::no_answer("the time limit passed"))?
        .map_err(Failure::no_answer)?;
    if status == 200 {
        serde_json::from_slice(&answer).map_err(|_| Failure::not_from_tamago(status))
    } else {
        Err(Failure::from_tamago(status, retry_after, &answer))
    }
}

fn client(api_key: &str) -> Result<Client, String> {
    let mut api_key = HeaderValue::from_str(api_key)
        .map_err(|_| "the API key holds a letter that no API key has, such as a line break")?;
    api_key.set_sensitive(true);
    Client::builder()
        .default_headers(HeaderMap::from_iter([(
            "x-api-key".parse().map_err(|_| "x-api-key")?,
            api_key,
        )]))
        .redirect(redirect::Policy::none())
        .retry(retry::never())
        .pool_idle_timeout(None)
        .http2_keep_alive_interval(BETWEEN_TWO_SIGNS_OF_LIFE)
        .http2_keep_alive_while_idle(true)
        .build()
        .map_err(whole_reason)
}

fn seconds_named(headers: &HeaderMap) -> Option<Duration> {
    let seconds = headers.get(RETRY_AFTER)?.to_str().ok()?.parse().ok()?;
    (seconds > 0).then(|| Duration::from_secs(seconds))
}

fn whole_reason(error: reqwest::Error) -> String {
    let mut reason = error.to_string();
    let mut deeper = error.source();
    while let Some(cause) = deeper {
        reason = format!("{reason}: {cause}");
        deeper = cause.source();
    }
    reason
}
