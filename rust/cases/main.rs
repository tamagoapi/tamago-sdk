use std::time::Duration;

use serde_json::{Value, json};
use tamagoapi::{
    Failure, Reese84Request, SensorRequest, Settings, SiteAnswer, Step, Tamago, UtmvcRequest,
    Visit, VisitRequest,
};
use tokio::io::{AsyncBufReadExt, BufReader, stdin};

type Problem = Box<dyn std::error::Error>;

const NO_VISIT: &str = "no visit was started";

#[tokio::main(flavor = "current_thread")]
async fn main() -> Result<(), Problem> {
    let mut lines = BufReader::new(stdin()).lines();
    println!("{}", json!({"ready": true}));
    let mut tamago = None;
    let mut visit = None;
    while let Some(line) = lines.next_line().await? {
        let line: Value = serde_json::from_str(&line)?;
        let (calls, with) = (&line["calls"], &line["with"]);
        let result = if calls == "Tamago" {
            tamago = Some(made(with));
            json!({})
        } else {
            let tamago = tamago.as_ref().ok_or("the first call is not Tamago")?;
            make_call(tamago, &mut visit, calls.as_str().unwrap_or_default(), with).await?
        };
        println!("{result}");
    }
    Ok(())
}

fn made(with: &Value) -> Tamago {
    let mut settings = Settings::default();
    if let Some(address) = with["address"].as_str() {
        settings.address = address.to_owned();
    }
    if let Some(seconds) = with["time_limit"].as_f64() {
        settings.time_limit = Duration::from_secs_f64(seconds);
    }
    match with["rules_every"].as_f64() {
        Some(seconds) => Tamago::asking_for_the_rules_every(
            Duration::from_secs_f64(seconds),
            text(with, "api_key"),
            settings,
        ),
        None => Tamago::with_settings(text(with, "api_key"), settings),
    }
}

async fn make_call(
    tamago: &Tamago,
    visit: &mut Option<Visit>,
    calls: &str,
    with: &Value,
) -> Result<Value, Problem> {
    let result = match calls {
        "sensor" => tamago
            .sensor(sensor_request(with))
            .await
            .map(|answer| json!({"payload": answer.payload, "context": answer.context})),
        "utmvc" => {
            let session_ids: Vec<&str> = list(with, "session_ids")
                .filter_map(Value::as_str)
                .collect();
            let request = UtmvcRequest {
                user_agent: text(with, "user_agent"),
                script: text(with, "script"),
                session_ids: &session_ids,
            };
            let asked = tamago.utmvc(request).await;
            asked.map(|answer| json!({"payload": answer.payload}))
        }
        "reese84" => {
            let request = Reese84Request {
                page_url: text(with, "page_url"),
                user_agent: text(with, "user_agent"),
                script_url: text(with, "script_url"),
                script: with["script"].as_str(),
                script_hash: with["script_hash"].as_str(),
            };
            let asked = tamago.reese84(request).await;
            asked.map(|answer| json!({"payload": answer.payload}))
        }
        "preload" => tamago
            .preload(
                text(with, "protection"),
                text(with, "page_url"),
                text(with, "script"),
            )
            .await
            .map(|()| json!({})),
        "usage" => tamago
            .usage()
            .await
            .map(|usage| json!({"remaining": usage.remaining, "used": usage.used})),
        "page_parsing_rules" => tamago.page_parsing_rules().await,
        "start_visit" => match tamago.start_visit(visit_request(with)).await {
            Ok((started, step)) => {
                *visit = Some(started);
                Ok(told(&step))
            }
            Err(failure) => Err(failure),
        },
        "script_fetched" => visit
            .as_mut()
            .ok_or(NO_VISIT)?
            .script_fetched(text(with, "script"), cookies(with))
            .await
            .map(|step| told(&step)),
        "payload_sent" => {
            let visit = visit.as_mut().ok_or(NO_VISIT)?;
            let sent = match with["answer"].as_str() {
                Some(answer) => visit.payload_sent(SiteAnswer(answer)).await,
                None => visit.payload_sent(cookies(with)).await,
            };
            sent.map(|step| told(&step))
        }
        _ => return Err(format!("the Rust SDK has no call {calls} yet").into()),
    };
    result.or_else(|failure| handed_back(&failure))
}

