package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	waitWhenBusyNamesNone = time.Second
	timerSlack            = 100 * time.Millisecond
	latestAfterAWait      = 2 * time.Second
	longestShown          = 300
)

var (
	zstdStart           = []byte{0x28, 0xb5, 0x2f, 0xfd}
	oneNameAndVersion   = regexp.MustCompile(`^[A-Za-z][A-Za-z_-]*(/[0-9][0-9.]*)?$`)
	rulesOfACaseWithout = Answer{Status: 200, Headers: map[string]string{"content-type": "application/json"}, Body: json.RawMessage(`{"form":1,"protections":{}}`)}
	notInTheCase        = Answer{Status: 500, Headers: map[string]string{"content-type": "application/json"}, Body: json.RawMessage(`{"error":{"code":"not_in_the_case","message":"The case has no such request."}}`)}
)

type connectionKey struct{}

type Tamago struct {
	offersHTTP2 bool
	rulesEvery  time.Duration
	server      *http.Server
	address     string
	apiKey      string
	path        string
	served      chan struct{}

	mu               sync.Mutex
	differences      []string
	calls, rules     []Exchange
	callsAsked       int
	rulesAsked       int
	busyFor          time.Duration
	inACall          bool
	outOfStep        bool
	askedTooSoon     bool
	lastCallAnswered time.Time
	madeAt           time.Time
	open             map[net.Conn]bool
	servedACallLast  map[net.Conn]bool
	lastCallOn       net.Conn
	connections      int
	ended            int
}

func startTamago(c Case, offersHTTP2 bool, certificate tls.Certificate, made map[string]any) (*Tamago, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	t := &Tamago{
		offersHTTP2:     offersHTTP2,
		rulesEvery:      seconds(made["rules_every"]),
		address:         "https://" + listener.Addr().String(),
		served:          make(chan struct{}),
		open:            map[net.Conn]bool{},
		servedACallLast: map[net.Conn]bool{},
	}
	t.apiKey, _ = made["api_key"].(string)
	t.path, _ = made["address"].(string)
	t.address += t.path
	for _, exchange := range c.Tamago {
		if exchange.asksForTheRules() {
			t.rules = append(t.rules, exchange)
		} else {
			t.calls = append(t.calls, exchange)
		}
	}
	t.server = &http.Server{
		Handler:   t,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{certificate}},
		ErrorLog:  log.New(io.Discard, "", 0),
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connectionKey{}, conn)
		},
		ConnState: t.connectionIs,
	}
	if !offersHTTP2 {
		t.server.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){}
	}
	go func() {
		defer close(t.served)
		_ = t.server.ServeTLS(listener, "", "")
	}()
	return t, nil
}

func (t *Tamago) stop() {
	_ = t.server.Close()
	<-t.served
}

func (t *Tamago) connectionIs(conn net.Conn, state http.ConnState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch state {
	case http.StateNew:
		t.connections++
		t.open[conn] = true
	case http.StateClosed, http.StateHijacked:
		delete(t.open, conn)
	}
}

func (t *Tamago) endEveryConnection() {
	t.mu.Lock()
	conns := slices.Collect(maps.Keys(t.open))
	t.ended += len(conns)
	clear(t.servedACallLast)
	t.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (t *Tamago) differs(format string, values ...any) {
	t.differences = append(t.differences, fmt.Sprintf(format, values...))
}

func (t *Tamago) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	arrived := time.Now()
	body, err := io.ReadAll(r.Body)
	t.mu.Lock()
	if err != nil {
		t.differs("%s %s: its body does not arrive whole", r.Method, r.URL.RequestURI())
	}
	if t.offersHTTP2 && r.ProtoMajor != 2 {
		t.differs("asks over %s although Tamago offers HTTP/2", r.Proto)
	}
	conn, _ := r.Context().Value(connectionKey{}).(net.Conn)
	_, used := t.servedACallLast[conn]
	isACall := r.URL.Path != t.path+rulesPath
	t.servedACallLast[conn] = isACall
	var answer *Answer
	if isACall {
		answer = t.answerACall(r, body, arrived)
		if !used && t.servedACallLast[t.lastCallOn] {
			t.differs("request %d, %s %s: sent on a new connection, although the one before was free", t.callsAsked, r.Method, r.URL.RequestURI())
		}
		t.lastCallOn = conn
		t.lastCallAnswered = time.Now()
	} else {
		answer = t.answerWithRules(r, body, arrived)
	}
	if answer == nil {
		t.ended++
		delete(t.servedACallLast, conn)
	}
	t.mu.Unlock()

	if answer == nil {
		_ = conn.Close()
	} else {
		for name, value := range answer.Headers {
			w.Header().Set(name, value)
		}
		w.WriteHeader(answer.Status)
		_, _ = w.Write(answer.Body)
	}
	if answer == nil {
		panic(http.ErrAbortHandler)
	}
}

