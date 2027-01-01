# The SDK

For a caller of sensor, reese84 or utmvc in one of the four languages below. The SDK does the work that [SKILL.md](SKILL.md) describes by hand: it keeps one connection, fetches and applies the page-parsing rules, sends the script hash first, waits on `busy`, and makes each failure a kind of its own. The caller still makes every request to the site.

| Language | Install it | Its front page, once installed |
|---|---|---|
| Rust | `cargo add tamagoapi` | `README.md` in the package's folder under `~/.cargo/registry/src`, there once `cargo fetch` has run |
| Go | `go get github.com/tamagoapi/tamago-sdk/go` | `README.md` in the folder that `go list -m -f '{{.Dir}}' github.com/tamagoapi/tamago-sdk/go` prints |
| Python 3.11 or newer | `pip install tamagoapi` | `METADATA` in the folder `tamagoapi-<version>.dist-info`, beside the installed package |
| TypeScript and JavaScript, on Node 22.19 or newer | `npm install tamagoapi` | `node_modules/tamagoapi/README.md` |

In a project that uses another package manager, add the same package with that one. On an older Python or Node, or in a browser, Bun or Deno, call Tamago by hand.

## Steps

1. **Install it** in the customer's project. reese84 and utmvc need version 0.2.0 or newer, so update a project that has an older one. Its caller of sensor goes on working.
2. **Read its front page to the end** before you write code. It holds a whole caller and the names of the installed version. The names differ a little in each language, so take them from there and not from memory.
3. **Write the caller.** Start from the example that walks a visit of the protection. Take the one that gets a single payload only when the program already reads the site's pages itself.
   - Make one `Tamago` when the program starts, and share it.
   - Read the API key as SKILL.md says, and make the address a setting.
   - Take the user agent from the protection's file, [sensor.md](sensor.md#the-address), [reese84.md](reese84.md#the-address) or [utmvc.md](utmvc.md#the-address), and use the same one for the site.
   - For sensor, always give `ip`, even where the language lets you leave it out: without it Tamago answers `bad_request`, and there is no payload. [sensor.md](sensor.md#the-address) says which address it is. Make it a setting of the program.
   - Give a sensor visit a largest number of payloads that the customer can set: each one costs a request.
   - A reese84 or utmvc visit takes one payload, and its last step is `set_cookie`. For utmvc, hand over the cookies in the order you hold them, and make the request of `then_fetch` at once after setting the cookie.
   - Renew a reese84 cookie by walking the visit again after `renew_in_seconds`. That costs a request, and the SDK never does it by itself. Hand a new script to `preload` first, so that no visit waits for Tamago to read it.
4. **Give each failure its own outcome,** as the table [Failures](SKILL.md#failures) says, with one difference: never send a call again yourself. The SDK has already done that where it helps, so a `busy` that reaches the program means that the time limit ran out.
5. **Try it** against a small server of your own that plays Tamago, and use the real address last. Your server answers `bad_request` to a request without a needed field, for sensor `ip` included, as Tamago does; otherwise a trial passes that Tamago refuses. Done when a visit was seen to end, and `busy`, a refused API key and no answer each gave their own outcome.

The address is `Settings` with `Tamago::with_settings` in Rust, the option `Address` of `NewTamago` in Go, and `address` when you make `Tamago` in Python and TypeScript.

For sensor, compare with the largest number of payloads after the site's answer to a payload and before you call `payload_sent`, because that call asks for the next payload unless the visit is done. Versions after 0.1.0 have a call that says whether the visit is done and costs nothing: at the limit, make that one first.

## When it fails

1. **The failure is one of Tamago's codes:** do what its row in [Failures](SKILL.md#failures) says.
2. **No answer:** look at the address, the network and the proxy settings. Tamago may have counted a payload, so do not send it again.
3. **Something was not found on the page:** the failure names what is missing. The page can be an error page of the site, or one without the protection. For reese84 it can also be the site's answer to the payload, which then holds no cookie.
4. **The SDK asks for an update:** Tamago serves rules this version cannot read. Install the newest version.
5. **A payload came, and the sensor visit does not end, or the site stops the caller all the same:** go through "When a visit fails" of [sensor](sensor.md#when-a-visit-fails), [reese84](reese84.md#when-a-visit-fails) or [utmvc](utmvc.md#when-a-visit-fails), except what the SDK does in a visit it walks, such as the input lists.
6. **It is slow:** look for a new `Tamago` for each call.
