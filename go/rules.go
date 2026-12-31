package tamagoapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptrace"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"time"
)

const (
	rulesPath            = "/v1/page-parsing-rules?form=1"
	formThisVersionKnows = 1
)

var kindsThisVersionKnows = []string{"script_src", "cookie", "cookie_contains", "page_inputs", "post",
	"cookies_with_name_prefix", "set_cookie", "get", "no_sign"}

type number string

func (n *number) UnmarshalJSON(text []byte) error {
	whole, err := strconv.ParseInt(string(text), 10, 64)
	*n = number(strconv.FormatInt(whole, 10))
	return err
}

type servedRules struct {
	asServed json.RawMessage
	form     int64
	sensor   *sensorRules
	utmvc    *utmvcRules
}

type sensorRules struct {
	ScriptURL   scriptURLRule  `json:"script_url"`
	Abck        cookieRule     `json:"abck"`
	BmSz        cookieRule     `json:"bm_sz"`
	PageInputs  pageInputsRule `json:"page_inputs"`
	PayloadPost struct {
		Find string `json:"find"`
		URL  struct {
			Rule string `json:"rule"`
		} `json:"url"`
		Method      string `json:"method"`
		ContentType string `json:"content_type"`
		Body        struct {
			JSONMember string `json:"json_member"`
		} `json:"body"`
	} `json:"payload_post"`
	VisitDone struct {
		Find string `json:"find"`
		Name string `json:"name"`
		Text string `json:"text"`
	} `json:"visit_done"`
}

type utmvcRules struct {
	ScriptURL     scriptURLRule  `json:"script_url"`
	SessionIDs    sessionIDsRule `json:"session_ids"`
	PayloadCookie struct {
		Find  string `json:"find"`
		Name  string `json:"name"`
		Value struct {
			From string `json:"from"`
		} `json:"value"`
		HostOf string `json:"host_of"`
	} `json:"payload_cookie"`
	PayloadRequest payloadRequestRule `json:"payload_request" may:"be missing"`
	VisitDone      struct {
		Find string `json:"find"`
	} `json:"visit_done"`
}

type scriptURLRule struct {
	Find           string         `json:"find"`
	Type           string         `json:"type"`
	SrcMatches     *regexp.Regexp `json:"src_matches"`
	Take           string         `json:"take"`
	ResolveAgainst string         `json:"resolve_against"`
}

type sessionIDsRule struct {
	Find       string `json:"find"`
	NamePrefix string `json:"name_prefix"`
	Order      string `json:"order"`
	AtLeast    *int   `json:"at_least"`
	AtMost     *int   `json:"at_most"`
}

type payloadRequestRule struct {
	Find  string `json:"find"`
	After struct {
		Rule string `json:"rule"`
	} `json:"after"`
	Method string `json:"method"`
	URL    struct {
		ResolveAgainst string      `json:"resolve_against"`
		Path           string      `json:"path"`
		Query          []queryPart `json:"query"`
	} `json:"url"`
}

type queryPart struct {
	Name  string  `json:"name"`
	Value *string `json:"value" may:"be missing"`
	Make  string  `json:"make" may:"be missing"`
}

type cookieRule struct {
	Find string `json:"find"`
	Name string `json:"name"`
}

type pageInputsRule struct {
	Find                string            `json:"find"`
	OmitTypes           []string          `json:"omit_types"`
	TypeValues          map[string]number `json:"type_values"`
	MissingType         number            `json:"missing_type"`
	OtherTypes          string            `json:"other_types"`
	AutocompleteValues  map[string]number `json:"autocomplete_values"`
	OtherAutocomplete   number            `json:"other_autocomplete"`
	MissingAutocomplete number            `json:"missing_autocomplete"`
	Typed               number            `json:"typed"`
	RequiredPresent     number            `json:"required_present"`
	RequiredAbsent      number            `json:"required_absent"`
	CharacterCodeUnits  string            `json:"character_code_units"`
	MissingID           number            `json:"missing_id"`
	MissingName         number            `json:"missing_name"`
	DefaultPresent      number            `json:"default_present"`
	DefaultAbsent       number            `json:"default_absent"`
	NumberSeparator     string            `json:"number_separator"`
	EntryTerminator     string            `json:"entry_terminator"`
	LaterAdditions      []struct {
		PageURL string `json:"page_url"`
		Prepend string `json:"prepend"`
	} `json:"later_additions"`
}

func (r *servedRules) isWhole() bool { return r.form > 0 }

func (r *servedRules) UnmarshalJSON(text []byte) error {
	var served struct {
		Form        int64           `json:"form"`
		Protections json.RawMessage `json:"protections"`
	}
	if err := json.Unmarshal(text, &served); err != nil {
		return err
	}
	r.asServed, r.form = bytes.Clone(text), served.Form
	if r.form == formThisVersionKnows {
		r.sensor = readRules(served.Protections, "sensor", (*sensorRules).haveChoicesThisVersionKnows)
		r.utmvc = readRules(served.Protections, "utmvc", (*utmvcRules).haveChoicesThisVersionKnows)
	}
	return nil
}

