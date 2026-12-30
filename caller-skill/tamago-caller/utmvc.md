# utmvc

What a caller of Incapsula's protection `utmvc` needs beside [SKILL.md](SKILL.md) and [page-parsing-rules.md](page-parsing-rules.md).

**Three things differ from sensor:**

- **The whole script goes with every request.** There is no `script_hash` and no preload, so squeeze the body.
- **No site.** The request names none, there is no `page_url`, and nothing has to be on the allow list.
- **No sign that the site accepted the payload.** The caller does what the rules say once, and waits for nothing.

There is no visit context: a request carries nothing from the answer before.

## The address

### `POST /v1/utmvc`, request

| Field | What it is |
|---|---|
| `user_agent` | The user agent the caller sends to the site. Tamago takes only those it has a device fingerprint for, today `Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36` |
| `script` | The whole script, exactly as the site served it |
| `session_ids` | A list of 1 to 8 cookie values, without the cookies' names, from the rule `session_ids`. Each is 1 to 4096 bytes long |

### `POST /v1/utmvc`, answer

| Field | What it is |
|---|---|
| `payload` | What the caller sets as a cookie |

## A visit

1. Take the page-parsing rules the program holds now, and keep this set to the end of the visit.
2. The caller fetches the page from the site and keeps its cookies, in the order the site set them.
3. Read the script's address from the page, as the rule `script_url` says. When it is not found, stop: name `script_url` as what is missing, and ask Tamago for nothing.
4. The caller fetches the script from the site, and keeps its cookies.
5. Read the cookie values as the rule `session_ids` says. When there are too few or too many, stop in the same way and name `session_ids`.
6. Get a payload, with the whole script. This costs one request.
7. The caller sets the payload as a cookie, as the rule `payload_cookie` says.
8. At once, the caller makes the request that the rule `payload_request` says, with all its cookies, the new one included. That ends the visit.

Another page with a utmvc script is a visit of its own, with a payload of its own.

**Try it** on a whole visit, on one with too few and one with too many cookies, and on two visits one after the other, which must not use the same number in the last address.

## The rules of utmvc

Every value in this example is made up. The real ones come only from Tamago.

```json
{
  "script_url": {
    "find": "script_src",
    "type": "application/made-up",
    "src_matches": "^/made-up\\?made=[a-z]+$",
    "take": "last",
    "resolve_against": "page_url"
  },
  "session_ids": {
    "find": "cookies_with_name_prefix",
    "name_prefix": "made_up_session_",
    "order": "cookie_jar",
    "at_least": 2,
    "at_most": 5
  },
  "payload_cookie": {
    "find": "set_cookie",
    "name": "made_up_payload",
    "value": {"from": "payload"},
    "host_of": "page_url",
    "path": "/made-up",
    "lifetime_seconds": 60
  },
  "payload_request": {
    "find": "get",
    "after": {"rule": "payload_cookie"},
    "method": "GET",
    "url": {
      "resolve_against": "page_url",
      "path": "/made-up/resource",
      "query": [{"name": "made", "value": "up"}, {"name": "chance", "make": "javascript_math_random"}]
    }
  },
  "visit_done": {"find": "no_sign"}
}
```

[`script_src`](page-parsing-rules.md#script_src) is in page-parsing-rules.md. The other four kinds are utmvc's own.

### `cookies_with_name_prefix`

The values of all cookies whose name starts with `name_prefix`, as a list without the names. `order` is `cookie_jar`: the order the caller holds them in, never sorted. With fewer than `at_least` or more than `at_most`, there is no list. Send no request, and do not cut the list short.

### `set_cookie`

The cookie that holds the payload. `value` is `{"from":"payload"}`: the payload exactly as Tamago gave it, not encoded again. The cookie is for the host of the page's address alone, so it gets no domain. It has the path `path` and ends after `lifetime_seconds`.

### `get`

One more request to the site, right after what the rule in `after` says was done. Its address is `path` on the site of the page, with the parts of `query` in order, each as `name=value`.

- A part with `value` is used as written.
- A part with `make` is new for each request. `javascript_math_random` is a random number of at least 0 and below 1, as JavaScript writes one: the shortest decimal text that reads back as the same number, such as `0.5312874`. Below 0.000001 JavaScript writes an exponent, so draw such a number again.

The body of the answer does not matter.

### `no_sign`

The site gives no sign that a visit needs no more payloads. The visit is over after the last request.

**Worked example.** With the rules above, for the page `https://www.example.com/`:

```html
<html><head><script type="application/made-up" src="/made-up?made=one"></script></head></html>
```

- The script's address is `https://www.example.com/made-up?made=one`.
- The caller holds these cookies, in this order: `made_up_session_9=made-up-session-b`, `made_up_visitor=made-up-visitor`, `made_up_session_1=made-up-session-c`, `another_made_up_session_5=made-up-other-session`, `made_up_session_4=made-up-session-a`. `session_ids` is `["made-up-session-b", "made-up-session-c", "made-up-session-a"]`.
- The payload is set as the cookie `made_up_payload`.
- The last request is `GET` to `https://www.example.com/made-up/resource?made=up&chance=0.5312874`, with a new number each time.

## When a visit fails

Look in this order:

1. **`bad_request`:** `message` names the field. The usual faults are a field that belongs to another protection, such as `page_url` or `script_hash`, and cookies' names in `session_ids`.
2. **`script_not_handled`:** `script` is not what the site served, or is another script of the page. Apply the rule `script_url` by hand.
3. **Nothing for `session_ids`:** the caller lost the cookies of the page or of the script. Look at whether both answers go into the same cookie jar.
4. **A payload came, and the site stops the caller all the same:** Tamago cannot tell why, because it never contacts the site. Compare with the rules:
   - `session_ids`: every value, in the order of the cookie jar, and those of this visit
   - the cookie: its name, path and value, letter for letter the payload
   - the last request: made right after the cookie was set, before it ends, and carrying it, with a new number in the address
   - the same user agent to the site as in `user_agent`

   Asking again with the same page changes none of these and costs a request. Mend first.
