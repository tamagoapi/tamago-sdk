package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
	"github.com/tamagoapi/tamago-sdk/go/internal/settings"
)

const longestLine = 1 << 20

type result map[string]any

func main() {
	lines := bufio.NewScanner(os.Stdin)
	lines.Buffer(nil, longestLine)
	results := json.NewEncoder(os.Stdout)
	stopOn(results.Encode(result{"ready": true}))
	var tamago *tamagoapi.Tamago
	var visit *tamagoapi.Visit
	for lines.Scan() {
		var call struct {
			Calls string          `json:"calls"`
			With  json.RawMessage `json:"with"`
		}
		stopOn(json.Unmarshal(lines.Bytes(), &call))
		if call.Calls == "Tamago" {
			tamago = makeTamago(call.With)
			stopOn(results.Encode(result{}))
			continue
		}
		if call.Calls == "start_visit" {
			var step tamagoapi.Step
			var err error
			visit, step, err = startVisit(tamago, call.With)
			stopOn(results.Encode(stepOrFailure(step, err)))
			continue
		}
		stopOn(results.Encode(makeCall(tamago, visit, call.Calls, call.With)))
	}
	stopOn(lines.Err())
}

func stopOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func makeTamago(with json.RawMessage) *tamagoapi.Tamago {
	var made struct {
		APIKey     string  `json:"api_key"`
		Address    string  `json:"address"`
		TimeLimit  float64 `json:"time_limit"`
		RulesEvery float64 `json:"rules_every"`
	}
	stopOn(json.Unmarshal(with, &made))
	options := []tamagoapi.Option{tamagoapi.Address(made.Address)}
	if made.TimeLimit > 0 {
		options = append(options, tamagoapi.TimeLimit(time.Duration(made.TimeLimit*float64(time.Second))))
	}
	if made.RulesEvery > 0 {
		options = append(options, func(s *settings.Settings) {
			s.RulesEvery = time.Duration(made.RulesEvery * float64(time.Second))
		})
	}
	return tamagoapi.NewTamago(made.APIKey, options...)
}

func startVisit(tamago *tamagoapi.Tamago, with json.RawMessage) (*tamagoapi.Visit, tamagoapi.Step, error) {
	var request struct {
		Protection string `json:"protection"`
		PageURL    string `json:"page_url"`
		Page       string `json:"page"`
		UserAgent  string `json:"user_agent"`
		IP         string `json:"ip"`
	}
	stopOn(json.Unmarshal(with, &request))
	return tamago.StartVisit(context.Background(), tamagoapi.VisitRequest(request))
}

func stepOrFailure(step tamagoapi.Step, err error) result {
	if err != nil {
		return failure(err)
	}
	switch step := step.(type) {
	case tamagoapi.FetchScript:
		return result{"step": "fetch_script", "url": step.URL}
	case tamagoapi.SendPayload:
		return result{
			"step": "send_payload", "url": step.URL, "method": step.Method,
			"content_type": step.ContentType, "body": step.Body,
		}
	case tamagoapi.SetCookie:
		told := result{"step": "set_cookie", "name": step.Name, "value": step.Value}
		if step.ThenFetch != nil {
			told["then_fetch"] = result{"url": step.ThenFetch.URL, "method": step.ThenFetch.Method}
		}
		if step.Domain != "" {
			told["domain"] = step.Domain
		}
		if step.RenewInSeconds != 0 {
			told["renew_in_seconds"] = step.RenewInSeconds
		}
		return told
	case tamagoapi.Done:
		return result{"step": "done"}
	}
	stopOn(fmt.Errorf("a step of no known kind: %T", step))
	return nil
}

