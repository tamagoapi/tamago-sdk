use std::collections::BTreeMap;
use std::fmt;

use reqwest::Url;
use serde::Deserialize;
use serde_json::Value;

use crate::rules::{
    AnswerTo, HostOf, PayloadUrl, Reese84Done, Reese84Post, Reese84Rules, SentPayload, TokenCookie,
};
use crate::{Failure, Step, Tamago};

#[derive(Clone, Copy, Default)]
pub struct Reese84Request<'a> {
    pub page_url: &'a str,
    pub user_agent: &'a str,
    pub script_url: &'a str,
    pub script: Option<&'a str>,
    pub script_hash: Option<&'a str>,
}

#[derive(Clone, Deserialize)]
#[non_exhaustive]
pub struct Reese84Answer {
    pub payload: String,
}

pub(crate) struct Reese84Visit {
    rules: Reese84Rules,
    page_url: String,
    user_agent: String,
    script_url: String,
    payload_url: String,
    is_done: bool,
}

impl<'a> Reese84Request<'a> {
    pub(crate) fn fields(&self) -> BTreeMap<&'static str, &'a str> {
        [
            ("page_url", Some(self.page_url)),
            ("user_agent", Some(self.user_agent)),
            ("script_url", Some(self.script_url)),
            ("script", self.script),
            ("script_hash", self.script_hash),
        ]
        .into_iter()
        .filter_map(|(name, value)| Some((name, value?)))
        .collect()
    }
}

impl Reese84Visit {
    pub(crate) fn start(
        rules: Reese84Rules,
        page_url: &str,
        user_agent: &str,
        script_url: &str,
    ) -> Result<Self, Failure> {
        let payload_url = payload_url(&rules.payload_post, page_url, script_url)
            .ok_or_else(|| Failure::not_found_on_page("payload_post"))?;
        Ok(Self {
            rules,
            page_url: page_url.to_owned(),
            user_agent: user_agent.to_owned(),
            script_url: script_url.to_owned(),
            payload_url,
            is_done: false,
        })
    }

    pub(crate) async fn script_fetched(
        &self,
        tamago: &Tamago,
        script: &str,
    ) -> Result<Step, Failure> {
        let request = Reese84Request {
            page_url: &self.page_url,
            user_agent: &self.user_agent,
            script_url: &self.script_url,
            script: Some(script),
            script_hash: None,
        };
        let answer = tamago.reese84(request).await?;
        let Reese84Post::PostPayloadAsJson {
            method,
            body: SentPayload::Payload,
            ..
        } = &self.rules.payload_post;
        Ok(Step::SendPayload {
            url: self.payload_url.clone(),
            method: method.clone(),
            content_type: String::new(),
            body: answer.payload,
        })
    }

    pub(crate) fn payload_sent(&mut self, site_answer: &str) -> Result<Step, Failure> {
        let answer: Value = serde_json::from_str(site_answer).unwrap_or_default();
        let cookie = cookie_in(&answer, &self.rules.token_cookie);
        let Reese84Done::JsonAnswerHas {
            answer_to: AnswerTo::PayloadPost,
            json_member,
        } = &self.rules.visit_done;
        self.is_done = cookie.is_some() && !answer[json_member].is_null();
        cookie.ok_or_else(|| Failure::not_found_on_page("token_cookie"))
    }

    pub(crate) fn is_done(&self) -> bool {
        self.is_done
    }
}

fn payload_url(rule: &Reese84Post, page_url: &str, script_url: &str) -> Option<String> {
    let Reese84Post::PostPayloadAsJson { url, .. } = rule;
    let PayloadUrl::ScriptUrl = url.rule;
    let page_url = Url::parse(page_url).ok()?;
    let host = page_url.host_str()?;
    let host = match page_url.port() {
        Some(port) => format!("{host}:{port}"),
        None => host.to_owned(),
    };
    let query: Vec<String> = url
        .replace_query
        .iter()
        .map(|part| match part.host_of {
            HostOf::PageUrl => format!("{}={host}", part.name),
        })
        .collect();
    let mut address = Url::parse(script_url).ok()?;
    address.set_query(Some(&query.join("&")));
    Some(address.into())
}

fn cookie_in(answer: &Value, rule: &TokenCookie) -> Option<Step> {
    let TokenCookie::CookieFromJsonAnswer {
        answer_to: AnswerTo::PayloadPost,
        name,
        value,
        domain,
        renew_after_seconds,
    } = rule;
    let value = answer[&value.json_member].as_str()?;
    let seconds = answer[&renew_after_seconds.json_member].as_f64();
    (!value.is_empty()).then(|| Step::SetCookie {
        name: name.clone(),
        value: value.to_owned(),
        then_fetch: None,
        domain: answer[&domain.json_member].as_str().map(str::to_owned),
        renew_in_seconds: seconds.map(|seconds| seconds as u64),
    })
}

impl fmt::Debug for Reese84Request<'_> {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Reese84Request").finish_non_exhaustive()
    }
}

impl fmt::Debug for Reese84Answer {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Reese84Answer").finish_non_exhaustive()
    }
}
