import { type DefaultTreeAdapterMap, type DefaultTreeAdapterTypes, Parser } from "parse5";
import { type PageInputsRule, patternIn, type ScriptUrlRule } from "./rules.ts";

type Attributes = Map<string, string>;

export class Page {
  readonly #url: string;
  readonly #scripts: Attributes[] = [];
  readonly #inputs: Attributes[] = [];

  constructor(url: string, page: string) {
    this.#url = url;
    for (const element of elementsOf(ParserThatReopensNothing.parse<DefaultTreeAdapterMap>(page))) {
      const attributes = new Map(element.attrs.map(({ name, value }) => [name, value]));
      if (element.tagName === "script") this.#scripts.push(attributes);
      if (element.tagName === "input") this.#inputs.push(attributes);
    }
  }

  scriptUrl(rule: ScriptUrlRule): string | undefined {
    const fits = patternIn(rule.src_matches);
    const src = this.#scripts
      .filter((script) => script.get("type") === rule.type)
      .map((script) => script.get("src"))
      .findLast((src) => src !== undefined && fits.test(src));
    return src === undefined ? undefined : this.addressOf(src);
  }

  addressOf(place: string): string | undefined {
    return URL.parse(place, this.#url)?.href;
  }

  inputLists(rule: PageInputsRule): { now: string; later: string } {
    const now = this.#inputs.map((input) => entryOf(input, rule)).join("");
    const added = rule.later_additions
      .filter((addition) => addition.page_url === this.#url)
      .map((addition) => addition.prepend);
    return { now, later: added.join("") + now };
  }
}

class ParserThatReopensNothing extends Parser<DefaultTreeAdapterMap> {
  override _reconstructActiveFormattingElements(): void {}
}

function* elementsOf(page: DefaultTreeAdapterTypes.Document) {
  const next: DefaultTreeAdapterTypes.Node[] = [page];
  for (let node = next.pop(); node; node = next.pop()) {
    if ("tagName" in node) yield node;
    if ("childNodes" in node) {
      for (const child of node.childNodes.toReversed()) next.push(child);
    }
  }
}

function entryOf(input: Attributes, rule: PageInputsRule): string {
  const type = input.get("type");
  const kind = type === undefined ? rule.missing_type : valueIn(rule.type_values, type);
  if (kind === undefined || (type !== undefined && rule.omit_types.includes(type))) return "";
  const autocomplete = input.get("autocomplete");
  const numbers = [
    kind,
    autocomplete === undefined
      ? rule.missing_autocomplete
      : (valueIn(rule.autocomplete_values, autocomplete) ?? rule.other_autocomplete),
    rule.typed,
    input.has("required") ? rule.required_present : rule.required_absent,
    sumOf(input.get("id")) ?? rule.missing_id,
    sumOf(input.get("name")) ?? rule.missing_name,
    input.get("value") ? rule.default_present : rule.default_absent,
  ];
  return numbers.join(rule.number_separator) + rule.entry_terminator;
}

const valueIn = (values: Record<string, number>, name: string) =>
  Object.hasOwn(values, name) ? values[name] : undefined;

function sumOf(text: string | undefined): number | undefined {
  if (text === undefined) return undefined;
  let sum = 0;
  for (let place = 0; place < text.length; place++) sum += text.charCodeAt(place);
  return sum;
}
