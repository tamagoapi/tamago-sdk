package tamagoapi

import (
	"fmt"
	"net/http"
	"time"
)

type Failure struct {
	Code    string
	Message string
	Status  int
}

func (f Failure) text() string {
	return fmt.Sprintf("tamagoapi: %s (%s, status %d)", f.Message, f.Code, f.Status)
}

type APIKeyRefused struct{ Failure }

type OutOfRequests struct{ Failure }

type SiteNotOnAllowList struct{ Failure }

type NotFound struct{ Failure }

type BadRequest struct{ Failure }

type ScriptNotHandled struct{ Failure }

type SendTheWholeScript struct{ Failure }

type PageNotProfiled struct{ Failure }

type Busy struct {
	Failure
	RetryAfter time.Duration
}

type Other struct{ Failure }

type NoAnswer struct{ cause error }

type NotFoundOnPage struct{ Missing string }

type UpdateTheSDK struct{}

func (f *APIKeyRefused) Error() string      { return f.text() }
func (f *OutOfRequests) Error() string      { return f.text() }
func (f *SiteNotOnAllowList) Error() string { return f.text() }
func (f *NotFound) Error() string           { return f.text() }
func (f *BadRequest) Error() string         { return f.text() }
func (f *ScriptNotHandled) Error() string   { return f.text() }
func (f *SendTheWholeScript) Error() string { return f.text() }
func (f *PageNotProfiled) Error() string    { return f.text() }
func (f *Busy) Error() string               { return f.text() }
func (f *Other) Error() string              { return f.text() }

func (f *NoAnswer) Error() string {
	if f.cause == nil {
		return "tamagoapi: no answer arrived"
	}
	return "tamagoapi: no answer arrived: " + f.cause.Error()
}

func (f *NoAnswer) Unwrap() error { return f.cause }

func (f *NotFoundOnPage) Error() string {
	return "tamagoapi: the page, the cookies or the site's answer hold nothing for the rule " + f.Missing
}

func (f *UpdateTheSDK) Error() string {
	return "tamagoapi: this version cannot read the page-parsing rules of this protection: update the SDK"
}

func notFromTamago(response *http.Response) error {
	return &NoAnswer{cause: fmt.Errorf("what came with status %d is not Tamago's", response.StatusCode)}
}

func newFailure(said Failure, retryAfter time.Duration) error {
	switch said.Code {
	case "api_key_refused":
		return &APIKeyRefused{said}
	case "out_of_requests":
		return &OutOfRequests{said}
	case "site_not_on_allow_list":
		return &SiteNotOnAllowList{said}
	case "not_found":
		return &NotFound{said}
	case "bad_request":
		return &BadRequest{said}
	case "script_not_handled":
		return &ScriptNotHandled{said}
	case "send_the_whole_script":
		return &SendTheWholeScript{said}
	case "page_not_profiled":
		return &PageNotProfiled{said}
	case "busy":
		return &Busy{Failure: said, RetryAfter: retryAfter}
	}
	return &Other{said}
}
