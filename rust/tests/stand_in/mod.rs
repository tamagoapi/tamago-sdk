use std::collections::HashMap;
use std::convert::Infallible;
use std::path::PathBuf;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};

use http_body_util::{BodyExt, Full};
use hyper::body::{Bytes, Incoming};
use hyper::service::service_fn;
use hyper::{Request, Response};
use hyper_util::rt::{TokioExecutor, TokioIo};
use hyper_util::server::conn::auto;
use rcgen::{BasicConstraints, CertificateParams, IsCa, Issuer, KeyPair};
use serde_json::{Value, json};
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::net::{TcpListener, TcpStream};
use tokio::process::Command;
use tokio::sync::Barrier;
use tokio_rustls::TlsAcceptor;
use tokio_rustls::rustls::ServerConfig;
use tokio_rustls::rustls::crypto::aws_lc_rs;
use tokio_rustls::rustls::pki_types::PrivatePkcs8KeyDer;

const PAGE: &str = "<form><input type=\"color\"></form>\
    <script type=\"application/made-up\" src=\"/made-up/script.js\"></script>\
    <script type=\"application/made-up\" src=\"/made-up?made=one\"></script>\
    <script>madeUpAddress = '/made-up/one?made=up'</script>";
const REESE84_ANSWER: &str =
    r#"{"made_up_value":"made-up-token","made_up_domain":"example.com","made_up_seconds":1}"#;
const SENSOR_RULES: &str = include_str!("../../../cases/sensor/rules/made-up.json");
const UTMVC_RULES: &str = include_str!("../../../cases/utmvc/rules/made-up.json");
const REESE84_RULES: &str = include_str!("../../../cases/reese84/rules/made-up.json");

static STAND_INS: AtomicUsize = AtomicUsize::new(0);

pub struct StandIn {
    folder: PathBuf,
    address: String,
    pub seen: Arc<Seen>,
}

pub struct Seen {
    pub preloads: AtomicUsize,
    pub payloads_counted: AtomicUsize,
    pub payloads_until_done: AtomicUsize,
    connections: Mutex<Vec<String>>,
    site_requests: Mutex<Vec<String>>,
    pub site_cookies: Mutex<Vec<String>>,
    all_wait: Barrier,
}

impl StandIn {
    pub async fn answering_payloads_once_this_many_wait(callers: usize) -> Self {
        let number = STAND_INS.fetch_add(1, Ordering::Relaxed);
        let folder =
            PathBuf::from(env!("CARGO_TARGET_TMPDIR")).join(format!("for-{callers}-{number}"));
        std::fs::create_dir_all(&folder).unwrap();
        std::fs::write(folder.join("script.js"), "var madeUp = 1;").unwrap();
        let tls = TlsAcceptor::from(Arc::new(certified(&folder)));
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let address = "http://".to_owned() + &listener.local_addr().unwrap().to_string();
        let seen = Arc::new(Seen {
            preloads: AtomicUsize::new(0),
            payloads_counted: AtomicUsize::new(0),
            payloads_until_done: AtomicUsize::new(2),
            connections: Mutex::default(),
            site_requests: Mutex::default(),
            site_cookies: Mutex::default(),
            all_wait: Barrier::new(callers),
        });
        let sees = seen.clone();
        tokio::spawn(async move {
            loop {
                let (caller, _) = listener.accept().await.unwrap();
                tokio::spawn(serve(caller, tls.clone(), sees.clone()));
            }
        });
        Self {
            folder,
            address,
            seen,
        }
    }

    pub fn led_to(&self, program: PathBuf) -> Command {
        let mut command = Command::new(program);
        command
            .current_dir(&self.folder)
            .env("SSL_CERT_FILE", self.folder.join("trusted"))
            .env("HTTPS_PROXY", &self.address)
            .env_remove("https_proxy")
            .env_remove("NO_PROXY")
            .env_remove("no_proxy");
        command
    }

    pub fn connections(&self) -> Vec<String> {
        self.seen.connections.lock().unwrap().clone()
    }

    pub fn site_requests(&self) -> Vec<String> {
        self.seen.site_requests.lock().unwrap().clone()
    }
}

fn certified(folder: &std::path::Path) -> ServerConfig {
    let mut authority = CertificateParams::new([]).unwrap();
    authority.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
    let authority_key = KeyPair::generate().unwrap();
    let trusted = authority.self_signed(&authority_key).unwrap();
    std::fs::write(folder.join("trusted"), trusted.pem()).unwrap();
    let key = KeyPair::generate().unwrap();
    let certificate =
        CertificateParams::new(["api.tamagoapi.com", "www.example.com"].map(str::to_owned))
            .unwrap()
            .signed_by(&key, &Issuer::new(authority, authority_key))
            .unwrap();
    let key = PrivatePkcs8KeyDer::from(key.serialize_der());
    let mut config = ServerConfig::builder_with_provider(Arc::new(aws_lc_rs::default_provider()))
        .with_safe_default_protocol_versions()
        .unwrap()
        .with_no_client_auth()
        .with_single_cert(vec![certificate.der().clone()], key.into())
        .unwrap();
    config.alpn_protocols = vec![b"h2".to_vec()];
    config
}

