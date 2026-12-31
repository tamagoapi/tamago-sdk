# sensor

What a caller of the protection `sensor` needs beside [SKILL.md](SKILL.md) and [page-parsing-rules.md](page-parsing-rules.md).

## The address

### `POST /v1/sensor`, first request of a visit

| Field | What it is |
|---|---|
| `page_url` | The address of the page the caller visits. Its site must be on the customer's allow list |
| `user_agent` | The user agent the caller sends to the site, the same one for the whole visit. Tamago takes only those it has a device fingerprint for, today `Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36` |
| `abck` | The value of the cookie that the rule `abck` names |
| `bm_sz` | The value of the cookie that the rule `bm_sz` names |
| `ip` | The public IPv4 or IPv6 address the site sees the caller at: the one the proxy goes out from, when the caller uses a proxy. Nothing on the page holds it, so make it a setting of the program and ask the customer for the value |
| `script_url` | The script's address, from the rule `script_url` |
| `script_hash` | The sha256 of the script exactly as the site served it, as 64 lowercase hex characters |
| `script` | The whole script. Send either this or `script_hash` |
| `page_inputs` | The page's input list, from the rule `page_inputs`. It may be empty |
| `page_inputs_later` | The list for later payloads, from the same rule. Send both lists |

### `POST /v1/sensor`, later request of the same visit

| Field | What it is |
|---|---|
| `page_url` | As in the first request |
| `user_agent` | As in the first request |
| `abck` | The cookie's value now |
| `bm_sz` | The cookie's value now |
| `ip` | As above |
| `context` | The `context` of the answer before |

**Every field in these two tables is needed,** in the SDK too, even where a language lets you leave one out. Of `script_hash` and `script`, send one. With neither input list, Tamago answers `page_not_profiled` for a page it does not know. Without any other field, such as `ip`, it answers `bad_request`.

### `POST /v1/sensor`, answer

| Field | What it is |
|---|---|
| `payload` | What the caller sends to the site |
| `context` | The visit context. Keep it unread and send it with the next request of this visit |
| `script_hash` | Only when the request held `script`: its hash as Tamago worked it out |

## A visit

1. Take the page-parsing rules the program holds now, and keep this set to the end of the visit.
2. The caller fetches the page from the site and keeps its cookies.
3. Read the script's address and both input lists from the page, as the rules say. When the script is not found, stop: name what is missing, and ask Tamago for nothing.
4. The caller fetches the script from the site, and keeps its cookies.
5. Read the two cookie values. When one is missing, stop in the same way.
6. Get a payload with the first request.
7. The caller sends the payload to the site as the rule `payload_post` says, and keeps the cookies of the site's answer.
8. When the rule `visit_done` finds its sign in the cookies, the visit needs no more payloads.
9. Otherwise get a payload with a later request, and go on from step 7.

Each round costs a request, so give the visit a largest number of payloads that the customer can set.

**Try it** on a visit that ends, and with both input lists of the worked example below.

## The rules of sensor

Every value in this example is made up. The real ones come only from Tamago.

```json
{
  "script_url": {
    "find": "script_src",
    "type": "application/made-up",
    "src_matches": "^/made-up/[a-z]+\\.js$",
    "take": "last",
    "resolve_against": "page_url"
  },
  "abck": {"find": "cookie", "name": "made_up_abck"},
  "bm_sz": {"find": "cookie", "name": "made_up_bm_sz"},
  "page_inputs": {
    "find": "page_inputs",
    "omit_types": ["reset", "image"],
    "type_values": {"color": 11, "date": 12},
    "missing_type": -13,
    "other_types": "omit",
    "autocomplete_values": {"nickname": 14, "birthday": 15},
    "other_autocomplete": 16,
    "missing_autocomplete": -17,
    "typed": 18,
    "required_present": 19,
    "required_absent": 20,
    "character_code_units": "utf-16",
    "missing_id": -21,
    "missing_name": -22,
    "default_present": 23,
    "default_absent": 24,
    "number_separator": ",",
    "entry_terminator": ";",
    "later_additions": [{"page_url": "https://www.example.com/made-up-page", "prepend": "31,-32,33,34,35,36,37;"}]
  },
  "payload_post": {
    "find": "post",
    "url": {"rule": "script_url"},
    "method": "POST",
    "content_type": "text/made-up",
    "body": {"json_member": "made_up_member"}
  },
  "visit_done": {"find": "cookie_contains", "name": "made_up_abck", "text": "made-up-done"}
}
```

