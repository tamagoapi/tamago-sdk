package tamagoapi_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

var aUtmvcPayload = says(http.StatusOK, `{"payload":"made-up-payload"}`)

func aUtmvcVisitRequest() tamagoapi.VisitRequest {
	return tamagoapi.VisitRequest{
		Protection: "utmvc", PageURL: "https://www.example.com/made-up-page?made=up#part", UserAgent: "made-up browser",
		Page: `<script type="application/made-up" src="/made-up?made=one"></script>`,
	}
}

func utmvcRules(t *testing.T) (all, utmvc map[string]any) {
	t.Helper()
	text, err := os.ReadFile("../../cases/utmvc/rules/made-up.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(text, &all); err != nil {
		t.Fatal(err)
	}
	return all, all["protections"].(map[string]any)["utmvc"].(map[string]any)
}

func startUtmvcVisit(t *testing.T, rules any) (*standIn, *tamagoapi.Visit) {
	t.Helper()
	text, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	tamago := startStandInWithRules(t, true, says(http.StatusOK, string(text)), aUtmvcPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	t.Cleanup(sdk.Close)
	visit, _, err := sdk.StartVisit(t.Context(), aUtmvcVisitRequest())
	if err != nil {
		t.Fatal(err)
	}
	return tamago, visit
}

func sessionCookies(number int) []*http.Cookie {
	var held []*http.Cookie
	for n := range number {
		held = append(held, &http.Cookie{Name: fmt.Sprintf("made_up_session_%d", n), Value: cookie})
	}
	return held
}

func TestAUtmvcPayloadNeedsNoRules(t *testing.T) {
	t.Parallel()
	got := make(chan string, 1)
	tamago := startStandInWithRules(t, true, keyRefused, func(w http.ResponseWriter, r *http.Request) {
		reader, err := zstd.NewReader(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		defer reader.Close()
		var asked any
		if err := json.NewDecoder(reader).Decode(&asked); err != nil {
			t.Error(err)
		}
		got <- fmt.Sprint(r.URL.Path, asked)
		aUtmvcPayload(w, r)
	})
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	answer, err := sdk.Utmvc(t.Context(), tamagoapi.UtmvcRequest{UserAgent: "made-up browser", Script: script, SessionIDs: []string{"b", "a"}})
	if err != nil || answer.Payload != "made-up-payload" {
		t.Fatalf("got %q and %v", answer.Payload, err)
	}
	if asked := <-got; asked != "/v1/utmvcmap[script:"+script+" session_ids:[b a] user_agent:made-up browser]" {
		t.Errorf("sent %s", asked)
	}
}

func TestAUtmvcVisitTakesAsManyCookiesAsTheRulesAllow(t *testing.T) {
	t.Parallel()
	rules, _ := utmvcRules(t)
	tamago, visit := startUtmvcVisit(t, rules)
	for number, taken := range map[int]bool{1: false, 2: true, 5: true, 6: false} {
		_, err := visit.ScriptFetchedInOrder(t.Context(), script, sessionCookies(number))
		missing, is := errors.AsType[*tamagoapi.NotFoundOnPage](err)
		if taken && err != nil || !taken && (!is || missing.Missing != "session_ids") {
			t.Errorf("%d cookies: got %v", number, err)
		}
	}
	if calls := tamago.calls.Load(); calls != 2 {
		t.Errorf("Tamago was asked %d times", calls)
	}
}

func TestAUtmvcVisitRefusesCookiesWithoutTheirOrder(t *testing.T) {
	t.Parallel()
	rules, _ := utmvcRules(t)
	tamago, visit := startUtmvcVisit(t, rules)
	held := map[string]string{"made_up_session_1": cookie, "made_up_session_2": cookie}
	_, err := visit.ScriptFetched(t.Context(), script, held)
	if err == nil || !strings.HasSuffix(err.Error(), "call ScriptFetchedInOrder") {
		t.Errorf("got %v", err)
	}
	if calls := tamago.calls.Load(); calls != 0 {
		t.Errorf("Tamago was asked %d times", calls)
	}
}

func TestASensorVisitTakesCookiesInOrderToo(t *testing.T) {
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	visit, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	step, err := visit.ScriptFetchedInOrder(t.Context(), script, []*http.Cookie{
		{Name: "made_up_abck", Value: cookie}, {Name: "made_up_bm_sz", Value: cookie},
	})
	contentTypeOf(t, step, err)
}

func TestAUtmvcVisitEndsWithItsCookie(t *testing.T) {
	t.Parallel()
	rules, _ := utmvcRules(t)
	tamago, visit := startUtmvcVisit(t, rules)
	step, err := visit.ScriptFetchedInOrder(t.Context(), script, sessionCookies(2))
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		text := fmt.Sprintf(form, []any{step, *visit, visit, tamagoapi.UtmvcRequest{Script: script, SessionIDs: []string{cookie}}})
		for _, secret := range []string{apiKey, cookie, "madeUpScript", "made-up-payload"} {
			if strings.Contains(text, secret) {
				t.Errorf("printed with %s, it shows %s: %s", form, secret, text)
			}
		}
	}
	if !visit.IsDone(nil) {
		t.Error("the visit is not done")
	}
	if step, err := visit.PayloadSent(t.Context(), nil); err != nil || step != (tamagoapi.Done{}) {
		t.Errorf("got %v and %v", step, err)
	}
	if calls := tamago.calls.Load(); calls != 1 {
		t.Errorf("Tamago was asked %d times", calls)
	}
}

func TestRulesWithoutARequestAfterTheCookieGiveNoThenFetch(t *testing.T) {
	t.Parallel()
	rules, utmvc := utmvcRules(t)
	delete(utmvc, "payload_request")
	_, visit := startUtmvcVisit(t, rules)
	step, err := visit.ScriptFetchedInOrder(t.Context(), script, sessionCookies(2))
	if err != nil || step != (tamagoapi.SetCookie{Name: "made_up_payload", Value: "made-up-payload"}) {
		t.Errorf("got %v and %v", step, err)
	}
}

func TestUtmvcRulesThisVersionCannotReadSayToUpdate(t *testing.T) {
	in := func(rules map[string]any, names ...string) map[string]any {
		for _, name := range names {
			rules = rules[name].(map[string]any)
		}
		return rules
	}
	for name, change := range map[string]func(utmvc map[string]any){
		"a new rule of an unknown kind": func(r map[string]any) { r["made_up_rule"] = map[string]any{"find": "made_up_kind"} },
		"no session_ids":                func(r map[string]any) { delete(r, "session_ids") },
		"another order":                 func(r map[string]any) { in(r, "session_ids")["order"] = "by_name" },
		"no at_least":                   func(r map[string]any) { delete(in(r, "session_ids"), "at_least") },
		"at_most in quotes":             func(r map[string]any) { in(r, "session_ids")["at_most"] = "5" },
		"a value from elsewhere":        func(r map[string]any) { in(r, "payload_cookie", "value")["from"] = "script" },
		"the host of elsewhere":         func(r map[string]any) { in(r, "payload_cookie")["host_of"] = "script_url" },
		"a request after another rule":  func(r map[string]any) { in(r, "payload_request", "after")["rule"] = "script_url" },
		"a request with no method":      func(r map[string]any) { delete(in(r, "payload_request"), "method") },
		"another address":               func(r map[string]any) { in(r, "payload_request", "url")["resolve_against"] = "script_url" },
		"another number": func(r map[string]any) {
			in(r, "payload_request", "url")["query"] = []any{map[string]any{"name": "chance", "make": "another_number"}}
		},
		"a part with no value": func(r map[string]any) {
			in(r, "payload_request", "url")["query"] = []any{map[string]any{"name": "chance"}}
		},
		"a sign of the end": func(r map[string]any) { in(r, "visit_done")["find"] = "cookie_contains" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rules, utmvc := utmvcRules(t)
			change(utmvc)
			err := startVisitWith(t, rules, aUtmvcVisitRequest())
			if _, is := errors.AsType[*tamagoapi.UpdateTheSDK](err); !is {
				t.Errorf("got %v", err)
			}
		})
	}
}
