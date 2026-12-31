use std::collections::HashMap;
use std::fmt;

use serde_json::{Value, json};

use crate::page::Page;
use crate::rules::{Cookie, PayloadPost, PayloadUrl, SensorRules, VisitDone};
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
    Done,
}

pub struct Visit {
    tamago: Tamago,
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
        let rules = SensorRules::read(served, request.protection)?;
        let page = Page::new(request.page_url, request.page);
        let script_url = page
            .script_url(&rules.script_url)
            .ok_or_else(|| Failure::not_found_on_page("script_url"))?;
        let (page_inputs, page_inputs_later) = page.input_lists(&rules.page_inputs);
        let step = Step::FetchScript {
            url: script_url.clone(),
        };
        let visit = Self {
            tamago,
            rules,
            page_url: request.page_url.to_owned(),
            user_agent: request.user_agent.to_owned(),
            ip: request.ip.map(str::to_owned),
            script_url,
            page_inputs,
            page_inputs_later,
            context: None,
        };
        Ok((visit, step))
    }

    pub async fn script_fetched(
        &mut self,
        script: &str,
        cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
    ) -> Result<Step, Failure> {
        let request = SensorRequest {
            script_url: Some(&self.script_url),
            script: Some(script),
            page_inputs: Some(&self.page_inputs),
            page_inputs_later: Some(&self.page_inputs_later),
            ..SensorRequest::default()
        };
        let (step, context) = self.payload(request, &by_name(cookies)).await?;
        self.context = Some(context);
        Ok(step)
    }

    pub async fn payload_sent(
        &mut self,
        cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
    ) -> Result<Step, Failure> {
        let cookies = by_name(cookies);
        if self.is_done(&cookies) {
            return Ok(Step::Done);
        }
        let request = SensorRequest {
            context: self.context.as_deref(),
            ..SensorRequest::default()
        };
        let (step, context) = self.payload(request, &cookies).await?;
        self.context = Some(context);
        Ok(step)
    }

    pub fn is_done(
        &self,
        cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
    ) -> bool {
        let VisitDone::CookieContains { name, text } = &self.rules.visit_done;
        by_name(cookies)
            .get(name)
            .is_some_and(|value| value.contains(text))
    }

    async fn payload(
        &self,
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
        let answer = self.tamago.sensor(request).await?;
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

fn by_name(
    cookies: impl IntoIterator<Item = (impl AsRef<str>, impl AsRef<str>)>,
) -> HashMap<String, String> {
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

impl fmt::Debug for Step {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let step = match self {
            Self::FetchScript { .. } => "FetchScript",
            Self::SendPayload { .. } => "SendPayload",
            Self::Done => return f.write_str("Done"),
        };
        f.debug_struct(step).finish_non_exhaustive()
    }
}
