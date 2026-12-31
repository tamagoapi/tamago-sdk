package tamagoapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"golang.org/x/net/html"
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

type Done struct{}

func (FetchScript) isStep() {}
func (SendPayload) isStep() {}
func (Done) isStep()        {}

func (SendPayload) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "SendPayload")
}

type Visit struct {
	client          func() *client
	rules           *sensorRules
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
	if held.sensor == nil || request.Protection != "sensor" {
		return nil, nil, &UpdateTheSDK{}
	}
	page, err := html.Parse(strings.NewReader(request.Page))
	if err != nil {
		return nil, nil, &NotFoundOnPage{Missing: "script_url"}
	}
	scriptURL, found := held.sensor.scriptURL(page, request.PageURL)
	if !found {
		return nil, nil, &NotFoundOnPage{Missing: "script_url"}
	}
	visit := &Visit{
		client:    t.client,
		rules:     held.sensor,
		pageURL:   request.PageURL,
		userAgent: request.UserAgent,
		ip:        request.IP,
		scriptURL: scriptURL,
	}
	visit.pageInputs, visit.pageInputsLater = held.sensor.PageInputs.lists(page, request.PageURL)
	return visit, FetchScript{URL: scriptURL}, nil
}

func (v *Visit) ScriptFetched(ctx context.Context, script string, cookies map[string]string) (Step, error) {
	return v.sendPayload(ctx, cookies, sentSensorRequest{
		SensorRequest:   SensorRequest{ScriptURL: v.scriptURL, Script: script},
		PageInputs:      &v.pageInputs,
		PageInputsLater: &v.pageInputsLater,
	})
}

func (v *Visit) PayloadSent(ctx context.Context, cookies map[string]string) (Step, error) {
	if v.IsDone(cookies) {
		return Done{}, nil
	}
	return v.sendPayload(ctx, cookies, sentSensorRequest{SensorRequest: SensorRequest{Context: v.context}})
}

func (v *Visit) IsDone(cookies map[string]string) bool {
	return strings.Contains(cookies[v.rules.VisitDone.Name], v.rules.VisitDone.Text)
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
