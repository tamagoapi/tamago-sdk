package tamagoapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

const (
	reese84Page    = `<script>madeUpAddress = '/made-up/one?made=up'</script>`
	reese84Site    = "https://www.example.com:8443"
	theSitesAnswer = `{"made_up_value":"made-up-cookie","made_up_domain":"example.com","made_up_seconds":60}`
	theScriptsHash = "ee577b00ed99419f0ca932d3b83f1f71af9ecbf9b143fe49ccc392d2fdb51517"
)

var aReese84Payload = says(http.StatusOK, `{"payload":"{\"made-up\":\"<payload>\"}"}`)

func aReese84Request() tamagoapi.Reese84Request {
	return tamagoapi.Reese84Request{
		PageURL: "https://www.example.com/", UserAgent: "made-up browser",
		ScriptURL: "https://www.example.com/made-up/one?made=up", Script: script,
	}
}

func aReese84VisitRequest(page string) tamagoapi.VisitRequest {
	return tamagoapi.VisitRequest{Protection: "reese84", PageURL: reese84Site + "/made-up-page?made=up", UserAgent: "made-up browser", Page: page}
}

func reese84Rules(t *testing.T) (all, reese84 map[string]any) {
	t.Helper()
	text, err := os.ReadFile("../../cases/reese84/rules/made-up.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(text, &all); err != nil {
		t.Fatal(err)
	}
	return all, all["protections"].(map[string]any)["reese84"].(map[string]any)
}

