use std::collections::BTreeMap;
use std::sync::Arc;

use regex::Regex;
use serde::de::DeserializeOwned;
use serde::{Deserialize, Deserializer, de};
use serde_json::Value;
use tokio::sync::watch;
use tokio::time::Instant;

use crate::Failure;

const FORM_THIS_VERSION_KNOWS: u64 = 1;
const KINDS_THIS_VERSION_KNOWS: [&str; 15] = [
    "script_src",
    "cookie",
    "cookie_contains",
    "page_inputs",
    "post",
    "cookies_with_name_prefix",
    "set_cookie",
    "get",
    "no_sign",
    "first_of",
    "script_text_between",
    "script_src_without_type",
    "post_payload_as_json",
    "cookie_from_json_answer",
    "json_answer_has",
];

pub(crate) struct HeldRules {
    held: watch::Sender<Option<Arc<Value>>>,
    asked_at: watch::Sender<Instant>,
}

impl HeldRules {
    pub(crate) fn none_yet() -> Self {
        Self {
            held: watch::Sender::new(None),
            asked_at: watch::Sender::new(Instant::now()),
        }
    }

    pub(crate) fn held(&self) -> Option<Arc<Value>> {
        self.held.borrow().clone()
    }

    pub(crate) fn keep(&self, rules: Arc<Value>) {
        self.held.send_replace(Some(rules));
    }

    pub(crate) fn asked_at(&self) -> Instant {
        *self.asked_at.borrow()
    }

    pub(crate) fn are_asked_for_now(&self) {
        self.asked_at.send_replace(Instant::now());
    }
}

#[derive(Deserialize)]
#[serde(try_from = "Value")]
pub(crate) struct ServedRules(pub(crate) Arc<Value>);

impl TryFrom<Value> for ServedRules {
    type Error = &'static str;

    fn try_from(served: Value) -> Result<Self, Self::Error> {
        if served["form"].is_u64() {
            Ok(Self(Arc::new(served)))
        } else {
            Err("the page-parsing rules name no form")
        }
    }
}

