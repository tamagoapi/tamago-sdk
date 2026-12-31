package tamagoapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"runtime/pprof"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
	"github.com/tamagoapi/tamago-sdk/go/internal/settings"
)

const (
	aPage     = `<input type="color" id="a" name="bc"><script type="application/made-up" src="/made-up/script.js"></script>`
	scriptURL = "https://www.example.com/made-up/script.js"
	soon      = 20 * time.Millisecond
	longest   = 10 * time.Second
)

var (
	cookies    = map[string]string{"made_up_abck": cookie, "made_up_bm_sz": cookie}
	aPayload   = says(http.StatusOK, `{"payload":"made-up payload","context":"made-up context"}`)
	everySoon  = tamagoapi.Option(func(s *settings.Settings) { s.RulesEvery = soon })
	keyRefused = says(http.StatusUnauthorized, `{"error":{"code":"api_key_refused","message":"API key refused."}}`)
)

func aVisitRequest(page string) tamagoapi.VisitRequest {
	return tamagoapi.VisitRequest{
		Protection: "sensor", PageURL: "https://www.example.com/", Page: page,
		UserAgent: "made-up browser", IP: "203.0.113.7",
	}
}

func madeUpRules(t *testing.T) string {
	t.Helper()
	rules, err := os.ReadFile("../../cases/sensor/rules/made-up.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(rules)
}

func waitUntil(t *testing.T, what string, holds func() bool) {
	t.Helper()
	for end := time.Now().Add(longest); !holds(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: not after %v", what, longest)
		}
	}
}

func contentTypeOf(t *testing.T, step tamagoapi.Step, err error) string {
	t.Helper()
	send, is := step.(tamagoapi.SendPayload)
	if err != nil || !is {
		t.Fatalf("got %T and %v", step, err)
	}
	return send.ContentType
}

func TestAVisitKeepsTheRulesItStartedWith(t *testing.T) {
	t.Parallel()
	first := madeUpRules(t)
	changed := strings.ReplaceAll(first, "text/made-up", "text/made-up-again")
	var rules atomic.Pointer[string]
	rules.Store(&first)
	tamago := startStandInWithRules(t, true, func(w http.ResponseWriter, r *http.Request) { says(http.StatusOK, *rules.Load())(w, r) }, aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), everySoon)
	defer sdk.Close()
	before, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	rules.Store(&changed)
	waitUntil(t, "the changed rules are held", func() bool {
		held, err := sdk.PageParsingRules(t.Context())
		return err == nil && string(held) == strings.TrimSpace(changed)
	})
	step, err := before.ScriptFetched(t.Context(), script, cookies)
	if got := contentTypeOf(t, step, err); got != "text/made-up" {
		t.Errorf("the visit from before the change sends %s", got)
	}
	after, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	step, err = after.ScriptFetched(t.Context(), script, cookies)
	if got := contentTypeOf(t, step, err); got != "text/made-up-again" {
		t.Errorf("the visit from after the change sends %s", got)
	}
}

func TestAnAnswerThatHoldsNoRulesReplacesNone(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	good := says(http.StatusOK, madeUpRules(t))
	tamago := startStandInWithRules(t, true, func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 1 {
			good(w, r)
			return
		}
		says(http.StatusOK, `{"status":"ok"}`)(w, r)
	}, aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), everySoon)
	defer sdk.Close()
	waitUntil(t, "the rules are asked for again", func() bool { return asked.Load() > 3 })
	if _, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage)); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestNoCallWaitsForNewerRules(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	good := says(http.StatusOK, madeUpRules(t))
	tamago := startStandInWithRules(t, true, func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 1 {
			good(w, r)
			return
		}
		<-r.Context().Done()
	}, aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), everySoon)
	defer sdk.Close()
	waitUntil(t, "newer rules are asked for", func() bool { return asked.Load() == 2 })
	started := time.Now()
	visit, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := visit.ScriptFetched(t.Context(), script, cookies); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > longest {
		t.Errorf("it took %v", took)
	}
}

