import type { Socket } from "node:net";
import { setTimeout as wait } from "node:timers/promises";
import { promisify } from "node:util";
import { zstdCompress } from "node:zlib";
import { buildConnector, Pool } from "undici";
import { Busy, failureOf, NoAnswer } from "./failures.ts";

const WAIT_WHEN_BUSY_NAMES_NONE = 1;
const A_DAY_IN_MS = 24 * 60 * 60 * 1000;
const MANY_AT_ONCE = 1000;

const squeeze = promisify(zstdCompress);

export const squeezed = (fields: object): Promise<Uint8Array> => squeeze(JSON.stringify(fields));

export class TimeLeft {
  readonly stoppedBy: AbortSignal | undefined;
  readonly #ends: number;

  constructor(seconds: number, stoppedBy?: AbortSignal) {
    this.#ends = performance.now() + seconds * 1000;
    this.stoppedBy = stoppedBy;
  }

  get ms(): number {
    return this.#ends - performance.now();
  }
}

async function waitUnlessStopped(ms: number, stoppedBy: AbortSignal | undefined): Promise<void> {
  try {
    await wait(ms, undefined, stoppedBy ? { signal: stoppedBy } : {});
  } catch {
    stoppedBy?.throwIfAborted();
  }
}

export async function holdingTheProgramOpen<T>(work: Promise<T>): Promise<T> {
  const open = setInterval(() => {}, A_DAY_IN_MS);
  try {
    return await work;
  } finally {
    clearInterval(open);
  }
}

export class Connection {
  readonly #pool: Pool;
  readonly #path: string;
  readonly #apiKey: string;
  readonly #sockets = new Set<Socket>();
  readonly #closing = new AbortController();

  constructor(address: URL, apiKey: string) {
    this.#apiKey = apiKey;
    this.#path = address.pathname.replace(/\/+$/, "");
    this.#pool = new Pool(address.origin, {
      connect: connectAndKeepIn(this.#sockets),
      keepAliveTimeout: A_DAY_IN_MS,
      headersTimeout: 0,
      bodyTimeout: 0,
      h2Options: { maxConcurrentStreams: MANY_AT_ONCE },
    });
  }

  failIfClosed() {
    if (this.#closing.signal.aborted) throw new Error("This Tamago is closed.");
  }

  async close(): Promise<void> {
    if (this.#closing.signal.aborted) return;
    this.#closing.abort();
    await this.#pool.close();
    for (const socket of this.#sockets) socket.destroy();
  }

  async askUntilNotBusy(
    path: string,
    timeLeft: TimeLeft,
    body?: Uint8Array,
    bodyAfterANamedWait = body,
  ): Promise<object> {
    let next = body;
    for (;;) {
      try {
        return await this.ask(path, timeLeft, next);
      } catch (failure) {
        if (!(failure instanceof Busy)) throw failure;
        const seconds = failure.retryAfter ?? WAIT_WHEN_BUSY_NAMES_NONE;
        if (seconds * 1000 >= timeLeft.ms) throw failure;
        if (failure.retryAfter !== undefined) next = bodyAfterANamedWait;
        await waitUnlessStopped(seconds * 1000, timeLeft.stoppedBy);
      }
    }
  }

  async ask(path: string, timeLeft: TimeLeft, body?: Uint8Array): Promise<object> {
    const { stoppedBy } = timeLeft;
    stoppedBy?.throwIfAborted();
    const timeLimit = AbortSignal.timeout(Math.max(0, Math.ceil(timeLeft.ms)));
    const endsAt = stoppedBy ? AbortSignal.any([timeLimit, stoppedBy]) : timeLimit;
    try {
      return await holdingTheProgramOpen(this.#answer(path, endsAt, body));
    } catch (failure) {
      stoppedBy?.throwIfAborted();
      throw failure;
    }
  }

  askInTheBackground(path: string, timeLeft: TimeLeft): Promise<object> {
    const timeLimit = AbortSignal.timeout(Math.max(0, Math.ceil(timeLeft.ms)));
    return this.#answer(path, AbortSignal.any([timeLimit, this.#closing.signal]));
  }

  async #answer(path: string, endsAt: AbortSignal, body?: Uint8Array): Promise<object> {
    this.failIfClosed();
    const { status, retryAfter, text } = await this.#exchange(path, endsAt, body);
    const answer = readObject(text);
    if (status === 200 && answer) return answer;
    throw failureOf(status, answer, retryAfter) ?? notTamagosOwn(status);
  }

  async #exchange(path: string, endsAt: AbortSignal, body: Uint8Array | undefined) {
    try {
      const answer = await this.#pool.request({
        method: body ? "POST" : "GET",
        path: this.#path + path,
        signal: endsAt,
        headers: {
          "x-api-key": this.#apiKey,
          ...(body && { "content-type": "application/json", "content-encoding": "zstd" }),
        },
        body: body ?? null,
      });
      return {
        status: answer.statusCode,
        retryAfter: secondsIn(answer.headers["retry-after"]),
        text: await answer.body.text(),
      };
    } catch (error) {
      throw new NoAnswer(endsAt.aborted ? "the time limit passed" : whyItEnded(error));
    }
  }
}

function connectAndKeepIn(sockets: Set<Socket>): buildConnector.connector {
  const connect = buildConnector({ preferH2: true }) as (
    ...asked: Parameters<buildConnector.connector>
  ) => Socket;
  return (options, connected) => {
    const socket = connect(options, connected).unref();
    socket.ref = () => socket;
    sockets.add(socket);
    socket.once("close", () => sockets.delete(socket));
  };
}

export const notTamagosOwn = (status: number) =>
  new NoAnswer(`what came with status ${status} is not Tamago's`);

function readObject(text: string): object | undefined {
  try {
    const read: unknown = JSON.parse(text);
    return typeof read === "object" && read !== null ? read : undefined;
  } catch {
    return undefined;
  }
}

const secondsIn = (header: string | string[] | undefined) =>
  typeof header === "string" && /^[1-9][0-9]*$/.test(header) ? Number(header) : undefined;

function whyItEnded(error: unknown): string {
  const { code } = error as { code?: unknown };
  return typeof code === "string" && /^[A-Z0-9_]+$/.test(code)
    ? `the connection failed with ${code}`
    : "the connection failed";
}
