use std::collections::BTreeMap;
use std::sync::Arc;

use regex::Regex;
use serde::{Deserialize, Deserializer, de};
use serde_json::Value;
use tokio::sync::watch;
use tokio::time::Instant;

use crate::Failure;

const FORM_THIS_VERSION_KNOWS: u64 = 1;
const KINDS_THIS_VERSION_KNOWS: [&str; 5] = [
    "script_src",
    "cookie",
    "cookie_contains",
    "page_inputs",
    "post",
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
        body: PayloadBody,
    },
}

#[derive(Deserialize)]
#[serde(tag = "rule", rename_all = "snake_case")]
pub(crate) enum PayloadUrl {
    ScriptUrl,
}

#[derive(Deserialize)]
pub(crate) struct PayloadBody {
    pub(crate) json_member: String,
}

#[derive(Deserialize)]
#[serde(tag = "find", rename_all = "snake_case")]
pub(crate) enum VisitDone {
    CookieContains { name: String, text: String },
}

impl SensorRules {
    pub(crate) fn read(served: &Value, protection: &str) -> Result<Self, Failure> {
        let rules = &served["protections"][protection];
        if served["form"] != FORM_THIS_VERSION_KNOWS || !knows_every_kind(rules) {
            return Err(Failure::UpdateTheSdk {});
        }
        Self::deserialize(rules).map_err(|_| Failure::UpdateTheSdk {})
    }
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
