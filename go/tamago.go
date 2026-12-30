package tamagoapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/tamagoapi/tamago-sdk/go/internal/settings"
)

type Tamago struct {
	client func() *client
}

type Option func(*settings.Settings)

func Address(address string) Option {
	return func(s *settings.Settings) { s.Address = strings.TrimRight(address, "/") }
}

func TimeLimit(limit time.Duration) Option {
	return func(s *settings.Settings) { s.TimeLimit = limit }
}

func NewTamago(apiKey string, options ...Option) *Tamago {
	made := newClient(apiKey, options)
	return &Tamago{client: func() *client { return made }}
}

func (t *Tamago) Close() { t.client().close() }

type SensorRequest struct {
	PageURL         string `json:"page_url,omitempty"`
	UserAgent       string `json:"user_agent,omitempty"`
	Abck            string `json:"abck,omitempty"`
	BmSz            string `json:"bm_sz,omitempty"`
	IP              string `json:"ip,omitempty"`
	ScriptURL       string `json:"script_url,omitempty"`
	Script          string `json:"script,omitempty"`
	ScriptHash      string `json:"script_hash,omitempty"`
	PageInputs      string `json:"page_inputs,omitempty"`
	PageInputsLater string `json:"page_inputs_later,omitempty"`
	Context         string `json:"context,omitempty"`
}

func (SensorRequest) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "SensorRequest")
}

type SensorAnswer struct {
	Payload string `json:"payload"`
	Context string `json:"context"`
}

func (a *SensorAnswer) isWhole() bool { return a.Payload != "" && a.Context != "" }

type sentSensorRequest struct {
	SensorRequest
	PageInputs      *string `json:"page_inputs,omitempty"`
	PageInputsLater *string `json:"page_inputs_later,omitempty"`
}

func (t *Tamago) Sensor(ctx context.Context, request SensorRequest) (SensorAnswer, error) {
	sent := sentSensorRequest{SensorRequest: request}
	if request.PageInputs != "" {
		sent.PageInputs = &request.PageInputs
	}
	if request.PageInputsLater != "" {
		sent.PageInputsLater = &request.PageInputsLater
	}
	return t.client().sensor(ctx, sent)
}

func (c *client) sensor(ctx context.Context, request sentSensorRequest) (SensorAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, c.TimeLimit)
	defer cancel()
	var answer SensorAnswer
	hashed := request
	if request.Script != "" {
		sum := sha256.Sum256([]byte(request.Script))
		hashed.Script, hashed.ScriptHash = "", hex.EncodeToString(sum[:])
	}
	err := c.ask(ctx, "POST", "/v1/sensor", hashed, hashed, &answer)
	if _, asked := errors.AsType[*SendTheWholeScript](err); asked && request.Script != "" {
		request.ScriptHash = ""
		err = c.ask(ctx, "POST", "/v1/sensor", request, hashed, &answer)
	}
	return answer, err
}

type PreloadRequest struct {
	Protection string `json:"protection,omitempty"`
	PageURL    string `json:"page_url,omitempty"`
	Script     string `json:"script,omitempty"`
}

func (PreloadRequest) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, "PreloadRequest")
}

type preloadAnswer struct {
	Ready bool `json:"ready"`
}

func (a *preloadAnswer) isWhole() bool { return a.Ready }

func (t *Tamago) Preload(ctx context.Context, request PreloadRequest) error {
	ctx, cancel := context.WithTimeout(ctx, t.client().TimeLimit)
	defer cancel()
	return t.client().ask(ctx, "POST", "/v1/preload", request, request, &preloadAnswer{})
}

type Usage struct {
	Remaining int64            `json:"remaining"`
	Used      map[string]int64 `json:"used"`
}

func (u *Usage) isWhole() bool { return u.Used != nil }

func (t *Tamago) Usage(ctx context.Context) (Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, t.client().TimeLimit)
	defer cancel()
	var usage Usage
	err := t.client().ask(ctx, "GET", "/v1/usage", nil, nil, &usage)
	return usage, err
}
