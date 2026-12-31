export abstract class Failure extends Error {
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

abstract class Answered extends Failure {
  readonly status: number;

  constructor(code: string, message: string, status: number) {
    super(code, message);
    this.status = status;
  }
}

export class ApiKeyRefused extends Answered {
  override get name() {
    return "ApiKeyRefused";
  }
}

export class OutOfRequests extends Answered {
  override get name() {
    return "OutOfRequests";
  }
}

export class SiteNotOnAllowList extends Answered {
  override get name() {
    return "SiteNotOnAllowList";
  }
}

export class NotFound extends Answered {
  override get name() {
    return "NotFound";
  }
}

export class BadRequest extends Answered {
  override get name() {
    return "BadRequest";
  }
}

export class ScriptNotHandled extends Answered {
  override get name() {
    return "ScriptNotHandled";
  }
}

export class SendTheWholeScript extends Answered {
  override get name() {
    return "SendTheWholeScript";
  }
}

export class PageNotProfiled extends Answered {
  override get name() {
    return "PageNotProfiled";
  }
}

export class Busy extends Answered {
  override get name() {
    return "Busy";
  }

  readonly retryAfter?: number;

  constructor(code: string, message: string, status: number, retryAfter?: number) {
    super(code, message, status);
    if (retryAfter !== undefined) this.retryAfter = retryAfter;
  }
}

export class Other extends Answered {
  override get name() {
    return "Other";
  }
}

export class NoAnswer extends Failure {
  override get name() {
    return "NoAnswer";
  }

  constructor(reason: string) {
    super("no_answer", `No answer arrived: ${reason}. Tamago may have counted a payload.`);
  }
}

export class NotFoundOnPage extends Failure {
  override get name() {
    return "NotFoundOnPage";
  }

  readonly missing: string;

  constructor(missing: string) {
    super(
      "not_found_on_page",
      `The page-parsing rule ${missing} finds nothing on the page, in the cookies or in the site's answer.`,
    );
    this.missing = missing;
  }
}

export class UpdateTheSdk extends Failure {
  override get name() {
    return "UpdateTheSdk";
  }

  constructor() {
    super(
      "update_the_sdk",
      "This version cannot read the page-parsing rules of this protection. Update the SDK.",
    );
  }
}

const KINDS = new Map([
  ["api_key_refused", ApiKeyRefused],
  ["out_of_requests", OutOfRequests],
  ["site_not_on_allow_list", SiteNotOnAllowList],
  ["not_found", NotFound],
  ["bad_request", BadRequest],
  ["script_not_handled", ScriptNotHandled],
  ["send_the_whole_script", SendTheWholeScript],
  ["page_not_profiled", PageNotProfiled],
]);

export function failureOf(
  status: number,
  answer: object | undefined,
  retryAfter: number | undefined,
): Failure | undefined {
  const { code, message } =
    (answer as { error?: { code?: unknown; message?: unknown } } | undefined)?.error ?? {};
  if (typeof code !== "string" || typeof message !== "string") return undefined;
  if (code === "busy") return new Busy(code, message, status, retryAfter);
  return new (KINDS.get(code) ?? Other)(code, message, status);
}