#[derive(Deserialize)]
pub(crate) struct SensorRules {
    pub(crate) script_url: ScriptUrl,
    pub(crate) abck: Cookie,
    pub(crate) bm_sz: Cookie,
    pub(crate) page_inputs: PageInputs,
    pub(crate) payload_post: PayloadPost,
    pub(crate) visit_done: VisitDone,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum ScriptUrl {
    ScriptSrc {
        r#type: String,
        #[serde(deserialize_with = "pattern")]
        src_matches: Regex,
        take: Take,
        resolve_against: ResolveAgainst,
    },
    FirstOf {
        alternatives: Vec<ScriptUrl>,
    },
    ScriptTextBetween {
        before: String,
        after: String,
        #[serde(deserialize_with = "pattern")]
        value_matches: Regex,
        take: Take,
        resolve_against: ResolveAgainst,
    },
    ScriptSrcWithoutType {
        #[serde(deserialize_with = "pattern")]
        src_matches: Regex,
        src_length: usize,
        take: Take,
        resolve_against: ResolveAgainst,
    },
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum Take {
    Last,
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum ResolveAgainst {
    PageUrl,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum Cookie {
    Cookie { name: String },
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum PageInputs {
    PageInputs(InputLists),
}

#[derive(Deserialize)]
pub(crate) struct InputLists {
    pub(crate) omit_types: Vec<String>,
    pub(crate) type_values: BTreeMap<String, i64>,
    pub(crate) missing_type: i64,
    pub(crate) other_types: OtherTypes,
    pub(crate) autocomplete_values: BTreeMap<String, i64>,
    pub(crate) other_autocomplete: i64,
    pub(crate) missing_autocomplete: i64,
    pub(crate) typed: i64,
    pub(crate) required_present: i64,
    pub(crate) required_absent: i64,
    pub(crate) character_code_units: CharacterCodeUnits,
    pub(crate) missing_id: i64,
    pub(crate) missing_name: i64,
    pub(crate) default_present: i64,
    pub(crate) default_absent: i64,
    pub(crate) number_separator: String,
    pub(crate) entry_terminator: String,
    pub(crate) later_additions: Vec<LaterAddition>,
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum OtherTypes {
    Omit,
}

#[derive(Deserialize)]
pub(crate) enum CharacterCodeUnits {
    #[serde(rename = "utf-16")]
    Utf16,
}

#[derive(Deserialize)]
pub(crate) struct LaterAddition {
    pub(crate) page_url: String,
    pub(crate) prepend: String,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum PayloadPost {
    Post {
        url: PayloadUrl,
        method: String,
        content_type: String,
        body: JsonMember,
    },
}

#[derive(Deserialize)]
#[serde(tag = "rule", rename_all = "snake_case")]
pub(crate) enum PayloadUrl {
    ScriptUrl,
}

#[derive(Deserialize)]
pub(crate) struct JsonMember {
    pub(crate) json_member: String,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum VisitDone {
    CookieContains { name: String, text: String },
}

#[derive(Deserialize)]
pub(crate) struct UtmvcRules {
    pub(crate) script_url: ScriptUrl,
    pub(crate) session_ids: SessionIds,
    pub(crate) payload_cookie: PayloadCookie,
    pub(crate) payload_request: Option<PayloadRequest>,
    pub(crate) visit_done: UtmvcDone,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum SessionIds {
    CookiesWithNamePrefix {
        name_prefix: String,
        order: CookieOrder,
        at_least: usize,
        at_most: usize,
    },
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum CookieOrder {
    CookieJar,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum PayloadCookie {
    SetCookie {
        name: String,
        value: SentPayload,
        host_of: HostOf,
    },
}

#[derive(Deserialize)]
#[serde(tag = "from", rename_all = "snake_case")]
pub(crate) enum SentPayload {
    Payload,
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum HostOf {
    PageUrl,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum PayloadRequest {
    Get {
        after: After,
        method: String,
        url: RequestUrl,
    },
}

#[derive(Deserialize)]
#[serde(tag = "rule", rename_all = "snake_case")]
pub(crate) enum After {
    PayloadCookie,
}

#[derive(Deserialize)]
pub(crate) struct RequestUrl {
    pub(crate) resolve_against: ResolveAgainst,
    pub(crate) path: String,
    pub(crate) query: Vec<QueryPart>,
}

#[derive(Deserialize)]
pub(crate) struct QueryPart {
    pub(crate) name: String,
    #[serde(flatten)]
    pub(crate) value: QueryValue,
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum QueryValue {
    Value(String),
    Make(Made),
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum Made {
    JavascriptMathRandom,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum UtmvcDone {
    NoSign,
}

#[derive(Deserialize)]
pub(crate) struct Reese84Rules {
    pub(crate) script_url: ScriptUrl,
    pub(crate) payload_post: Reese84Post,
    pub(crate) token_cookie: TokenCookie,
    pub(crate) visit_done: Reese84Done,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum Reese84Post {
    PostPayloadAsJson {
        url: UrlWithAnotherQuery,
        method: String,
        body: SentPayload,
    },
}

#[derive(Deserialize)]
pub(crate) struct UrlWithAnotherQuery {
    #[serde(flatten)]
    pub(crate) rule: PayloadUrl,
    pub(crate) replace_query: Vec<HostInTheQuery>,
}

#[derive(Deserialize)]
pub(crate) struct HostInTheQuery {
    pub(crate) name: String,
    pub(crate) host_of: HostOf,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum TokenCookie {
    CookieFromJsonAnswer {
        answer_to: AnswerTo,
        name: String,
        value: JsonMember,
        domain: JsonMember,
        renew_after_seconds: JsonMember,
    },
}

#[derive(Deserialize)]
#[serde(tag = "rule", rename_all = "snake_case")]
pub(crate) enum AnswerTo {
    PayloadPost,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum Reese84Done {
    JsonAnswerHas {
        answer_to: AnswerTo,
        json_member: String,
    },
}

pub(crate) fn read<R: DeserializeOwned>(served: &Value, protection: &str) -> Result<R, Failure> {
    let rules = &served["protections"][protection];
    if served["form"] != FORM_THIS_VERSION_KNOWS || !knows_every_kind(rules) {
        return Err(Failure::UpdateTheSdk {});
    }
    R::deserialize(rules).map_err(|_| Failure::UpdateTheSdk {})
}

fn knows_every_kind(rules: &Value) -> bool {
    match rules {
        Value::Object(members) => {
            let kind = members.get("find").and_then(Value::as_str);
            kind.is_none_or(|kind| KINDS_THIS_VERSION_KNOWS.contains(&kind))
                && members.values().all(knows_every_kind)
        }
        Value::Array(items) => items.iter().all(knows_every_kind),
        _ => true,
    }
}

fn pattern<'de, D: Deserializer<'de>>(rule: D) -> Result<Regex, D::Error> {
    Regex::new(&String::deserialize(rule)?).map_err(de::Error::custom)
}
