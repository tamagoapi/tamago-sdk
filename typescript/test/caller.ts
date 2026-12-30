import { createInterface } from "node:readline";
import {
  type Cookies,
  Failure,
  type PreloadFields,
  type SensorFields,
  type Step,
  Tamago,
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

const stepped = (step: Step | undefined) => {
  if (!step) throw new Error("no visit was started");
  const { kind, ...fields } = step;
  return { step: kind, ...named(fields, inTheCases) };
};

let tamago: Tamago | undefined;
let visit: Visit | undefined;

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
    case "preload":
      return (await tamago?.preload(fields as unknown as PreloadFields)) ?? {};
    case "usage":
      return tamago?.usage();
    case "page_parsing_rules":
      return tamago?.pageParsingRules();
    case "start_visit": {
      const started = await tamago?.startVisit(fields as unknown as VisitFields);
      visit = started?.visit;
      return stepped(started?.step);
    }
    case "script_fetched":
      return stepped(
        await visit?.scriptFetched(fields.script as string, fields.cookies as Cookies),
      );
    case "payload_sent":
      return stepped(await visit?.payloadSent(fields.cookies as Cookies));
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
