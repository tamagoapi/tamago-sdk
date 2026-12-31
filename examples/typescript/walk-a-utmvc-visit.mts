import { Tamago } from "tamagoapi";

const PAGE_URL = process.argv[2] ?? "";
const USER_AGENT = "the user agent you send to the site";

const cookies: Record<string, string> = {};

async function askTheSite(url: string, method = "GET"): Promise<Response> {
  const cookie = Object.entries(cookies)
    .map((held) => held.join("="))
    .join("; ");
  const answer = await fetch(url, { method, headers: { "user-agent": USER_AGENT, cookie } });
  for (const line of answer.headers.getSetCookie()) {
    const [, name, value] = /^([^=;]+)=([^;]*)/.exec(line) ?? [];
    if (name !== undefined && value !== undefined) cookies[name.trim()] = value.trim();
  }
  return answer;
}

async function textFrom(url: string): Promise<string> {
  const answer = await askTheSite(url);
  if (!answer.ok) throw new Error(`The site answered with ${answer.status}.`);
  return answer.text();
}

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");
const { visit, step } = await tamago.startVisit({
  protection: "utmvc",
  pageUrl: PAGE_URL,
  page: await textFrom(PAGE_URL),
  userAgent: USER_AGENT,
});

const script = await textFrom(step.url);
const { name, value, thenFetch } = await visit.scriptFetched(script, cookies);
cookies[name] = value;
await askTheSite(thenFetch.url, thenFetch.method);

await tamago.close();
console.log("The cookie is set, and the site got the request that carries it.");
