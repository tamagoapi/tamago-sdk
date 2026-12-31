package tamagoapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type VisitRequest struct {
	Protection string
	PageURL    string
	Page       string
	UserAgent  string
	IP         string
}

func (VisitRequest) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "VisitRequest")
}

type Step interface{ isStep() }

type FetchScript struct {
	URL string
}

type SendPayload struct {
	URL         string
	Method      string
	ContentType string
	Body        string
}

type SetCookie struct {
	Name           string
	Value          string
	ThenFetch      *ThenFetch
	Domain         string
	RenewInSeconds int64
}

type ThenFetch struct {
	URL    string
	Method string
}

type Done struct{}

func (FetchScript) isStep() {}
func (SendPayload) isStep() {}
func (SetCookie) isStep()   {}
func (Done) isStep()        {}

func (SendPayload) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "SendPayload")
}

func (SetCookie) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "SetCookie")
}

type Visit struct {
	client          func() *client
	rules           *sensorRules
	utmvc           *utmvcRules
	reese84         *reese84Rules
	reese84Done     bool
	pageURL         string
	userAgent       string
	ip              string
	scriptURL       string
	pageInputs      string
	pageInputsLater string
	context         string
}

func (Visit) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "Visit")
}

func (t *Tamago) PageParsingRules(ctx context.Context) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, t.client().TimeLimit)
	defer cancel()
	held, err := t.client().heldRules(ctx)
	if err != nil {
		return nil, err
	}
	return bytes.Clone(held.asServed), nil
}

func (t *Tamago) StartVisit(ctx context.Context, request VisitRequest) (*Visit, Step, error) {
	ctx, cancel := context.WithTimeout(ctx, t.client().TimeLimit)
	defer cancel()
	held, err := t.client().heldRules(ctx)
	if err != nil {
		return nil, nil, err
	}
	var rule *scriptURLRule
	visit := &Visit{client: t.client, pageURL: request.PageURL, userAgent: request.UserAgent, ip: request.IP}
	switch {
	case request.Protection == "sensor" && held.sensor != nil:
		visit.rules, rule = held.sensor, &held.sensor.ScriptURL
	case request.Protection == "utmvc" && held.utmvc != nil:
		visit.utmvc, rule = held.utmvc, &held.utmvc.ScriptURL
	case request.Protection == "reese84" && held.reese84 != nil:
		visit.reese84, rule = held.reese84, &held.reese84.ScriptURL
	default:
		return nil, nil, &UpdateTheSDK{}
	}
	page, err := parsePage(request.Page)
	if err != nil {
		return nil, nil, &NotFoundOnPage{Missing: "script_url"}
	}
	scriptURL, found := rule.address(page, request.PageURL)
	if !found {
		return nil, nil, &NotFoundOnPage{Missing: "script_url"}
	}
	visit.scriptURL = scriptURL
	if visit.rules != nil {
		visit.pageInputs, visit.pageInputsLater = visit.rules.PageInputs.lists(page, request.PageURL)
	}
	return visit, FetchScript{URL: scriptURL}, nil
}

func (v *Visit) ScriptFetched(ctx context.Context, script string, cookies map[string]string) (Step, error) {
	if v.utmvc != nil {
		return nil, errors.New("tamagoapi: a utmvc visit needs the cookies in the order you hold them: call ScriptFetchedInOrder")
	}
	if v.reese84 != nil {
		return v.sendReese84Payload(ctx, script)
	}
	return v.sendPayload(ctx, cookies, sentSensorRequest{
		SensorRequest:   SensorRequest{ScriptURL: v.scriptURL, Script: script},
		PageInputs:      &v.pageInputs,
		PageInputsLater: &v.pageInputsLater,
	})
}

func (v *Visit) ScriptFetchedInOrder(ctx context.Context, script string, cookies []*http.Cookie) (Step, error) {
	if v.utmvc != nil {
		return v.setCookie(ctx, script, cookies)
	}
	byName := map[string]string{}
	for _, cookie := range cookies {
		byName[cookie.Name] = cookie.Value
	}
	return v.ScriptFetched(ctx, script, byName)
}

func (v *Visit) PayloadSent(ctx context.Context, cookies map[string]string) (Step, error) {
	if v.reese84 != nil {
		return nil, errors.New("tamagoapi: a reese84 visit needs the site's answer to the payload: call PayloadSentWithAnswer")
	}
	if v.IsDone(cookies) {
		return Done{}, nil
	}
	return v.sendPayload(ctx, cookies, sentSensorRequest{SensorRequest: SensorRequest{Context: v.context}})
}

func (v *Visit) IsDone(cookies map[string]string) bool {
	if v.reese84 != nil {
		return v.reese84Done
	}
	return v.utmvc != nil || strings.Contains(cookies[v.rules.VisitDone.Name], v.rules.VisitDone.Text)
}

func (v *Visit) sendPayload(ctx context.Context, cookies map[string]string, request sentSensorRequest) (Step, error) {
	request.PageURL, request.UserAgent, request.IP = v.pageURL, v.userAgent, v.ip
	var there bool
	if request.Abck, there = cookies[v.rules.Abck.Name]; !there {
		return nil, &NotFoundOnPage{Missing: "abck"}
	}
	if request.BmSz, there = cookies[v.rules.BmSz.Name]; !there {
		return nil, &NotFoundOnPage{Missing: "bm_sz"}
	}
	answer, err := v.client().sensor(ctx, request)
	if err != nil {
		return nil, err
	}
	post := v.rules.PayloadPost
	body, err := asJSON(map[string]string{post.Body.JSONMember: answer.Payload})
	if err != nil {
		return nil, err
	}
	v.context = answer.Context
	return SendPayload{URL: v.scriptURL, Method: post.Method, ContentType: post.ContentType, Body: string(body)}, nil
}