func (t *Tamago) answerACall(r *http.Request, body []byte, arrived time.Time) *Answer {
	t.callsAsked++
	number := t.callsAsked
	if number > len(t.calls) {
		t.differs("request %d, %s %s: the case lists %d", number, r.Method, r.URL.RequestURI(), len(t.calls))
		return &notInTheCase
	}
	exchange := t.calls[number-1]
	t.compare(fmt.Sprintf("request %d, %s", number, exchange), exchange, r, body)
	if t.busyFor > 0 {
		waited := arrived.Sub(t.lastCallAnswered)
		if waited < t.busyFor-timerSlack {
			t.askedTooSoon = t.askedTooSoon || !t.outOfStep
			t.differs("request %d, %s: sent %.1f seconds after `busy`, before %.0f have passed", number, exchange, waited.Seconds(), t.busyFor.Seconds())
		}
		if waited > t.busyFor+latestAfterAWait {
			t.differs("request %d, %s: sent %.1f seconds after `busy`, and %.0f are enough", number, exchange, waited.Seconds(), t.busyFor.Seconds())
		}
	}
	t.busyFor = busyFor(exchange)
	return exchange.Answer
}

func busyFor(exchange Exchange) time.Duration {
	switch exchange.AnswersWith {
	case "busy_with_retry_after":
		if seconds, _ := strconv.Atoi(exchange.Answer.Headers["retry-after"]); seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
		return waitWhenBusyNamesNone
	case "busy_without_retry_after":
		return waitWhenBusyNamesNone
	}
	return 0
}

func (t *Tamago) answerWithRules(r *http.Request, body []byte, arrived time.Time) *Answer {
	t.rulesAsked++
	number := t.rulesAsked
	if number > 1 && t.inACall {
		t.outOfStep = true
	}
	exchange := Exchange{AnswersWith: "page_parsing_rules", Answer: &rulesOfACaseWithout}
	exchange.IsAsked.Method, exchange.IsAsked.Path = "GET", t.path+rulesPath+"?form=1"
	exchange.IsAsked.Headers = map[string]string{"x-api-key": t.apiKey}
	if len(t.rules) > 0 {
		exchange = t.rules[min(number, len(t.rules))-1]
	}
	place := fmt.Sprintf("rules request %d", number)
	t.compare(place, exchange, r, body)
	if number > max(1, len(t.rules)) && t.rulesEvery == 0 {
		t.differs("%s: the case lists %d", place, max(1, len(t.rules)))
	}
	if since, soonest := arrived.Sub(t.madeAt), time.Duration(number-1)*t.rulesEvery; since < soonest-timerSlack {
		t.askedTooSoon = t.askedTooSoon || !t.outOfStep
		t.differs("%s: sent %.1f seconds after Tamago was made, sooner than every %.0f", place, since.Seconds(), t.rulesEvery.Seconds())
	}
	return exchange.Answer
}

func (t *Tamago) compare(place string, exchange Exchange, r *http.Request, body []byte) {
	if got := r.Method + " " + r.URL.RequestURI(); got != exchange.String() {
		t.differs("%s: got %s", place, got)
	}
	hasBody := exchange.IsAsked.Body != nil
	t.compareHeaders(place, exchange.IsAsked.Headers, r.Header, hasBody)
	if !hasBody {
		if len(body) > 0 {
			t.differs("%s: has a body, and the case lists none", place)
		}
		return
	}
	if !bytes.HasPrefix(body, zstdStart) {
		t.differs("%s: the body is not squeezed with zstd", place)
	} else if opened, err := opened(body); err != nil {
		t.differs("%s: the body does not open: %v", place, err)
	} else {
		body = opened
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.differs("%s: the body is not one JSON object", place)
		return
	}
	for _, difference := range fieldDifferences(got, exchange.IsAsked.Body) {
		t.differs("%s, body: %s", place, difference)
	}
}

