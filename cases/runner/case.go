package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

const (
	noAnswer          = "no_answer"
	rulesPath         = "/v1/page-parsing-rules"
	theConnectionEnds = "the_connection_ends"
)

type Case struct {
	Name   string         `json:"-"`
	Part   string         `json:"-"`
	Shows  string         `json:"shows"`
	Caller []Call         `json:"caller"`
	Site   []SiteExchange `json:"site"`
	Tamago []Exchange     `json:"tamago"`
}

type Call struct {
	WaitsForTheRules int            `json:"waits_for_the_rules"`
	Calls            string         `json:"calls"`
	With             map[string]any `json:"with"`
	Gets             any            `json:"gets"`
}

type SiteExchange struct {
	IsAsked struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"is_asked"`
	Answers struct {
		Status  int                    `json:"status"`
		Headers map[string]headerLines `json:"headers"`
		Body    string                 `json:"body"`
	} `json:"answers"`
}

type headerLines []string

func (h *headerLines) UnmarshalJSON(text []byte) error {
	var one string
	if err := json.Unmarshal(text, &one); err == nil {
		*h = headerLines{one}
		return nil
	}
	return json.Unmarshal(text, (*[]string)(h))
}

type Exchange struct {
	IsAsked struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    map[string]any    `json:"body"`
	} `json:"is_asked"`
	AnswersWith string  `json:"answers_with"`
	MadeUpRules string  `json:"made_up_rules"`
	Answer      *Answer `json:"answer"`
	Then        string  `json:"then"`
}

type Answer struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

func (e Exchange) String() string {
	return e.IsAsked.Method + " " + e.IsAsked.Path
}

func (e Exchange) asksForTheRules() bool {
	return strings.HasPrefix(e.IsAsked.Path, rulesPath)
}

func readCases(folder string) ([]Case, error) {
	var cases []Case
	for _, pattern := range []string{"*/*.json", "*/by-hand/*.json"} {
		files, err := filepath.Glob(filepath.Join(folder, pattern))
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			c, err := readCase(folder, file)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
			cases = append(cases, c)
		}
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("there is no case in %s", folder)
	}
	return cases, nil
}

func readCase(folder, file string) (Case, error) {
	var c Case
	if err := readStrictly(file, &c); err != nil {
		return c, err
	}
	name, err := filepath.Rel(folder, file)
	if err != nil {
		return c, err
	}
	c.Name = strings.TrimSuffix(filepath.ToSlash(name), ".json")
	protection, _, _ := strings.Cut(c.Name, "/")
	c.Part = protection + " calls"
	if slices.ContainsFunc(c.Caller, func(call Call) bool {
		return call.Calls == "start_visit" || call.Calls == "page_parsing_rules"
	}) {
		c.Part = protection + " visits"
	}
	return c, c.agreesWithItself()
}

func readStrictly(file string, into any) error {
	text, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	reader := json.NewDecoder(bytes.NewReader(text))
	reader.DisallowUnknownFields()
	return reader.Decode(into)
}

func (c Case) agreesWithItself() error {
	if len(c.Caller) == 0 {
		return fmt.Errorf("the caller calls nothing")
	}
	for number, exchange := range c.Tamago {
		if (exchange.Answer == nil) != (exchange.AnswersWith == noAnswer) {
			return fmt.Errorf("request %d has no answer, or one too many", number+1)
		}
		if exchange.Then != "" && exchange.Then != theConnectionEnds {
			return fmt.Errorf("request %d: `then` is not known: %s", number+1, exchange.Then)
		}
	}
	return c.siteServesWhatTheCallerHands()
}

func (c Case) siteServesWhatTheCallerHands() error {
	asked := 0
	var held jar
	step := map[string]any{}
	protection := ""
	for number, call := range c.Caller {
		wanted := map[string]any{"method": "GET", "content_type": "", "cookie": "", "body": ""}
		var handed any
		switch call.Calls {
		case "start_visit":
			protection, _ = call.With["protection"].(string)
			wanted["url"], handed = call.With["page_url"], call.With["page"]
		case "script_fetched":
			wanted["url"], handed = step["url"], call.With["script"]
		case "payload_sent":
			wanted = map[string]any{"method": step["method"], "url": step["url"], "content_type": step["content_type"], "cookie": "", "body": step["body"]}
			handed = ""
			if protection == "reese84" {
				handed = call.With["answer"]
			}
		default:
			continue
		}
		if asked == len(c.Site) {
			return fmt.Errorf("call %d: the site has no request for it", number+1)
		}
		site := c.Site[asked]
		asked++
		if got := site.asked(); !reflect.DeepEqual(got, wanted) {
			return fmt.Errorf("call %d: the site is asked %v, and the caller asks %v", number+1, got, wanted)
		}
		if site.Answers.Body != handed {
			return fmt.Errorf("call %d: the caller hands on something the site did not serve", number+1)
		}
		held.takeFrom(site)
		handsCookies := call.Calls != "start_visit" && protection != "reese84"
		if handsCookies && !held.isHandedOnAs(call.With["cookies"]) {
			return fmt.Errorf("call %d: the caller hands on the cookies %v, and the site set %v", number+1, call.With["cookies"], held)
		}
		step, _ = call.Gets.(map[string]any)
		if step["step"] == "set_cookie" {
			held.set(fmt.Sprint(step["name"]), fmt.Sprint(step["value"]))
		}
		if next, there := step["then_fetch"].(map[string]any); there {
			if asked == len(c.Site) {
				return fmt.Errorf("call %d, `then_fetch`: the site has no request for it", number+1)
			}
			site := c.Site[asked]
			asked++
			wanted := map[string]any{"method": next["method"], "url": next["url"], "content_type": "", "cookie": held.String(), "body": ""}
			if got := site.asked(); !reflect.DeepEqual(got, wanted) {
				return fmt.Errorf("call %d, `then_fetch`: the site is asked %v, and the caller asks %v", number+1, got, wanted)
			}
			held.takeFrom(site)
		}
	}
	if asked < len(c.Site) {
		return fmt.Errorf("the site has %d requests, and the caller makes %d", len(c.Site), asked)
	}
	return nil
}

func (s SiteExchange) asked() map[string]any {
	return map[string]any{
		"method": s.IsAsked.Method, "url": s.IsAsked.URL, "body": s.IsAsked.Body,
		"content_type": s.IsAsked.Headers["content-type"], "cookie": s.IsAsked.Headers["cookie"],
	}
}

type cookie struct{ name, value string }

type jar []cookie

func (j *jar) takeFrom(site SiteExchange) {
	for _, line := range site.Answers.Headers["set-cookie"] {
		if name, value, sets := strings.Cut(line, "="); sets {
			j.set(name, value)
		}
	}
}

func (j *jar) set(name, value string) {
	at := slices.IndexFunc(*j, func(c cookie) bool { return c.name == name })
	if at < 0 {
		*j = append(*j, cookie{name, value})
		return
	}
	(*j)[at].value = value
}

func (j jar) isHandedOnAs(cookies any) bool {
	if _, inOrder := cookies.([]any); inOrder {
		list := []any{}
		for _, c := range j {
			list = append(list, map[string]any{"name": c.name, "value": c.value})
		}
		return reflect.DeepEqual(cookies, any(list))
	}
	byName := map[string]any{}
	for _, c := range j {
		byName[c.name] = c.value
	}
	return reflect.DeepEqual(cookies, any(byName))
}

func (j jar) String() string {
	var pairs []string
	for _, c := range j {
		pairs = append(pairs, c.name+"="+c.value)
	}
	return strings.Join(pairs, "; ")
}
