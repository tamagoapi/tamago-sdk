use std::collections::BTreeMap;
use std::fmt;

use serde::Deserialize;
use sha2::{Digest, Sha256};

#[derive(Clone, Copy, Default)]
pub struct SensorRequest<'a> {
    pub page_url: &'a str,
    pub user_agent: &'a str,
    pub abck: &'a str,
    pub bm_sz: &'a str,
    pub ip: Option<&'a str>,
    pub script_url: Option<&'a str>,
    pub script: Option<&'a str>,
    pub script_hash: Option<&'a str>,
    pub page_inputs: Option<&'a str>,
    pub page_inputs_later: Option<&'a str>,
    pub context: Option<&'a str>,
}

#[derive(Clone, Deserialize)]
#[non_exhaustive]
pub struct SensorAnswer {
    pub payload: String,
    pub context: String,
}

impl<'a> SensorRequest<'a> {
    pub(crate) fn fields(&self) -> BTreeMap<&'static str, &'a str> {
        [
            ("page_url", Some(self.page_url)),
            ("user_agent", Some(self.user_agent)),
            ("abck", Some(self.abck)),
            ("bm_sz", Some(self.bm_sz)),
            ("ip", self.ip),
            ("script_url", self.script_url),
            ("script", self.script),
            ("script_hash", self.script_hash),
            ("page_inputs", self.page_inputs),
            ("page_inputs_later", self.page_inputs_later),
            ("context", self.context),
        ]
        .into_iter()
        .filter_map(|(name, value)| Some((name, value?)))
        .collect()
    }
}

pub(crate) fn script_hash(script: &str) -> String {
    Sha256::digest(script)
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect()
}

impl fmt::Debug for SensorRequest<'_> {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("SensorRequest").finish_non_exhaustive()
    }
}

impl fmt::Debug for SensorAnswer {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("SensorAnswer").finish_non_exhaustive()
    }
}
