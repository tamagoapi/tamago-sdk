use std::collections::BTreeMap;
use std::fmt;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::Duration;

use reqwest::Method;
use serde::de::{DeserializeOwned, IgnoredAny};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use tokio::runtime::Handle;
use tokio::task::AbortHandle;
use tokio::time::{Instant, sleep, timeout_at};

use crate::connection::{Connection, RULES};
use crate::rules::ServedRules;
use crate::sensor::script_hash;
use crate::{
    Failure, Reese84Answer, Reese84Request, SensorAnswer, SensorRequest, Step, UtmvcAnswer,
    UtmvcRequest, Visit, VisitRequest,
};

const WAIT_WHEN_BUSY_NAMES_NO_TIME: Duration = Duration::from_secs(1);
const TIME_LIMIT_WHEN_THE_CALLER_SETS_NONE: Duration = Duration::new(30, 1);
const TIME_LIMIT_OF_REESE84_WHEN_THE_CALLER_SETS_NONE: Duration = Duration::from_secs(60);
const BETWEEN_TWO_ASKS_FOR_THE_RULES: Duration = Duration::from_secs(5 * 60);
const LONGEST_TIME_LIMIT: Duration = Duration::from_secs(365 * 24 * 60 * 60);

#[derive(Clone)]
pub struct Tamago {
    connection: Arc<Connection>,
    time_limit: Duration,
    time_limit_of_reese84: Duration,
    background: Option<Arc<Background>>,
}

struct Background {
    every: Duration,
    task: Mutex<Option<AbortHandle>>,
}

#[derive(Clone, Debug)]
pub struct Settings {
    pub address: String,
    pub time_limit: Duration,
}

impl Default for Settings {
    fn default() -> Self {
        Self {
            address: "https://api.tamagoapi.com".to_owned(),
            time_limit: TIME_LIMIT_WHEN_THE_CALLER_SETS_NONE,
        }
    }
}

#[derive(Clone, Debug, Deserialize)]
#[non_exhaustive]
pub struct Usage {
    pub remaining: i64,
    pub used: BTreeMap<String, u64>,
}

type Fields<'a> = BTreeMap<&'static str, &'a str>;

impl Tamago {
    pub fn new(api_key: impl AsRef<str>) -> Self {
        Self::with_settings(api_key, Settings::default())
    }

    pub fn with_settings(api_key: impl AsRef<str>, settings: Settings) -> Self {
        Self::asking_for_the_rules_every(BETWEEN_TWO_ASKS_FOR_THE_RULES, api_key, settings)
    }

    #[doc(hidden)]
    pub fn asking_for_the_rules_every(
        every: Duration,
        api_key: impl AsRef<str>,
        settings: Settings,
    ) -> Self {
        let time_limit = settings.time_limit.min(LONGEST_TIME_LIMIT);
        let tamago = Self {
            connection: Arc::new(Connection::new(api_key.as_ref(), settings.address)),
            time_limit,
            time_limit_of_reese84: if time_limit == TIME_LIMIT_WHEN_THE_CALLER_SETS_NONE {
                TIME_LIMIT_OF_REESE84_WHEN_THE_CALLER_SETS_NONE
            } else {
                time_limit
            },
            background: Some(Arc::new(Background {
                every,
                task: Mutex::new(None),
            })),
        };
        tamago.keep_the_rules_new();
        tamago
    }

    pub(crate) fn without_background(&self) -> Self {
        Self {
            background: None,
            ..self.clone()
        }
    }

    fn keep_the_rules_new(&self) {
        let (Some(background), Ok(runtime)) = (&self.background, Handle::try_current()) else {
            return;
        };
        let mut task = background
            .task
            .lock()
            .unwrap_or_else(PoisonError::into_inner);
        if task.as_ref().is_none_or(AbortHandle::is_finished) {
            let connection = self.connection.clone();
            let (every, time_limit) = (background.every, self.time_limit);
            let asking = async move { connection.keep_the_rules_new(every, time_limit).await };
            *task = Some(runtime.spawn(asking).abort_handle());
        }
    }

    pub async fn sensor(&self, request: SensorRequest<'_>) -> Result<SensorAnswer, Failure> {
        self.post_the_script_hash_first(self.time_limit, "/v1/sensor", request.fields())
            .await
    }

    pub async fn reese84(&self, request: Reese84Request<'_>) -> Result<Reese84Answer, Failure> {
        let time_limit = self.time_limit_of_reese84;
        self.post_the_script_hash_first(time_limit, "/v1/reese84", request.fields())
            .await
    }

    pub async fn utmvc(&self, request: UtmvcRequest<'_>) -> Result<UtmvcAnswer, Failure> {
        self.post(self.time_limit, "/v1/utmvc", request, None).await
    }

