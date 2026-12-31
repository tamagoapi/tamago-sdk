use std::collections::hash_map::RandomState;
use std::fmt;
use std::hash::{BuildHasher, Hasher};

use reqwest::Url;
use serde::{Deserialize, Serialize};

use crate::rules::{
    After, CookieOrder, HostOf, Made, PayloadCookie, PayloadRequest, QueryValue, ResolveAgainst,
    SentPayload, SessionIds, UtmvcDone, UtmvcRules,
};
use crate::{Failure, Step, Tamago, ThenFetch};

const SMALLEST_THAT_JAVASCRIPT_WRITES_WITHOUT_AN_EXPONENT: f64 = 1e-6;

#[derive(Clone, Copy, Default, Serialize)]
pub struct UtmvcRequest<'a> {
    pub user_agent: &'a str,
    pub script: &'a str,
    pub session_ids: &'a [&'a str],
}

#[derive(Clone, Deserialize)]
#[non_exhaustive]
pub struct UtmvcAnswer {
    pub payload: String,
}

pub(crate) struct UtmvcVisit {
    pub(crate) rules: UtmvcRules,
    pub(crate) page_url: String,
    pub(crate) user_agent: String,
}

impl UtmvcVisit {
    pub(crate) async fn script_fetched(
        &self,
        tamago: &Tamago,
        script: &str,
        cookies: &[(String, String)],
    ) -> Result<Step, Failure> {
        let session_ids = session_ids(&self.rules.session_ids, cookies)
            .ok_or_else(|| Failure::not_found_on_page("session_ids"))?;
        let then_fetch = match &self.rules.payload_request {
            Some(rule) => Some(
                then_fetch(rule, &self.page_url)
                    .ok_or_else(|| Failure::not_found_on_page("payload_request"))?,
            ),
            None => None,
        };
        let request = UtmvcRequest {
            user_agent: &self.user_agent,
            script,
            session_ids: &session_ids,
        };
        let answer = tamago.utmvc(request).await?;
        let PayloadCookie::SetCookie {
            name,
            value: SentPayload::Payload,
            host_of: HostOf::PageUrl,
        } = &self.rules.payload_cookie;
        Ok(Step::SetCookie {
            name: name.clone(),
            value: answer.payload,
            then_fetch,
            domain: None,
            renew_in_seconds: None,
        })
    }

    pub(crate) fn is_done(&self) -> bool {
        match self.rules.visit_done {
            UtmvcDone::NoSign => true,
        }
    }
}

fn session_ids<'a>(rule: &SessionIds, cookies: &'a [(String, String)]) -> Option<Vec<&'a str>> {
    let SessionIds::CookiesWithNamePrefix {
        name_prefix,
        order: CookieOrder::CookieJar,
        at_least,
        at_most,
    } = rule;
    let values: Vec<&str> = cookies
        .iter()
        .filter(|(name, _)| name.starts_with(name_prefix))
        .map(|(_, value)| value.as_str())
        .collect();
    (*at_least..=*at_most)
        .contains(&values.len())
        .then_some(values)
}

fn then_fetch(rule: &PayloadRequest, page_url: &str) -> Option<ThenFetch> {
    let PayloadRequest::Get {
        after: After::PayloadCookie,
        method,
        url,
    } = rule;
    let ResolveAgainst::PageUrl = url.resolve_against;
    let query: Vec<String> = url
        .query
        .iter()
        .map(|part| match &part.value {
            QueryValue::Value(value) => format!("{}={value}", part.name),
            QueryValue::Make(Made::JavascriptMathRandom) => {
                format!("{}={}", part.name, javascript_math_random())
            }
        })
        .collect();
    let mut address = Url::parse(page_url).ok()?.join(&url.path).ok()?;
    address.set_query(Some(&query.join("&")));
    Some(ThenFetch {
        url: address.into(),
        method: method.clone(),
    })
}

fn javascript_math_random() -> String {
    loop {
        let drawn = RandomState::new().build_hasher().finish() >> 11;
        let number = drawn as f64 / (1_u64 << 53) as f64;
        if number >= SMALLEST_THAT_JAVASCRIPT_WRITES_WITHOUT_AN_EXPONENT {
            return number.to_string();
        }
    }
}

impl fmt::Debug for UtmvcRequest<'_> {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("UtmvcRequest").finish_non_exhaustive()
    }
}

impl fmt::Debug for UtmvcAnswer {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("UtmvcAnswer").finish_non_exhaustive()
    }
}