func readRules[Rules any](protections []byte, protection string, haveKnownChoices func(*Rules) bool) *Rules {
	var served map[string]json.RawMessage
	var everything any
	var rules Rules
	if json.Unmarshal(protections, &served) != nil ||
		json.Unmarshal(served[protection], &everything) != nil ||
		!knowsEveryKind(everything) ||
		json.Unmarshal(served[protection], &rules) != nil ||
		!hasEveryMember(reflect.ValueOf(rules)) ||
		!haveKnownChoices(&rules) {
		return nil
	}
	return &rules
}

func knowsEveryKind(rules any) bool {
	switch rules := rules.(type) {
	case map[string]any:
		if kind, names := rules["find"].(string); names && !slices.Contains(kindsThisVersionKnows, kind) {
			return false
		}
		for _, inner := range rules {
			if !knowsEveryKind(inner) {
				return false
			}
		}
	case []any:
		for _, inner := range rules {
			if !knowsEveryKind(inner) {
				return false
			}
		}
	}
	return true
}

func hasEveryMember(rules reflect.Value) bool {
	switch rules.Kind() {
	case reflect.Struct:
		for field, member := range rules.Fields() {
			if member.IsZero() && field.Tag.Get("may") == "be missing" {
				continue
			}
			if !hasEveryMember(member) {
				return false
			}
		}
		return true
	case reflect.Slice:
		for _, member := range rules.Seq2() {
			if !hasEveryMember(member) {
				return false
			}
		}
	}
	return !rules.IsZero()
}

func (r *sensorRules) haveChoicesThisVersionKnows() bool {
	return r.ScriptURL.hasChoicesThisVersionKnows() &&
		r.Abck.Find == "cookie" &&
		r.BmSz.Find == "cookie" &&
		r.PageInputs.Find == "page_inputs" &&
		r.PageInputs.OtherTypes == "omit" &&
		r.PageInputs.CharacterCodeUnits == "utf-16" &&
		r.PayloadPost.Find == "post" &&
		r.PayloadPost.URL.Rule == "script_url" &&
		r.VisitDone.Find == "cookie_contains"
}

func (r *utmvcRules) haveChoicesThisVersionKnows() bool {
	return r.ScriptURL.hasChoicesThisVersionKnows() &&
		r.SessionIDs.Find == "cookies_with_name_prefix" &&
		r.SessionIDs.Order == "cookie_jar" &&
		r.PayloadCookie.Find == "set_cookie" &&
		r.PayloadCookie.Value.From == "payload" &&
		r.PayloadCookie.HostOf == "page_url" &&
		(r.PayloadRequest.Find == "" || r.PayloadRequest.hasChoicesThisVersionKnows()) &&
		r.VisitDone.Find == "no_sign"
}

func (r *scriptURLRule) hasChoicesThisVersionKnows() bool {
	return r.Find == "script_src" && r.Take == "last" && r.ResolveAgainst == "page_url"
}

func (r *payloadRequestRule) hasChoicesThisVersionKnows() bool {
	return r.Find == "get" &&
		r.After.Rule == "payload_cookie" &&
		r.URL.ResolveAgainst == "page_url" &&
		!slices.ContainsFunc(r.URL.Query, func(part queryPart) bool {
			return part.Value == nil && part.Make != "javascript_math_random"
		})
}

func (c *client) heldRules(ctx context.Context) (*servedRules, error) {
	if held := c.rules.Load(); held != nil {
		return held, nil
	}
	select {
	case c.asksForRules <- struct{}{}:
	case <-ctx.Done():
		return nil, &NoAnswer{cause: ctx.Err()}
	}
	defer func() { <-c.asksForRules }()
	if held := c.rules.Load(); held != nil {
		return held, nil
	}
	err := c.askForRules(func(answer answer) error {
		return c.ask(ctx, "GET", rulesPath, nil, nil, answer)
	})
	return c.rules.Load(), err
}

func (c *client) keepAskingForRules(untilClosed context.Context) {
	for wait := c.RulesEvery; ; {
		select {
		case <-time.After(wait):
		case <-untilClosed.Done():
			return
		}
		select {
		case c.asksForRules <- struct{}{}:
		case <-untilClosed.Done():
			return
		}
		if wait = c.RulesEvery - time.Since(c.rulesAskedAt); wait <= 0 {
			c.askForRulesOnce(untilClosed)
			wait = c.RulesEvery
		}
		<-c.asksForRules
	}
}

func (c *client) askForRulesOnce(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, c.TimeLimit)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, endsASecondTry(cancel))
	_ = c.askForRules(func(answer answer) error {
		return c.askOnce(ctx, "GET", rulesPath, nil, answer)
	})
}

func endsASecondTry(end context.CancelFunc) *httptrace.ClientTrace {
	tried := false
	return &httptrace.ClientTrace{GetConn: func(string) {
		if tried {
			end()
		}
		tried = true
	}}
}

func (c *client) askForRules(ask func(answer) error) error {
	var served servedRules
	err := ask(&served)
	c.rulesAskedAt = time.Now()
	if err == nil {
		c.rules.Store(&served)
	}
	return err
}
