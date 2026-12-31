from html.parser import HTMLParser

import httpx

from ._rules import pattern


class Page(HTMLParser):
    """Holds the scripts and the inputs of a page, in the order they stand there."""

    CDATA_CONTENT_ELEMENTS = (
        "script",
        "style",
        "textarea",
        "title",
        "iframe",
        "noembed",
        "noframes",
        "noscript",
        "xmp",
    )

    def __init__(self, url: str, page: str) -> None:
        super().__init__()
        self._url = url
        self._found = {"script": [], "input": []}
        self._open_templates = 0
        self.feed(page)
        self.close()

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag == "template":
            self._open_templates += 1
        if tag in self._found and (tag != "input" or self._open_templates == 0):
            first_counts = {name: value or "" for name, value in reversed(attrs)}
            self._found[tag].append(first_counts)

    def handle_endtag(self, tag: str) -> None:
        if tag == "template" and self._open_templates:
            self._open_templates -= 1

    def script_url(self, rule: dict) -> str | None:
        fits = pattern(rule["src_matches"])
        addresses = [
            script["src"]
            for script in self._found["script"]
            if script.get("type") == rule["type"] and "src" in script and fits.search(script["src"])
        ]
        return self.address_of(addresses[-1].strip(" \t\n\f\r")) if addresses else None

    def address_of(self, place: str) -> str | None:
        try:
            address = httpx.URL(self._url).join(place)
        except (httpx.InvalidURL, ValueError):
            return None
        return str(address) if address.is_absolute_url else None

    def input_lists(self, rule: dict) -> tuple[str, str]:
        now = "".join(_entry(given, rule) for given in self._found["input"])
        added = "".join(
            addition["prepend"]
            for addition in rule["later_additions"]
            if addition["page_url"] == self._url
        )
        return now, added + now


def _entry(given: dict[str, str], rule: dict) -> str:
    kind = given.get("type")
    if kind in rule["omit_types"] or (kind is not None and kind not in rule["type_values"]):
        return ""
    fill = given.get("autocomplete")
    numbers = (
        rule["missing_type"] if kind is None else rule["type_values"][kind],
        rule["missing_autocomplete"]
        if fill is None
        else rule["autocomplete_values"].get(fill, rule["other_autocomplete"]),
        rule["typed"],
        rule["required_present" if "required" in given else "required_absent"],
        _sum_of(given["id"]) if "id" in given else rule["missing_id"],
        _sum_of(given["name"]) if "name" in given else rule["missing_name"],
        rule["default_present" if given.get("value") else "default_absent"],
    )
    return rule["number_separator"].join(map(str, numbers)) + rule["entry_terminator"]


def _sum_of(text: str) -> int:
    code_units = text.encode("utf-16-le", "surrogatepass")
    return sum(code_units[::2]) + 256 * sum(code_units[1::2])
