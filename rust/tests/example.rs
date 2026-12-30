mod stand_in;

use std::path::Path;

use stand_in::StandIn;

const ONE_PAYLOAD: &str = include_str!("../../examples/rust/get_a_payload.rs");
const A_VISIT: &str = include_str!("../../examples/rust/walk_a_visit.rs");
const FRONT_PAGE: &str = include_str!("../README.md");

async fn says(example: &str, stand_in: &StandIn) -> String {
    let built = Path::new(env!("CARGO_TARGET_TMPDIR")).with_file_name("debug");
    let example = stand_in
        .led_to(built.join("examples").join(example))
        .env("TAMAGO_API_KEY", "made-up API key")
        .output()
        .await
        .unwrap();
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

#[test]
fn the_front_page_shows_both_examples() {
    for example in [ONE_PAYLOAD, A_VISIT] {
        assert!(FRONT_PAGE.contains(&format!("```rust,no_run\n{example}```\n")));
    }
}