async fn serve(caller: TcpStream, tls: TlsAcceptor, seen: Arc<Seen>) {
    let mut caller = BufReader::new(caller);
    let mut first = String::new();
    caller.read_line(&mut first).await.unwrap();
    let to = first.split(' ').nth(1).unwrap().to_owned();
    seen.connections.lock().unwrap().push(to.clone());
    let mut line = String::new();
    while line != "\r\n" {
        line.clear();
        caller.read_line(&mut line).await.unwrap();
    }
    let opened = b"HTTP/1.1 200 OK\r\n\r\n";
    caller.write_all(opened).await.unwrap();
    let caller = TokioIo::new(tls.accept(caller).await.unwrap());
    let answers = service_fn(move |request| {
        let (seen, is_the_site) = (seen.clone(), to.starts_with("www.example.com"));
        async move {
            if is_the_site {
                site_answers(request, &seen).await
            } else {
                tamago_answers(request, &seen).await
            }
        }
    });
    let _ = auto::Builder::new(TokioExecutor::new())
        .serve_connection(caller, answers)
        .await;
}

async fn site_answers(
    request: Request<Incoming>,
    seen: &Seen,
) -> Result<Response<Full<Bytes>>, Infallible> {
    let (asked, body) = request.into_parts();
    let header = |name| asked.headers.get(name).map_or("", |v| v.to_str().unwrap());
    let body = body.collect().await.unwrap().to_bytes();
    let request = format!(
        "{} {} | {} | {} | {}",
        asked.method,
        asked.uri.path(),
        header("user-agent"),
        header("content-type"),
        String::from_utf8_lossy(&body),
    );
    let query = asked.uri.query().unwrap_or_default().to_owned();
    let mut cookies = seen.site_cookies.lock().unwrap();
    cookies.push(format!("{query} | {}", header("cookie")));
    drop(cookies);
    let mut requests = seen.site_requests.lock().unwrap();
    requests.push(request);
    let payloads = requests.iter().filter(|r| r.starts_with("POST")).count();
    drop(requests);
    let abck = if payloads == seen.payloads_until_done.load(Ordering::Relaxed) {
        "made_up_abck=made-up-done; path=/".to_owned()
    } else {
        format!("made_up_abck=made-up-abck-{}; path=/", payloads + 1)
    };
    let (cookies, answer) = match (asked.method.as_str(), asked.uri.path()) {
        ("GET", "/") => (
            vec![
                "made_up_bm_sz=made-up-bm-sz; path=/".to_owned(),
                "made_up_session_2=made-up-session-b; path=/".to_owned(),
            ],
            PAGE,
        ),
        ("GET", "/made-up") => (
            vec!["made_up_session_1=made-up-session-a; path=/".to_owned()],
            "var madeUpUtmvcScript = 1;",
        ),
        ("GET", "/made-up/resource") => (vec![], ""),
        ("GET", "/made-up/one") => (vec![], "var madeUpReese84Script = 1;"),
        ("POST", "/made-up/one") => (vec![], REESE84_ANSWER),
        ("GET", _) => (vec![abck], "var madeUp = 1;"),
        _ => (vec![abck], ""),
    };
    let served = Response::builder();
    let served = cookies
        .iter()
        .fold(served, |served, cookie| served.header("set-cookie", cookie));
    Ok(served.body(Full::from(answer)).unwrap())
}

async fn tamago_answers(
    request: Request<Incoming>,
    seen: &Seen,
) -> Result<Response<Full<Bytes>>, Infallible> {
    assert_eq!(request.headers()["x-api-key"], "made-up API key");
    let path = request.uri().path().to_owned();
    if path.starts_with("/v1/page-parsing-rules") {
        return Ok(Response::new(Full::from(rules().to_string())));
    }
    let body = request.into_body().collect().await.unwrap().to_bytes();
    let body = zstd::decode_all(&body[..]).unwrap();
    if path == "/v1/preload" {
        seen.preloads.fetch_add(1, Ordering::Relaxed);
        return Ok(Response::new(Full::from(r#"{"ready":true}"#)));
    }
    let counted = seen.payloads_counted.fetch_add(1, Ordering::Relaxed) + 1;
    if path == "/v1/reese84" {
        let payload = json!({"payload": format!("made-up payload {counted}")});
        return Ok(Response::new(Full::from(payload.to_string())));
    }
    if path == "/v1/utmvc" {
        let fields: Value = serde_json::from_slice(&body).unwrap();
        let payload = format!("made-up payload for {}", fields["session_ids"]);
        return Ok(Response::new(Full::from(
            json!({"payload": payload}).to_string(),
        )));
    }
    let fields: HashMap<String, String> = serde_json::from_slice(&body).unwrap();
    seen.all_wait.wait().await;
    let answer = json!({
        "payload": format!("made-up payload for {}", fields["abck"]),
        "context": "made-up visit context",
    });
    Ok(Response::new(Full::from(answer.to_string())))
}

fn rules() -> Value {
    let mut rules: Value = serde_json::from_str(SENSOR_RULES).unwrap();
    for (protection, served) in [("utmvc", UTMVC_RULES), ("reese84", REESE84_RULES)] {
        let served: Value = serde_json::from_str(served).unwrap();
        rules["protections"][protection] = served["protections"][protection].clone();
    }
    rules
}
