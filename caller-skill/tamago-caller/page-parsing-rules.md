# The page-parsing rules

They say where a page holds what a request needs, where a payload goes, and how a visit ends. Tamago changes them when a vendor changes its pages, and a caller that applies them goes on without a change to its code. They are data: read them, never run them.

## Fetch them

`GET /v1/page-parsing-rules?form=1` with the API key. It costs no request.

- Fetch them when the program starts, and every five minutes after that, in the background. A call for a payload never waits for a fetch once the program holds rules.
- Keep them in memory only. When a fetch fails, go on with those the program holds and ask again five minutes later. A visit that finds none held yet asks once, and hands on the failure.
- Before a visit, check that `form` is `1`, that you know every `find` in the rules of the visit's protection, however deep, and that you know every value those kinds give to the words described below and in the protection's file. The kinds are those below and those in the protection's file. When not, start no visit, and tell the customer that the caller must be updated. Check nothing more: a member you do not know is no reason to stop, because a change of the form gets a new number. Rules of other protections do not matter to the visit, and other calls go on.

## Read them

The answer is `{"form":1,"protections":{"sensor":{…},"reese84":{…}}}`, with one entry for each protection. An entry holds that protection's rules by name. The protection's file shows a made-up entry, explains each kind of rule and works an example.

`find` names the kind of rule. Some words mean the same in every kind:

- `take` is `last`: of all that match, the last on the page counts.
- `resolve_against` is `page_url`: resolve what was found against the page's address.
- `{"rule":"…"}` stands for what that rule of the same protection found or did.
- `{"json_member":"…"}` names a member of a JSON object.
- `src_matches` and `value_matches` are regular expressions. `^` is the start of the whole text and `$` its very end. In many languages `$` also matches before a final line break, and in Ruby both match at each line. Use what your language has for the whole text, such as `\A` and `\z`: a text that ends in a line break does not match.

### `script_src`

The address of a script on the page. sensor and utmvc use this kind.

1. Take each `script` element whose `type` attribute is exactly `type` and whose `src` attribute matches `src_matches`. Read the page with an HTML parser, and compare `src` as the parser gives it, not trimmed.
2. The last of them counts.
3. Resolve that `src` against the page's address.
