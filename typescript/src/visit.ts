import { inspect } from "node:util";
import { NotFoundOnPage } from "./failures.ts";
import { Page } from "./page.ts";
import {
  type Reese84Rules,
  reese84Rules,
  type SensorRules,
  sensorRules,
  type UtmvcRules,
  utmvcRules,
} from "./rules.ts";
import type {
  CallOptions,
  Reese84Fields,
  Reese84Payload,
  SensorFields,
  SensorPayload,
  UtmvcFields,
  UtmvcPayload,
} from "./tamago.ts";

export interface VisitFields {
  protection: "sensor";
  pageUrl: string;
  page: string;
  userAgent: string;
  ip: string;
}

export interface UtmvcVisitFields {
  protection: "utmvc";
  pageUrl: string;
  page: string;
  userAgent: string;
}

export interface Reese84VisitFields {
  protection: "reese84";
  pageUrl: string;
  page: string;
  userAgent: string;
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

export interface ThenFetch {
  url: string;
  method: string;
}

export class SetCookie {
  readonly kind = "set_cookie";
  readonly name: string;
  readonly thenFetch: ThenFetch;
  readonly #value: string;

  constructor(name: string, value: string, thenFetch: ThenFetch) {
    this.name = name;
    this.#value = value;
    this.thenFetch = thenFetch;
  }

  get value(): string {
    return this.#value;
  }

  [inspect.custom]() {
    return { ...this };
  }
}

export class Reese84SendPayload {
  readonly kind = "send_payload";
  readonly url: string;
  readonly method: string;
  readonly contentType = "";
  readonly #body: string;

  constructor(url: string, method: string, body: string) {
    this.url = url;
    this.method = method;
    this.#body = body;
  }

  get body(): string {
    return this.#body;
  }

  [inspect.custom]() {
    return { ...this };
  }
}

export class Reese84SetCookie {
  readonly kind = "set_cookie";
  readonly name: string;
  readonly domain: string | undefined;
  readonly renewInSeconds: number | undefined;
  readonly #value: string;

  constructor(name: string, value: string, domain?: string, renewInSeconds?: number) {
    this.name = name;
    this.#value = value;
    this.domain = domain;
    this.renewInSeconds = renewInSeconds;
  }

  get value(): string {
    return this.#value;
  }

  [inspect.custom]() {
    return { ...this };
  }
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

type GetsAUtmvcPayload = (fields: UtmvcFields) => Promise<UtmvcPayload>;

export class UtmvcVisit {
  readonly #getsAPayload: GetsAUtmvcPayload;
  readonly #rules: UtmvcRules;
  readonly #userAgent: string;
  readonly #page: Page;

  private constructor(
    getsAPayload: GetsAUtmvcPayload,
    served: object,
    { protection, pageUrl, page, userAgent }: UtmvcVisitFields,
  ) {
    this.#getsAPayload = getsAPayload;
    this.#rules = utmvcRules(served, protection);
    this.#userAgent = userAgent;
    this.#page = new Page(pageUrl, page);
  }

  static start(getsAPayload: GetsAUtmvcPayload, served: object, fields: UtmvcVisitFields) {
    const visit = new UtmvcVisit(getsAPayload, served, fields);
    const url = visit.#page.scriptUrl(visit.#rules.script_url);
    if (url === undefined) throw new NotFoundOnPage("script_url");
    const step: FetchScript = { kind: "fetch_script", url };
    return { visit, step };
  }

  async scriptFetched(script: string, cookies: Cookies): Promise<SetCookie> {
    const thenFetch = this.#requestAfterTheCookie();
    const sessionIds = this.#sessionIds(cookies);
    const { payload } = await this.#getsAPayload({
      userAgent: this.#userAgent,
      script,
      sessionIds,
    });
    return new SetCookie(this.#rules.payload_cookie.name, payload, thenFetch);
  }

  #sessionIds(cookies: Cookies): string[] {
    const { name_prefix, at_least, at_most } = this.#rules.session_ids;
    const values = Object.entries(cookies)
      .filter(([name]) => name.startsWith(name_prefix))
      .map(([, value]) => value);
    if (values.length < at_least || values.length > at_most) {
      throw new NotFoundOnPage("session_ids");
    }
    return values;
  }

  #requestAfterTheCookie(): ThenFetch {
    const { method, url: place } = this.#rules.payload_request;
    const query = place.query.map(
      (part) => `${part.name}=${"value" in part ? part.value : javascriptMathRandom()}`,
    );
    const url = this.#page.addressOf(`${place.path}?${query.join("&")}`);
    if (url === undefined) throw new NotFoundOnPage("payload_request");
    return { url, method };
  }
}

type GetsAReese84Payload = (
  fields: Reese84Fields,
  options?: CallOptions,
) => Promise<Reese84Payload>;

export class Reese84Visit {
  readonly #getsAPayload: GetsAReese84Payload;
  readonly #rules: Reese84Rules;
  readonly #fields: { pageUrl: string; userAgent: string; scriptUrl: string };
  readonly #payloadUrl: string;

  private constructor(
    getsAPayload: GetsAReese84Payload,
    served: object,
    { protection, pageUrl, page, userAgent }: Reese84VisitFields,
  ) {
    this.#getsAPayload = getsAPayload;
    this.#rules = reese84Rules(served, protection);
    const read = new Page(pageUrl, page);
    const scriptUrl = read.scriptUrl(this.#rules.script_url);
    if (scriptUrl === undefined) throw new NotFoundOnPage("script_url");
    const payloadUrl = read.withTheQuery(scriptUrl, this.#rules.payload_post.url.replace_query);
    if (payloadUrl === undefined) throw new NotFoundOnPage("payload_post");
    this.#fields = { pageUrl, userAgent, scriptUrl };
    this.#payloadUrl = payloadUrl;
  }

  static start(getsAPayload: GetsAReese84Payload, served: object, fields: Reese84VisitFields) {
    const visit = new Reese84Visit(getsAPayload, served, fields);
    const step: FetchScript = { kind: "fetch_script", url: visit.#fields.scriptUrl };
    return { visit, step };
  }

  async scriptFetched(script: string, options?: CallOptions): Promise<Reese84SendPayload> {
    const { payload } = await this.#getsAPayload({ ...this.#fields, script }, options);
    return new Reese84SendPayload(this.#payloadUrl, this.#rules.payload_post.method, payload);
  }

  async payloadSent(answer: string): Promise<Reese84SetCookie> {
    const rule = this.#rules.token_cookie;
    const held = membersOf(answer);
    const value = held[rule.value.json_member];
    const domain = held[rule.domain.json_member];
    const seconds = held[rule.renew_after_seconds.json_member];
    const isFilled = (text: unknown): text is string => typeof text === "string" && text !== "";
    const isATime = (time: unknown): time is number => Number.isFinite(time) && Number(time) >= 0;
    if (!isFilled(value)) throw new NotFoundOnPage("token_cookie");
    return new Reese84SetCookie(
      rule.name,
      value,
      isFilled(domain) ? domain : undefined,
      isATime(seconds) ? seconds : undefined,
    );
  }
}

function membersOf(answer: string): Record<string, unknown> {
  try {
    return { ...JSON.parse(answer) };
  } catch {
    return {};
  }
}

const SMALLEST_WITHOUT_AN_EXPONENT = 0.000001;

function javascriptMathRandom(): string {
  let number = Math.random();
  while (number < SMALLEST_WITHOUT_AN_EXPONENT) number = Math.random();
  return String(number);
}

const cookieIn = (cookies: Cookies, name: string) =>
  Object.hasOwn(cookies, name) ? cookies[name] : undefined;
