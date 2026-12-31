#[path = "visits/reese84.rs"]
mod reese84;

use std::collections::{HashMap, VecDeque};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use http_body_util::{BodyExt, Full};
use hyper::body::{Bytes, Incoming};
use hyper::service::service_fn;
use hyper::{Request, Response};
use hyper_util::rt::{TokioExecutor, TokioIo};
use hyper_util::server::conn::auto;
use serde_json::{Value, json};
use tamagoapi::{Failure, Settings, Step, Tamago, UtmvcRequest, Visit, VisitRequest};
use tokio::net::TcpListener;
use tokio::time::{sleep, timeout};

const RULES: &str = include_str!("../../cases/sensor/rules/made-up.json");
const UTMVC_RULES: &str = include_str!("../../cases/utmvc/rules/made-up.json");
const FIVE_MINUTES: Duration = Duration::from_secs(300);
const TIME_LIMIT: Duration = Duration::from_secs(5);
const SOON: Duration = Duration::from_millis(100);
const LONG_ENOUGH: Duration = Duration::from_secs(10);
const COOKIES: [(&str, &str); 2] = [
    ("made_up_abck", "secret-abck"),
    ("made_up_bm_sz", "secret-bm-sz"),
];
const VISIT: VisitRequest<'static> = VisitRequest {
    protection: "sensor",
    page_url: "https://www.example.com/",
    page: "<script type=\"application/made-up\" src=\"/made-up/secret.js\"></script>",
    user_agent: "made-up user agent",
    ip: None,
};

#[derive(Clone)]
enum Rules {
    Served(Value),
    Refused,
    NeverAnswered,
}

#[derive(Clone)]
struct ScriptedTamago {
    address: String,
    asked: Arc<Mutex<Asked>>,
}

struct Asked {
    rules: VecDeque<Rules>,
    for_the_rules: usize,
    with: Value,
    for_a_payload: usize,
    busy_seconds: VecDeque<u64>,
}

impl ScriptedTamago {
    async fn with_rules(rules: impl IntoIterator<Item = Rules>) -> Self {
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let tamago = Self {
            address: "http://".to_owned() + &listener.local_addr().unwrap().to_string(),
            asked: Arc::new(Mutex::new(Asked {
                rules: rules.into_iter().collect(),
                for_the_rules: 0,
                with: Value::Null,
                for_a_payload: 0,
                busy_seconds: VecDeque::new(),
            })),
        };
        let answering = tamago.clone();
        tokio::spawn(async move {
            loop {
                let (caller, _) = listener.accept().await.unwrap();
                let tamago = answering.clone();
                tokio::spawn(async move {
                    let answers = service_fn(move |request| tamago.clone().answer(request));
                    let _ = auto::Builder::new(TokioExecutor::new())
                        .serve_connection(TokioIo::new(caller), answers)
                        .await;
                });
            }
        });
        tamago
    }

    async fn answer(self, request: Request<Incoming>) -> hyper::Result<Response<Full<Bytes>>> {
        let (status, answer) = match request.uri().path() {
            "/v1/page-parsing-rules" => match self.next_rules() {
                Rules::Served(rules) => (200, rules),
                Rules::Refused => (
                    401,
                    json!({"error": {"code": "api_key_refused", "message": "Made-up."}}),
                ),
                Rules::NeverAnswered => std::future::pending().await,
            },
            "/v1/usage" => (200, json!({"remaining": 1, "used": {}})),
            _ => {
                let asked = request.into_body().collect().await?.to_bytes();
                let asked: Value =
                    serde_json::from_slice(&zstd::decode_all(&asked[..]).unwrap()).unwrap();
                let mut so_far = self.asked.lock().unwrap();
                so_far.with = asked;
                so_far.for_a_payload += 1;
                let busy = so_far.busy_seconds.pop_front();
                drop(so_far);
                if let Some(seconds) = busy {
                    let answer = json!({"error": {"code": "busy", "message": "Made-up."}});
                    let answer = Response::builder()
                        .status(503)
                        .header("retry-after", seconds)
                        .body(Full::from(answer.to_string()));
                    return Ok(answer.unwrap());
                }
                (
                    200,
                    json!({"payload": "secret-payload", "context": "secret-context"}),
                )
            }
        };
        let answer = Response::builder()
            .status(status)
            .body(Full::from(answer.to_string()));
        Ok(answer.unwrap())
    }

