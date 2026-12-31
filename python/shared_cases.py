import dataclasses
import json
import re
import sys

import tamagoapi
from tamagoapi import _rules


def words(named):
    return re.sub(r"(?<=[a-z])(?=[A-Z])", "_", type(named).__name__).lower()


def handed_back(failure):
    result = {"failure": words(failure)}
    if isinstance(failure, tamagoapi.NotFoundOnPage):
        result["missing"] = failure.missing
    if hasattr(failure, "status"):
        result |= {"status": failure.status, "message": failure.message}
    if isinstance(failure, tamagoapi.Other):
        result["code"] = failure.code
    if isinstance(failure, tamagoapi.Busy) and failure.retry_after is not None:
        result["retry_after"] = failure.retry_after
    return result


def given(result):
    if dataclasses.is_dataclass(result):
        step = words(result).removeprefix("reese84")
        named = {"step": step} if isinstance(result, tamagoapi.Step) else {}
        return named | dataclasses.asdict(result)
    return result or {}


def as_the_sdk_takes_it(cookies):
    if isinstance(cookies, list):
        return {cookie["name"]: cookie["value"] for cookie in cookies}
    return cookies


def make_tamago(rules_every=None, **settings):
    if rules_every is not None:
        _rules.BETWEEN_TWO_ASKS = rules_every
    return tamagoapi.Tamago(**settings)


def say(result):
    print(json.dumps(result), flush=True)


def main():
    tamago = visit = None
    say({"ready": True})
    for line in sys.stdin:
        call = json.loads(line)
        try:
            match call["calls"]:
                case "Tamago":
                    tamago = make_tamago(**call["with"])
                    say({})
                    continue
                case "start_visit":
                    visit, result = tamago.start_visit(**call["with"])
                case "script_fetched" | "payload_sent" as name:
                    if "cookies" in call["with"]:
                        call["with"]["cookies"] = as_the_sdk_takes_it(call["with"]["cookies"])
                    result = getattr(visit, name)(**call["with"])
                case name:
                    result = getattr(tamago, name)(**call["with"])
        except tamagoapi.Failure as failure:
            say(handed_back(failure))
        else:
            say(given(result))


if __name__ == "__main__":
    main()