fn text<'a>(with: &'a Value, name: &str) -> &'a str {
    with[name].as_str().unwrap_or_default()
}

fn sensor_request(with: &Value) -> SensorRequest<'_> {
    SensorRequest {
        page_url: text(with, "page_url"),
        user_agent: text(with, "user_agent"),
        abck: text(with, "abck"),
        bm_sz: text(with, "bm_sz"),
        ip: with["ip"].as_str(),
        script_url: with["script_url"].as_str(),
        script: with["script"].as_str(),
        script_hash: with["script_hash"].as_str(),
        page_inputs: with["page_inputs"].as_str(),
        page_inputs_later: with["page_inputs_later"].as_str(),
        context: with["context"].as_str(),
    }
}

fn visit_request(with: &Value) -> VisitRequest<'_> {
    VisitRequest {
        protection: text(with, "protection"),
        page_url: text(with, "page_url"),
        page: text(with, "page"),
        user_agent: text(with, "user_agent"),
        ip: with["ip"].as_str(),
    }
}

fn cookies(with: &Value) -> impl Iterator<Item = (&str, &str)> {
    let by_name = with["cookies"].as_object().into_iter().flatten();
    by_name
        .map(|(name, value)| (name.as_str(), value.as_str().unwrap_or_default()))
        .chain(list(with, "cookies").map(|cookie| (text(cookie, "name"), text(cookie, "value"))))
}

fn list<'a>(with: &'a Value, name: &str) -> impl Iterator<Item = &'a Value> {
    with[name].as_array().into_iter().flatten()
}

fn told(step: &Step) -> Value {
    match step {
        Step::FetchScript { url, .. } => json!({"step": "fetch_script", "url": url}),
        Step::SendPayload {
            url,
            method,
            content_type,
            body,
            ..
        } => json!({
            "step": "send_payload",
            "url": url,
            "method": method,
            "content_type": content_type,
            "body": body,
        }),
        Step::SetCookie {
            name,
            value,
            then_fetch,
            domain,
            renew_in_seconds,
            ..
        } => {
            let mut told = json!({"step": "set_cookie", "name": name, "value": value});
            if let Some(next) = then_fetch {
                told["then_fetch"] = json!({"url": next.url, "method": next.method});
            }
            if let Some(domain) = domain {
                told["domain"] = json!(domain);
            }
            if let Some(seconds) = renew_in_seconds {
                told["renew_in_seconds"] = json!(seconds);
            }
            told
        }
        Step::Done => json!({"step": "done"}),
        _ => json!({"step": "one this program does not know"}),
    }
}

fn handed_back(failure: &Failure) -> Result<Value, Problem> {
    let kind = match failure {
        Failure::ApiKeyRefused { .. } => "api_key_refused",
        Failure::OutOfRequests { .. } => "out_of_requests",
        Failure::SiteNotOnAllowList { .. } => "site_not_on_allow_list",
        Failure::NotFound { .. } => "not_found",
        Failure::BadRequest { .. } => "bad_request",
        Failure::ScriptNotHandled { .. } => "script_not_handled",
        Failure::SendTheWholeScript { .. } => "send_the_whole_script",
        Failure::PageNotProfiled { .. } => "page_not_profiled",
        Failure::Busy { .. } => "busy",
        Failure::NoAnswer { .. } => return Ok(json!({"failure": "no_answer"})),
        Failure::NotFoundOnPage { missing, .. } => {
            return Ok(json!({"failure": "not_found_on_page", "missing": missing}));
        }
        Failure::UpdateTheSdk { .. } => return Ok(json!({"failure": "update_the_sdk"})),
        Failure::Other { .. } => "other",
        _ => return Err(format!("this program does not know the failure {failure:?}").into()),
    };
    let mut result = json!({
        "failure": kind,
        "status": failure.status(),
        "message": failure.message(),
    });
    match failure {
        Failure::Other { code, .. } => result["code"] = json!(code),
        Failure::Busy {
            retry_after: Some(wait),
            ..
        } => result["retry_after"] = json!(wait.as_secs()),
        _ => {}
    }
    Ok(result)
}
