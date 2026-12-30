package main

import (
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/net/html"
)

var kindsThisVersionKnows = []string{"script_src", "cookie", "cookie_contains", "page_inputs", "post",
	"cookies_with_name_prefix", "set_cookie", "get", "no_sign",
	"first_of", "script_text_between", "script_src_without_type", "post_payload_as_json",
	"cookie_from_json_answer", "json_answer_has"}

type rule map[string]any

func (r rule) text(name string) string {
	text, _ := r[name].(string)
	return text
}

func (r rule) in(name string) rule {
	inner, _ := r[name].(map[string]any)
	return inner
}

func (r rule) number(name string) string {
	number, _ := r[name].(float64)
	return strconv.Itoa(int(number))
}

type Visit struct {
	tamago *Tamago
	rules  rule
	with   map[string]any
	inputs map[string]any
	script string
	next   string
}

func updateTheSDK() Failure {
	return Failure{"failure": "update_the_sdk"}
}

func notFoundOnPage(missing string) Failure {
	return Failure{"failure": "not_found_on_page", "missing": missing}
}

func (t *Tamago) startVisit(with map[string]any) (*Visit, any, Failure) {
	held, failure := t.heldRules()
	if failure != nil {
		return nil, nil, failure
	}
	rules := rule(held.(map[string]any))
	if rules["form"] != 1.0 {
		return nil, nil, updateTheSDK()
	}
	read := any(map[string]any(rules.in("protections").in(with["protection"].(string))))
	if t.wrong == "stops at a kind of another protection" {
		read = held
	}
	if !knowsEveryKind(read) {
		return nil, nil, updateTheSDK()
	}
	v := &Visit{tamago: t, rules: rules.in("protections").in(with["protection"].(string)), with: with}
	page := elements(with["page"].(string))
	address, found := v.scriptAddress(page)
	if !found {
		return nil, nil, notFoundOnPage("script_url")
	}
	v.script = address
	v.inputs = v.inputLists(page)
	if t.wrong == "fetches the script itself" {
		if response, err := http.Get(address); err == nil {
			_ = response.Body.Close()
		}
	}
	return v, map[string]any{"step": "fetch_script", "url": address}, nil
}

func knowsEveryKind(rules any) bool {
	switch rules := rules.(type) {
	case map[string]any:
		kind, has := rules["find"].(string)
		if has && !slices.Contains(kindsThisVersionKnows, kind) {
			return false
		}
		for _, inner := range rules {
			if !knowsEveryKind(inner) {
				return false
			}
		}
	case []any:
		return !slices.ContainsFunc(rules, func(inner any) bool { return !knowsEveryKind(inner) })
	}
	return true
}

type element struct {
	name       string
	attributes map[string]string
	text       string
}

func elements(page string) []element {
	var found []element
	tokens := html.NewTokenizer(strings.NewReader(page))
	leftOut := 0
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return found
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			if token.Data == "template" || token.Data == "noscript" {
				leftOut++
			}
			if leftOut > 0 && token.Data == "input" {
				continue
			}
			attributes := map[string]string{}
			for _, attribute := range token.Attr {
				attributes[attribute.Key] = attribute.Val
			}
			found = append(found, element{name: token.Data, attributes: attributes})
		case html.TextToken:
			if len(found) > 0 {
				found[len(found)-1].text += tokens.Token().Data
			}
		case html.EndTagToken:
			token := tokens.Token()
			if (token.Data == "template" || token.Data == "noscript") && leftOut > 0 {
				leftOut--
			}
		}
	}
}

func (v *Visit) scriptAddress(page []element) (string, bool) {
	return v.addressFromRule(page, v.rules.in("script_url"))
}

func (v *Visit) addressFromRule(page []element, r rule) (string, bool) {
	switch r.text("find") {
	case "first_of":
		alternatives, _ := r["alternatives"].([]any)
		for _, alternative := range alternatives {
			if address, found := v.addressFromRule(page, rule(alternative.(map[string]any))); found {
				return address, true
			}
		}
		return "", false
	case "script_text_between":
		return v.addressBetween(page, r)
	case "script_src_without_type":
		return v.addressWithoutType(page, r)
	}
	pattern := regexp.MustCompile(r.text("src_matches"))
	last, found := "", false
	for _, e := range page {
		source, has := e.attributes["src"]
		compared := source
		if v.tamago.wrong == "lets a line break through" {
			compared = strings.TrimSuffix(source, "\n")
		}
		if e.name == "script" && has && e.attributes["type"] == r.text("type") && pattern.MatchString(compared) {
			last, found = source, true
		}
	}
	return v.resolved(last, found)
}

func (v *Visit) addressBetween(page []element, r rule) (string, bool) {
	pattern := regexp.MustCompile(r.text("value_matches"))
	last, found := "", false
	for _, e := range page {
		if e.name != "script" {
			continue
		}
		if _, has := e.attributes["src"]; has {
			continue
		}
		rest := e.text
		for {
			_, after, cut := strings.Cut(rest, r.text("before"))
			if !cut {
				break
			}
			value, restAfter, closed := strings.Cut(after, r.text("after"))
			if !closed {
				break
			}
			if pattern.MatchString(value) {
				last, found = value, true
			}
			rest = restAfter
		}
	}
	return v.resolved(last, found)
}

