package tamagoapi_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

const (
	apiKey      = "made-up-api-key"
	cookie      = "made-up-cookie"
	script      = "var madeUpScript = '<&>';"
	manyCallers = 50
	busyAnswer  = `{"error":{"code":"busy","message":"Busy, try again later."}}`
)

func TestMain(m *testing.M) {
	os.Exit(func() int {
		folder, err := os.MkdirTemp("", "tamago-tests-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(folder)
		server := httptest.NewTLSServer(nil)
		certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
		server.Close()
		trusted := filepath.Join(folder, "trusted")
		if err := os.WriteFile(trusted, certificate, 0o600); err != nil {
			panic(err)
		}
		if err := os.Setenv("SSL_CERT_FILE", trusted); err != nil {
			panic(err)
		}
		return m.Run()
	}())
}

type standIn struct {
	address     string
	connections atomic.Int32
	open        atomic.Int32
	rulesAsked  atomic.Int32
	calls       atomic.Int32
}

func startStandIn(t *testing.T, offersHTTP2 bool, answers http.HandlerFunc) *standIn {
	t.Helper()
	return startStandInWithRules(t, offersHTTP2, says(http.StatusOK, `{"form":1,"protections":{}}`), answers)
}

func startStandInWithRules(t *testing.T, offersHTTP2 bool, rules, answers http.HandlerFunc) *standIn {
	t.Helper()
	s := &standIn{}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/page-parsing-rules" {
			s.rulesAsked.Add(1)
			rules(w, r)
			return
		}
		s.calls.Add(1)
		answers(w, r)
	}))
	server.EnableHTTP2 = offersHTTP2
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			s.connections.Add(1)
			s.open.Add(1)
		case http.StateClosed:
			s.open.Add(-1)
		}
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	s.address = server.URL
	return s
}

func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func aRequest() tamagoapi.SensorRequest {
	return tamagoapi.SensorRequest{
		PageURL: "https://www.example.com/", UserAgent: "made-up browser", Abck: cookie, BmSz: cookie,
		IP: "203.0.113.7", ScriptURL: "https://www.example.com/script.js", Script: script,
	}
}

func TestTheConnectionIsOpenedBeforeTheFirstCall(t *testing.T) {
	t.Parallel()
	tamago := startStandIn(t, true, says(http.StatusOK, `{"remaining":1,"used":{}}`))
	tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	for end := time.Now().Add(10 * time.Second); tamago.connections.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no connection was opened")
		}
	}
	if calls := tamago.calls.Load(); calls != 0 {
		t.Fatalf("%d calls were made by themselves", calls)
	}
}

func TestACallDoesNotWaitForTheAnswerThatOpensTheConnection(t *testing.T) {
	t.Parallel()
	answered := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/page-parsing-rules" {
			<-answered
			return
		}
		says(http.StatusOK, `{"remaining":7,"used":{"akamai":1}}`)(w, r)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	defer close(answered)
	usage, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(server.URL), tamagoapi.TimeLimit(5*time.Second)).Usage(t.Context())
	if err != nil || usage.Remaining != 7 || usage.Used["akamai"] != 1 {
		t.Fatalf("got %v and %v", usage, err)
	}
}

func TestManyCallersAtOnceEachGetTheirOwnAnswer(t *testing.T) {
	for _, offersHTTP2 := range []bool{true, false} {
		t.Run(fmt.Sprintf("HTTP/2 is offered: %v", offersHTTP2), func(t *testing.T) {
			t.Parallel()
			tamago := startStandIn(t, offersHTTP2, answersEachCallerByItsPage)
			sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
			var callers sync.WaitGroup
			for number := range manyCallers {
				callers.Go(func() {
					request := aRequest()
					request.PageURL = fmt.Sprintf("https://www.example.com/%d", number)
					answer, err := sdk.Sensor(t.Context(), request)
					if err != nil || answer.Payload != "payload for "+request.PageURL {
						t.Errorf("caller %d got %q and %v", number, answer.Payload, err)
					}
				})
			}
			callers.Wait()
			if opened := tamago.connections.Load(); offersHTTP2 && opened != 1 {
				t.Errorf("%d connections were opened", opened)
			}
		})
	}
}

