use std::time::Duration;

use serde_json::{Value, json};
use tamagoapi::{
    Failure, Reese84Request, SensorRequest, Settings, SiteAnswer, Step, Tamago, Visit, VisitRequest,
};
use tokio::time::{sleep, timeout};

use super::{
    COOKIES, FIVE_MINUTES, LONG_ENOUGH, Rules, ScriptedTamago, VISIT, changed, made_up_rules,
};

const REESE84_RULES: &str = include_str!("../../../cases/reese84/rules/made-up.json");
const REESE84_VISIT: VisitRequest<'static> = VisitRequest {
    protection: "reese84",
    page_url: "https://www.example.com:8443/made-up-page?made=up#part",
    page: "<script>madeUpAddress = '/made-up/secret?made=up'</script>",
    user_agent: "made-up user agent",
    ip: None,
};
const REESE84_REQUEST: Reese84Request<'static> = Reese84Request {
    page_url: "https://www.example.com/",
    user_agent: "made-up user agent",
    script_url: "https://www.example.com/made-up/one?made=up",
    script: Some("made-up script"),
    script_hash: None,
};
const SITE_ANSWER: SiteAnswer<'static> = SiteAnswer(
    r#"{"made_up_value":"secret-token","made_up_domain":"example.com","made_up_seconds":60}"#,
);

fn reese84_rules() -> Value {
    serde_json::from_str(REESE84_RULES).unwrap()
}