func makeCall(tamago *tamagoapi.Tamago, visit *tamagoapi.Visit, name string, with json.RawMessage) any {
	ctx := context.Background()
	switch name {
	case "sensor":
		var request tamagoapi.SensorRequest
		stopOn(json.Unmarshal(with, &request))
		answer, err := tamago.Sensor(ctx, request)
		if err != nil {
			return failure(err)
		}
		return result{"payload": answer.Payload, "context": answer.Context}
	case "utmvc":
		var request tamagoapi.UtmvcRequest
		stopOn(json.Unmarshal(with, &request))
		answer, err := tamago.Utmvc(ctx, request)
		if err != nil {
			return failure(err)
		}
		return result{"payload": answer.Payload}
	case "reese84":
		var request tamagoapi.Reese84Request
		stopOn(json.Unmarshal(with, &request))
		answer, err := tamago.Reese84(ctx, request)
		if err != nil {
			return failure(err)
		}
		return result{"payload": answer.Payload}
	case "preload":
		var request tamagoapi.PreloadRequest
		stopOn(json.Unmarshal(with, &request))
		if err := tamago.Preload(ctx, request); err != nil {
			return failure(err)
		}
		return result{}
	case "usage":
		usage, err := tamago.Usage(ctx)
		if err != nil {
			return failure(err)
		}
		return result{"remaining": usage.Remaining, "used": usage.Used}
	case "page_parsing_rules":
		rules, err := tamago.PageParsingRules(ctx)
		if err != nil {
			return failure(err)
		}
		return rules
	case "script_fetched", "payload_sent":
		var fetched struct {
			Script  string          `json:"script"`
			Cookies json.RawMessage `json:"cookies"`
			Answer  *string         `json:"answer"`
		}
		stopOn(json.Unmarshal(with, &fetched))
		if fetched.Answer != nil {
			return stepOrFailure(visit.PayloadSentWithAnswer(*fetched.Answer))
		}
		var inOrder []*http.Cookie
		if name == "script_fetched" && json.Unmarshal(fetched.Cookies, &inOrder) == nil {
			return stepOrFailure(visit.ScriptFetchedInOrder(ctx, fetched.Script, inOrder))
		}
		var byName map[string]string
		if fetched.Cookies != nil {
			stopOn(json.Unmarshal(fetched.Cookies, &byName))
		}
		if name == "script_fetched" {
			return stepOrFailure(visit.ScriptFetched(ctx, fetched.Script, byName))
		}
		return stepOrFailure(visit.PayloadSent(ctx, byName))
	}
	stopOn(fmt.Errorf("the Go SDK has no call %s", name))
	return nil
}

func failure(err error) result {
	if _, is := errors.AsType[*tamagoapi.NoAnswer](err); is {
		return result{"failure": "no_answer"}
	}
	if missing, is := errors.AsType[*tamagoapi.NotFoundOnPage](err); is {
		return result{"failure": "not_found_on_page", "missing": missing.Missing}
	}
	if _, is := errors.AsType[*tamagoapi.UpdateTheSDK](err); is {
		return result{"failure": "update_the_sdk"}
	}
	if failure, is := errors.AsType[*tamagoapi.APIKeyRefused](err); is {
		return answered("api_key_refused", failure.Failure)
	}
	if failure, is := errors.AsType[*tamagoapi.OutOfRequests](err); is {
		return answered("out_of_requests", failure.Failure)
	}
	if failure, is := errors.AsType[*tamagoapi.SiteNotOnAllowList](err); is {
		return answered("site_not_on_allow_list", failure.Failure)
	}
	if failure, is := errors.AsType[*tamagoapi.NotFound](err); is {
		return answered("not_found", failure.Failure)
	}
	if failure, is := errors.AsType[*tamagoapi.BadRequest](err); is {
		return answered("bad_request", failure.Failure)
	}
	if failure, is := errors.AsType[*tamagoapi.ScriptNotHandled](err); is {
		return answered("script_not_handled", failure.Failure)
	}
	if failure, is := errors.AsType[*tamagoapi.SendTheWholeScript](err); is {
		return answered("send_the_whole_script", failure.Failure)
	}
	if failure, is := errors.AsType[*tamagoapi.PageNotProfiled](err); is {
		return answered("page_not_profiled", failure.Failure)
	}
	if busy, is := errors.AsType[*tamagoapi.Busy](err); is {
		said := answered("busy", busy.Failure)
		if busy.RetryAfter > 0 {
			said["retry_after"] = busy.RetryAfter.Seconds()
		}
		return said
	}
	if other, is := errors.AsType[*tamagoapi.Other](err); is {
		said := answered("other", other.Failure)
		said["code"] = other.Code
		return said
	}
	stopOn(fmt.Errorf("a failure of no known kind: %w", err))
	return nil
}

func answered(kind string, failure tamagoapi.Failure) result {
	return result{"failure": kind, "status": failure.Status, "message": failure.Message}
}
