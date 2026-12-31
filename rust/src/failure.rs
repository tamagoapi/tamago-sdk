use std::error::Error;
use std::fmt;
use std::time::Duration;

use serde::Deserialize;

#[derive(Debug)]
#[non_exhaustive]
pub enum Failure {
    #[non_exhaustive]
    ApiKeyRefused { status: u16, message: String },
    #[non_exhaustive]
    OutOfRequests { status: u16, message: String },
    #[non_exhaustive]
    SiteNotOnAllowList { status: u16, message: String },
    #[non_exhaustive]
    NotFound { status: u16, message: String },
    #[non_exhaustive]
    BadRequest { status: u16, message: String },
    #[non_exhaustive]
    ScriptNotHandled { status: u16, message: String },
    #[non_exhaustive]
    SendTheWholeScript { status: u16, message: String },
    #[non_exhaustive]
    PageNotProfiled { status: u16, message: String },
    #[non_exhaustive]
    Busy {
        status: u16,
        message: String,
        retry_after: Option<Duration>,
    },
    #[non_exhaustive]
    NoAnswer {
        source: Box<dyn Error + Send + Sync>,
    },
    #[non_exhaustive]
    NotFoundOnPage { missing: String },
    #[non_exhaustive]
    UpdateTheSdk {},
    #[non_exhaustive]
    Other {
        code: String,
        status: u16,
        message: String,
    },
}

#[derive(Deserialize)]
struct Refusal {
    error: WhatTamagoSays,
}

#[derive(Deserialize)]
struct WhatTamagoSays {
    code: String,
    message: String,
}

impl Failure {
    pub fn code(&self) -> Option<&str> {
        self.said().map(|(code, _, _)| code)
    }

    pub fn status(&self) -> Option<u16> {
        self.said().map(|(_, status, _)| status)
    }

    pub fn message(&self) -> Option<&str> {
        self.said().map(|(_, _, message)| message)
    }

    fn said(&self) -> Option<(&str, u16, &str)> {
        let (code, status, message) = match self {
            Self::ApiKeyRefused { status, message } => ("api_key_refused", status, message),
            Self::OutOfRequests { status, message } => ("out_of_requests", status, message),
            Self::SiteNotOnAllowList { status, message } => {
                ("site_not_on_allow_list", status, message)
            }
            Self::NotFound { status, message } => ("not_found", status, message),
            Self::BadRequest { status, message } => ("bad_request", status, message),
            Self::ScriptNotHandled { status, message } => ("script_not_handled", status, message),
            Self::SendTheWholeScript { status, message } => {
                ("send_the_whole_script", status, message)
            }
            Self::PageNotProfiled { status, message } => ("page_not_profiled", status, message),
            Self::Busy {
                status, message, ..
            } => ("busy", status, message),
            Self::Other {
                code,
                status,
                message,
            } => (code.as_str(), status, message),
            Self::NoAnswer { .. } | Self::NotFoundOnPage { .. } | Self::UpdateTheSdk { .. } => {
                return None;
            }
        };
        Some((code, *status, message))
    }

    pub(crate) fn no_answer(why: impl Into<Box<dyn Error + Send + Sync>>) -> Self {
        Self::NoAnswer { source: why.into() }
    }

    pub(crate) fn not_found_on_page(missing: &str) -> Self {
        Self::NotFoundOnPage {
            missing: missing.to_owned(),
        }
    }

    pub(crate) fn not_from_tamago(status: u16) -> Self {
        Self::no_answer(format!(
            "an answer with status {status} came, and it is not one of Tamago's"
        ))
    }

    pub(crate) fn from_tamago(status: u16, retry_after: Option<Duration>, body: &[u8]) -> Self {
        let Ok(Refusal { error }) = serde_json::from_slice(body) else {
            return Self::not_from_tamago(status);
        };
        let WhatTamagoSays { code, message } = error;
        match code.as_str() {
            "api_key_refused" => Self::ApiKeyRefused { status, message },
            "out_of_requests" => Self::OutOfRequests { status, message },
            "site_not_on_allow_list" => Self::SiteNotOnAllowList { status, message },
            "not_found" => Self::NotFound { status, message },
            "bad_request" => Self::BadRequest { status, message },
            "script_not_handled" => Self::ScriptNotHandled { status, message },
            "send_the_whole_script" => Self::SendTheWholeScript { status, message },
            "page_not_profiled" => Self::PageNotProfiled { status, message },
            "busy" => Self::Busy {
                status,
                message,
                retry_after,
            },
            _ => Self::Other {
                code,
                status,
                message,
            },
        }
    }
}

impl fmt::Display for Failure {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::NotFoundOnPage { missing } => write!(
                f,
                "The page-parsing rule {missing} finds nothing on the page, in the cookies or in the site's answer."
            ),
            Self::UpdateTheSdk {} => f.write_str(
                "This version of the SDK cannot read the page-parsing rules for this protection. Update the SDK.",
            ),
            _ => f.write_str(self.message().unwrap_or("No answer arrived.")),
        }
    }
}

impl Error for Failure {
    fn source(&self) -> Option<&(dyn Error + 'static)> {
        match self {
            Self::NoAnswer { source } => Some(source.as_ref()),
            _ => None,
        }
    }
}