func TestAVisitAsksForTheRulesWhenNoneAreHeld(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	good := says(http.StatusOK, madeUpRules(t))
	tamago := startStandInWithRules(t, true, func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) < 3 {
			keyRefused(w, r)
			return
		}
		good(w, r)
	}, aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	_, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if _, is := errors.AsType[*tamagoapi.APIKeyRefused](err); !is {
		t.Fatalf("got %v", err)
	}
	for range 2 {
		if _, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage)); err != nil {
			t.Fatal(err)
		}
	}
	if asked.Load() != 3 {
		t.Errorf("the rules were asked for %d times", asked.Load())
	}
}

func TestCloseEndsTheAskingAndTheConnection(t *testing.T) {
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), everySoon)
	waitUntil(t, "the rules are asked for again", func() bool { return tamago.rulesAsked.Load() > 2 })
	sdk.Close()
	sdk.Close()
	waitUntil(t, "the connection is closed", func() bool { return tamago.open.Load() == 0 })
	asked := tamago.rulesAsked.Load()
	time.Sleep(10 * soon)
	if again := tamago.rulesAsked.Load(); again != asked {
		t.Errorf("the rules were asked for %d more times", again-asked)
	}
}

func TestCloseEndsTheConnectionOfAnAskUnderWay(t *testing.T) {
	good := says(http.StatusOK, madeUpRules(t))
	for name, underWay := range map[string]int32{"the first ask": 1, "a later ask": 2} {
		for _, offersHTTP2 := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, HTTP/2 is offered: %v", name, offersHTTP2), func(t *testing.T) {
				t.Parallel()
				var asked atomic.Int32
				tamago := startStandInWithRules(t, offersHTTP2, func(w http.ResponseWriter, r *http.Request) {
					if asked.Add(1) == underWay {
						<-r.Context().Done()
						return
					}
					good(w, r)
				}, aPayload)
				sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), everySoon)
				waitUntil(t, "the ask is under way", func() bool { return asked.Load() == underWay })
				sdk.Close()
				waitUntil(t, "the connection is closed", func() bool { return tamago.open.Load() == 0 })
			})
		}
	}
}

func TestACallUnderWayAtCloseIsAnsweredAndThenItsConnectionCloses(t *testing.T) {
	t.Parallel()
	arrived, closed := make(chan struct{}), make(chan struct{})
	tamago := startStandIn(t, true, func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-closed
		aPayload(w, r)
	})
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	go func() {
		<-arrived
		sdk.Close()
		time.Sleep(10 * soon)
		close(closed)
	}()
	if _, err := sdk.Sensor(t.Context(), aRequest()); err != nil {
		t.Errorf("got %v", err)
	}
	waitUntil(t, "the connection is closed", func() bool { return tamago.open.Load() == 0 })
}

func TestCloseClosesConnectionsUntilNoCallCanBeUnderWay(t *testing.T) {
	const timeLimit, margin = 1500 * time.Millisecond, time.Second
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
	running := func() bool {
		var all strings.Builder
		if err := pprof.Lookup("goroutine").WriteTo(&all, 1); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(all.String(), "made-up-label")
	}
	var sdk *tamagoapi.Tamago
	pprof.Do(t.Context(), pprof.Labels("made-up-label", "made-up"), func(context.Context) {
		sdk = tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), tamagoapi.TimeLimit(timeLimit))
	})
	if _, err := sdk.PageParsingRules(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !running() {
		t.Fatal("nothing runs before Close")
	}
	closed := time.Now()
	sdk.Close()
	waitUntil(t, "nothing runs", func() bool { return !running() })
	if took := time.Since(closed); took < timeLimit+margin {
		t.Errorf("it ended after %v, and a call may still have been under way", took)
	}
}

func TestTamagoCanBePrintedWhileItAsksForTheRules(t *testing.T) {
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address), everySoon)
	defer sdk.Close()
	visit, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	callers := struct {
		tamago *tamagoapi.Tamago
		visit  *tamagoapi.Visit
	}{sdk, visit}
	waitUntil(t, "the rules are asked for again", func() bool {
		for _, form := range []string{"%s", "%q", "%+v"} {
			for _, value := range []any{sdk, visit, callers} {
				if text := fmt.Sprintf(form, value); strings.Contains(text, "made_up_abck") {
					t.Fatalf("it shows the rules: %s", text)
				}
			}
		}
		return tamago.rulesAsked.Load() > 4
	})
}

