use std::error::Error;
use std::time::{Duration, Instant};

use tamagoapi::{Failure, Settings, Tamago};
use tokio::net::TcpListener;
use tokio::time::timeout;

async fn made_with_a_silent_tamago(time_limit: Duration) -> (Tamago, TcpListener) {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let address = "http://".to_owned() + &listener.local_addr().unwrap().to_string();
    let settings = Settings {
        address,
        time_limit,
    };
    let tamago = Tamago::with_settings("made-up API key", settings);
    (tamago, listener)
}

#[tokio::test]
async fn the_connection_is_opened_before_the_first_call() {
    let (_tamago, listener) = made_with_a_silent_tamago(Duration::from_secs(30)).await;
    let opened = timeout(Duration::from_secs(10), listener.accept()).await;
    opened.unwrap().unwrap();
}

#[tokio::test]
async fn a_silent_tamago_gives_no_answer_once_the_time_limit_passes() {
    let limit = Duration::from_millis(300);
    let (tamago, _listener) = made_with_a_silent_tamago(limit).await;
    let started = Instant::now();
    let failure = tamago.usage().await.unwrap_err();
    assert!(started.elapsed() >= limit);
    assert!(started.elapsed() < Duration::from_secs(10));
    assert!(matches!(failure, Failure::NoAnswer { .. }), "{failure:?}");
    assert_eq!(
        failure.source().unwrap().to_string(),
        "the time limit passed"
    );
}

#[test]
fn tamago_can_be_made_before_tokio_runs() {
    let settings = Settings {
        address: "http://127.0.0.1:1".to_owned(),
        time_limit: Duration::from_secs(10),
    };
    let tamago = Tamago::with_settings("made-up API key", settings);
    let runtime = tokio::runtime::Runtime::new().unwrap();
    let failure = runtime.block_on(tamago.usage()).unwrap_err();
    assert!(matches!(failure, Failure::NoAnswer { .. }), "{failure:?}");
}