func answersEachCallerByItsPage(w http.ResponseWriter, r *http.Request) {
	reader, err := zstd.NewReader(r.Body)
	if err != nil {
		panic(err)
	}
	defer reader.Close()
	var asked struct {
		PageURL string `json:"page_url"`
		Script  string `json:"script"`
	}
	if err := json.NewDecoder(reader).Decode(&asked); err != nil {
		panic(err)
	}
	if asked.Script == "" {
		says(http.StatusUnprocessableEntity, `{"error":{"code":"send_the_whole_script","message":"Send the whole script."}}`)(w, r)
		return
	}
	says(http.StatusOK, fmt.Sprintf(`{"payload":"payload for %s","context":"made-up"}`, asked.PageURL))(w, r)
}

func TestNothingPrintedShowsAnAPIKeyACookieOrAScript(t *testing.T) {
	t.Parallel()
	printed := map[string]any{
		"Tamago":             tamagoapi.NewTamago(apiKey, tamagoapi.Address("https://127.0.0.1:1")),
		"Tamago in a struct": struct{ tamago tamagoapi.Tamago }{*tamagoapi.NewTamago(apiKey, tamagoapi.Address("https://127.0.0.1:1"))},
		"a sensor request":   aRequest(),
		"a preload request":  tamagoapi.PreloadRequest{Protection: "sensor", PageURL: "https://www.example.com/", Script: script},
		"a visit request":    aVisitRequest("<script>" + script + "</script>"),
	}
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), says(http.StatusOK, `{"payload":"made-up-cookie","context":"made-up-cookie"}`))
	visit, _, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address)).StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	if printed["a step"], err = visit.ScriptFetched(t.Context(), script, cookies); err != nil {
		t.Fatal(err)
	}
	printed["a visit"], printed["a visit's value"] = visit, *visit
	for _, code := range []string{
		"api_key_refused", "out_of_requests", "site_not_on_allow_list", "not_found", "bad_request",
		"script_not_handled", "send_the_whole_script", "page_not_profiled", "busy", "made_up_code",
	} {
		body := fmt.Sprintf(`{"error":{"code":%q,"message":"A made-up sentence."}}`, code)
		tamago := startStandIn(t, true, says(http.StatusUnprocessableEntity, body))
		_, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), tamagoapi.TimeLimit(900*time.Millisecond)).Sensor(t.Context(), aRequest())
		if err == nil || !strings.Contains(err.Error(), code) || !strings.Contains(err.Error(), "A made-up sentence.") {
			t.Errorf("%s: the failure says %v", code, err)
		}
		printed[code] = err
	}
	for name, made := range map[string]struct{ key, address string }{
		"no answer":                         {apiKey, "https://127.0.0.1:1"},
		"an API key no header can hold":     {apiKey + "\n", "https://127.0.0.1:1"},
		"an address with the API key in it": {apiKey, "https://" + apiKey + ":" + apiKey + "@127.0.0.1:1"},
		"an address that cannot be one":     {apiKey, "https://" + apiKey + ":" + apiKey + "@127.0.0.1:port"},
	} {
		_, err := tamagoapi.NewTamago(made.key, tamagoapi.Address(made.address)).Sensor(t.Context(), aRequest())
		if _, is := errors.AsType[*tamagoapi.NoAnswer](err); !is {
			t.Errorf("%s: got %v", name, err)
		}
		printed[name] = err
	}
	for name, value := range printed {
		for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			text := fmt.Sprintf(form, value)
			for _, secret := range []string{apiKey, cookie, "madeUpScript"} {
				if strings.Contains(text, secret) {
					t.Errorf("%s, printed with %s, shows %s: %s", name, form, secret, text)
				}
			}
		}
	}
}