    fn next_rules(&self) -> Rules {
        let mut asked = self.asked.lock().unwrap();
        asked.for_the_rules += 1;
        if asked.rules.len() > 1 {
            asked.rules.pop_front().unwrap()
        } else {
            asked.rules[0].clone()
        }
    }

    fn asked_for_the_rules(&self) -> usize {
        self.asked.lock().unwrap().for_the_rules
    }

    async fn is_asked_for_the_rules(&self, times: usize) {
        let asked = async {
            while self.asked_for_the_rules() < times {
                sleep(Duration::from_millis(5)).await;
            }
        };
        timeout(LONG_ENOUGH, asked).await.unwrap();
    }

    fn called_every(&self, every: Duration) -> Tamago {
        let settings = Settings {
            address: self.address.clone(),
            time_limit: TIME_LIMIT,
        };
        Tamago::asking_for_the_rules_every(every, "made-up API key", settings)
    }
}

fn made_up_rules() -> Value {
    serde_json::from_str(RULES).unwrap()
}

fn rules_with(place: &str, value: Value) -> Value {
    changed(made_up_rules(), place, value)
}

fn utmvc_rules() -> Value {
    serde_json::from_str(UTMVC_RULES).unwrap()
}

fn changed(mut rules: Value, place: &str, value: Value) -> Value {
    *rules.pointer_mut(place).unwrap() = value;
    rules
}

async fn first_payload(visit: &mut Visit) -> String {
    match visit.script_fetched("secret-script", COOKIES).await {
        Ok(Step::SendPayload { body, .. }) => body,
        other => panic!("{other:?}"),
    }
}

#[tokio::test]
async fn a_visit_keeps_the_rules_it_started_with() {
    let changed = rules_with(
        "/protections/sensor/payload_post/body/json_member",
        json!("changed_member"),
    );
    let tamago =
        ScriptedTamago::with_rules([Rules::Served(made_up_rules()), Rules::Served(changed)]).await;
    let caller = tamago.called_every(SOON);
    let (mut before, _) = caller.start_visit(VISIT).await.unwrap();
    tamago.is_asked_for_the_rules(3).await;
    let (mut after, _) = caller.start_visit(VISIT).await.unwrap();

    assert_eq!(
        first_payload(&mut before).await,
        r#"{"made_up_member":"secret-payload"}"#
    );
    assert_eq!(
        first_payload(&mut after).await,
        r#"{"changed_member":"secret-payload"}"#
    );
}

#[tokio::test]
async fn asking_whether_a_visit_is_done_asks_tamago_for_nothing() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let (mut visit, _) = caller.start_visit(VISIT).await.unwrap();
    first_payload(&mut visit).await;
    assert!(!visit.is_done(COOKIES));
    assert!(!visit.is_done([COOKIES[1]]));
    assert!(visit.is_done([("made_up_abck", "a made-up-done cookie")]));
    assert_eq!(tamago.asked.lock().unwrap().for_a_payload, 1);
    let step = visit.payload_sent(COOKIES).await.unwrap();
    assert!(matches!(step, Step::SendPayload { .. }), "{step:?}");
}

