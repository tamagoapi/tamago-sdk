mod stand_in;

use stand_in::StandIn;
use tamagoapi::{SensorRequest, Tamago};
use tokio::task::JoinSet;

const CALLERS: usize = 50;
const THIS_TEST: &str = "many_callers_at_once_each_get_their_own_answer_on_one_connection";
const CALLS_NOW: &str = "MANY_CALLERS_CALL_NOW";

#[tokio::test]
async fn many_callers_at_once_each_get_their_own_answer_on_one_connection() {
    if std::env::var_os(CALLS_NOW).is_some() {
        return many_callers_call().await;
    }
    let tamago = StandIn::answering_payloads_once_this_many_wait(CALLERS).await;

    let callers = tamago
        .led_to(std::env::current_exe().unwrap())
        .args(["--exact", THIS_TEST])
        .env(CALLS_NOW, "")
        .output()
        .await
        .unwrap();

    let said = String::from_utf8_lossy(&callers.stdout);
    assert!(callers.status.success(), "{said}");
    assert!(said.contains("1 passed"), "{said}");
    assert_eq!(tamago.connections(), ["api.tamagoapi.com:443"]);
    assert!(tamago.site_requests().is_empty());
}

async fn many_callers_call() {
    let tamago = Tamago::new("made-up API key");
    let mut callers = JoinSet::new();
    for number in 0..CALLERS {
        let tamago = tamago.clone();
        callers.spawn(async move {
            let abck = format!("caller {number}");
            let request = SensorRequest {
                abck: &abck,
                script: Some("var madeUp = 1;"),
                ..SensorRequest::default()
            };
            let answer = tamago.sensor(request).await.unwrap();
            assert_eq!(answer.payload, format!("made-up payload for {abck}"));
        });
    }
    while let Some(caller) = callers.join_next().await {
        caller.unwrap();
    }
}
