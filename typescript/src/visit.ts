import { NotFoundOnPage } from "./failures.ts";
import { Page } from "./page.ts";
import { type SensorRules, sensorRules } from "./rules.ts";
import type { SensorFields, SensorPayload } from "./tamago.ts";

export interface VisitFields {
  protection: "sensor";
  pageUrl: string;
  page: string;
  userAgent: string;
  ip: string;
}

export interface FetchScript {
  kind: "fetch_script";
  url: string;
}

export interface SendPayload {
  kind: "send_payload";
  url: string;
  method: string;
  contentType: string;
  body: string;
}

export interface Done {
  kind: "done";
}

export type Step = FetchScript | SendPayload | Done;

export type Cookies = Readonly<Record<string, string>>;

type GetsAPayload = (fields: SensorFields) => Promise<SensorPayload>;

export class Visit {
  readonly #getsAPayload: GetsAPayload;
  readonly #rules: SensorRules;
  readonly #scriptUrl: string;
  readonly #eachTime: { pageUrl: string; userAgent: string; ip: string };
  readonly #firstTime: { scriptUrl: string; pageInputs: string; pageInputsLater: string };
  #context: string | undefined;

  private constructor(getsAPayload: GetsAPayload, served: object, fields: VisitFields) {
    const { protection, pageUrl, page, userAgent, ip } = fields;
    this.#getsAPayload = getsAPayload;
    this.#rules = sensorRules(served, protection);
    const read = new Page(pageUrl, page);
    const scriptUrl = read.scriptUrl(this.#rules.script_url);
    if (scriptUrl === undefined) throw new NotFoundOnPage("script_url");
    const { now, later } = read.inputLists(this.#rules.page_inputs);
    this.#scriptUrl = scriptUrl;
    this.#eachTime = { pageUrl, userAgent, ip };
    this.#firstTime = { scriptUrl, pageInputs: now, pageInputsLater: later };
  }

  static start(getsAPayload: GetsAPayload, served: object, fields: VisitFields) {
    const visit = new Visit(getsAPayload, served, fields);
    const step: Step = { kind: "fetch_script", url: visit.#scriptUrl };
    return { visit, step };
  }

  async scriptFetched(script: string, cookies: Cookies): Promise<Step> {
    return this.#sendPayload(cookies, { ...this.#firstTime, script });
  }

  async payloadSent(cookies: Cookies): Promise<Step> {
    if (this.isDone(cookies)) return { kind: "done" };
    return this.#sendPayload(
      cookies,
      this.#context === undefined ? {} : { context: this.#context },
    );
  }

  isDone(cookies: Cookies): boolean {
    const { name, text } = this.#rules.visit_done;
    return cookieIn(cookies, name)?.includes(text) ?? false;
  }

  async #sendPayload(cookies: Cookies, fields: Partial<SensorFields>): Promise<Step> {
    const abck = cookieIn(cookies, this.#rules.abck.name);
    if (abck === undefined) throw new NotFoundOnPage("abck");
    const bmSz = cookieIn(cookies, this.#rules.bm_sz.name);
    if (bmSz === undefined) throw new NotFoundOnPage("bm_sz");
    const { payload, context } = await this.#getsAPayload({
      ...this.#eachTime,
      ...fields,
      abck,
      bmSz,
    });
    this.#context = context;
    const { method, content_type, body } = this.#rules.payload_post;
    return {
      kind: "send_payload",
      url: this.#scriptUrl,
      method,
      contentType: content_type,
      body: JSON.stringify({ [body.json_member]: payload }),
    };
  }
}

const cookieIn = (cookies: Cookies, name: string) =>
  Object.hasOwn(cookies, name) ? cookies[name] : undefined;