#[tokio::test]
async fn a_visit_can_be_walked_in_a_task_of_its_own() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let walked = tokio::spawn(async move {
        let cookies: HashMap<String, String> = COOKIES
            .map(|(name, value)| (name.to_owned(), value.to_owned()))
            .into();
        let (mut visit, _) = caller.start_visit(VISIT).await?;
        visit.script_fetched("made-up script", &cookies).await?;
        visit.payload_sent(&cookies).await
    });
    let step = walked.await.unwrap().unwrap();
    assert!(matches!(step, Step::SendPayload { .. }), "{step:?}");
}

#[tokio::test]
async fn asking_stops_when_the_last_tamago_is_dropped_and_the_visit_goes_on() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(SOON);
    let (mut visit, _) = caller.start_visit(VISIT).await.unwrap();
    let last = caller.clone();
    drop(caller);
    let asked = tamago.asked_for_the_rules();
    tamago.is_asked_for_the_rules(asked + 2).await;

    drop(last);
    sleep(SOON).await;
    let asked = tamago.asked_for_the_rules();
    sleep(SOON * 5).await;
    first_payload(&mut visit).await;
    sleep(SOON * 5).await;
    assert_eq!(tamago.asked_for_the_rules(), asked);
}

#[tokio::test]
async fn start_visit_asks_when_there_are_no_rules_yet_and_hands_that_failure_on() {
    let tamago = ScriptedTamago::with_rules([
        Rules::Refused,
        Rules::Refused,
        Rules::Served(made_up_rules()),
    ])
    .await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let failure = caller.start_visit(VISIT).await.unwrap_err();
    assert!(
        matches!(failure, Failure::ApiKeyRefused { .. }),
        "{failure:?}"
    );
    caller.start_visit(VISIT).await.unwrap();
    caller.start_visit(VISIT).await.unwrap();
    assert_eq!(tamago.asked_for_the_rules(), 3);
}

#[tokio::test]
async fn no_call_waits_for_newer_rules() {
    let tamago =
        ScriptedTamago::with_rules([Rules::Served(made_up_rules()), Rules::NeverAnswered]).await;
    let caller = tamago.called_every(Duration::from_secs(1));
    caller.usage().await.unwrap();
    tamago.is_asked_for_the_rules(2).await;
    let calls = async {
        caller.usage().await.unwrap();
        let (mut visit, _) = caller.start_visit(VISIT).await.unwrap();
        first_payload(&mut visit).await;
    };
    timeout(Duration::from_millis(900), calls).await.unwrap();
}

#[tokio::test]
async fn an_answer_that_holds_no_rules_does_not_replace_them() {
    let tamago = ScriptedTamago::with_rules([
        Rules::Served(made_up_rules()),
        Rules::Served(json!({"status": "ok"})),
    ])
    .await;
    let caller = tamago.called_every(SOON);
    tamago.is_asked_for_the_rules(3).await;
    assert_eq!(caller.page_parsing_rules().await.unwrap(), made_up_rules());
}

#[test]
fn a_tamago_made_before_tokio_runs_follows_changed_rules_across_runtimes() {
    let serving = tokio::runtime::Runtime::new().unwrap();
    let changed = rules_with("/protections/sensor", json!({"made_up": "rule"}));
    let tamago = serving.block_on(ScriptedTamago::with_rules([
        Rules::Served(made_up_rules()),
        Rules::Served(changed.clone()),
    ]));
    let caller = tamago.called_every(SOON);
    let first = tokio::runtime::Runtime::new().unwrap();
    let served = first.block_on(caller.page_parsing_rules()).unwrap();
    assert_eq!(served, made_up_rules());
    drop(first);

    let second = tokio::runtime::Runtime::new().unwrap();
    second.block_on(async {
        let follows = async {
            while caller.page_parsing_rules().await.unwrap() != changed {
                sleep(Duration::from_millis(5)).await;
            }
        };
        timeout(LONG_ENOUGH, follows).await.unwrap();
    });
}

