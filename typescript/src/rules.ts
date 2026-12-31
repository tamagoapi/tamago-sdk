import { type Connection, holdingTheProgramOpen, notTamagosOwn, TimeLeft } from "./connection.ts";
import { UpdateTheSdk } from "./failures.ts";

const ADDRESS = "/v1/page-parsing-rules?form=1";

export const betweenTwoAsks = { seconds: 5 * 60 };

export class HeldRules {
  readonly #connection: Connection;
  readonly #timer: NodeJS.Timeout;
  readonly #timeLimit: number;
  readonly #firstAsk: Promise<void>;
  #held: object | undefined;

  constructor(connection: Connection, timeLimit: number) {
    this.#connection = connection;
    this.#timeLimit = Math.min(timeLimit, betweenTwoAsks.seconds);
    this.#timer = setInterval(() => this.#askInTheBackground(), betweenTwoAsks.seconds * 1000);
    this.#timer.unref();
    this.#firstAsk = this.#askInTheBackground();
  }

  async get(timeLeft: TimeLeft): Promise<object> {
    this.#connection.failIfClosed();
    if (!this.#held) await holdingTheProgramOpen(this.#firstAsk);
    if (this.#held) return this.#held;
    this.#timer.refresh();
    return this.#keep(await this.#connection.askUntilNotBusy(ADDRESS, timeLeft));
  }

  close() {
    clearInterval(this.#timer);
  }

  async #askInTheBackground(): Promise<void> {
    try {
      const timeLeft = new TimeLeft(this.#timeLimit);
      this.#keep(await this.#connection.askInTheBackground(ADDRESS, timeLeft));
    } catch {}
  }

  #keep(served: object): object {
    if (typeof (served as { form?: unknown }).form !== "number") throw notTamagosOwn(200);
    this.#held = served;
    return served;
  }
}

type Fits<T> = (rule: unknown) => rule is T;

const text = (rule: unknown): rule is string => typeof rule === "string";

const filledText = (rule: unknown): rule is string => text(rule) && rule !== "";

const wholeNumber = (rule: unknown): rule is number => Number.isSafeInteger(rule);

const only =
  <T extends string | number>(value: T): Fits<T> =>
  (rule): rule is T =>
    rule === value;

const listOf =
  <T>(each: Fits<T>): Fits<T[]> =>
  (rule): rule is T[] =>
    Array.isArray(rule) && rule.every(each);

const isObject = (rule: unknown): rule is Record<string, unknown> =>
  typeof rule === "object" && rule !== null && !Array.isArray(rule);

const byAnyName =
  <T>(each: Fits<T>): Fits<Record<string, T>> =>
  (rule): rule is Record<string, T> =>
    isObject(rule) && Object.values(rule).every(each);

const holding =
  <T extends object>(members: { [Name in keyof T]: Fits<T[Name]> }): Fits<T> =>
  (rule): rule is T =>
    isObject(rule) &&
    Object.entries<Fits<unknown>>(members).every(([name, fits]) => fits(rule[name]));

const either =
  <A, B>(one: Fits<A>, other: Fits<B>): Fits<A | B> =>
  (rule): rule is A | B =>
    one(rule) || other(rule);

const pattern = (rule: unknown): rule is string => {
  try {
    return text(rule) && patternIn(rule) instanceof RegExp;
  } catch {
    return false;
  }
};

export const patternIn = (rule: string) => new RegExp(rule, "u");

const cookie = holding({ find: only("cookie"), name: text });

const scriptUrl = holding({
  find: only("script_src"),
  type: text,
  src_matches: pattern,
  take: only("last"),
  resolve_against: only("page_url"),
});

const pageInputs = holding({
  find: only("page_inputs"),
  omit_types: listOf(text),
  type_values: byAnyName(wholeNumber),
  missing_type: wholeNumber,
  other_types: only("omit"),
  autocomplete_values: byAnyName(wholeNumber),
  other_autocomplete: wholeNumber,
  missing_autocomplete: wholeNumber,
  typed: wholeNumber,
  required_present: wholeNumber,
  required_absent: wholeNumber,
  character_code_units: only("utf-16"),
  missing_id: wholeNumber,
  missing_name: wholeNumber,
  default_present: wholeNumber,
  default_absent: wholeNumber,
  number_separator: text,
  entry_terminator: text,
  later_additions: listOf(holding({ page_url: text, prepend: text })),
});

const sensor = holding({
  script_url: scriptUrl,
  abck: cookie,
  bm_sz: cookie,
  page_inputs: pageInputs,
  payload_post: holding({
    find: only("post"),
    url: holding({ rule: only("script_url") }),
    method: text,
    content_type: text,
    body: holding({ json_member: text }),
  }),
  visit_done: holding({ find: only("cookie_contains"), name: text, text }),
});

const utmvc = holding({
  script_url: scriptUrl,
  session_ids: holding({
    find: only("cookies_with_name_prefix"),
    name_prefix: text,
    order: only("cookie_jar"),
    at_least: wholeNumber,
    at_most: wholeNumber,
  }),
  payload_cookie: holding({
    find: only("set_cookie"),
    name: text,
    value: holding({ from: only("payload") }),
    host_of: only("page_url"),
  }),
  payload_request: holding({
    find: only("get"),
    after: holding({ rule: only("payload_cookie") }),
    method: text,
    url: holding({
      resolve_against: only("page_url"),
      path: text,
      query: listOf(
        either(
          holding({ name: text, value: text }),
          holding({ name: text, make: only("javascript_math_random") }),
        ),
      ),
    }),
  }),
  visit_done: holding({ find: only("no_sign") }),
});

const oneScriptUrl = either(
  scriptUrl,
  either(
    holding({
      find: only("script_text_between"),
      before: filledText,
      after: filledText,
      value_matches: pattern,
      take: only("last"),
      resolve_against: only("page_url"),
    }),
    holding({
      find: only("script_src_without_type"),
      src_matches: pattern,
      src_length: wholeNumber,
      take: only("last"),
      resolve_against: only("page_url"),
    }),
  ),
);

const reese84ScriptUrl = either(
  oneScriptUrl,
  holding({ find: only("first_of"), alternatives: listOf(oneScriptUrl) }),
);

const replaceQuery = listOf(holding({ name: text, host_of: only("page_url") }));

const jsonMember = holding({ json_member: text });

const answerToThePayload = holding({ rule: only("payload_post") });

const reese84 = holding({
  script_url: reese84ScriptUrl,
  payload_post: holding({
    find: only("post_payload_as_json"),
    url: holding({ rule: only("script_url"), replace_query: replaceQuery }),
    method: text,
    body: holding({ from: only("payload") }),
  }),
  token_cookie: holding({
    find: only("cookie_from_json_answer"),
    answer_to: answerToThePayload,
    name: text,
    value: jsonMember,
    domain: jsonMember,
    path: text,
    renew_after_seconds: jsonMember,
  }),
  visit_done: holding({
    find: only("json_answer_has"),
    answer_to: answerToThePayload,
    json_member: text,
    ask_again_after_seconds: jsonMember,
  }),
});

type Held<F> = F extends Fits<infer T> ? T : never;
export type ScriptUrlRule = Held<typeof scriptUrl>;
export type Reese84ScriptUrlRule = Held<typeof reese84ScriptUrl>;
export type ReplaceQueryRule = Held<typeof replaceQuery>;
export type PageInputsRule = Held<typeof pageInputs>;
export type SensorRules = Held<typeof sensor>;
export type UtmvcRules = Held<typeof utmvc>;
export type Reese84Rules = Held<typeof reese84>;

const KINDS = new Set([
  "script_src",
  "cookie",
  "cookie_contains",
  "page_inputs",
  "post",
  "cookies_with_name_prefix",
  "set_cookie",
  "get",
  "no_sign",
  "first_of",
  "script_text_between",
  "script_src_without_type",
  "post_payload_as_json",
  "cookie_from_json_answer",
  "json_answer_has",
]);

const knowsEveryKind = (rules: unknown): boolean => {
  if (typeof rules !== "object" || rules === null) return true;
  const { find } = rules as { find?: unknown };
  return (
    (typeof find !== "string" || KINDS.has(find)) && Object.values(rules).every(knowsEveryKind)
  );
};

const rulesOf =
  <T extends object>(shape: Fits<T>) =>
  (served: object, protection: string): T => {
    const fits = holding({ form: only(1), protections: holding({ [protection]: shape }) });
    if (fits(served)) {
      const rules = served.protections[protection];
      if (rules && knowsEveryKind(rules)) return rules;
    }
    throw new UpdateTheSdk();
  };

export const sensorRules = rulesOf(sensor);

export const utmvcRules = rulesOf(utmvc);

export const reese84Rules = rulesOf(reese84);