func startReese84Visit(t *testing.T, page string) (*standIn, *tamagoapi.Visit, tamagoapi.Step, error) {
	t.Helper()
	rules, _ := reese84Rules(t)
	text, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	tamago := startStandInWithRules(t, true, says(http.StatusOK, string(text)), aReese84Payload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	t.Cleanup(sdk.Close)
	visit, step, err := sdk.StartVisit(t.Context(), aReese84VisitRequest(page))
	return tamago, visit, step, err
}

func missingIn(err error) string {
	if missing, is := errors.AsType[*tamagoapi.NotFoundOnPage](err); is {
		return missing.Missing
	}
	return fmt.Sprint("another failure: ", err)
}

func TestAReese84PayloadAndPreloadingNeedNoRules(t *testing.T) {
	t.Parallel()
	asked := make(chan map[string]string, 2)
	tamago := startStandInWithRules(t, true, keyRefused, func(w http.ResponseWriter, r *http.Request) {
		fields := askedOf(t, r)
		fields["path"] = r.URL.Path
		asked <- fields
		says(http.StatusOK, `{"payload":"made-up-payload","ready":true}`)(w, r)
	})
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	answer, err := sdk.Reese84(t.Context(), aReese84Request())
	if err != nil || answer.Payload != "made-up-payload" {
		t.Errorf("got %q and %v", answer.Payload, err)
	}
	if fields := <-asked; !maps.Equal(fields, map[string]string{
		"path": "/v1/reese84", "page_url": "https://www.example.com/", "user_agent": "made-up browser",
		"script_url": "https://www.example.com/made-up/one?made=up", "script_hash": theScriptsHash,
	}) {
		t.Errorf("sent %v", fields)
	}
	if err := sdk.Preload(t.Context(), tamagoapi.PreloadRequest{Protection: "reese84", PageURL: "https://www.example.com/", Script: script}); err != nil {
		t.Error(err)
	}
	if fields := <-asked; !maps.Equal(fields, map[string]string{
		"path": "/v1/preload", "protection": "reese84", "page_url": "https://www.example.com/", "script": script,
	}) {
		t.Errorf("sent %v", fields)
	}
}

func TestAReese84VisitIsDoneOnceTheSiteAnswersWithTheCookie(t *testing.T) {
	t.Parallel()
	tamago, visit, _, err := startReese84Visit(t, reese84Page)
	if err != nil {
		t.Fatal(err)
	}
	step, err := visit.ScriptFetchedInOrder(t.Context(), script, nil)
	if err != nil || step != (tamagoapi.SendPayload{
		URL: reese84Site + "/made-up/one?made=www.example.com:8443", Method: "POST", Body: `{"made-up":"<payload>"}`,
	}) {
		t.Fatalf("got %#v and %v", step, err)
	}
	for _, answer := range []string{
		"", "<title>Made-up</title>", "[]", "null", `{"made_up_value":"","made_up_seconds":60}`, `{"made_up_value":["made-up"]}`,
	} {
		if _, err := visit.PayloadSentWithAnswer(answer); missingIn(err) != "token_cookie" {
			t.Errorf("%s: got %v", answer, err)
		}
		if visit.IsDone(nil) {
			t.Errorf("%s: the visit is done", answer)
		}
	}
	for answer, expected := range map[string]tamagoapi.SetCookie{
		theSitesAnswer:                       {Name: "made_up_cookie", Value: cookie, Domain: "example.com", RenewInSeconds: 60},
		`{"made_up_value":"made-up-cookie"}`: {Name: "made_up_cookie", Value: cookie},
	} {
		if step, err := visit.PayloadSentWithAnswer(answer); err != nil || step != expected {
			t.Errorf("%s: got %v and %v", answer, step, err)
		}
		if !visit.IsDone(nil) {
			t.Errorf("%s: the visit is not done", answer)
		}
	}
	if calls := tamago.calls.Load(); calls != 1 {
		t.Errorf("Tamago was asked %d times", calls)
	}
}

func TestAVisitNamesTheCallThatTakesWhatItNeeds(t *testing.T) {
	t.Parallel()
	tamago, visit, _, err := startReese84Visit(t, reese84Page)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := visit.PayloadSent(t.Context(), cookies); err == nil || !strings.HasSuffix(err.Error(), "call PayloadSentWithAnswer") {
		t.Errorf("got %v", err)
	}
	if calls := tamago.calls.Load(); calls != 0 {
		t.Errorf("Tamago was asked %d times", calls)
	}
	rules, _ := utmvcRules(t)
	_, visit = startUtmvcVisit(t, rules)
	if _, err := visit.PayloadSentWithAnswer(theSitesAnswer); err == nil || !strings.HasSuffix(err.Error(), "call PayloadSent") {
		t.Errorf("got %v", err)
	}
}

func TestOnlyReese84HasSixtySecondsWhenTheCallerSetsNoTimeLimit(t *testing.T) {
	busyFor := func(seconds string) string {
		return startStandIn(t, true, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("retry-after", seconds)
			says(http.StatusServiceUnavailable, busyAnswer)(w, r)
		}).address
	}
	address := busyFor("45")
	noneSet := tamagoapi.NewTamago(apiKey, tamagoapi.Address(address))
	t.Cleanup(noneSet.Close)
	busyForLonger := tamagoapi.NewTamago(apiKey, tamagoapi.Address(busyFor("61")))
	t.Cleanup(busyForLonger.Close)
	set := tamagoapi.NewTamago(apiKey, tamagoapi.Address(address), tamagoapi.TimeLimit(30*time.Second))
	t.Cleanup(set.Close)
	reese84 := func(sdk *tamagoapi.Tamago) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := sdk.Reese84(ctx, aReese84Request())
			return err
		}
	}
	preload := func(sdk *tamagoapi.Tamago, protection string) func(context.Context) error {
		return func(ctx context.Context) error {
			return sdk.Preload(ctx, tamagoapi.PreloadRequest{Protection: protection, PageURL: "https://www.example.com/", Script: script})
		}
	}
	for name, called := range map[string]struct {
		call  func(context.Context) error
		waits bool
	}{
		"reese84, none set":               {reese84(noneSet), true},
		"preloading reese84, none set":    {preload(noneSet, "reese84"), true},
		"preloading sensor, none set":     {preload(noneSet, "sensor"), false},
		"reese84, busy for 61":            {reese84(busyForLonger), false},
		"preloading reese84, busy for 61": {preload(busyForLonger, "reese84"), false},
		"reese84, 30 seconds set":         {reese84(set), false},
		"preloading reese84, 30 set":      {preload(set, "reese84"), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ended := make(chan error, 1)
			go func() { ended <- called.call(ctx) }()
			waits := false
			select {
			case err := <-ended:
				if _, is := errors.AsType[*tamagoapi.Busy](err); !is {
					t.Errorf("got %v", err)
				}
			case <-time.After(5 * time.Second):
				waits = true
			}
			if waits != called.waits {
				t.Errorf("waits is %v", waits)
			}
		})
	}
}

