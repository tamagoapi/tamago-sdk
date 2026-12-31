package tamagoapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

type Reese84Request struct {
	PageURL    string `json:"page_url,omitempty"`
	UserAgent  string `json:"user_agent,omitempty"`
	ScriptURL  string `json:"script_url,omitempty"`
	Script     string `json:"script,omitempty"`
	ScriptHash string `json:"script_hash,omitempty"`
}

func (Reese84Request) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "Reese84Request")
}

type Reese84Answer struct {
	Payload string `json:"payload"`
}

func (a *Reese84Answer) isWhole() bool { return a.Payload != "" }

func (t *Tamago) Reese84(ctx context.Context, request Reese84Request) (Reese84Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, t.client().TimeLimitOfReese84)
	defer cancel()
	var answer Reese84Answer
	var whole any
	if request.Script != "" {
		withTheScript := request
		withTheScript.ScriptHash = ""
		whole = withTheScript
		request.Script, request.ScriptHash = "", scriptHash(request.Script)
	}
	err := t.client().askWithTheScriptHashFirst(ctx, "/v1/reese84", request, whole, &answer)
	return answer, err
}

func (v *Visit) sendReese84Payload(ctx context.Context, script string) (Step, error) {
	address, found := v.reese84.PayloadPost.address(v.pageURL, v.scriptURL)
	if !found {
		return nil, &NotFoundOnPage{Missing: "payload_post"}
	}
	tamago := Tamago{client: v.client}
	answer, err := tamago.Reese84(ctx, Reese84Request{PageURL: v.pageURL, UserAgent: v.userAgent, ScriptURL: v.scriptURL, Script: script})
	if err != nil {
		return nil, err
	}
	return SendPayload{URL: address, Method: v.reese84.PayloadPost.Method, Body: answer.Payload}, nil
}

func (v *Visit) PayloadSentWithAnswer(siteAnswer string) (Step, error) {
	if v.reese84 == nil {
		return nil, errors.New("tamagoapi: only a reese84 visit takes the site's answer: call PayloadSent")
	}
	var members map[string]any
	_ = json.Unmarshal([]byte(siteAnswer), &members)
	cookie := v.reese84.TokenCookie
	value, _ := members[cookie.Value.JSONMember].(string)
	if v.reese84Done = value != "" && members[v.reese84.VisitDone.JSONMember] != nil; value == "" {
		return nil, &NotFoundOnPage{Missing: "token_cookie"}
	}
	domain, _ := members[cookie.Domain.JSONMember].(string)
	seconds, _ := members[cookie.RenewAfterSeconds.JSONMember].(float64)
	return SetCookie{Name: cookie.Name, Value: value, Domain: domain, RenewInSeconds: int64(seconds)}, nil
}

func (r *payloadAsJSONRule) address(pageURL, scriptURL string) (string, bool) {
	page, err := url.Parse(pageURL)
	if err != nil {
		return "", false
	}
	address, err := url.Parse(scriptURL)
	if err != nil {
		return "", false
	}
	var query []string
	for _, part := range r.URL.ReplaceQuery {
		query = append(query, part.Name+"="+page.Host)
	}
	address.RawQuery = strings.Join(query, "&")
	return address.String(), true
}