#[tokio::test]
async fn rules_this_version_cannot_read_say_to_update_it() {
    for (place, value) in [
        ("/form", json!(2)),
        ("/protections", json!({})),
        ("/protections/sensor/script_url/take", json!("first")),
        ("/protections/sensor/script_url/src_matches", json!("(")),
        (
            "/protections/sensor/abck",
            json!({"find": "cookie_contains", "name": "a", "text": "b"}),
        ),
        (
            "/protections/sensor/page_inputs/character_code_units",
            json!("utf-8"),
        ),
        (
            "/protections/sensor/payload_post/url/rule",
            json!("another_rule"),
        ),
    ] {
        let rules = rules_with(place, value);
        let tamago = ScriptedTamago::with_rules([Rules::Served(rules)]).await;
        let caller = tamago.called_every(FIVE_MINUTES);
        let failure = caller.start_visit(VISIT).await.unwrap_err();
        assert!(
            matches!(failure, Failure::UpdateTheSdk { .. }),
            "{place}: {failure:?}"
        );
        assert!(failure.to_string().ends_with("Update the SDK."));
        assert_eq!(failure.code(), None);
    }
}

#[tokio::test]
async fn the_last_script_that_fits_the_rule_counts() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let page = "<script type=\"application/made-up\" src=\"/made-up/first.js\"></script>\
        <script type=\"application/made-up\" src=\"/made-up/last.js\"></script>\
        <script type=\"application/other\" src=\"/made-up/other.js\"></script>";
    let request = VisitRequest { page, ..VISIT };
    match caller.start_visit(request).await.unwrap() {
        (_, Step::FetchScript { url, .. }) => {
            assert_eq!(url, "https://www.example.com/made-up/last.js");
        }
        other => panic!("{other:?}"),
    }
}

#[tokio::test]
async fn a_failure_of_a_rule_names_it() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let failure = caller
        .start_visit(VisitRequest { page: "", ..VISIT })
        .await
        .unwrap_err();
    assert_eq!(
        failure.to_string(),
        "The page-parsing rule script_url finds nothing on the page, in the cookies or in the site's answer."
    );
}

#[tokio::test]
async fn printing_a_visit_shows_no_page_cookie_script_or_payload() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let (mut visit, fetch) = caller.start_visit(VISIT).await.unwrap();
    let send = visit.script_fetched("secret-script", COOKIES).await;
    let missing = visit.payload_sent([COOKIES[1]]).await;
    let prints = format!(
        "{VISIT:?} {VISIT:#?} {visit:?} {visit:#?} {fetch:?} {fetch:#?} {send:?} {send:#?} {missing:?}"
    );
    assert!(prints.contains("SendPayload"), "{prints}");
    assert!(!prints.contains("secret"), "{prints}");
}

const SCRIPT_AND_INPUTS: &str = "<script type=\"application/made-up\" src=\"/made-up/secret.js\"></script>\
    <input type=\"color\"><input type=\"date\">";

async fn page_inputs_read_from(page: &str) -> Value {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let request = VisitRequest { page, ..VISIT };
    let (mut visit, step) = caller.start_visit(request).await.unwrap();
    match step {
        Step::FetchScript { url, .. } => {
            assert_eq!(url, "https://www.example.com/made-up/secret.js");
        }
        other => panic!("{other:?}"),
    }
    first_payload(&mut visit).await;
    let asked = tamago.asked.lock().unwrap();
    asked.with["page_inputs"].clone()
}

async fn start_visit_does_not_hold_the_caller(page: &str) {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let request = VisitRequest { page, ..VISIT };
    let started = Instant::now();
    caller.start_visit(request).await.unwrap();
    let held = started.elapsed();
    assert!(held < TIME_LIMIT, "{held:?}");
}

#[tokio::test]
async fn a_deeply_nested_page_does_not_hold_start_visit() {
    let nested = "<div>".repeat(64_000) + &"</div>".repeat(64_000);
    start_visit_does_not_hold_the_caller(&(nested + SCRIPT_AND_INPUTS)).await;
}

