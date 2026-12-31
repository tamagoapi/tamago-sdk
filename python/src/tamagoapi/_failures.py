class Failure(Exception):
    """Every failure a call can hand you."""

    def __init__(self, message: str) -> None:
        super().__init__(message)
        self.message = message

    def __str__(self) -> str:
        return self.message


class NoAnswer(Failure):
    """No answer of Tamago's arrived. A payload may have been counted, so the SDK stops."""


class NotFoundOnPage(Failure):
    """A page-parsing rule finds nothing. `missing` names what is missing."""

    def __init__(self, missing: str) -> None:
        super().__init__(
            f"The page-parsing rule {missing} finds nothing on the page, in the cookies "
            "or in the site's answer."
        )
        self.args = (missing,)
        self.missing = missing


class UpdateTheSdk(Failure):
    """This version cannot read the page-parsing rules of the protection you asked for."""

    def __init__(self) -> None:
        super().__init__(
            "This version cannot read the page-parsing rules of this protection. Update the SDK."
        )
        self.args = ()


class _Refusal(Failure):
    def __init__(self, message: str, status: int, code: str) -> None:
        super().__init__(message)
        self.args = (message, status, code)
        self.status = status
        self.code = code


class ApiKeyRefused(_Refusal):
    """The API key is missing, unknown, paused or deleted, or its customer is paused or banned."""


class OutOfRequests(_Refusal):
    """No remaining requests, or a usage limit is reached."""


class SiteNotOnAllowList(_Refusal):
    """The site is not on your allow list."""


class NotFound(_Refusal):
    """Tamago has no such address."""


class BadRequest(_Refusal):
    """The request is not as Tamago takes it. The message says what to change."""


class ScriptNotHandled(_Refusal):
    """Tamago does not handle this script."""


class SendTheWholeScript(_Refusal):
    """Tamago does not know this script hash."""


class PageNotProfiled(_Refusal):
    """You sent no `page_inputs`, and Tamago does not know this page."""


class Other(_Refusal):
    """A `code` this version does not know."""


class Busy(_Refusal):
    """Try again later. `retry_after` has the seconds to wait, when Tamago names them."""

    def __init__(
        self, message: str, status: int, code: str, retry_after: int | None = None
    ) -> None:
        super().__init__(message, status, code)
        self.args = (message, status, code, retry_after)
        self.retry_after = retry_after


_KINDS = {
    "api_key_refused": ApiKeyRefused,
    "out_of_requests": OutOfRequests,
    "site_not_on_allow_list": SiteNotOnAllowList,
    "not_found": NotFound,
    "bad_request": BadRequest,
    "script_not_handled": ScriptNotHandled,
    "send_the_whole_script": SendTheWholeScript,
    "page_not_profiled": PageNotProfiled,
}


def refusal(code: str, message: str, status: int, retry_after: str | None) -> Failure:
    if code == "busy":
        named = retry_after is not None and retry_after.isdecimal() and int(retry_after) > 0
        return Busy(message, status, code, int(retry_after) if named else None)
    return _KINDS.get(code, Other)(message, status, code)