func TestWhatIsNotTamagosOwnAnswerIsNoAnswer(t *testing.T) {
	elsewhere := startStandIn(t, true, says(http.StatusOK, `{"payload":"made-up","context":"made-up"}`))
	for name, answers := range map[string]http.HandlerFunc{
		"an error page":             says(http.StatusBadGateway, "<h1>Bad gateway</h1>"),
		"an error without a code":   says(http.StatusBadGateway, `{"error":{"message":"Bad gateway"}}`),
		"a page in place of JSON":   says(http.StatusOK, "<h1>Welcome</h1>"),
		"JSON without a payload":    says(http.StatusOK, `{"status":"ok"}`),
		"JSON without a context":    says(http.StatusOK, `{"payload":"made-up"}`),
		"JSON that holds nothing":   says(http.StatusOK, "null"),
		"a redirect somewhere else": http.RedirectHandler(elsewhere.address+"/v1/sensor", http.StatusTemporaryRedirect).ServeHTTP,
	} {
		t.Run(name, func(t *testing.T) {
			tamago := startStandIn(t, true, answers)
			_, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address)).Sensor(t.Context(), aRequest())
			if _, is := errors.AsType[*tamagoapi.NoAnswer](err); !is {
				t.Errorf("got %v", err)
			}
			if calls := tamago.calls.Load(); calls != 1 {
				t.Errorf("Tamago was asked %d times", calls)
			}
			if elsewhere.calls.Load() != 0 {
				t.Error("the request went somewhere else")
			}
		})
	}
}

func TestEveryOtherCallTakesTamagosOwnAnswerOnly(t *testing.T) {
	notTamagos := says(http.StatusOK, `{"status":"ok"}`)
	tamago := startStandInWithRules(t, true, notTamagos, notTamagos)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	failures := map[string]error{"Preload": sdk.Preload(t.Context(), tamagoapi.PreloadRequest{Script: script})}
	_, failures["Usage"] = sdk.Usage(t.Context())
	_, failures["PageParsingRules"] = sdk.PageParsingRules(t.Context())
	_, _, failures["StartVisit"] = sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	for name, err := range failures {
		if _, is := errors.AsType[*tamagoapi.NoAnswer](err); !is {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestTheCallersContextEndsACall(t *testing.T) {
	t.Parallel()
	arrived := make(chan struct{})
	slow := startStandIn(t, true, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-arrived
		cancel()
	}()
	_, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(slow.address)).Sensor(ctx, aRequest())
	if _, is := errors.AsType[*tamagoapi.NoAnswer](err); !is || !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestACallThatWaitsForBusyEndsWithTheCallersContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	tamago := startStandIn(t, true, func(w http.ResponseWriter, r *http.Request) {
		says(http.StatusServiceUnavailable, busyAnswer)(w, r)
		time.AfterFunc(200*time.Millisecond, cancel)
	})
	_, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address)).Sensor(ctx, aRequest())
	if _, is := errors.AsType[*tamagoapi.Busy](err); !is || !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestBusyComesAtOnceWhenTheCallersContextEndsFirst(t *testing.T) {
	t.Parallel()
	tamago := startStandIn(t, true, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("retry-after", "20")
		says(http.StatusServiceUnavailable, busyAnswer)(w, r)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address)).Sensor(ctx, aRequest())
	busy, is := errors.AsType[*tamagoapi.Busy](err)
	if !is || busy.RetryAfter != 20*time.Second || ctx.Err() != nil {
		t.Errorf("got %v, and the context says %v", err, ctx.Err())
	}
}

func TestBusyThatNamesNoSecondsToWaitIsAskedAgainAfterOne(t *testing.T) {
	for _, named := range []string{"0", "-5", "soon", "99999999999999999999"} {
		t.Run(named, func(t *testing.T) {
			t.Parallel()
			tamago := startStandIn(t, true, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("retry-after", named)
				says(http.StatusServiceUnavailable, busyAnswer)(w, r)
			})
			_, err := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), tamagoapi.TimeLimit(1900*time.Millisecond)).Usage(t.Context())
			busy, is := errors.AsType[*tamagoapi.Busy](err)
			if !is || busy.RetryAfter != 0 || tamago.calls.Load() != 2 {
				t.Errorf("got %v after %d requests", err, tamago.calls.Load())
			}
		})
	}
}