func opened(body []byte) ([]byte, error) {
	reader, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return reader.DecodeAll(body, nil)
}

func (t *Tamago) compareHeaders(place string, listed map[string]string, got http.Header, hasBody bool) {
	for _, name := range slices.Sorted(maps.Keys(listed)) {
		if value := strings.Join(got.Values(name), ", "); value != listed[name] {
			t.differs("%s, header: `%s` is %q, and the case lists %q", place, name, value, listed[name])
		}
	}
	if hasBody {
		if value := got.Get("Content-Type"); value != "application/json" {
			t.differs("%s, header: `content-type` is %q, not application/json", place, value)
		}
		if value := got.Get("Content-Encoding"); value != "zstd" {
			t.differs("%s, header: `content-encoding` is %q, not zstd", place, value)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		name, value := strings.ToLower(name), strings.Join(got[name], ", ")
		if _, isListed := listed[name]; isListed {
			continue
		}
		known := false
		switch name {
		case "content-length", "accept-encoding", "connection":
			known = true
		case "content-type", "content-encoding":
			known = hasBody
		case "accept":
			known = value == "*/*" || value == "application/json"
		case "user-agent":
			known = oneNameAndVersion.MatchString(value)
		}
		if !known {
			t.differs("%s, header: `%s` with %q is not in the case", place, name, value)
		}
	}
}

func fieldDifferences(got, listed map[string]any) []string {
	var differences []string
	for _, name := range slices.Sorted(maps.Keys(listed)) {
		if value, there := got[name]; !there {
			differences = append(differences, fmt.Sprintf("`%s` is missing", name))
		} else if !reflect.DeepEqual(value, listed[name]) {
			differences = append(differences, fmt.Sprintf("`%s` is %s, and the case lists %s", name, short(value), short(listed[name])))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if _, there := listed[name]; !there {
			differences = append(differences, fmt.Sprintf("`%s` is not in the case", name))
		}
	}
	return differences
}

func short(value any) string {
	var text bytes.Buffer
	writer := json.NewEncoder(&text)
	writer.SetEscapeHTML(false)
	_ = writer.Encode(value)
	letters := []rune(strings.TrimSpace(text.String()))
	if len(letters) > longestShown {
		return string(letters[:longestShown]) + "…"
	}
	return string(letters)
}

func (t *Tamago) isMadeNow() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.madeAt = time.Now()
}

func (t *Tamago) hasBeenAskedForRules(times int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rulesAsked >= times
}

func (t *Tamago) startsACall() (askedBefore int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.busyFor = 0
	t.inACall = true
	return t.callsAsked
}

func (t *Tamago) endsACall(asListed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.inACall = false
	t.outOfStep = t.outOfStep || !asListed
}

func (t *Tamago) wasAskedTooSoon() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.askedTooSoon
}

func (t *Tamago) progress() (callsAsked int, lastCallAnswered time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.callsAsked, t.lastCallAnswered
}

func (t *Tamago) endsTheConnectionAfter(callsAsked int) bool {
	return callsAsked > 0 && callsAsked <= len(t.calls) && t.calls[callsAsked-1].Then == theConnectionEnds
}

func (t *Tamago) allDifferences() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for number := t.callsAsked; number < len(t.calls); number++ {
		t.differs("request %d, %s: never sent", number+1, t.calls[number])
	}
	for number := t.rulesAsked; number < len(t.rules); number++ {
		t.differs("rules request %d: never sent", number+1)
	}
	enough := 1 + t.ended
	if !t.offersHTTP2 && t.rulesAsked > 0 {
		enough++
	}
	if t.connections > enough {
		t.differs("opens %d connections, and %d is enough", t.connections, enough)
	}
	return t.differences
}
