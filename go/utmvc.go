package tamagoapi

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const smallestThatJavaScriptWritesWithoutAnExponent = 1e-6

type UtmvcRequest struct {
	UserAgent  string   `json:"user_agent,omitempty"`
	Script     string   `json:"script,omitempty"`
	SessionIDs []string `json:"session_ids,omitempty"`
}

func (UtmvcRequest) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "UtmvcRequest")
}

type UtmvcAnswer struct {
	Payload string `json:"payload"`
}

func (a *UtmvcAnswer) isWhole() bool { return a.Payload != "" }

func (t *Tamago) Utmvc(ctx context.Context, request UtmvcRequest) (UtmvcAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, t.client().TimeLimit)
	defer cancel()
	var answer UtmvcAnswer
	err := t.client().ask(ctx, "POST", "/v1/utmvc", request, request, &answer)
	return answer, err
}

func (v *Visit) setCookie(ctx context.Context, script string, cookies []*http.Cookie) (Step, error) {
	sessionIDs, found := v.utmvc.SessionIDs.valuesIn(cookies)
	if !found {
		return nil, &NotFoundOnPage{Missing: "session_ids"}
	}
	var next *ThenFetch
	if v.utmvc.PayloadRequest.Find != "" {
		if next, found = v.utmvc.PayloadRequest.thenFetch(v.pageURL); !found {
			return nil, &NotFoundOnPage{Missing: "payload_request"}
		}
	}
	tamago := Tamago{client: v.client}
	answer, err := tamago.Utmvc(ctx, UtmvcRequest{UserAgent: v.userAgent, Script: script, SessionIDs: sessionIDs})
	if err != nil {
		return nil, err
	}
	return SetCookie{Name: v.utmvc.PayloadCookie.Name, Value: answer.Payload, ThenFetch: next}, nil
}

func (r *sessionIDsRule) valuesIn(cookies []*http.Cookie) ([]string, bool) {
	var values []string
	for _, cookie := range cookies {
		if strings.HasPrefix(cookie.Name, r.NamePrefix) {
			values = append(values, cookie.Value)
		}
	}
	return values, len(values) >= *r.AtLeast && len(values) <= *r.AtMost
}

func (r *payloadRequestRule) thenFetch(pageURL string) (*ThenFetch, bool) {
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, false
	}
	address, err := base.Parse(r.URL.Path)
	if err != nil {
		return nil, false
	}
	var query []string
	for _, part := range r.URL.Query {
		value := javaScriptMathRandom()
		if part.Value != nil {
			value = *part.Value
		}
		query = append(query, part.Name+"="+value)
	}
	address.RawQuery = strings.Join(query, "&")
	return &ThenFetch{URL: address.String(), Method: r.Method}, true
}

func javaScriptMathRandom() string {
	for {
		if drawn := rand.Float64(); drawn >= smallestThatJavaScriptWritesWithoutAnExponent {
			return strconv.FormatFloat(drawn, 'f', -1, 64)
		}
	}
}
