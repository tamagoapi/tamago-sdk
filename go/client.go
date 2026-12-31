package tamagoapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/tamagoapi/tamago-sdk/go/internal/settings"
)

const (
	usualAddress          = "https://api.tamagoapi.com"
	usualTimeLimit        = 30 * time.Second
	usualLimitOfReese84   = 60 * time.Second
	usualRulesEvery       = 5 * time.Minute
	waitWhenBusyNamesNone = time.Second
	longestHandshake      = 10 * time.Second
	pingAfterSilenceOf    = 30 * time.Second
	betweenTriesToClose   = 50 * time.Millisecond
	afterTheLastCall      = time.Second
)

var squeezer, _ = zstd.NewWriter(nil)

type client struct {
	settings.Settings
	apiKey       func() string
	http         http.Client
	opened       chan struct{}
	close        context.CancelFunc
	rules        atomic.Pointer[servedRules]
	asksForRules chan struct{}
	rulesAskedAt time.Time
}

type answer interface{ isWhole() bool }

func newClient(apiKey string, options []Option) *client {
	c := &client{
		Settings: settings.Settings{
			Address: usualAddress, TimeLimit: usualTimeLimit, TimeLimitOfReese84: usualLimitOfReese84, RulesEvery: usualRulesEvery,
		},
		apiKey:       func() string { return apiKey },
		opened:       make(chan struct{}),
		asksForRules: make(chan struct{}, 1),
	}
	for _, option := range options {
		option(&c.Settings)
	}
	c.http.Transport = &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: longestHandshake,
		HTTP2:               &http.HTTP2Config{SendPingTimeout: pingAfterSilenceOf},
	}
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	untilClosed, cancel := context.WithCancel(context.Background())
	c.close = cancel
	c.asksForRules <- struct{}{}
	go c.run(untilClosed)
	return c
}

func (c *client) run(untilClosed context.Context) {
	defer c.closeUnusedConnections()
	c.open(untilClosed)
	<-c.asksForRules
	c.keepAskingForRules(untilClosed)
}

func (c *client) closeUnusedConnections() {
	for end := time.Now().Add(max(c.TimeLimit, c.TimeLimitOfReese84) + afterTheLastCall); time.Now().Before(end); time.Sleep(betweenTriesToClose) {
		c.http.CloseIdleConnections()
	}
}

func (c *client) open(untilClosed context.Context) {
	letCallsStart := sync.OnceFunc(func() { close(c.opened) })
	defer letCallsStart()
	c.askForRulesOnce(httptrace.WithClientTrace(untilClosed, &httptrace.ClientTrace{GotConn: func(got httptrace.GotConnInfo) {
		if conn, is := got.Conn.(*tls.Conn); is && conn.ConnectionState().NegotiatedProtocol == "h2" {
			letCallsStart()
		}
	}}))
}

func (c *client) ask(ctx context.Context, method, path string, body, bodyAfterANamedWait any, answer answer) error {
	select {
	case <-c.opened:
	case <-ctx.Done():
		return &NoAnswer{cause: ctx.Err()}
	}
	for {
		err := c.askOnce(ctx, method, path, body, answer)
		busy, is := errors.AsType[*Busy](err)
		if !is {
			return err
		}
		wait := waitWhenBusyNamesNone
		if busy.RetryAfter > 0 {
			wait, body = busy.RetryAfter, bodyAfterANamedWait
		}
		if deadline, _ := ctx.Deadline(); time.Until(deadline) <= wait {
			return busy
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return errors.Join(busy, ctx.Err())
		}
	}
}

func (c *client) askWithTheScriptHashFirst(ctx context.Context, path string, hashed, whole any, answer answer) error {
	err := c.ask(ctx, "POST", path, hashed, hashed, answer)
	if _, asked := errors.AsType[*SendTheWholeScript](err); asked && whole != nil {
		err = c.ask(ctx, "POST", path, whole, hashed, answer)
	}
	return err
}

func scriptHash(script string) string {
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

func (c *client) askOnce(ctx context.Context, method, path string, body any, answer answer) error {
	written, err := squeezed(body)
	if err != nil {
		return &NoAnswer{cause: err}
	}
	request, err := http.NewRequestWithContext(ctx, method, c.Address+path, bytes.NewReader(written))
	if err != nil {
		return &NoAnswer{cause: withoutTheAddress(err)}
	}
	request.Header.Set("x-api-key", c.apiKey())
	if body != nil {
		request.Header.Set("content-type", "application/json")
		request.Header.Set("content-encoding", "zstd")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return &NoAnswer{cause: withoutTheAddress(err)}
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		return &NoAnswer{cause: err}
	}
	if response.StatusCode != http.StatusOK {
		return failureIn(response, text)
	}
	if json.Unmarshal(text, answer) != nil || !answer.isWhole() {
		return notFromTamago(response)
	}
	return nil
}

func squeezed(body any) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	text, err := asJSON(body)
	if err != nil {
		return nil, err
	}
	return squeezer.EncodeAll(text, nil), nil
}

func asJSON(value any) ([]byte, error) {
	var text bytes.Buffer
	writer := json.NewEncoder(&text)
	writer.SetEscapeHTML(false)
	err := writer.Encode(value)
	return bytes.TrimSuffix(text.Bytes(), []byte("\n")), err
}

func withoutTheAddress(err error) error {
	if withAddress, is := errors.AsType[*url.Error](err); is {
		return withAddress.Err
	}
	return err
}

func failureIn(response *http.Response, text []byte) error {
	var answer struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(text, &answer) != nil || answer.Error.Code == "" {
		return notFromTamago(response)
	}
	return newFailure(
		Failure{Code: answer.Error.Code, Message: answer.Error.Message, Status: response.StatusCode},
		secondsNamed(response.Header.Get("retry-after")),
	)
}

func secondsNamed(retryAfter string) time.Duration {
	seconds, err := strconv.ParseUint(retryAfter, 10, 32)
	if err != nil {
		return 0
	}
	return time.Duration(seconds) * time.Second
}