func TestTheRulesHandedToACallerAreItsOwn(t *testing.T) {
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	handed, err := sdk.PageParsingRules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	clear(handed)
	again, err := sdk.PageParsingRules(t.Context())
	if err != nil || string(again) != strings.TrimSpace(madeUpRules(t)) {
		t.Errorf("got %q and %v", again, err)
	}
}

func startVisitWith(t *testing.T, rules any, request tamagoapi.VisitRequest) error {
	t.Helper()
	text, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	tamago := startStandInWithRules(t, true, says(http.StatusOK, string(text)), aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	_, _, err = sdk.StartVisit(t.Context(), request)
	return err
}

func readRules(t *testing.T) (all, sensor map[string]any) {
	t.Helper()
	if err := json.Unmarshal([]byte(madeUpRules(t)), &all); err != nil {
		t.Fatal(err)
	}
	return all, all["protections"].(map[string]any)["sensor"].(map[string]any)
}

func TestRulesThisVersionCannotReadSayToUpdate(t *testing.T) {
	changes := map[string]func(sensor map[string]any){
		"a new rule of an unknown kind": func(sensor map[string]any) {
			sensor["made_up_rule"] = []any{map[string]any{"find": "made_up_kind"}}
		},
		"a known kind in the wrong place": func(sensor map[string]any) {
			sensor["abck"].(map[string]any)["find"] = "post"
		},
		"a number that is null": func(sensor map[string]any) {
			sensor["page_inputs"].(map[string]any)["type_values"] = map[string]any{"color": nil}
		},
		"a number with a fraction": func(sensor map[string]any) {
			sensor["page_inputs"].(map[string]any)["typed"] = 1.5
		},
		"a number in quotes": func(sensor map[string]any) {
			sensor["page_inputs"].(map[string]any)["autocomplete_values"] = map[string]any{"nickname": "7"}
		},
		"an addition that adds nothing": func(sensor map[string]any) {
			sensor["page_inputs"].(map[string]any)["later_additions"] = []any{map[string]any{"page_url": "https://www.example.com/"}}
		},
		"a pattern Go cannot read": func(sensor map[string]any) {
			sensor["script_url"].(map[string]any)["src_matches"] = "(?=made-up)"
		},
	}
	for member, choice := range map[string]string{
		"take": "script_url", "resolve_against": "script_url", "other_types": "page_inputs", "character_code_units": "page_inputs",
	} {
		changes["another "+member] = func(sensor map[string]any) {
			sensor[choice].(map[string]any)[member] = "made-up"
		}
	}
	_, whole := readRules(t)
	for rule, members := range whole {
		changes["no "+rule] = func(sensor map[string]any) { delete(sensor, rule) }
		for member := range members.(map[string]any) {
			changes["no "+member+" in "+rule] = func(sensor map[string]any) { delete(sensor[rule].(map[string]any), member) }
		}
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rules, sensor := readRules(t)
			change(sensor)
			err := startVisitWith(t, rules, aVisitRequest(aPage))
			if _, is := errors.AsType[*tamagoapi.UpdateTheSDK](err); !is {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestAnotherFormSaysToUpdateEvenWhenItLooksKnown(t *testing.T) {
	t.Parallel()
	rules, _ := readRules(t)
	rules["form"] = 2
	err := startVisitWith(t, rules, aVisitRequest(aPage))
	if _, is := errors.AsType[*tamagoapi.UpdateTheSDK](err); !is {
		t.Errorf("got %v", err)
	}
}

func TestTheLastScriptThatFitsTheRuleCounts(t *testing.T) {
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	page := `<script type="application/made-up" src="/made-up/first.js"></script>` + aPage + `<script src="/made-up/other.js"></script>`
	_, step, err := sdk.StartVisit(t.Context(), aVisitRequest(page))
	if err != nil || step != (tamagoapi.FetchScript{URL: scriptURL}) {
		t.Errorf("got %v and %v", step, err)
	}
}

func TestAProtectionThisVersionDoesNotWalkSaysToUpdate(t *testing.T) {
	t.Parallel()
	rules, sensor := readRules(t)
	rules["protections"].(map[string]any)["made_up_protection"] = sensor
	request := aVisitRequest(aPage)
	request.Protection = "made_up_protection"
	err := startVisitWith(t, rules, request)
	if _, is := errors.AsType[*tamagoapi.UpdateTheSDK](err); !is {
		t.Errorf("got %v", err)
	}
}

func TestAPageThatNamesNoScriptAddressSaysWhatIsMissing(t *testing.T) {
	t.Parallel()
	at := func(pageURL string) tamagoapi.VisitRequest {
		request := aVisitRequest(aPage)
		request.PageURL = pageURL
		return request
	}
	for name, request := range map[string]tamagoapi.VisitRequest{
		"an empty page":              aVisitRequest(""),
		"a script in a comment":      aVisitRequest("<!--" + aPage + "-->"),
		"a page too deep to read":    aVisitRequest(strings.Repeat("<div>", 600) + aPage),
		"a page of no address":       at("made-up"),
		"an address with no scheme":  at("//www.example.com/"),
		"an address of another kind": at("ftp://www.example.com/"),
	} {
		rules, _ := readRules(t)
		err := startVisitWith(t, rules, request)
		missing, is := errors.AsType[*tamagoapi.NotFoundOnPage](err)
		if !is || missing.Missing != "script_url" {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func askedOf(t *testing.T, r *http.Request) map[string]string {
	t.Helper()
	reader, err := zstd.NewReader(r.Body)
	if err != nil {
		t.Error(err)
		return nil
	}
	defer reader.Close()
	var asked map[string]string
	if err := json.NewDecoder(reader).Decode(&asked); err != nil && !errors.Is(err, io.EOF) {
		t.Error(err)
	}
	return asked
}

func TestThePageIsReadAsABrowserReadsIt(t *testing.T) {
	const plain, dated = "11,-17,18,20,-21,-22,24;", "12,-17,18,20,-21,-22,24;"
	for name, seen := range map[string]struct{ page, inputs string }{
		"no input":                         {"", ""},
		"capital letters":                  {`<INPUT TYPE="color">`, plain},
		"the first of two like attributes": {`<input type="color" type="date">`, plain},
		"text that looks like an input":    {`<!--<input type="date">--><script>'<input type="date">'</script><input type="color">`, plain},
		"inputs among bold and links":      {`<b><p><input type="color"></b><a title='<input type="date">'></a><a><input type="date"></a>`, plain + dated},
		"a formatting tag in a name":       {`<input type="color" name="<b>">`, "11,-17,18,20,-21,220,24;"},
		"bold that ends a picture":         {`<svg><b></b><script>'<input type="date">'</script></svg><input type="color">`, plain},
		"an input a table pushes out":      {`<table><tr><td><input type="color"></td></tr><input type="date"></table>`, dated + plain},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := make(chan map[string]string, 1)
			tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), func(w http.ResponseWriter, r *http.Request) {
				got <- askedOf(t, r)
				aPayload(w, r)
			})
			sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
			defer sdk.Close()
			page := seen.page + `<script type="application/made-up" src="/made-up/script.js"></script>`
			visit, step, err := sdk.StartVisit(t.Context(), aVisitRequest(page))
			if err != nil || step != (tamagoapi.FetchScript{URL: scriptURL}) {
				t.Fatalf("got %v and %v", step, err)
			}
			if _, err := visit.ScriptFetched(t.Context(), script, cookies); err != nil {
				t.Fatal(err)
			}
			asked := <-got
			if now, there := asked["page_inputs"]; !there || now != seen.inputs || asked["page_inputs_later"] != seen.inputs {
				t.Errorf("sent %q and %q", asked["page_inputs"], asked["page_inputs_later"])
			}
		})
	}
}

func TestAPageThatReopensManyTagsDoesNotHoldTheCaller(t *testing.T) {
	const limit = 5 * time.Second
	for name, start := range map[string]string{
		"in a paragraph":                "<p>%s",
		"in a select":                   "<p><select>%s</select>",
		"in the style of a picture":     "<p><svg><style>%s</style></svg>",
		"in what looks like an input":   `<p><svg><title/><g x="</title><input y=">%s">`,
		"in what looks like a tag":      `<p><svg><title/><g x="</title><g y=">%s">`,
		"after a picture's empty title": "<p><svg><title/>%s</svg>",
	} {
		t.Run(name, func(t *testing.T) {
			var different strings.Builder
			for id := range 240 {
				_, _ = fmt.Fprintf(&different, "<b id=%d>", id)
			}
			page := fmt.Sprintf(start, different.String()) + strings.Repeat("<p>x", 32_000) + aPage
			tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
			sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
			defer sdk.Close()
			started := time.Now()
			_, step, err := sdk.StartVisit(t.Context(), aVisitRequest(page))
			if held := time.Since(started); held > limit {
				t.Errorf("held the caller for %v", held)
			}
			if err != nil || step != (tamagoapi.FetchScript{URL: scriptURL}) {
				t.Errorf("got %v and %v", step, err)
			}
		})
	}
}

func TestThePayloadGoesToTheSiteLetterForLetter(t *testing.T) {
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), says(http.StatusOK, `{"payload":"<made-up> & \"payload\"","context":"made-up"}`))
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	visit, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	step, err := visit.ScriptFetched(t.Context(), script, cookies)
	if err != nil || step.(tamagoapi.SendPayload).Body != `{"made_up_member":"<made-up> & \"payload\""}` {
		t.Errorf("got %#v and %v", step, err)
	}
}

func TestAskingWhetherAVisitIsDoneAsksTamagoForNothing(t *testing.T) {
	t.Parallel()
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), aPayload)
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	visit, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := visit.ScriptFetched(t.Context(), script, cookies); err != nil {
		t.Fatal(err)
	}
	if visit.IsDone(cookies) || visit.IsDone(nil) {
		t.Error("the visit is done before the site says so")
	}
	if !visit.IsDone(map[string]string{"made_up_abck": "a made-up-done cookie"}) {
		t.Error("the visit is not done after the site says so")
	}
	if calls := tamago.calls.Load(); calls != 1 {
		t.Errorf("Tamago was asked %d times", calls)
	}
	step, err := visit.PayloadSent(t.Context(), cookies)
	contentTypeOf(t, step, err)
}

