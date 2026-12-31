from collections.abc import Iterator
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
        self._script_texts = []
        self._open_script = None
        self._open_templates = 0
        self.feed(page)
        self.close()

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag == "template":
            self._open_templates += 1
        if tag in self._found and (tag != "input" or self._open_templates == 0):
            first_counts = {name: value or "" for name, value in reversed(attrs)}
            self._found[tag].append(first_counts)
            if tag == "script" and "src" not in first_counts:
                self._open_script = []
                self._script_texts.append(self._open_script)

    def handle_data(self, data: str) -> None:
        if self._open_script is not None:
            self._open_script.append(data)

    def handle_endtag(self, tag: str) -> None:
        if tag == "template" and self._open_templates:
            self._open_templates -= 1
        if tag == "script":
            self._open_script = None

    def script_url(self, rule: dict) -> str | None:
        if rule["find"] == "first_of":
            found = map(self.script_url, rule["alternatives"])
            return next((address for address in found if address is not None), None)
        places = self._places_that_fit(rule)
        return self.address_of(places[-1].strip(" \t\n\f\r")) if places else None

    def _places_that_fit(self, rule: dict) -> list[str]:
        if rule["find"] == "script_text_between":
            fits = pattern(rule["value_matches"])
            texts = map("".join, self._script_texts)
            between = (_between(text, rule["before"], rule["after"]) for text in texts)
            return [value for values in between for value in values if fits.search(value)]
        fits = pattern(rule["src_matches"])
        with_an_address = [script for script in self._found["script"] if "src" in script]
        if rule["find"] == "script_src_without_type":
            places = [script["src"] for script in with_an_address if "type" not in script]
            return [src for src in places if len(src) == rule["src_length"] and fits.search(src)]
        places = [script["src"] for script in with_an_address if script.get("type") == rule["type"]]
        return [src for src in places if fits.search(src)]

    def script_url_with_the_query(self, script_url: str, query: list[dict]) -> str | None:
        """Puts the page's host under each name of `query`, in place of the query it has."""
        host = httpx.URL(self._url).netloc.decode()
        if not host:
            return None
        asked = "&".join(f"{part['name']}={host}" for part in query)
        return str(httpx.URL(script_url).copy_with(query=asked.encode() or None))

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


def _between(text: str, before: str, after: str) -> Iterator[str]:
    end = 0
    while (found := text.find(before, end)) != -1:
        start = found + len(before)
        end = text.find(after, start)
        if end == -1:
            return
        yield text[start:end]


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
