package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	usualTimeLimit   = 30 * time.Second
	reese84TimeLimit = 60 * time.Second
	usualRulesEvery  = 5 * time.Minute
	waitWhenBusy     = time.Second
)

type Failure map[string]any

type Tamago struct {
	apiKey, address string
	timeLimit       time.Duration
	timeLimitSet    bool
	client          *http.Client
	squeezer        *zstd.Encoder
	wrong           string

	mu    sync.Mutex
	rules any
}

func newTamago(with map[string]any, wrong string) *Tamago {
	t := &Tamago{apiKey: with["api_key"].(string), address: with["address"].(string), timeLimit: usualTimeLimit, wrong: wrong}
	if limit := seconds(with["time_limit"]); limit > 0 {
		t.timeLimit = limit
		t.timeLimitSet = true
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if wrong == "opens a connection for each request" {
		transport.DisableKeepAlives = true
	}
	if wrong == "stays on HTTP/1.1" {
		transport.ForceAttemptHTTP2 = false
		transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
		transport.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}}
	}
	if wrong == "never opens a connection again" {
		dial, opened := transport.DialContext, false
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			if opened {
				return nil, errors.New("one connection was opened already")
			}
			opened = true
			return dial(ctx, network, address)
		}
	}
	t.client = &http.Client{Transport: transport}
	t.squeezer, _ = zstd.NewWriter(nil)
	every := usualRulesEvery
	if seconds(with["rules_every"]) > 0 {
		every = seconds(with["rules_every"])
	}
	if wrong == "asks for the rules too often" {
		every /= 4
	}
	_ = t.askForTheRules()
	if wrong == "asks for the rules twice" {
		_ = t.askForTheRules()
	}
	go func() {
		for range time.Tick(every) {
			_ = t.askForTheRules()
		}
	}()
	return t
}

