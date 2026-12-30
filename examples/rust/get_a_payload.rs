use tamagoapi::{Failure, SensorRequest, Tamago};

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let tamago = Tamago::new(std::env::var("TAMAGO_API_KEY")?);
    let script = std::fs::read_to_string("script.js")?;

    let asked = tamago
        .sensor(SensorRequest {
            page_url: "https://www.example.com/",
            user_agent: "the user agent you fetched the page with",
            abck: "the _abck cookie the site set",
            bm_sz: "the bm_sz cookie the site set",
            ip: Some("203.0.113.7"),
            script_url: Some("https://www.example.com/made-up/script.js"),
            script: Some(&script),
            page_inputs: Some("11,-17,18,20,97,197,24;"),
            page_inputs_later: Some("11,-17,18,20,97,197,24;"),
            ..SensorRequest::default()
        })
        .await;

    match asked {
        Ok(answer) => println!("{}", answer.payload),
        Err(Failure::OutOfRequests { .. }) => println!("Buy more requests first."),
        Err(failure) => return Err(failure.into()),
    }
    Ok(())
}
