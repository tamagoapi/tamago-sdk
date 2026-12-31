use std::collections::HashMap;
use std::fmt;

use serde_json::{Value, json};

use crate::page::Page;
use crate::reese84::Reese84Visit;
use crate::rules::{
    self, Cookie, PayloadPost, PayloadUrl, Reese84Rules, ScriptUrl, SensorRules, UtmvcRules,
    VisitDone,
};
use crate::utmvc::UtmvcVisit;
use crate::{Failure, SensorRequest, Tamago};

#[derive(Clone, Copy, Default)]
pub struct VisitRequest<'a> {
    pub protection: &'a str,
    pub page_url: &'a str,
    pub page: &'a str,
    pub user_agent: &'a str,
    pub ip: Option<&'a str>,
}

#[derive(Clone, PartialEq, Eq)]
#[non_exhaustive]
pub enum Step {
    #[non_exhaustive]
    FetchScript {
        url: String,
    },
    #[non_exhaustive]
    SendPayload {
        url: String,
        method: String,
        content_type: String,
        body: String,
    },
    #[non_exhaustive]
    SetCookie {
        name: String,
        value: String,
        then_fetch: Option<ThenFetch>,
        domain: Option<String>,
        renew_in_seconds: Option<u64>,
    },
    Done,
}

#[derive(Clone, PartialEq, Eq)]
#[non_exhaustive]
pub struct ThenFetch {
    pub url: String,
    pub method: String,
}

#[derive(Clone, Copy)]
pub struct SiteAnswer<'a>(pub &'a str);

pub enum AfterThePayload {
    Cookies(HashMap<String, String>),
    SiteAnswer(String),
}

impl<C, N, V> From<C> for AfterThePayload
where
    C: IntoIterator<Item = (N, V)>,
    N: AsRef<str>,
    V: AsRef<str>,
{
    fn from(cookies: C) -> Self {
        Self::Cookies(by_name(cookies))
    }
}

impl From<SiteAnswer<'_>> for AfterThePayload {
    fn from(SiteAnswer(answer): SiteAnswer<'_>) -> Self {
        Self::SiteAnswer(answer.to_owned())
    }
}

pub struct Visit {
    tamago: Tamago,
    walks: Walks,
}

enum Walks {
    Sensor(Box<SensorVisit>),
    Utmvc(Box<UtmvcVisit>),
    Reese84(Box<Reese84Visit>),
}

struct SensorVisit {
    rules: SensorRules,
    page_url: String,
    user_agent: String,
    ip: Option<String>,
    script_url: String,
    page_inputs: String,
    page_inputs_later: String,
    context: Option<String>,
}

impl Visit {
    pub(crate) fn start(
        tamago: Tamago,
        served: &Value,
        request: VisitRequest<'_>,
    ) -> Result<(Self, Step), Failure> {
        let (walks, url) = match request.protection {
            "sensor" => {
                let visit = SensorVisit::start(rules::read(served, "sensor")?, request)?;
                let url = visit.script_url.clone();
                (Walks::Sensor(Box::new(visit)), url)
            }
            "utmvc" => {
                let rules: UtmvcRules = rules::read(served, "utmvc")?;
                let page = Page::new(request.page_url, request.page);
                let url = script_url(&page, &rules.script_url)?;
                let visit = UtmvcVisit {
                    rules,
                    page_url: request.page_url.to_owned(),
                    user_agent: request.user_agent.to_owned(),
                };
                (Walks::Utmvc(Box::new(visit)), url)
            }
            "reese84" => {
                let rules: Reese84Rules = rules::read(served, "reese84")?;
                let page = Page::new(request.page_url, request.page);
                let url = script_url(&page, &rules.script_url)?;
                let visit = Reese84Visit::start(rules, request.page_url, request.user_agent, &url)?;
                (Walks::Reese84(Box::new(visit)), url)
            }
            _ => return Err(Failure::UpdateTheSdk {}),
        };
        Ok((Self { tamago, walks }, Step::FetchScript { url }))
    }

    pub async fn script_fetched(
        &mut self,
        script: &str,
        cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
    ) -> Result<Step, Failure> {
        let cookies = in_order(cookies);
        match &mut self.walks {
            Walks::Sensor(visit) => {
                let cookies = by_name(cookies);
                visit.script_fetched(&self.tamago, script, &cookies).await
            }
            Walks::Utmvc(visit) => visit.script_fetched(&self.tamago, script, &cookies).await,
            Walks::Reese84(visit) => visit.script_fetched(&self.tamago, script).await,
        }
    }