func TestAfterAFailureTheSameCallWorksAgain(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	contexts := make(chan string, 3)
	tamago := startStandInWithRules(t, true, says(http.StatusOK, madeUpRules(t)), func(w http.ResponseWriter, r *http.Request) {
		contexts <- askedOf(t, r)["context"]
		if calls.Add(1) == 2 {
			keyRefused(w, r)
			return
		}
		aPayload(w, r)
	})
	sdk := tamagoapi.NewTamago(apiKey, tamagoapi.Address(tamago.address))
	defer sdk.Close()
	visit, _, err := sdk.StartVisit(t.Context(), aVisitRequest(aPage))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := visit.ScriptFetched(t.Context(), script, cookies); err != nil {
		t.Fatal(err)
	}
	withoutOne := maps.Clone(cookies)
	delete(withoutOne, "made_up_bm_sz")
	_, err = visit.PayloadSent(t.Context(), withoutOne)
	if missing, is := errors.AsType[*tamagoapi.NotFoundOnPage](err); !is || missing.Missing != "bm_sz" {
		t.Errorf("got %v", err)
	}
	_, err = visit.PayloadSent(t.Context(), cookies)
	if _, is := errors.AsType[*tamagoapi.APIKeyRefused](err); !is {
		t.Errorf("got %v", err)
	}
	if _, err := visit.PayloadSent(t.Context(), cookies); err != nil {
		t.Error(err)
	}
	close(contexts)
	var sent []string
	for context := range contexts {
		sent = append(sent, context)
	}
	if !slices.Equal(sent, []string{"", "made-up context", "made-up context"}) {
		t.Errorf("sent the contexts %q", sent)
	}
}
