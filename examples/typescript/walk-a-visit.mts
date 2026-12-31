import { Tamago } from "tamagoapi";

const PAGE_URL = "https://www.example.com/";
const USER_AGENT = "the user agent you send to the site";
const MOST_PAYLOADS = 5;

const cookies: Record<string, string> = {};

async function askTheSite(url: string, request: RequestInit = {}): Promise<string> {
  const headers = new Headers(request.headers);
  headers.set("user-agent", USER_AGENT);
  headers.set(
    "cookie",
    Object.entries(cookies)
      .map((cookie) => cookie.join("="))
      .join("; "),
  );
  const answer = await fetch(url, { ...request, headers });
  for (const line of answer.headers.getSetCookie()) {
    const [, name, value] = /^([^=;]+)=([^;]*)/.exec(line) ?? [];
    if (name !== undefined && value !== undefined) cookies[name.trim()] = value.trim();
  }
  if (!answer.ok) throw new Error(`The site answered with ${answer.status}.`);
  return answer.text();
}

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");
let { visit, step } = await tamago.startVisit({
  protection: "sensor",
  pageUrl: PAGE_URL,
  page: await askTheSite(PAGE_URL),
  userAgent: USER_AGENT,
  ip: "203.0.113.7",
});

let payloads = 0;
while (step.kind !== "done") {
  if (step.kind === "fetch_script") {
    step = await visit.scriptFetched(await askTheSite(step.url), cookies);
  } else {
    const { url, method, contentType, body } = step;
    await askTheSite(url, { method, headers: { "content-type": contentType }, body });
    payloads += 1;
    if (payloads >= MOST_PAYLOADS && !visit.isDone(cookies)) {
      throw new Error("The site still asks for more payloads.");
    }
    step = await visit.payloadSent(cookies);
  }
}
await tamago.close();
console.log(`The visit is done after ${payloads} payloads.`);