    pub async fn payload_sent(
        &mut self,
        cookies_or_site_answer: impl Into<AfterThePayload>,
    ) -> Result<Step, Failure> {
        let (cookies, site_answer) = match cookies_or_site_answer.into() {
            AfterThePayload::Cookies(cookies) => (cookies, String::new()),
            AfterThePayload::SiteAnswer(answer) => (HashMap::new(), answer),
        };
        match &mut self.walks {
            Walks::Reese84(visit) => visit.payload_sent(&site_answer),
            Walks::Sensor(visit) if !visit.is_done(&cookies) => {
                visit.payload_sent(&self.tamago, &cookies).await
            }
            Walks::Sensor(_) | Walks::Utmvc(_) => Ok(Step::Done),
        }
    }

    pub fn is_done(
        &self,
        cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
    ) -> bool {
        match &self.walks {
            Walks::Sensor(visit) => visit.is_done(&by_name(cookies)),
            Walks::Utmvc(visit) => visit.is_done(),
            Walks::Reese84(visit) => visit.is_done(),
        }
    }
}

impl SensorVisit {
    fn start(rules: SensorRules, request: VisitRequest<'_>) -> Result<Self, Failure> {
        let page = Page::new(request.page_url, request.page);
        let script_url = script_url(&page, &rules.script_url)?;
        let (page_inputs, page_inputs_later) = page.input_lists(&rules.page_inputs);
        Ok(Self {
            rules,
            page_url: request.page_url.to_owned(),
            user_agent: request.user_agent.to_owned(),
            ip: request.ip.map(str::to_owned),
            script_url,
            page_inputs,
            page_inputs_later,
            context: None,
        })
    }

    async fn script_fetched(
        &mut self,
        tamago: &Tamago,
        script: &str,
        cookies: &HashMap<String, String>,
    ) -> Result<Step, Failure> {
        let request = SensorRequest {
            script_url: Some(&self.script_url),
            script: Some(script),
            page_inputs: Some(&self.page_inputs),
            page_inputs_later: Some(&self.page_inputs_later),
            ..SensorRequest::default()
        };
        let (step, context) = self.payload(tamago, request, cookies).await?;
        self.context = Some(context);
        Ok(step)
    }

    async fn payload_sent(
        &mut self,
        tamago: &Tamago,
        cookies: &HashMap<String, String>,
    ) -> Result<Step, Failure> {
        let request = SensorRequest {
            context: self.context.as_deref(),
            ..SensorRequest::default()
        };
        let (step, context) = self.payload(tamago, request, cookies).await?;
        self.context = Some(context);
        Ok(step)
    }

    fn is_done(&self, cookies: &HashMap<String, String>) -> bool {
        let VisitDone::CookieContains { name, text } = &self.rules.visit_done;
        cookies.get(name).is_some_and(|value| value.contains(text))
    }

    async fn payload(
        &self,
        tamago: &Tamago,
        request: SensorRequest<'_>,
        cookies: &HashMap<String, String>,
    ) -> Result<(Step, String), Failure> {
        let value_of = |Cookie::Cookie { name }: &Cookie, rule| {
            cookies
                .get(name)
                .ok_or_else(|| Failure::not_found_on_page(rule))
        };
        let request = SensorRequest {
            page_url: &self.page_url,
            user_agent: &self.user_agent,
            abck: value_of(&self.rules.abck, "abck")?,
            bm_sz: value_of(&self.rules.bm_sz, "bm_sz")?,
            ip: self.ip.as_deref(),
            ..request
        };
        let answer = tamago.sensor(request).await?;
        let PayloadPost::Post {
            url: PayloadUrl::ScriptUrl,
            method,
            content_type,
            body,
        } = &self.rules.payload_post;
        let step = Step::SendPayload {
            url: self.script_url.clone(),
            method: method.clone(),
            content_type: content_type.clone(),
            body: json!({ &body.json_member: answer.payload }).to_string(),
        };
        Ok((step, answer.context))
    }
}

fn script_url(page: &Page<'_>, rule: &ScriptUrl) -> Result<String, Failure> {
    page.script_url(rule)
        .ok_or_else(|| Failure::not_found_on_page("script_url"))
}

fn by_name(
    cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
) -> HashMap<String, String> {
    in_order(cookies).into_iter().collect()
}

fn in_order(
    cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
) -> Vec<(String, String)> {
    cookies
        .into_iter()
        .map(|(name, value)| (name.as_ref().to_owned(), value.as_ref().to_owned()))
        .collect()
}

impl fmt::Debug for VisitRequest<'_> {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("VisitRequest").finish_non_exhaustive()
    }
}

impl fmt::Debug for Visit {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Visit").finish_non_exhaustive()
    }
}

impl fmt::Debug for SiteAnswer<'_> {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("SiteAnswer").finish_non_exhaustive()
    }
}

impl fmt::Debug for ThenFetch {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("ThenFetch").finish_non_exhaustive()
    }
}

impl fmt::Debug for Step {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let step = match self {
            Self::FetchScript { .. } => "FetchScript",
            Self::SendPayload { .. } => "SendPayload",
            Self::SetCookie { .. } => "SetCookie",
            Self::Done => return f.write_str("Done"),
        };
        f.debug_struct(step).finish_non_exhaustive()
    }
}