func TestAReese84CallThatWaitsHoldsNoOtherAndSendsNothingOnceItsContextEnds(t *testing.T) {
	t.Parallel()
	var tamago *standIn
	tamago = startStandIn(t, true, func(w http.ResponseWriter, r *http.Request) {
		if tamago.calls.Load() == 1 {
			w.Header().Set("retry-after", "4")
			says(http.StatusServiceUnavailable, busyAnswer)(w, r)
			return
		}
		says(http.StatusOK, `{"payload":"made-up-payload","context":"made-up","remaining":1,"used":{}}`)(w, r)
	})
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := sdk.Reese84(ctx, aReese84Request())
		ended <- err
	}()
	waitUntil(t, "the first call", func() bool { return tamago.calls.Load() == 1 })
	soonEnough, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	_, usage := sdk.Usage(soonEnough)
	_, sensor := sdk.Sensor(soonEnough, aRequest())
	_, reese84 := sdk.Reese84(soonEnough, aReese84Request())
	if err := errors.Join(usage, sensor, reese84); err != nil {
		t.Error(err)
	}
	select {
	case err := <-ended:
		t.Fatalf("the first call ended with %v", err)
	default:
	}
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	time.Sleep(4500 * time.Millisecond)
	if calls := tamago.calls.Load(); calls != 4 {
		t.Errorf("Tamago was asked %d times", calls)
	}
}

func TestTheAddressInAScriptsTextIsReadAsTheRuleSays(t *testing.T) {
	t.Parallel()
	for page, expected := range map[string]string{
		`<script>madeUpAddress = '/made-up/a?made=up'; madeUpAddress = '/made-up/b?made=up'; madeUpAddress = '/another'</script>`:           "/made-up/b?made=up",
		`<script>madeUpAddress = '/made-up/a?made=up'</script><script>madeUpAddress = '/made-up/last?made=up'</script><script></script>`:    "/made-up/last?made=up",
		`<script>madeUpAddress = '/made-up/a?made=up'</script><script src="/made-up-address">madeUpAddress = '/made-up/b?made=up'</script>`: "/made-up/a?made=up",
		`<script src="/made-up-address"></script><script src="/made-up-scripts"></script><script src="/made-up-longeraddress"></script>`:    "/made-up-scripts",
		`<p>madeUpAddress = '/made-up/a?made=up'</p><script type="" src="/made-up-address"></script>`:                                       "",
		`<script>madeUpAddress = '/made-up/open?made=up`:                                                                                    "",
	} {
		_, _, step, err := startReese84Visit(t, page)
		if expected == "" {
			if missingIn(err) != "script_url" {
				t.Errorf("%s: got %v and %v", page, step, err)
			}
			continue
		}
		if err != nil || step != (tamagoapi.FetchScript{URL: reese84Site + expected}) {
			t.Errorf("%s: got %v and %v", page, step, err)
		}
	}
}