    pub async fn preload(
        &self,
        protection: &str,
        page_url: &str,
        script: &str,
    ) -> Result<(), Failure> {
        let fields = BTreeMap::from([
            ("protection", protection),
            ("page_url", page_url),
            ("script", script),
        ]);
        let time_limit = match protection {
            "reese84" => self.time_limit_of_reese84,
            _ => self.time_limit,
        };
        let _: IgnoredAny = self.post(time_limit, "/v1/preload", fields, None).await?;
        Ok(())
    }

    pub async fn usage(&self) -> Result<Usage, Failure> {
        self.ask(after(self.time_limit), Method::GET, "/v1/usage", None, None)
            .await
    }

    pub async fn page_parsing_rules(&self) -> Result<Value, Failure> {
        Ok(self.rules().await?.as_ref().clone())
    }

    pub async fn start_visit(&self, request: VisitRequest<'_>) -> Result<(Visit, Step), Failure> {
        let rules = self.rules().await?;
        Visit::start(self.without_background(), &rules, request)
    }

    async fn rules(&self) -> Result<Arc<Value>, Failure> {
        self.keep_the_rules_new();
        let deadline = after(self.time_limit);
        let _ = timeout_at(deadline, self.connection.open(deadline)).await;
        if let Some(rules) = self.connection.rules.held() {
            return Ok(rules);
        }
        self.connection.rules.are_asked_for_now();
        let ServedRules(rules) = self.ask(deadline, Method::GET, RULES, None, None).await?;
        self.connection.rules.keep(rules.clone());
        Ok(rules)
    }

    async fn post_the_script_hash_first<A: DeserializeOwned>(
        &self,
        time_limit: Duration,
        path: &str,
        mut fields: Fields<'_>,
    ) -> Result<A, Failure> {
        let Some(script) = fields.get("script") else {
            return self.post(time_limit, path, fields, None).await;
        };
        let script_hash = script_hash(script);
        let mut with_the_script_hash = fields.clone();
        with_the_script_hash.remove("script");
        with_the_script_hash.insert("script_hash", &script_hash);
        fields.remove("script_hash");
        self.post(time_limit, path, with_the_script_hash, Some(fields))
            .await
    }

    async fn post<A: DeserializeOwned>(
        &self,
        time_limit: Duration,
        path: &str,
        fields: impl Serialize,
        with_the_whole_script: Option<Fields<'_>>,
    ) -> Result<A, Failure> {
        let first = squeezed(&fields)?;
        self.ask(
            after(time_limit),
            Method::POST,
            path,
            Some(first),
            with_the_whole_script,
        )
        .await
    }

    async fn ask<A: DeserializeOwned>(
        &self,
        deadline: Instant,
        method: Method,
        path: &str,
        first: Option<Vec<u8>>,
        mut with_the_whole_script: Option<Fields<'_>>,
    ) -> Result<A, Failure> {
        self.keep_the_rules_new();
        let mut body = first.clone();
        loop {
            let asked = self
                .connection
                .ask(deadline, method.clone(), path, body.clone())
                .await;
            match asked {
                Err(Failure::SendTheWholeScript { .. }) if with_the_whole_script.is_some() => {
                    body = with_the_whole_script
                        .take()
                        .map(|f| squeezed(&f))
                        .transpose()?;
                }
                Err(Failure::Busy {
                    status,
                    message,
                    retry_after,
                }) => {
                    let wait = retry_after.unwrap_or(WAIT_WHEN_BUSY_NAMES_NO_TIME);
                    if wait >= deadline.saturating_duration_since(Instant::now()) {
                        return Err(Failure::Busy {
                            status,
                            message,
                            retry_after,
                        });
                    }
                    sleep(wait).await;
                    if retry_after.is_some() {
                        body = first.clone();
                    }
                }
                done => return done,
            }
        }
    }
}

impl Drop for Background {
    fn drop(&mut self) {
        let task = self.task.get_mut().unwrap_or_else(PoisonError::into_inner);
        if let Some(task) = task {
            task.abort();
        }
    }
}

fn after(time_limit: Duration) -> Instant {
    Instant::now() + time_limit
}

fn squeezed(fields: &impl Serialize) -> Result<Vec<u8>, Failure> {
    let text = serde_json::to_vec(fields).map_err(Failure::no_answer)?;
    zstd::bulk::compress(&text, zstd::DEFAULT_COMPRESSION_LEVEL).map_err(Failure::no_answer)
}

impl fmt::Debug for Tamago {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Tamago")
            .field("time_limit", &self.time_limit)
            .finish_non_exhaustive()
    }
}
