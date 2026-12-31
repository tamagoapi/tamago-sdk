import { createHash } from "node:crypto";
import { Connection, notTamagosOwn, squeezed, TimeLeft } from "./connection.ts";
import { SendTheWholeScript } from "./failures.ts";
import { HeldRules } from "./rules.ts";
import {
  type FetchScript,
  Reese84Visit,
  type Reese84VisitFields,
  type Step,
  UtmvcVisit,
  type UtmvcVisitFields,
  Visit,
  type VisitFields,
} from "./visit.ts";

const USUAL_ADDRESS = "https://api.tamagoapi.com";
const USUAL_TIME_LIMIT = 30;
const USUAL_TIME_LIMIT_OF_REESE84 = 60;
const LONGEST_TIME_LIMIT = 24 * 60 * 60;

export interface Settings {
  address?: string;
  timeLimit?: number;
}

export interface CallOptions {
  signal?: AbortSignal;
}

export interface SensorFields {
  pageUrl: string;
  userAgent: string;
  abck: string;
  bmSz: string;
  ip: string;
  scriptUrl?: string;
  script?: string;
  scriptHash?: string;
  pageInputs?: string;
  pageInputsLater?: string;
  context?: string;
}

export interface SensorPayload {
  payload: string;
  context: string;
}

export interface Reese84Fields {
  pageUrl: string;
  userAgent: string;
  scriptUrl: string;
  script?: string;
  scriptHash?: string;
}

export interface Reese84Payload {
  payload: string;
}

export interface UtmvcFields {
  userAgent: string;
  script: string;
  sessionIds: readonly string[];
}

export interface UtmvcPayload {
  payload: string;
}

export interface PreloadFields {
  protection: "sensor" | "reese84";
  pageUrl: string;
  script: string;
}

export interface Usage {
  remaining: number;
  used: { akamai: number; incapsula: number };
}

export class Tamago {
  readonly #connection: Connection;
  readonly #rules: HeldRules;
  readonly #timeLimit: number | undefined;

  constructor(apiKey: string, { address = USUAL_ADDRESS, timeLimit }: Settings = {}) {
    if (typeof apiKey !== "string" || !/^[\x20-\x7e]+$/.test(apiKey)) {
      throw new TypeError("The API key must be one line of plain text.");
    }
    if (timeLimit !== undefined && !(timeLimit > 0 && timeLimit <= LONGEST_TIME_LIMIT)) {
      throw new RangeError("The time limit must be more than 0 seconds and at most a day.");
    }
    this.#timeLimit = timeLimit;
    this.#connection = new Connection(webAddress(address), apiKey);
    this.#rules = new HeldRules(this.#connection, timeLimit ?? USUAL_TIME_LIMIT);
  }

  #timeLeft(usual = USUAL_TIME_LIMIT, { signal }: CallOptions = {}): TimeLeft {
    return new TimeLeft(this.#timeLimit ?? usual, signal);
  }

  async sensor(fields: SensorFields): Promise<SensorPayload> {
    const answer = await this.#askByHashFirst("/v1/sensor", this.#timeLeft(), fields, {
      page_url: fields.pageUrl,
      user_agent: fields.userAgent,
      abck: fields.abck,
      bm_sz: fields.bmSz,
      ip: fields.ip,
      script_url: fields.scriptUrl,
      page_inputs: fields.pageInputs,
      page_inputs_later: fields.pageInputsLater,
      context: fields.context,
    });
    const { payload, context } = answer as SensorPayload;
    if (typeof payload !== "string" || typeof context !== "string") throw notTamagosOwn(200);
    return { payload, context };
  }

  async reese84(fields: Reese84Fields, options?: CallOptions): Promise<Reese84Payload> {
    const timeLeft = this.#timeLeft(USUAL_TIME_LIMIT_OF_REESE84, options);
    const answer = await this.#askByHashFirst("/v1/reese84", timeLeft, fields, {
      page_url: fields.pageUrl,
      user_agent: fields.userAgent,
      script_url: fields.scriptUrl,
    });
    const { payload } = answer as Reese84Payload;
    if (typeof payload !== "string") throw notTamagosOwn(200);
    return { payload };
  }

  async #askByHashFirst(
    path: string,
    timeLeft: TimeLeft,
    { script, scriptHash }: { script?: string; scriptHash?: string },
    more: object,
  ): Promise<object> {
    const hash = script === undefined ? scriptHash : hashOf(script);
    const hashed = await squeezed({ ...more, script_hash: hash });
    const ask = (body: Uint8Array) =>
      this.#connection.askUntilNotBusy(path, timeLeft, body, hashed);
    return ask(hashed).catch(async (failure) => {
      if (script === undefined || !(failure instanceof SendTheWholeScript)) throw failure;
      return ask(await squeezed({ ...more, script }));
    });
  }

  async utmvc(fields: UtmvcFields): Promise<UtmvcPayload> {
    const timeLeft = this.#timeLeft();
    const body = await squeezed({
      user_agent: fields.userAgent,
      script: fields.script,
      session_ids: fields.sessionIds,
    });
    const answer = await this.#connection.askUntilNotBusy("/v1/utmvc", timeLeft, body);
    const { payload } = answer as UtmvcPayload;
    if (typeof payload !== "string") throw notTamagosOwn(200);
    return { payload };
  }

  async preload(fields: PreloadFields, options?: CallOptions): Promise<void> {
    const usual = fields.protection === "reese84" ? USUAL_TIME_LIMIT_OF_REESE84 : USUAL_TIME_LIMIT;
    const timeLeft = this.#timeLeft(usual, options);
    const body = await squeezed({
      protection: fields.protection,
      page_url: fields.pageUrl,
      script: fields.script,
    });
    await this.#connection.askUntilNotBusy("/v1/preload", timeLeft, body);
  }

  async usage(): Promise<Usage> {
    const answer = await this.#connection.ask("/v1/usage", this.#timeLeft());
    const { remaining, used } = answer as Usage;
    if (typeof remaining !== "number" || typeof used !== "object" || !used)
      throw notTamagosOwn(200);
    return { remaining, used };
  }

  async pageParsingRules(): Promise<Record<string, unknown>> {
    return structuredClone({ ...(await this.#rules.get(this.#timeLeft())) });
  }

  async startVisit(fields: UtmvcVisitFields): Promise<{ visit: UtmvcVisit; step: FetchScript }>;
  async startVisit(fields: Reese84VisitFields): Promise<{ visit: Reese84Visit; step: FetchScript }>;
  async startVisit(fields: VisitFields): Promise<{ visit: Visit; step: Step }>;
  async startVisit(
    fields: VisitFields | UtmvcVisitFields | Reese84VisitFields,
  ): Promise<
    { visit: Visit; step: Step } | { visit: UtmvcVisit | Reese84Visit; step: FetchScript }
  > {
    const served = await this.#rules.get(this.#timeLeft());
    if (fields.protection === "utmvc") {
      return UtmvcVisit.start((asked) => this.utmvc(asked), served, fields);
    }
    if (fields.protection === "reese84") {
      return Reese84Visit.start((asked, options) => this.reese84(asked, options), served, fields);
    }
    return Visit.start((asked) => this.sensor(asked), served, fields);
  }

  async close(): Promise<void> {
    this.#rules.close();
    await this.#connection.close();
  }
}

const hashOf = (script: string) => createHash("sha256").update(script).digest("hex");

function webAddress(address: string): URL {
  const read = URL.parse(address);
  if (!read || !/^https?:$/.test(read.protocol)) {
    throw new TypeError("The address must start with https:// and name Tamago's host.");
  }
  return read;
}
