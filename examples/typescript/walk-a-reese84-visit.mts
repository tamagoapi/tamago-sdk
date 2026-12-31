import { setTimeout as wait } from "node:timers/promises";
import { Tamago } from "tamagoapi";

const PAGE_URL = process.argv[2] ?? "";
const USER_AGENT = "the user agent you send to the site";

const cookies: Record<string, string> = {};

async function askTheSite(url: string, method = "GET", body?: string): Promise<string> {
  const cookie = Object.entries(cookies)
    .map((held) => held.join("="))
    .join("; ");
  const answer = await fetch(url, {
    method,
    headers: { "user-agent": USER_AGENT, cookie },
    body: body === undefined ? null : new TextEncoder().encode(body),
  });
  for (const line of answer.headers.getSetCookie()) {
    const [, name, value] = /^([^=;]+)=([^;]*)/.exec(line) ?? [];
    if (name !== undefined && value !== undefined) cookies[name.trim()] = value.trim();
  }
  if (!answer.ok) throw new Error(`The site answered with ${answer.status}.`);
  return answer.text();
}

async function walkAVisit(tamago: Tamago, preload: boolean): Promise<number | undefined> {
  const { visit, step } = await tamago.startVisit({
    protection: "reese84",
    pageUrl: PAGE_URL,
    page: await askTheSite(PAGE_URL),
    userAgent: USER_AGENT,
  });
  const script = await askTheSite(step.url);
  if (preload) await tamago.preload({ protection: "reese84", pageUrl: PAGE_URL, script });
  const { url, method, body } = await visit.scriptFetched(script);
  const { name, value, renewInSeconds } = await visit.payloadSent(
    await askTheSite(url, method, body),
  );
  cookies[name] = value;
  return renewInSeconds;
}

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");
const renewInSeconds = await walkAVisit(tamago, true);
if (renewInSeconds === undefined) {
  throw new Error("The cookie is set. The site does not say when to renew it.");
}
console.log(`The cookie is set. It is renewed in ${renewInSeconds} seconds.`);
await wait(renewInSeconds * 1000);
await walkAVisit(tamago, false);

await tamago.close();
console.log("The cookie is renewed.");