async fn reese84_visit() -> (ScriptedTamago, Visit, Step) {
    let tamago = ScriptedTamago::with_rules([Rules::Served(reese84_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let (visit, step) = caller.start_visit(REESE84_VISIT).await.unwrap();
    (tamago, visit, step)
}

fn missing(asked: Result<Step, Failure>) -> String {
    match asked {
        Err(Failure::NotFoundOnPage { missing, .. }) => missing,
        other => panic!("{other:?}"),
    }
}

#[tokio::test]
async fn a_reese84_payload_and_preloading_need_no_rules() {
    let tamago = ScriptedTamago::with_rules([Rules::Refused]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let answer = caller.reese84(REESE84_REQUEST).await.unwrap();
    assert_eq!(answer.payload, "secret-payload");
    assert_eq!(
        tamago.asked.lock().unwrap().with,
        json!({
            "page_url": "https://www.example.com/",
            "user_agent": "made-up user agent",
            "script_url": "https://www.example.com/made-up/one?made=up",
            "script_hash": "43b218bfe8099dcac898c22123a8b82915bee3c1ef6a3ff57d87c68f2ae5ee9a",
        })
    );
    let page_url = "https://www.example.com/";
    let preloaded = caller.preload("reese84", page_url, "made-up script").await;
    preloaded.unwrap();
    assert_eq!(
        tamago.asked.lock().unwrap().with,
        json!({"protection": "reese84", "page_url": page_url, "script": "made-up script"})
    );
}

#[tokio::test]
async fn a_reese84_visit_is_done_once_the_site_answers_with_the_cookie() {
    let (tamago, mut visit, _) = reese84_visit().await;
    match visit.script_fetched("made-up script", COOKIES).await {
        Ok(Step::SendPayload { url, body, .. }) => {
            assert_eq!(
                url,
                "https://www.example.com:8443/made-up/secret?made=www.example.com:8443"
            );
            assert_eq!(body, "secret-payload");
        }
        other => panic!("{other:?}"),
    }
    assert!(!visit.is_done(COOKIES));
    for answer in [
        "",
        "<title>Made-up</title>",
        "[]",
        "null",
        r#"{"made_up_value":"","made_up_seconds":60}"#,
        r#"{"made_up_value":["secret-token"],"made_up_seconds":60}"#,
    ] {
        let step = visit.payload_sent(SiteAnswer(answer)).await;
        assert_eq!(missing(step), "token_cookie", "{answer}");
        assert!(!visit.is_done(COOKIES), "{answer}");
    }
    let step = visit.payload_sent(SITE_ANSWER).await;
    assert!(matches!(step, Ok(Step::SetCookie { .. })), "{step:?}");
    assert!(visit.is_done(COOKIES));
    assert_eq!(tamago.asked.lock().unwrap().for_a_payload, 1);
}

#[tokio::test]
async fn a_cookie_whose_domain_and_seconds_the_site_leaves_out_is_still_handed_over() {
    let (_tamago, mut visit, _) = reese84_visit().await;
    let answer = SiteAnswer(r#"{"made_up_value":"secret-token"}"#);
    match visit.payload_sent(answer).await.unwrap() {
        Step::SetCookie {
            name,
            value,
            then_fetch,
            domain,
            renew_in_seconds,
            ..
        } => {
            assert_eq!(
                (name.as_str(), value.as_str()),
                ("made_up_cookie", "secret-token")
            );
            assert_eq!((then_fetch, domain, renew_in_seconds), (None, None, None));
        }
        other => panic!("{other:?}"),
    }
}

#[tokio::test]
async fn payload_sent_names_what_the_protection_needs_when_it_gets_the_other() {
    let (tamago, mut visit, _) = reese84_visit().await;
    assert_eq!(missing(visit.payload_sent(COOKIES).await), "token_cookie");
    assert_eq!(tamago.asked.lock().unwrap().for_a_payload, 0);

    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let (mut visit, _) = caller.start_visit(VISIT).await.unwrap();
    assert_eq!(missing(visit.payload_sent(SITE_ANSWER).await), "abck");
    assert_eq!(tamago.asked.lock().unwrap().for_a_payload, 0);
}

async fn is_told_busy_at_once(call: impl Future<Output = Option<Failure>>) -> bool {
    match timeout(Duration::from_secs(5), call).await {
        Ok(Some(Failure::Busy { .. })) => true,
        Ok(other) => panic!("{other:?}"),
        Err(_) => false,
    }
}

#[tokio::test]
async fn only_reese84_has_sixty_seconds_when_the_caller_sets_no_time_limit() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    tamago.asked.lock().unwrap().busy_seconds = [45, 45, 45, 45, 45, 45, 61, 61, 61].into();
    let none_set = Settings {
        address: tamago.address.clone(),
        ..Settings::default()
    };
    let set = Settings {
        time_limit: Duration::from_secs(30),
        ..none_set.clone()
    };
    for (settings, waits) in [(none_set.clone(), true), (set, false), (none_set, false)] {
        let caller = Tamago::with_settings("made-up API key", settings);
        let sensor = async { caller.sensor(SensorRequest::default()).await.err() };
        let reese84 = async { caller.reese84(REESE84_REQUEST).await.err() };
        let preload = async { caller.preload("reese84", "", "").await.err() };
        let (sensor, reese84, preload) = tokio::join!(
            is_told_busy_at_once(sensor),
            is_told_busy_at_once(reese84),
            is_told_busy_at_once(preload)
        );
        assert_eq!((sensor, reese84, preload), (true, !waits, !waits));
    }
}

#[tokio::test]
async fn a_reese84_call_that_waits_holds_no_other_and_sends_nothing_once_dropped() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(made_up_rules())]).await;
    tamago.asked.lock().unwrap().busy_seconds = [4].into();
    let caller = tamago.called_every(FIVE_MINUTES);
    let waits = caller.clone();
    let waits = tokio::spawn(async move { waits.reese84(REESE84_REQUEST).await });
    let asked = async {
        while tamago.asked.lock().unwrap().for_a_payload < 1 {
            sleep(Duration::from_millis(5)).await;
        }
    };
    timeout(LONG_ENOUGH, asked).await.unwrap();
    let others = async {
        caller.usage().await.unwrap();
        caller.sensor(SensorRequest::default()).await.unwrap();
        caller.reese84(REESE84_REQUEST).await.unwrap();
    };
    timeout(Duration::from_secs(3), others).await.unwrap();
    assert!(!waits.is_finished());
    waits.abort();
    sleep(Duration::from_millis(4500)).await;
    assert_eq!(tamago.asked.lock().unwrap().for_a_payload, 3);
}

#[tokio::test]
async fn the_address_in_a_scripts_text_is_read_as_the_rule_says() {
    let tamago = ScriptedTamago::with_rules([Rules::Served(reese84_rules())]).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    for (page, expected) in [
        (
            "<script>madeUpAddress = '/made-up/first?made=up'; madeUpAddress = '/made-up/second?made=up'; madeUpAddress = '/another'</script>",
            Some("/made-up/second?made=up"),
        ),
        (
            "<script>madeUpAddress = '/made-up/first?made=up'</script><script>madeUpAddress = '/made-up/last?made=up'</script>",
            Some("/made-up/last?made=up"),
        ),
        (
            "<script>madeUpAddress = '/made-up/text?made=up'</script><script src=\"/made-up-address\">madeUpAddress = '/made-up/src?made=up'</script>",
            Some("/made-up/text?made=up"),
        ),
        (
            "<script src=\"/made-up-address\"></script><script src=\"/made-up-scripts\"></script><script src=\"/made-up-longeraddress\"></script>",
            Some("/made-up-scripts"),
        ),
        (
            "<p>madeUpAddress = '/made-up/text?made=up'</p><script type=\"\" src=\"/made-up-address\"></script>",
            None,
        ),
        ("<script>madeUpAddress = '/made-up/open?made=up", None),
    ] {
        let request = VisitRequest {
            page,
            ..REESE84_VISIT
        };
        let found = match caller.start_visit(request).await {
            Ok((_, Step::FetchScript { url, .. })) => Some(url),
            Err(Failure::NotFoundOnPage { missing, .. }) if missing == "script_url" => None,
            other => panic!("{other:?}"),
        };
        let expected = expected.map(|path| "https://www.example.com:8443".to_owned() + path);
        assert_eq!(found, expected, "{page}");
    }
}

#[tokio::test]
async fn reese84_rules_this_version_cannot_read_say_to_update_it() {
    for (place, value) in [
        ("/script_url/alternatives/0/find", json!("another_kind")),
        ("/script_url/alternatives/0/value_matches", json!("(")),
        ("/script_url/alternatives/1/src_length", json!("sixteen")),
        ("/script_url/alternatives/1/take", json!("first")),
        ("/payload_post/url/rule", json!("another_rule")),
        (
            "/payload_post/url/replace_query/0/host_of",
            json!("script_url"),
        ),
        ("/payload_post/body/from", json!("script")),
        ("/token_cookie/answer_to/rule", json!("script_url")),
        ("/token_cookie/value", json!({"header": "made-up"})),
        ("/token_cookie/renew_after_seconds", json!(60)),
        ("/visit_done", json!({"find": "no_sign"})),
    ] {
        let place = format!("/protections/reese84{place}");
        let rules = changed(reese84_rules(), &place, value);
        let tamago = ScriptedTamago::with_rules([Rules::Served(rules)]).await;
        let caller = tamago.called_every(FIVE_MINUTES);
        let failure = caller.start_visit(REESE84_VISIT).await.unwrap_err();
        assert!(
            matches!(failure, Failure::UpdateTheSdk { .. }),
            "{place}: {failure:?}"
        );
    }
}

#[tokio::test]
async fn printing_a_reese84_visit_shows_no_page_cookie_script_or_payload() {
    let (tamago, mut visit, fetch) = reese84_visit().await;
    let send = visit.script_fetched("secret-script", COOKIES).await;
    let missing = visit.payload_sent(SiteAnswer("secret")).await;
    let set = visit.payload_sent(SITE_ANSWER).await;
    let caller = tamago.called_every(FIVE_MINUTES);
    let answer = caller.reese84(REESE84_REQUEST).await;
    let prints = format!(
        "{visit:?} {visit:#?} {fetch:?} {send:?} {send:#?} {missing:?} {SITE_ANSWER:?} {SITE_ANSWER:#?} {set:?} {set:#?} {answer:?} {answer:#?}"
    );
    assert!(prints.contains("SetCookie"), "{prints}");
    assert!(!prints.contains("secret"), "{prints}");
}