#[tokio::test]
async fn a_nested_page_with_end_tags_that_close_nothing_does_not_hold_start_visit() {
    let nested = "<div></x>".repeat(16_000);
    start_visit_does_not_hold_the_caller(&(nested + SCRIPT_AND_INPUTS)).await;
}

fn page_that_reopens_many_tags() -> String {
    let different: String = (0..240).map(|id| format!("<b id={id}>")).collect();
    "<p>".to_owned() + &different + &"<p>x".repeat(32_000)
}

#[tokio::test]
async fn a_page_that_reopens_many_tags_does_not_hold_start_visit() {
    let expected = page_inputs_read_from(SCRIPT_AND_INPUTS).await;
    let page = page_that_reopens_many_tags() + SCRIPT_AND_INPUTS;
    start_visit_does_not_hold_the_caller(&page).await;
    assert_eq!(page_inputs_read_from(&page).await, expected);
}

#[tokio::test]
async fn an_ordinary_large_page_does_not_hold_start_visit() {
    let large = "<p>ordinary</p>".repeat(20_000);
    start_visit_does_not_hold_the_caller(&(large + SCRIPT_AND_INPUTS)).await;
}

#[tokio::test]
async fn the_script_and_the_inputs_are_found_after_many_elements() {
    let expected = page_inputs_read_from(SCRIPT_AND_INPUTS).await;
    for (before, repeated, after) in [
        ("<svg>", "<path d=\"M0 0\"/>", "</svg>"),
        ("<ul>", "<li>made-up", "</ul>"),
        ("", "<p>made-up", ""),
        ("<select>", "<option>made-up", "</select>"),
        ("", "<div>", ""),
        ("", "<div></x>", ""),
        ("", "<b>", ""),
        ("<svg>", "<g>", ""),
        ("", "<div><title>made-up</title><style>made-up</style>", ""),
    ] {
        let page = [before, &repeated.repeat(2_000), after, SCRIPT_AND_INPUTS].concat();
        assert_eq!(page_inputs_read_from(&page).await, expected, "{repeated}");
    }
}

const UTMVC_VISIT: VisitRequest<'static> = VisitRequest {
    protection: "utmvc",
    page_url: "https://www.example.com/made-up-page?made=up#part",
    page: "<script type=\"application/made-up\" src=\"/made-up?made=secret\"></script>",
    user_agent: "made-up user agent",
    ip: None,
};

fn session_cookies(number: usize) -> Vec<(String, String)> {
    let cookie = |n| {
        (
            format!("made_up_session_{n}"),
            format!("secret-session-{n}"),
        )
    };
    (0..number).map(cookie).collect()
}

