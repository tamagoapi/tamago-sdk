mod stand_in;

use std::path::Path;
use std::process::Output;
use std::sync::atomic::Ordering;

use stand_in::StandIn;

const ONE_PAYLOAD: &str = include_str!("../../examples/rust/get_a_payload.rs");
const A_VISIT: &str = include_str!("../../examples/rust/walk_a_visit.rs");
const A_UTMVC_VISIT: &str = include_str!("../../examples/rust/walk_a_utmvc_visit.rs");
const A_REESE84_VISIT: &str = include_str!("../../examples/rust/walk_a_reese84_visit.rs");
const FRONT_PAGE: &str = include_str!("../README.md");

async fn runs(example: &str, stand_in: &StandIn) -> Output {
    let built = Path::new(env!("CARGO_TARGET_TMPDIR")).with_file_name("debug");
    stand_in
        .led_to(built.join("examples").join(example))
        .env("TAMAGO_API_KEY", "made-up API key")
        .output()
        .await
        .unwrap()
}

async fn says(example: &str, stand_in: &StandIn) -> String {
    let example = runs(example, stand_in).await;
    assert_eq!(String::from_utf8_lossy(&example.stderr), "");
    String::from_utf8(example.stdout).unwrap()
}

#[tokio::test]
async fn the_first_example_gets_a_payload() {
    let stand_in = StandIn::answering_payloads_once_this_many_wait(1).await;
    assert_eq!(
        says("get_a_payload", &stand_in).await,
        "made-up payload for the _abck cookie the site set\n"
    );
    assert_eq!(stand_in.connections(), ["api.tamagoapi.com:443"]);
    assert!(stand_in.site_requests().is_empty());
}

#[tokio::test]
async fn the_second_example_walks_a_visit_and_the_site_sees_only_the_caller() {
    let stand_in = StandIn::answering_payloads_once_this_many_wait(1).await;
    assert_eq!(
        says("walk_a_visit", &stand_in).await,
        "The visit is done after 2 payloads.\n"
    );
    let mut connections = stand_in.connections();
    connections.sort();
    assert_eq!(
        connections,
        ["api.tamagoapi.com:443", "www.example.com:443"]
    );
    assert_eq!(
        stand_in.site_requests(),
        [
            "GET / | the user agent you send to the site |  | ",
            "GET /made-up/script.js | the user agent you send to the site |  | ",
            "POST /made-up/script.js | the user agent you send to the site | text/made-up | {\"made_up_member\":\"made-up payload for made-up-abck-1\"}",
            "POST /made-up/script.js | the user agent you send to the site | text/made-up | {\"made_up_member\":\"made-up payload for made-up-abck-2\"}",
        ]
    );
}

#[tokio::test]
async fn the_second_example_stops_at_its_own_limit() {
    let stand_in = StandIn::answering_payloads_once_this_many_wait(1).await;
    let seen = &stand_in.seen;
    seen.payloads_until_done.store(100, Ordering::Relaxed);
    let example = runs("walk_a_visit", &stand_in).await;
    let said = String::from_utf8_lossy(&example.stderr);
    assert!(!example.status.success());
    assert!(
        said.contains("The site still asks for more payloads."),
        "{said}"
    );
    assert_eq!(stand_in.site_requests().len(), 2 + 5);
    assert_eq!(seen.payloads_counted.load(Ordering::Relaxed), 5);
}

#[tokio::test]
async fn a_visit_that_ends_with_its_last_allowed_payload_is_done() {
    let stand_in = StandIn::answering_payloads_once_this_many_wait(1).await;
    let seen = &stand_in.seen;
    seen.payloads_until_done.store(5, Ordering::Relaxed);
    assert_eq!(
        says("walk_a_visit", &stand_in).await,
        "The visit is done after 5 payloads.\n"
    );
    assert_eq!(seen.payloads_counted.load(Ordering::Relaxed), 5);
}

#[tokio::test]
async fn the_utmvc_example_sets_the_cookie_and_makes_the_request_that_carries_it() {
    let stand_in = StandIn::answering_payloads_once_this_many_wait(1).await;
    assert_eq!(
        says("walk_a_utmvc_visit", &stand_in).await,
        "The cookie is set.\n"
    );
    let mut connections = stand_in.connections();
    connections.sort();
    assert_eq!(
        connections,
        ["api.tamagoapi.com:443", "www.example.com:443"]
    );
    assert_eq!(
        stand_in.site_requests(),
        [
            "GET / | the user agent you send to the site |  | ",
            "GET /made-up | the user agent you send to the site |  | ",
            "GET /made-up/resource | the user agent you send to the site |  | ",
        ]
    );
    let last = stand_in.seen.site_cookies.lock().unwrap().pop().unwrap();
    let (query, cookies) = last.split_once(" | ").unwrap();
    assert!(query.starts_with("made=up&chance=0."), "{query}");
    assert_eq!(
        cookies,
        "made_up_bm_sz=made-up-bm-sz; made_up_session_2=made-up-session-b; \
         made_up_session_1=made-up-session-a; \
         made_up_payload=made-up payload for [\"made-up-session-b\",\"made-up-session-a\"]"
    );
    let counted = &stand_in.seen.payloads_counted;
    assert_eq!(counted.load(Ordering::Relaxed), 1);
}

#[tokio::test]
async fn the_reese84_example_preloads_the_script_sets_the_cookie_and_renews_it_once() {
    let stand_in = StandIn::answering_payloads_once_this_many_wait(1).await;
    assert_eq!(
        says("walk_a_reese84_visit", &stand_in).await,
        "The cookie is set. Its renewal is due in 1 s.\nThe cookie is renewed.\n"
    );
    let mut connections = stand_in.connections();
    connections.sort();
    assert_eq!(
        connections,
        ["api.tamagoapi.com:443", "www.example.com:443"]
    );
    let page = "GET / | the user agent you send to the site |  | ";
    let script = "GET /made-up/one | the user agent you send to the site |  | ";
    let payload = "POST /made-up/one | the user agent you send to the site |  | made-up payload";
    assert_eq!(
        stand_in.site_requests(),
        [
            page,
            script,
            page,
            script,
            &format!("{payload} 1"),
            page,
            script,
            &format!("{payload} 2"),
        ]
    );
    let last = stand_in.seen.site_cookies.lock().unwrap().pop().unwrap();
    let (query, cookies) = last.split_once(" | ").unwrap();
    assert_eq!(query, "made=www.example.com");
    assert!(
        cookies.contains("made_up_cookie=made-up-token"),
        "{cookies}"
    );
    let seen = &stand_in.seen;
    assert_eq!(seen.preloads.load(Ordering::Relaxed), 1);
    assert_eq!(seen.payloads_counted.load(Ordering::Relaxed), 2);
}

#[test]
fn the_front_page_shows_every_example() {
    for example in [ONE_PAYLOAD, A_VISIT, A_UTMVC_VISIT, A_REESE84_VISIT] {
        assert!(FRONT_PAGE.contains(&format!("```rust,no_run\n{example}```\n")));
    }
}