func (v *Visit) addressWithoutType(page []element, r rule) (string, bool) {
	pattern := regexp.MustCompile(r.text("src_matches"))
	length, _ := r["src_length"].(float64)
	last, found := "", false
	for _, e := range page {
		source, has := e.attributes["src"]
		_, typed := e.attributes["type"]
		if e.name == "script" && has && !typed && len([]rune(source)) == int(length) && pattern.MatchString(source) {
			last, found = source, true
		}
	}
	return v.resolved(last, found)
}

func (v *Visit) resolved(last string, found bool) (string, bool) {
	base, err := url.Parse(v.with["page_url"].(string))
	if !found || err != nil {
		return "", false
	}
	address, err := base.Parse(strings.TrimSpace(last))
	if err != nil {
		return "", false
	}
	return address.String(), true
}

func (v *Visit) inputLists(page []element) map[string]any {
	r := v.rules.in("page_inputs")
	omitted, _ := r["omit_types"].([]any)
	var list strings.Builder
	for _, e := range page {
		kind, hasKind := e.attributes["type"]
		if e.name != "input" || slices.Contains(omitted, any(kind)) {
			continue
		}
		numbers := make([]string, 7)
		_, known := r.in("type_values")[kind]
		switch {
		case !hasKind:
			numbers[0] = r.number("missing_type")
		case known:
			numbers[0] = r.in("type_values").number(kind)
		default:
			continue
		}
		fill, hasFill := e.attributes["autocomplete"]
		_, known = r.in("autocomplete_values")[fill]
		switch {
		case !hasFill:
			numbers[1] = r.number("missing_autocomplete")
		case known:
			numbers[1] = r.in("autocomplete_values").number(fill)
		default:
			numbers[1] = r.number("other_autocomplete")
		}
		numbers[2] = r.number("typed")
		_, required := e.attributes["required"]
		numbers[3] = r.number(either(required, "required_present", "required_absent"))
		numbers[4] = v.sumOf(e, "id", r.number("missing_id"))
		numbers[5] = v.sumOf(e, "name", r.number("missing_name"))
		numbers[6] = r.number(either(e.attributes["value"] != "", "default_present", "default_absent"))
		list.WriteString(strings.Join(numbers, r.text("number_separator")) + r.text("entry_terminator"))
	}
	later := list.String()
	additions, _ := r["later_additions"].([]any)
	for _, addition := range additions {
		if addition := rule(addition.(map[string]any)); addition.text("page_url") == v.with["page_url"] {
			later = addition.text("prepend") + later
		}
	}
	return map[string]any{"page_inputs": list.String(), "page_inputs_later": later}
}

func either(holds bool, yes, no string) string {
	if holds {
		return yes
	}
	return no
}

func (v *Visit) sumOf(e element, name, missing string) string {
	text, has := e.attributes[name]
	if !has {
		return missing
	}
	sum := 0
	if v.tamago.wrong == "counts letters, not UTF-16 code units" {
		for _, letter := range text {
			sum += int(letter)
		}
		return strconv.Itoa(sum)
	}
	for _, unit := range utf16.Encode([]rune(text)) {
		sum += int(unit)
	}
	return strconv.Itoa(sum)
}

func (v *Visit) scriptFetched(script string, cookies any) (any, Failure) {
	if v.with["protection"] == "utmvc" {
		return v.setCookie(script, cookies.([]any))
	}
	if v.with["protection"] == "reese84" {
		return v.reese84Payload(script)
	}
	return v.payload(cookies.(map[string]any), map[string]any{"script_url": v.script, "script": script}, true)
}

func (v *Visit) payloadSent(with map[string]any) (any, Failure) {
	if v.with["protection"] == "reese84" {
		return v.cookieFromTheAnswer(with["answer"].(string))
	}
	cookies := with["cookies"].(map[string]any)
	done := v.rules.in("visit_done")
	value, _ := cookies[done.text("name")].(string)
	if strings.Contains(value, done.text("text")) {
		return map[string]any{"step": "done"}, nil
	}
	return v.payload(cookies, map[string]any{"context": v.next}, v.tamago.wrong == "sends the input lists each time")
}

func (v *Visit) reese84Payload(script string) (any, Failure) {
	answer, failure := v.tamago.reese84Answer(map[string]any{
		"page_url":   v.with["page_url"],
		"user_agent": v.with["user_agent"],
		"script_url": v.script,
		"script":     script,
	})
	if failure != nil {
		return nil, failure
	}
	return v.payloadPost(answer["payload"].(string)), nil
}

func (v *Visit) payloadPost(payload string) map[string]any {
	post := v.rules.in("payload_post")
	address, _ := url.Parse(v.script)
	address.RawQuery = ""
	parts, _ := post.in("url")["replace_query"].([]any)
	var query []string
	page, _ := url.Parse(v.with["page_url"].(string))
	for _, part := range parts {
		part := rule(part.(map[string]any))
		query = append(query, part.text("name")+"="+page.Host)
	}
	address.RawQuery = strings.Join(query, "&")
	step := map[string]any{"step": "send_payload", "url": address.String(), "method": post.text("method"), "body": payload}
	if post.text("content_type") != "" {
		step["content_type"] = post.text("content_type")
	} else {
		step["content_type"] = ""
	}
	return step
}