[`script_src`](page-parsing-rules.md#script_src) is in page-parsing-rules.md. The other four kinds are sensor's own.

### `cookie`

The value of the cookie `name`.

### `page_inputs`

Both input lists. Go through each `input` element of the page in order, inside a form or not. Leave out an `input` inside `<template>` or `<noscript>`, as a browser with scripting on does. Each gives one entry of seven whole numbers, or none. Compare each attribute's value exactly, as the parser gives it:

| Number | Where it comes from |
|---|---|
| 1 | The `type` attribute. One in `omit_types` gives no entry. One in `type_values` gives that value. No attribute gives `missing_type`. Any other gives no entry, as `other_types` is `omit` |
| 2 | The `autocomplete` attribute: its value in `autocomplete_values`, else `other_autocomplete`. No attribute gives `missing_autocomplete` |
| 3 | Always `typed` |
| 4 | `required_present` when there is a `required` attribute, else `required_absent` |
| 5 | The sum of the UTF-16 code units of the `id` attribute. No attribute gives `missing_id` |
| 6 | The same for the `name` attribute, with `missing_name` |
| 7 | `default_present` when there is a `value` attribute that is not empty, else `default_absent` |

Join the seven with `number_separator`, and end each entry with `entry_terminator`. A page with no entries gives an empty list, which is still sent.

- `page_inputs` is that list.
- `page_inputs_later` is the same list. When an entry of `later_additions` has exactly the visit's `page_url`, its `prepend` goes in front.

A letter past U+FFFF counts as its two code units, so a language that counts code points or bytes must convert the text to UTF-16 first. Test it with letters outside English: `é` gives `233`, and `ł😀` gives `112511`.

**Worked example.** With the rules above, for the page `https://www.example.com/made-up-page`:

```html
<form><input type="date" id="b" name="c" autocomplete="nickname" required value="1"><input type="reset" id="d" name="e"><input type="text" id="f" name="g"><input autocomplete="off" value=""></form><form><input type="color" id="a" name="bc"></form><script type="application/made-up" src="/made-up/script.js"></script>
```

`page_inputs` is `12,14,18,19,98,99,23;-13,16,18,20,-21,-22,24;11,-17,18,20,97,197,24;`, and `page_inputs_later` is `31,-32,33,34,35,36,37;12,14,18,19,98,99,23;-13,16,18,20,-21,-22,24;11,-17,18,20,97,197,24;`.

### `post`

How the caller sends a payload to the site.

- `url` is `{"rule":"script_url"}`: the address that rule found.
- `method` and `content_type` are used exactly as written.
- `body` is `{"json_member":"…"}`: the body is a JSON object with that one member, which holds the payload.

### `cookie_contains`

The visit needs no more payloads once the cookie `name` contains `text`. Look after each payload the caller sent, in the cookies as they are then.

## When a visit fails

- **The request is refused:** look for fields of the first request sent with `context`, an old `context` sent again, or `user_agent` or `page_url` changed within a visit.
- **A payload came, and the visit does not end:** compare what goes to the site with the rules:
  - the address, method, `content_type` and body as `payload_post` says
  - the same user agent to the site as in `user_agent`, and `ip` the address the site sees
  - the cookies of the site's last answer in the next request, and the newest `context`
  - the input lists the same as those worked out by hand: Tamago gives a payload for wrong lists too. When only pages with letters outside English go wrong, look at how the letters are summed
