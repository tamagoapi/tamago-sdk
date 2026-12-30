# reese84

What a caller of Incapsula's protection `reese84` needs beside [SKILL.md](SKILL.md) and [page-parsing-rules.md](page-parsing-rules.md).

**Two things differ from sensor:**

- **The first request for a script version can take a wait.** Tamago has to read a version it does not know yet, and can answer `busy` meanwhile. [Preload](#preload-a-new-script) takes that wait out of the visit.
- **The cookie runs out.** [Renewing](#renew-the-cookie) it is the same request again, and costs one request.

There is no visit context: a request carries nothing from the answer before.

## The address

### `POST /v1/reese84`, request

| Field | What it is |
|---|---|
| `page_url` | The address of the page the caller visits. Its site must be on the customer's allow list, and it must be, letter for letter, the address of a page Tamago has recorded |
| `user_agent` | The user agent the caller sends to the site. Tamago takes only those it has a device fingerprint for, today `Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36` |
| `script_url` | The script's address, from the rule `script_url` |
| `script_hash` | The sha256 of the script exactly as the site served it, as 64 lowercase hex characters |
| `script` | The whole script. Send either this or `script_hash` |

### `POST /v1/reese84`, answer

| Field | What it is |
|---|---|
| `payload` | What the caller sends to the site |
| `script_hash` | Only when the request held `script`: its hash as Tamago worked it out |

## A visit

1. Take the page-parsing rules the program holds now, and keep this set to the end of the visit.
2. The caller fetches the page from the site and keeps its cookies.
3. Read the script's address from the page, as the rule `script_url` says. When it is not found, stop: name `script_url` as what is missing, and ask Tamago for nothing.
4. The caller fetches the script from the site, and keeps its cookies.
5. Get a payload in [the fast way](SKILL.md#the-fast-way): the script hash first, then the whole script when Tamago asks for it, then a wait for each kind of `busy`.
6. The caller sends the payload to the site as the rule `payload_post` says, and reads the body of the site's answer.
7. Read the cookie from that body, as the rule `token_cookie` says. When it holds none, stop: name `token_cookie` as what is missing. Asking Tamago for another payload costs a request, so leave that to the program.
8. The caller sets the cookie. The visit needs no more payloads until it runs out.

The payload names the browser languages `en-US` and `en`, in that order. The caller's own requests to the site name the same ones.

**Try it** on a whole visit that meets, in this order, `send_the_whole_script`, `busy` without `Retry-After`, `busy` with it, the payload and the cookie, and then on a renewal.

### Preload a new script

When the program sees a script whose hash it has not met, it hands it to [`POST /v1/preload`](SKILL.md#post-v1preload-request) with `protection` set to `reese84`, outside any visit. That call also gets `busy`, waits, and goes again with the same body, `script` included. Once it answers, `script_hash` gets a payload with no wait for a read. It costs no request, but the customer needs at least one remaining.

### Renew the cookie

The rule `token_cookie` gives the number of seconds after which the cookie needs a new payload. Then do the visit again: the same request to Tamago, with `script_hash`, and on from step 6. It costs one request each time, like the first. The program decides whether the visit is still worth it, so renew nothing by itself.

## The rules of reese84

Every value in this example is made up. The real ones come only from Tamago.

```json
{
  "script_url": {
    "find": "first_of",
    "alternatives": [
      {
        "find": "script_text_between",
        "before": "madeUpAddress = '",
        "after": "'",
        "value_matches": "^/made-up/[a-z]+\\?made=[a-z]+$",
        "take": "last",
        "resolve_against": "page_url"
      },
      {
        "find": "script_src_without_type",
        "src_matches": "^/made-up-[a-z]+$",
        "src_length": 16,
        "take": "last",
        "resolve_against": "page_url"
      }
    ]
  },
  "payload_post": {
    "find": "post_payload_as_json",
    "url": {"rule": "script_url", "replace_query": [{"name": "made", "host_of": "page_url"}]},
    "method": "POST",
    "body": {"from": "payload"}
  },
  "token_cookie": {
    "find": "cookie_from_json_answer",
    "answer_to": {"rule": "payload_post"},
    "name": "made_up_cookie",
    "value": {"json_member": "made_up_value"},
    "domain": {"json_member": "made_up_domain"},
    "path": "/made-up",
    "renew_after_seconds": {"json_member": "made_up_seconds"}
  },
  "visit_done": {
    "find": "json_answer_has",
    "answer_to": {"rule": "payload_post"},
    "json_member": "made_up_value",
    "ask_again_after_seconds": {"json_member": "made_up_seconds"}
  }
}
```

All six kinds are reese84's own.

### `first_of`

Several rules in one. Try the rules in `alternatives` in order, and take what the first one finds that finds anything. When none does, the script is not found.

### `script_text_between`

The address of a script, from the text of a script on the page.

1. In the text of each `script` element without a `src` attribute, take what stands between `before` and the next `after`, each time it is there.
2. Keep those that match `value_matches`.
3. The last of them on the page counts. Resolve it against the page's address.

### `script_src_without_type`

The address of a script. Take each `script` element that has a `src` attribute and no `type` attribute, whose `src` matches `src_matches` and is exactly `src_length` characters long. The last of them counts. Resolve it against the page's address.

### `post_payload_as_json`

How the caller sends a payload to the site.

- `url` starts from the address that `rule` found. Put another query in place of its whole query: each entry of `replace_query` gives `name=value`, where `host_of` is `page_url` and the value is the host of the page's address.
- `method` is used exactly as written. The rule names no content type, so the request carries none.
- `body` is `{"from":"payload"}`: the body is the payload exactly as Tamago gave it. It is JSON already, so do not wrap it or write it anew.

### `cookie_from_json_answer`

The cookie to set, from the body of the site's answer to the request that `answer_to` names. That body is a JSON object.

- `name` and `path` are used as written. `value` and `domain` name the members that hold them.
- `renew_after_seconds` names the member with the seconds until the cookie needs a new payload.
- Without the member of `value`, or when it is empty or the body is not JSON, there is no cookie.

### `json_answer_has`

The visit needs no more payloads for now when the body of the site's answer has the member `json_member`. `ask_again_after_seconds` names the member with the seconds until it needs the next one, the same as `renew_after_seconds`.

**Worked example.** With the rules above, for the page `https://www.example.com/`:

```html
<html><head><script>madeUpAddress = '/made-up/one?made=up'</script></head></html>
```

- The script's address is `https://www.example.com/made-up/one?made=up`.
- The payload goes with `POST` to `https://www.example.com/made-up/one?made=www.example.com`.
- The site answers `{"made_up_value":"made-up-token","made_up_domain":"example.com","made_up_seconds":60}`. The cookie is `made_up_cookie` with the value `made-up-token`, for the domain `example.com`, and it is renewed after 60 seconds.

On the page `<html><head><script src="/made-up-address"></script><script type="application/made-up" src="/made-up-scripts"></script></head></html>`, the first rule finds nothing, and the address is `https://www.example.com/made-up-address`.

## When a visit fails

Look in this order:

1. **`page_not_profiled`:** Tamago has not recorded this page, so no field can mend it. Compare `page_url` with the address the caller fetched, a last `/` and the query included. When they are the same, stop, and tell the customer that reese84 gets payloads only for pages Tamago has recorded.
2. **`busy` until the time limit:** a new script version is being read. Look at whether the wait is as long as `Retry-After` says and whether the time limit is 60 seconds. Then preload.
3. **`script_not_handled`:** the script is not what the site served, or is another script of the page. Apply the rule `script_url` by hand.
4. **A payload came, and the site's answer holds no cookie:** compare what goes to the site with the rules:
   - the address with the query of the rule in place of the script's own
   - the body, letter for letter the payload
   - the same user agent to the site as in `user_agent`, and the cookies of the page and the script
5. **It worked, and the site stops the caller later:** the cookie has run out. Look at whether the renewal starts in time, and whether the new cookie takes the place of the old one: same name, domain and path.
