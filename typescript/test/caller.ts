import { createInterface } from "node:readline";
import {
  type Cookies,
  Failure,
  type PreloadFields,
  type Reese84Fields,
  type Reese84SendPayload,
  type Reese84SetCookie,
  type Reese84Visit,
  type Reese84VisitFields,
  type SensorFields,
  type SetCookie,
  type Step,
  Tamago,
  type UtmvcFields,
  type UtmvcVisit,
  type UtmvcVisitFields,
  type Visit,
  type VisitFields,
} from "tamagoapi";
import { betweenTwoAsks } from "../dist/rules.js";

type Fields = Record<string, unknown>;

const inTypeScript = (name: string) =>
  name.replace(/_([a-z])/g, (_, letter: string) => letter.toUpperCase());

const inTheCases = (name: string) =>
  name.replace(/(?<=.)[A-Z]/g, (letter) => `_${letter}`).toLowerCase();

const named = (fields: Fields, name: (from: string) => string) =>
  Object.fromEntries(Object.entries(fields).map(([from, value]) => [name(from), value]));

const failed = (failure: Failure) => {
  const { name, code, message, ...more } = failure;
  return {
    failure: inTheCases(name),
    ...(name === "Other" ? { code } : {}),
    ...("status" in failure ? { message } : {}),
    ...named(more, inTheCases),
  };
};

const print = (result: unknown) => console.log(JSON.stringify(result));

type AnyStep = Step | SetCookie | Reese84SendPayload | Reese84SetCookie;

const stepped = (step: AnyStep | undefined) => {
  if (!step) throw new Error("no visit was started");
  const { kind, ...fields } = step;
  const value = step.kind === "set_cookie" ? { value: step.value } : {};
  const body = step.kind === "send_payload" ? { body: step.body } : {};
  return { step: kind, ...named(fields, inTheCases), ...value, ...body };
};

let tamago: Tamago | undefined;
let visit: Visit | UtmvcVisit | Reese84Visit | undefined;

const asTheSdkTakesThem = (cookies: unknown): Cookies =>
  Array.isArray(cookies)
    ? Object.fromEntries(cookies.map(({ name, value }) => [name, value]))
    : (cookies as Cookies);

const make = async (call: string, fields: Fields): Promise<unknown> => {
  if (call === "Tamago") {
    const { apiKey, rulesEvery, ...settings } = fields;
    if (rulesEvery !== undefined) betweenTwoAsks.seconds = rulesEvery as number;
    tamago = new Tamago(apiKey as string, settings);
    return {};
  }
  switch (call) {
    case "sensor":
      return tamago?.sensor(fields as unknown as SensorFields);
    case "reese84":
      return tamago?.reese84(fields as unknown as Reese84Fields);
    case "utmvc":
      return tamago?.utmvc(fields as unknown as UtmvcFields);
    case "preload":
      return (await tamago?.preload(fields as unknown as PreloadFields)) ?? {};
    case "usage":
      return tamago?.usage();
    case "page_parsing_rules":
      return tamago?.pageParsingRules();
    case "start_visit": {
      const started = await tamago?.startVisit(
        fields as unknown as VisitFields & UtmvcVisitFields & Reese84VisitFields,
      );
      visit = started?.visit;
      return stepped(started?.step);
    }
    case "script_fetched":
      if (fields.cookies === undefined) {
        return stepped(await (visit as Reese84Visit).scriptFetched(fields.script as string));
      }
      return stepped(
        await (visit as Visit | UtmvcVisit).scriptFetched(
          fields.script as string,
          asTheSdkTakesThem(fields.cookies),
        ),
      );
    case "payload_sent":
      return stepped(
        fields.cookies === undefined
          ? await (visit as Reese84Visit).payloadSent(fields.answer as string)
          : await (visit as Visit).payloadSent(fields.cookies as Cookies),
      );
  }
  throw new Error(`the program does not know the call ${call}`);
};

print({ ready: true });
for await (const line of createInterface({ input: process.stdin })) {
  const { calls, with: fields } = JSON.parse(line);
  try {
    print(await make(calls, named(fields, inTypeScript)));
  } catch (error) {
    if (!(error instanceof Failure)) throw error;
    print(failed(error));
  }
}
