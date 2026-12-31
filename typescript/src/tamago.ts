import { createHash } from "node:crypto";
import { Connection, notTamagosOwn, squeezed, TimeLeft } from "./connection.ts";
import { SendTheWholeScript } from "./failures.ts";
import { HeldRules } from "./rules.ts";
import {
  type FetchScript,
  type Step,
  UtmvcVisit,
  type UtmvcVisitFields,
  Visit,
  type VisitFields,
} from "./visit.ts";

const USUAL_ADDRESS = "https://api.tamagoapi.com";
const USUAL_TIME_LIMIT = 30;
const LONGEST_TIME_LIMIT = 24 * 60 * 60;

export interface Settings {
  address?: string;
  timeLimit?: number;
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
  readonly #timeLimit: number;

  constructor(
    apiKey: string,
    { address = USUAL_ADDRESS, timeLimit = USUAL_TIME_LIMIT }: Settings = {},
  ) {
    if (typeof apiKey !== "string" || !/^[\x20-\x7e]+$/.test(apiKey)) {
      throw new TypeError("The API key must be one line of plain text.");
    }
    if (!(timeLimit > 0 && timeLimit <= LONGEST_TIME_LIMIT)) {
      throw new RangeError("The time limit must be more than 0 seconds and at most a day.");
    }
    this.#timeLimit = timeLimit;
    this.#connection = new Connection(webAddress(address), apiKey);
    this.#rules = new HeldRules(this.#connection, timeLimit);
  }

  async sensor(fields: SensorFields): Promise<SensorPayload> {
    const timeLeft = new TimeLeft(this.#timeLimit);
    const { script } = fields;
    const all = {
      page_url: fields.pageUrl,
      user_agent: fields.userAgent,
      abck: fields.abck,
      bm_sz: fields.bmSz,
      ip: fields.ip,
      script_url: fields.scriptUrl,
      page_inputs: fields.pageInputs,
      page_inputs_later: fields.pageInputsLater,
      context: fields.context,
    };
    const scriptHash = script === undefined ? fields.scriptHash : hashOf(script);
    const hashed = await squeezed({ ...all, script_hash: scriptHash });
    const ask = (body: Uint8Array) =>
      this.#connection.askUntilNotBusy("/v1/sensor", timeLeft, body, hashed);
    const answer = await ask(hashed).catch(async (failure) => {
      if (script === undefined || !(failure instanceof SendTheWholeScript)) throw failure;
      return ask(await squeezed({ ...all, script }));
    });
    const { payload, context } = answer as SensorPayload;
    if (typeof payload !== "string" || typeof context !== "string") throw notTamagosOwn(200);
    return { payload, context };
  }

  async utmvc(fields: UtmvcFields): Promise<UtmvcPayload> {
    const timeLeft = new TimeLeft(this.#timeLimit);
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

  async preload(fields: PreloadFields): Promise<void> {
    const timeLeft = new TimeLeft(this.#timeLimit);
    const body = await squeezed({
      protection: fields.protection,
      page_url: fields.pageUrl,
      script: fields.script,
    });
    await this.#connection.askUntilNotBusy("/v1/preload", timeLeft, body);
  }

  async usage(): Promise<Usage> {
    const answer = await this.#connection.ask("/v1/usage", new TimeLeft(this.#timeLimit));
    const { remaining, used } = answer as Usage;
    if (typeof remaining !== "number" || typeof used !== "object" || !used)
      throw notTamagosOwn(200);
    return { remaining, used };
  }

  async pageParsingRules(): Promise<Record<string, unknown>> {
    return structuredClone({ ...(await this.#rules.get(new TimeLeft(this.#timeLimit))) });
  }

  async startVisit(fields: UtmvcVisitFields): Promise<{ visit: UtmvcVisit; step: FetchScript }>;
  async startVisit(fields: VisitFields): Promise<{ visit: Visit; step: Step }>;
  async startVisit(
    fields: VisitFields | UtmvcVisitFields,
  ): Promise<{ visit: Visit; step: Step } | { visit: UtmvcVisit; step: FetchScript }> {
    const served = await this.#rules.get(new TimeLeft(this.#timeLimit));
    if (fields.protection === "utmvc") {
      return UtmvcVisit.start((asked) => this.utmvc(asked), served, fields);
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