func (t *Tamago) askForTheRules() Failure {
	rules, failure := t.askOnce(time.Now().Add(t.timeLimit), "GET", either(t.wrong == "asks for no form of the rules", "/v1/page-parsing-rules", "/v1/page-parsing-rules?form=1"), nil)
	if failure != nil && t.wrong == "asks for the rules again when they fail" {
		return t.askForTheRules()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if failure == nil && (t.rules == nil || t.wrong != "keeps its first rules") {
		t.rules = rules
	}
	return failure
}

func (t *Tamago) heldRules() (any, Failure) {
	held := func() any {
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.rules
	}
	if held() == nil {
		if failure := t.askForTheRules(); failure != nil {
			return nil, failure
		}
	}
	return held(), nil
}

func (t *Tamago) pageParsingRules() (any, Failure) {
	return t.heldRules()
}

func (t *Tamago) sensor(with map[string]any) (any, Failure) {
	answer, failure := t.sensorAnswer(with)
	if failure != nil {
		return nil, failure
	}
	return map[string]any{"payload": answer["payload"], "context": answer["context"]}, nil
}

func (t *Tamago) sensorAnswer(with map[string]any) (map[string]any, Failure) {
	deadline := time.Now().Add(t.timeLimit)
	if t.wrong == "opens a connection for each call" {
		t.client.CloseIdleConnections()
	}
	hashed := maps.Clone(with)
	script, hasScript := with["script"].(string)
	if hasScript {
		hashed["script_hash"] = hashOf(script)
		delete(hashed, "script")
	}
	if t.wrong == "sends the whole script first" {
		return t.ask(deadline, "/v1/sensor", with, with)
	}
	answer, failure := t.ask(deadline, "/v1/sensor", hashed, hashed)
	if hasScript && failure["failure"] == "send_the_whole_script" {
		return t.ask(deadline, "/v1/sensor", with, hashed)
	}
	return answer, failure
}

func (t *Tamago) reese84(with map[string]any) (any, Failure) {
	answer, failure := t.reese84Answer(with)
	if failure != nil {
		return nil, failure
	}
	return map[string]any{"payload": answer["payload"]}, nil
}

func (t *Tamago) reese84Answer(with map[string]any) (map[string]any, Failure) {
	deadline := time.Now().Add(t.limitFor(true))
	if t.wrong == "opens a connection for each call" {
		t.client.CloseIdleConnections()
	}
	hashed := maps.Clone(with)
	script, hasScript := with["script"].(string)
	if hasScript {
		hashed["script_hash"] = hashOf(script)
		delete(hashed, "script")
	}
	if t.wrong == "sends the whole script first" {
		return t.ask(deadline, "/v1/reese84", with, with)
	}
	answer, failure := t.ask(deadline, "/v1/reese84", hashed, hashed)
	if hasScript && failure["failure"] == "send_the_whole_script" {
		return t.ask(deadline, "/v1/reese84", with, hashed)
	}
	return answer, failure
}

func (t *Tamago) limitFor(reese84 bool) time.Duration {
	if t.timeLimitSet {
		return t.timeLimit
	}
	if reese84 {
		return reese84TimeLimit
	}
	return t.timeLimit
}

func (t *Tamago) utmvc(with map[string]any) (any, Failure) {
	if t.wrong == "sends the script hash of any protection" {
		with = maps.Clone(with)
		with["script_hash"] = hashOf(with["script"].(string))
		delete(with, "script")
	}
	answer, failure := t.ask(time.Now().Add(t.timeLimit), "/v1/utmvc", with, with)
	if failure != nil {
		return nil, failure
	}
	return map[string]any{"payload": answer["payload"]}, nil
}

func hashOf(script string) string {
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

func (t *Tamago) preload(with map[string]any) (any, Failure) {
	limit := t.limitFor(with["protection"] == "reese84")
	if _, failure := t.ask(time.Now().Add(limit), "/v1/preload", with, with); failure != nil {
		return nil, failure
	}
	return map[string]any{}, nil
}

func (t *Tamago) usage() (any, Failure) {
	answer, failure := t.askOnce(time.Now().Add(t.timeLimit), "GET", "/v1/usage", nil)
	if failure != nil {
		return nil, failure
	}
	return map[string]any{"remaining": answer["remaining"], "used": answer["used"]}, nil
}

func (t *Tamago) ask(deadline time.Time, path string, body, afterARead map[string]any) (map[string]any, Failure) {
	for tries := 1; ; tries++ {
		answer, failure := t.askOnce(deadline, "POST", path, body)
		if failure == nil {
			return answer, nil
		}
		again := failure["failure"] == "busy" ||
			t.wrong == "tries a lost answer again" && failure["failure"] == "no_answer" ||
			t.wrong == "tries every failure again" && tries == 1 && failure["status"] != nil && failure["failure"] != "send_the_whole_script"
		if !again {
			return nil, failure
		}
		wait := waitWhenBusy
		if named, does := failure["retry_after"].(int); does && (named > 0 || t.wrong == "takes 0 seconds as a time") {
			wait = time.Duration(named) * time.Second
			if t.wrong != "sends the whole script again after a wait" {
				body = afterARead
			}
		} else if t.wrong == "forgets the script when busy" {
			body = afterARead
		}
		if t.wrong == "asks a busy Tamago too soon" {
			wait = 300 * time.Millisecond
		}
		if t.wrong == "asks a busy Tamago too late" {
			wait += 3 * time.Second
		}
		if time.Now().Add(wait).After(deadline) {
			if t.wrong == "waits before it hands busy on" {
				time.Sleep(time.Until(deadline))
			}
			return nil, failure
		}
		time.Sleep(wait)
	}
}

func (t *Tamago) askOnce(deadline time.Time, method, path string, body map[string]any) (map[string]any, Failure) {
	lost := Failure{"failure": "no_answer"}
	request, err := http.NewRequest(method, t.address+path, t.written(body))
	if err != nil {
		return nil, lost
	}
	request.Header.Set("x-api-key", t.apiKey)
	if t.wrong == "sends a header of its own" {
		request.Header.Set("x-made-up-computer", "made-up")
	}
	if t.wrong == "tells about the computer" {
		request.Header.Set("user-agent", "tamagoapi/1.0 (made-up computer)")
	}
	if body != nil {
		request.Header.Set("content-type", "application/json")
		if t.wrong != "does not squeeze" {
			request.Header.Set("content-encoding", "zstd")
		}
	}
	switch t.wrong {
	case "gives another API key":
		request.Header.Set("x-api-key", "another made-up API key")
	case "calls its JSON text":
		if body != nil {
			request.Header.Set("content-type", "text/plain")
		}
	case "names a form for no body":
		request.Header.Set("content-type", "application/json")
	case "asks for a page":
		request.Header.Set("accept", "text/html")
	}
	client := *t.client
	client.Timeout = time.Until(deadline)
	response, err := client.Do(request)
	if err != nil {
		return nil, lost
	}
	defer response.Body.Close()
	var answer map[string]any
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return nil, lost
	}
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode == http.StatusOK {
		return answer, nil
	}
	return nil, t.failure(response, answer)
}

func (t *Tamago) written(body map[string]any) io.Reader {
	if body == nil {
		if t.wrong == "sends a body where none belongs" {
			return strings.NewReader("{}")
		}
		return io.MultiReader()
	}
	if t.wrong == "sends a field of its own" {
		body = maps.Clone(body)
		body["made_up_field"] = "made-up"
	}
	text, _ := json.Marshal(body)
	if t.wrong != "does not squeeze" {
		text = t.squeezer.EncodeAll(text, nil)
	}
	return bytes.NewReader(text)
}

func (t *Tamago) failure(response *http.Response, answer map[string]any) Failure {
	said, _ := answer["error"].(map[string]any)
	code, _ := said["code"].(string)
	failure := Failure{"failure": code, "status": response.StatusCode, "message": said["message"]}
	switch code {
	case "busy":
		if named, err := strconv.Atoi(response.Header.Get("retry-after")); err == nil && (named > 0 || t.wrong == "takes 0 seconds as a time" || t.wrong == "hands 0 seconds on") {
			failure["retry_after"] = named
		}
	case "api_key_refused", "bad_request", "site_not_on_allow_list", "out_of_requests",
		"script_not_handled", "send_the_whole_script", "page_not_profiled", "not_found":
		if t.wrong == "calls every failure bad_request" && code != "send_the_whole_script" {
			failure["failure"] = "bad_request"
		}
	default:
		failure["failure"], failure["code"] = "other", code
	}
	return failure
}
