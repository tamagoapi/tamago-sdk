# The shared cases

A case says what each side does while a caller uses the SDK. Every language
passes the same cases. Everything in them is made up. The names a caller
types and the failures are in [NAMES.md](../NAMES.md).

```sh
./check cases            # the runner's own tests, then every language
./check cases stand-in   # one language
```

The runner needs Go and runs on Linux.

## A case

A case is one `.json` file in the folder of its protection.

| Part | What it says |
|---|---|
| `shows` | What the case is about |
| `caller` | What the caller does, in order. `calls` is the call, `with` is what the caller hands the SDK, `gets` is what the SDK must hand back |
| `site` | Each request the caller makes to the site (`is_asked`), and what the site serves (`answers`) |
| `tamago` | Each request that must reach Tamago (`is_asked`), the kind of answer (`answers_with`) and that `answer` |

- The first call is `Tamago`, which makes the SDK's client. A case names it
  only to give it something other than the made-up API key.
- `waits_for_the_rules`: before this call, the runner waits until the rules
  were asked for that many times in all.
- `cookies` in a utmvc visit is a list, because their order counts. Where the
  site sets several cookies at once, `set-cookie` is a list too.
- A reese84 visit hands the site's answer to `payload_sent`, not cookies. Its
  last step is `set_cookie` with `name`, `value`, `domain` and
  `renew_in_seconds`.
- `{javascript_math_random}` in an address stands for the number the SDK puts
  there: at least 0 and below 1, as JavaScript writes one drawn at random.
- `answers_with` `no_answer`: the connection ends before the answer.
- `then` `the_connection_ends`: it ends once the caller has its result.

The `answer` parts are recorded from Tamago itself, never typed. Only the
cases in `by-hand` are typed, because they hold an answer Tamago does not give
to sensor today: `busy` with `Retry-After`, and a code no version knows.
reese84 does give `busy` with `Retry-After`, so those cases are recorded.

## What the runner checks

It plays Tamago for each case twice: once offering HTTP/2, once with HTTP/1.1
only. It names each difference.

- **Requests:** those of the case, in that order, and no other. Each has the
  listed method, path and `x-api-key`, and the listed fields and no more.
- **Bodies:** JSON, sent as `application/json` and squeezed with zstd.
- **Headers:** besides those listed, only `content-length`, `connection`,
  `accept-encoding`, an `accept` of `*/*` or `application/json`, and a
  `user-agent` of one name, with or without a version.
- **Connections:** one, and HTTP/2 when offered. A new one is allowed for each
  that Tamago ended. Over HTTP/1.1 the rules may have one of their own, but a
  call never opens one while that of the call before is free.
- **After `busy`:** the next request comes once the named seconds have passed,
  or 1 second when none are named, and at most 2 seconds later. `Retry-After: 0`
  counts as none named: the same body goes again, and the failure has no
  `retry_after`.
- **Results:** exactly `gets`, within the time limit, and at most 2 seconds
  after Tamago's last answer.
- **The number in the address of `then_fetch`:** written as JavaScript writes
  it, and a new one for each visit of a case.
- **The rules:** an SDK may ask for them once in any case, when the client is
  made. A case that lists them needs them. Their order among the other
  requests does not count. With `rules_every`, the last answer is repeated, and
  the SDK asks no more often than that, also after a failure.
- **The site:** the SDK never contacts it. The runner is the proxy that the
  environment names (`HTTPS_PROXY`), so it sees a connection that goes
  elsewhere, from an HTTP client that reads that setting.

A busy machine can hold a right caller up for seconds, and then the caller
differs from the case. So the runner asks Linux how long the program and the
runner waited for a processor. When that is a quarter of a second or more, a
play that differs is played again, up to 10 plays in all, and the runner says
so. A play that differs without such a wait counts at once. So does a request
sent too soon while every call before it gave its listed result: no wait can
cause that. A wrong caller differs in every play.

The runner makes no request to the site. When it reads a case, it checks that
the site is asked for what the steps say, that the caller hands on what the
site served, and that the request of `then_fetch` carries every cookie, the new
one included.

## Adding a language

Write one program, and add one line to [languages.json](languages.json).

| In the line | What it is |
|---|---|
| `build` | A command that runs once before the cases. Leave it out when nothing needs building |
| `run` | The command that starts the program. Both run in this folder |
| `passes` | The parts it must pass: `sensor calls`, `sensor visits`, `utmvc calls`, `utmvc visits`, `reese84 calls`, `reese84 visits`. The runner names every other case as not built yet |

The program is started once for each case. It first prints `{"ready":true}`,
so its start counts as no waiting. Then it reads one JSON object from each
line of its input, makes that call with the SDK, and prints one line with what
the SDK handed back. It ends when its input ends.

```
{"ready":true}
{"calls":"Tamago","with":{"address":"https://127.0.0.1:40000","api_key":"made-up API key"}}
{}
{"calls":"usage","with":{}}
{"remaining":999,"used":{"akamai":1,"incapsula":0}}
```

- `Tamago` may also have `time_limit` and `rules_every`, both in seconds.
  `rules_every` shortens the five minutes between two asks for the rules. It
  is for the cases, and no customer sees it.
- `script_fetched` and `payload_sent` are for the visit started last.
- A step is `{"step":"done"}`, or another step with its fields.
- A failure is `{"failure":"busy","status":503,"message":"…"}`: the kind, then
  what [NAMES.md](../NAMES.md) says it has.
- A call that gives nothing prints `{}`.
- Tamago's certificate is made for the run. The program trusts it through
  `SSL_CERT_FILE` or, for Node, `NODE_EXTRA_CA_CERTS`, which the runner sets.

[stand-in](stand-in) is such a program. It holds a small SDK of its own, so
the runner's tests can show that a right caller passes and a wrong one does
not. It is not for customers.