async fn utmvc_visit(rules: Value) -> (ScriptedTamago, Visit) {
    let tamago = ScriptedTamago::with_rules([Rules::Served(rules)]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let (visit, _) = caller.start_visit(UTMVC_VISIT).await.unwrap();
    (tamago, visit)
}

#[tokio::test]
async fn a_utmvc_payload_needs_no_rules() {
    let tamago = ScriptedTamago::with_rules([Rules::Refused]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let request = UtmvcRequest {
        user_agent: "made-up user agent",
        script: "made-up script",
        session_ids: &["made-up-session"],
    };
    let answer = caller.utmvc(request).await.unwrap();
    assert_eq!(answer.payload, "secret-payload");
    assert_eq!(
        tamago.asked.lock().unwrap().with,
        json!({
            "user_agent": "made-up user agent",
            "script": "made-up script",
            "session_ids": ["made-up-session"],
        })
    );
}

#[tokio::test]
async fn a_utmvc_visit_takes_as_many_cookies_as_the_rules_allow() {
    let (tamago, mut visit) = utmvc_visit(utmvc_rules()).await;
    for (number, is_taken) in [(1, false), (2, true), (5, true), (6, false)] {
        let cookies = session_cookies(number);
        let cookies = cookies.iter().map(|(name, value)| (name, value));
        let step = visit.script_fetched("made-up script", cookies).await;
        assert_eq!(step.is_ok(), is_taken, "{number}: {step:?}");
    }
    assert_eq!(tamago.asked.lock().unwrap().for_a_payload, 2);
}

#[tokio::test]
async fn a_utmvc_visit_ends_with_its_cookie() {
    let (tamago, mut visit) = utmvc_visit(utmvc_rules()).await;
    let cookies = session_cookies(2);
    let held = || cookies.iter().map(|(name, value)| (name, value));
    visit
        .script_fetched("made-up script", held())
        .await
        .unwrap();
    assert!(visit.is_done(held()));
    assert_eq!(visit.payload_sent(held()).await.unwrap(), Step::Done);
    assert_eq!(tamago.asked.lock().unwrap().for_a_payload, 1);
}

#[tokio::test]
async fn rules_without_a_request_after_the_cookie_give_no_then_fetch() {
    let mut rules = utmvc_rules();
    let utmvc = rules["protections"]["utmvc"].as_object_mut().unwrap();
    utmvc.remove("payload_request").unwrap();
    let (_tamago, mut visit) = utmvc_visit(rules).await;
    let cookies = session_cookies(2);
    let held = cookies.iter().map(|(name, value)| (name, value));
    match visit.script_fetched("made-up script", held).await.unwrap() {
        Step::SetCookie {
            name, then_fetch, ..
        } => {
            assert_eq!(name, "made_up_payload");
            assert_eq!(then_fetch, None);
        }
        other => panic!("{other:?}"),
    }
}

#[tokio::test]
async fn utmvc_rules_this_version_cannot_read_say_to_update_it() {
    for (place, value) in [
        ("/session_ids/order", json!("by_name")),
        ("/session_ids/at_most", json!("five")),
        ("/payload_cookie/value/from", json!("script")),
        ("/payload_cookie/host_of", json!("script_url")),
        ("/payload_request/after/rule", json!("script_url")),
        ("/payload_request/url/resolve_against", json!("script_url")),
        (
            "/payload_request/url/query/1",
            json!({"name": "chance", "make": "another_number"}),
        ),
        ("/payload_request/url/query/1", json!({"name": "chance"})),
        (
            "/visit_done",
            json!({"find": "cookie_contains", "name": "a", "text": "b"}),
        ),
    ] {
        let rules = changed(utmvc_rules(), &format!("/protections/utmvc{place}"), value);
        let tamago = ScriptedTamago::with_rules([Rules::Served(rules)]).await;
        let caller = tamago.called_every(FIVE_MINUTES);
        let failure = caller.start_visit(UTMVC_VISIT).await.unwrap_err();
        assert!(
            matches!(failure, Failure::UpdateTheSdk { .. }),
            "{place}: {failure:?}"
        );
    }
}

#[tokio::test]
async fn printing_a_utmvc_visit_shows_no_page_cookie_script_or_payload() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(utmvc_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let (mut visit, fetch) = caller.start_visit(UTMVC_VISIT).await.unwrap();
    let cookies = session_cookies(2);
    let held = cookies.iter().map(|(name, value)| (name, value));
    let missing = visit.script_fetched("secret-script", held.clone().skip(1));
    let missing = missing.await.unwrap_err();
    let set = visit.script_fetched("secret-script", held).await.unwrap();
    let Step::SetCookie { then_fetch, .. } = &set else {
        panic!("{set:?}")
    };
    let answer = caller.utmvc(UtmvcRequest::default()).await.unwrap();
    let prints = format!(
        "{visit:?} {visit:#?} {fetch:?} {fetch:#?} {set:?} {set:#?} {then_fetch:?} {missing} {missing:?} {answer:?}"
    );
    assert!(prints.contains("SetCookie"), "{prints}");
    assert!(!prints.contains("secret"), "{prints}");
    assert!(!prints.contains("chance"), "{prints}");
}