func (v *Visit) cookieFromTheAnswer(answer string) (any, Failure) {
	var body map[string]any
	_ = json.Unmarshal([]byte(answer), &body)
	cookie := v.rules.in("token_cookie")
	value, _ := body[cookie.in("value").text("json_member")].(string)
	if value == "" {
		return nil, notFoundOnPage("token_cookie")
	}
	domain, _ := body[cookie.in("domain").text("json_member")].(string)
	seconds, _ := body[cookie.in("renew_after_seconds").text("json_member")].(float64)
	step := map[string]any{
		"step": "set_cookie", "name": cookie.text("name"), "value": value,
		"domain": domain, "renew_in_seconds": seconds,
	}
	if v.tamago.wrong == "asks for a second payload by itself" {
		_, _ = v.tamago.reese84(map[string]any{
			"page_url": v.with["page_url"], "user_agent": v.with["user_agent"],
			"script_url": v.script, "script_hash": hashOf("var madeUpReese84Script = 1;"),
		})
	}
	return step, nil
}

func (v *Visit) payload(cookies, body map[string]any, withInputs bool) (any, Failure) {
	for _, name := range []string{"page_url", "user_agent", "ip"} {
		body[name] = v.with[name]
	}
	for _, name := range []string{"abck", "bm_sz"} {
		value, there := cookies[v.rules.in(name).text("name")]
		if !there {
			return nil, notFoundOnPage(name)
		}
		body[name] = value
	}
	if withInputs {
		for name, list := range v.inputs {
			body[name] = list
		}
	}
	answer, failure := v.tamago.sensorAnswer(body)
	if failure != nil {
		return nil, failure
	}
	v.next, _ = answer["context"].(string)
	post := v.rules.in("payload_post")
	sent, _ := json.Marshal(map[string]any{post.in("body").text("json_member"): answer["payload"]})
	return map[string]any{"step": "send_payload", "url": v.script, "method": post.text("method"), "content_type": post.text("content_type"), "body": string(sent)}, nil
}

func (v *Visit) setCookie(script string, cookies []any) (any, Failure) {
	sessionIDs, found := v.sessionIDs(cookies)
	if !found {
		return nil, notFoundOnPage("session_ids")
	}
	answer, failure := v.tamago.utmvc(map[string]any{"user_agent": v.with["user_agent"], "script": script, "session_ids": sessionIDs})
	if failure != nil {
		return nil, failure
	}
	step := map[string]any{"step": "set_cookie", "name": v.rules.in("payload_cookie").text("name"), "value": answer.(map[string]any)["payload"]}
	if v.tamago.wrong != "forgets the request after the cookie" {
		step["then_fetch"] = v.requestAfterTheCookie()
	}
	return step, nil
}

func (v *Visit) sessionIDs(cookies []any) ([]string, bool) {
	r, wrong := v.rules.in("session_ids"), v.tamago.wrong
	values := []string{}
	for _, held := range cookies {
		held := rule(held.(map[string]any))
		if strings.HasPrefix(held.text("name"), r.text("name_prefix")) || wrong == "sends every cookie" {
			values = append(values, held.text("value"))
		}
	}
	atLeast, _ := r["at_least"].(float64)
	atMost, _ := r["at_most"].(float64)
	if (len(values) < int(atLeast) || len(values) > int(atMost)) && wrong != "does not count the cookies" {
		return nil, false
	}
	switch wrong {
	case "leaves out a cookie":
		values = values[:len(values)-1]
	case "sorts the cookies":
		names := map[string]string{}
		for _, held := range cookies {
			held := rule(held.(map[string]any))
			names[held.text("value")] = held.text("name")
		}
		slices.SortFunc(values, func(one, other string) int { return strings.Compare(names[one], names[other]) })
	}
	return values, true
}

func (v *Visit) requestAfterTheCookie() map[string]any {
	r := v.rules.in("payload_request")
	address, _ := url.Parse(v.with["page_url"].(string))
	parts, _ := r.in("url")["query"].([]any)
	var query []string
	for _, part := range parts {
		part := rule(part.(map[string]any))
		value := part.text("value")
		if part.text("make") == "javascript_math_random" {
			value = v.number()
		}
		query = append(query, part.text("name")+"="+value)
	}
	address = address.ResolveReference(&url.URL{Path: r.in("url").text("path"), RawQuery: strings.Join(query, "&")})
	return map[string]any{"method": r.text("method"), "url": address.String()}
}

func (v *Visit) number() string {
	switch v.tamago.wrong {
	case "leaves the number to the caller":
		return "{javascript_math_random}"
	case "writes the number with an exponent":
		return "5e-1"
	case "uses one number for every visit":
		return "0.5"
	}
	return strconv.FormatFloat(rand.Float64(), 'f', -1, 64)
}
