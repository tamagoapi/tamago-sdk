use std::error::Error;
use std::time::Duration;

use tamagoapi::{Failure, Reese84Request, SensorRequest, Settings, Tamago, UtmvcRequest};
use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::TcpListener;

const API_KEY: &str = "secret-key";
const REQUEST: SensorRequest<'static> = SensorRequest {
    page_url: "https://www.example.com/",
    user_agent: "made-up user agent",
    abck: "secret-abck",
    bm_sz: "secret-bm-sz",
    ip: None,
    script_url: None,
    script: Some("secret-script"),
    script_hash: None,
    page_inputs: None,
    page_inputs_later: None,
    context: None,
};

const UTMVC_REQUEST: UtmvcRequest<'static> = UtmvcRequest {
    user_agent: "made-up user agent",
    script: "secret-script",
    session_ids: &["secret-session"],
};

const REESE84_REQUEST: Reese84Request<'static> = Reese84Request {
    page_url: "https://www.example.com/",
    user_agent: "made-up user agent",
    script_url: "https://www.example.com/made-up/secret",
    script: Some("secret-script"),
    script_hash: None,
};

async fn asked(status: u16, body: &'static str) -> (Tamago, Failure) {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let address = "http://".to_owned() + &listener.local_addr().unwrap().to_string();
    tokio::spawn(async move {
        loop {
            let (mut caller, _) = listener.accept().await.unwrap();
            let answer = format!(
                "HTTP/1.1 {status} Made-up\r\nlocation: /\r\nconnection: close\r\ncontent-length: {}\r\n\r\n{body}",
                body.len()
            );
            let _ = caller.read(&mut [0; 4096]).await;
            let _ = caller.write_all(answer.as_bytes()).await;
        }
    });
    asked_at(API_KEY, address).await
}

async fn asked_at(api_key: &str, address: String) -> (Tamago, Failure) {
    let settings = Settings {
        address,
        time_limit: Duration::from_millis(900),
    };
    let tamago = Tamago::with_settings(api_key, settings);
    let failure = tamago.sensor(REQUEST).await.unwrap_err();
    (tamago, failure)
}

fn printed(failure: &Failure) -> String {
    let mut printed = format!("{failure} {failure:?} {failure:#?}");
    let mut deeper = failure.source();
    while let Some(cause) = deeper {
        printed += &format!(" {cause} {cause:?}");
        deeper = cause.source();
    }
    printed
}

#[tokio::test]
async fn printing_shows_no_api_key_cookie_or_script() {
    let mut prints = vec![format!(
        "{REQUEST:?} {REQUEST:#?} {UTMVC_REQUEST:?} {UTMVC_REQUEST:#?} {REESE84_REQUEST:?} {REESE84_REQUEST:#?}"
    )];
    for code in [
        "api_key_refused",
        "out_of_requests",
        "site_not_on_allow_list",
        "not_found",
        "bad_request",
        "script_not_handled",
        "send_the_whole_script",
        "page_not_profiled",
        "busy",
        "made_up_code",
    ] {
        let body = format!(r#"{{"error":{{"code":"{code}","message":"Made-up sentence."}}}}"#);
        let (tamago, failure) = asked(422, body.leak()).await;
        assert_eq!(failure.code(), Some(code));
        assert_eq!(failure.to_string(), "Made-up sentence.");
        prints.push(format!("{tamago:?} {tamago:#?} {}", printed(&failure)));
    }
    for (tamago, failure) in [
        asked(200, r#"{"payload":["secret-script"]}"#).await,
        asked(502, "secret-script").await,
        asked_at("secret-key\n", "http://127.0.0.1:1".to_owned()).await,
        asked_at(API_KEY, "http://127.0.0.1:1".to_owned()).await,
        asked_at(API_KEY, "no address secret-key".to_owned()).await,
    ] {
        assert!(matches!(failure, Failure::NoAnswer { .. }), "{failure:?}");
        prints.push(format!("{tamago:?} {tamago:#?} {}", printed(&failure)));
    }
    for print in prints {
        assert!(!print.contains("secret"), "{print}");
    }
}

#[tokio::test]
async fn a_failure_without_an_answer_says_why() {
    let (_, failure) = asked(502, "<title>Bad gateway</title>").await;
    assert_eq!(
        failure.source().unwrap().to_string(),
        "an answer with status 502 came, and it is not one of Tamago's"
    );
    let (_, failure) = asked_at("made-up\n", "http://127.0.0.1:1".to_owned()).await;
    let why = failure.source().unwrap().to_string();
    assert!(why.starts_with("the API key holds a letter"), "{why}");
}

#[tokio::test]
async fn an_answer_that_redirects_is_not_followed() {
    let (_, failure) = asked(307, "").await;
    assert_eq!(
        failure.source().unwrap().to_string(),
        "an answer with status 307 came, and it is not one of Tamago's"
    );
}