func TestNothingPrintedOfAReese84VisitShowsASecret(t *testing.T) {
	t.Parallel()
	_, visit, _, err := startReese84Visit(t, reese84Page)
	if err != nil {
		t.Fatal(err)
	}
	send, err := visit.ScriptFetched(t.Context(), script, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, missing := visit.PayloadSentWithAnswer(cookie)
	set, err := visit.PayloadSentWithAnswer(theSitesAnswer)
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		text := fmt.Sprintf(form, []any{send, set, missing, *visit, visit, aReese84Request()})
		for _, secret := range []string{apiKey, cookie, "madeUpScript", "<payload>"} {
			if strings.Contains(text, secret) {
				t.Errorf("printed with %s, it shows %s: %s", form, secret, text)
			}
		}
	}
}

func TestReese84RulesThisVersionCannotReadSayToUpdate(t *testing.T) {
	in := func(rules map[string]any, names ...string) map[string]any {
		for _, name := range names {
			rules = rules[name].(map[string]any)
		}
		return rules
	}
	alternative := func(rules map[string]any, number int) map[string]any {
		return in(rules, "script_url")["alternatives"].([]any)[number].(map[string]any)
	}
	for name, change := range map[string]func(reese84 map[string]any){
		"an alternative of an unknown kind": func(r map[string]any) { alternative(r, 0)["find"] = "made_up_kind" },
		"an alternative of another kind":    func(r map[string]any) { alternative(r, 0)["find"] = "cookie" },
		"no alternatives":                   func(r map[string]any) { in(r, "script_url")["alternatives"] = []any{} },
		"a pattern that is none":            func(r map[string]any) { alternative(r, 0)["value_matches"] = "(" },
		"no value_matches":                  func(r map[string]any) { delete(alternative(r, 0), "value_matches") },
		"no before":                         func(r map[string]any) { delete(alternative(r, 0), "before") },
		"no after":                          func(r map[string]any) { delete(alternative(r, 0), "after") },
		"a length in quotes":                func(r map[string]any) { alternative(r, 1)["src_length"] = "16" },
		"no length":                         func(r map[string]any) { delete(alternative(r, 1), "src_length") },
		"no src_matches":                    func(r map[string]any) { delete(alternative(r, 1), "src_matches") },
		"the first script":                  func(r map[string]any) { alternative(r, 1)["take"] = "first" },
		"another address":                   func(r map[string]any) { alternative(r, 1)["resolve_against"] = "script_url" },
		"a payload to elsewhere":            func(r map[string]any) { in(r, "payload_post", "url")["rule"] = "page_url" },
		"no query":                          func(r map[string]any) { delete(in(r, "payload_post", "url"), "replace_query") },
		"the host of elsewhere": func(r map[string]any) {
			in(r, "payload_post", "url")["replace_query"] = []any{map[string]any{"name": "made", "host_of": "script_url"}}
		},
		"a body from elsewhere":      func(r map[string]any) { in(r, "payload_post", "body")["from"] = "script" },
		"a cookie of another answer": func(r map[string]any) { in(r, "token_cookie", "answer_to")["rule"] = "script_url" },
		"a cookie of another kind":   func(r map[string]any) { in(r, "token_cookie")["find"] = "set_cookie" },
		"no member with the domain":  func(r map[string]any) { delete(in(r, "token_cookie", "domain"), "json_member") },
		"the seconds as a number":    func(r map[string]any) { in(r, "token_cookie")["renew_after_seconds"] = 60 },
		"another sign of the end":    func(r map[string]any) { in(r, "visit_done")["find"] = "no_sign" },
		"the sign in another answer": func(r map[string]any) { in(r, "visit_done", "answer_to")["rule"] = "script_url" },
		"a payload with no method":   func(r map[string]any) { delete(in(r, "payload_post"), "method") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rules, reese84 := reese84Rules(t)
			change(reese84)
			err := startVisitWith(t, rules, aReese84VisitRequest(reese84Page))
			if _, is := errors.AsType[*tamagoapi.UpdateTheSDK](err); !is {
				t.Errorf("got %v", err)
			}
		})
	}
}
