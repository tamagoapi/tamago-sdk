package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const casesFolder = ".."

func standIn(wrong ...string) Language {
	return Language{Run: append([]string{filepath.Join(builtStandIn, "stand-in")}, wrong...), Passes: []string{"sensor calls", "sensor visits", "utmvc calls", "utmvc visits", "reese84 calls", "reese84 visits"}}
}

var builtStandIn string

func TestMain(m *testing.M) {
	os.Exit(func() int {
		folder, err := os.MkdirTemp("", "stand-in-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(folder)
		builtStandIn = folder
		build := Language{Build: []string{"go", "build", "-o", filepath.Join(folder, "stand-in"), "./stand-in"}}
		if err := build.build(casesFolder); err != nil {
			panic(err)
		}
		return m.Run()
	}())
}

func TestTheStandInPassesEveryCase(t *testing.T) {
	t.Parallel()
	cases := allCases(t)
	said, passed := playsAll(t, standIn(), cases)
	if !passed || strings.Count(said, ": passes\n") != 2*len(cases) {
		t.Fatalf("not every case passes over both protocols:\n%s", said)
	}
}

func TestAWrongCallerIsCaught(t *testing.T) {
	for _, wrong := range []struct{ does, in, over, difference string }{
		{"sends the whole script first", "sensor/known-script-hash", "HTTP/2", "request 1, POST /v1/sensor, body: `script_hash` is missing"},
		{"sends the whole script first", "sensor/known-script-hash", "HTTP/2", "request 1, POST /v1/sensor, body: `script` is not in the case"},
		{"opens a connection for each request", "sensor/unknown-script-hash", "HTTP/2", "opens 5 connections, and 1 is enough"},
		{"opens a connection for each request", "sensor/unknown-script-hash", "HTTP/1.1", "opens 5 connections, and 2 is enough"},
		{"opens a connection for each call", "sensor/unknown-script-hash", "HTTP/1.1", "request 2, POST /v1/sensor: sent on a new connection, although the one before was free"},
		{"never opens a connection again", "sensor/connection-ends-between-calls", "HTTP/2", "call 2, sensor: hands back {\"failure\":\"no_answer\"}"},
		{"gives another API key", "sensor/usage", "HTTP/2", "request 2, GET /v1/usage, header: `x-api-key` is \"another made-up API key\", and the case lists \"made-up API key\""},
		{"asks for no form of the rules", "sensor/usage", "HTTP/2", "rules request 1: got GET /v1/page-parsing-rules"},
		{"asks for the rules twice", "sensor/usage", "HTTP/2", "rules request 2: the case lists 1"},
		{"calls its JSON text", "sensor/usage", "HTTP/2", "request 1, POST /v1/sensor, header: `content-type` is \"text/plain\", not application/json"},
		{"names a form for no body", "sensor/usage", "HTTP/2", "request 2, GET /v1/usage, header: `content-type` with \"application/json\" is not in the case"},
		{"asks for a page", "sensor/usage", "HTTP/2", "request 2, GET /v1/usage, header: `accept` with \"text/html\" is not in the case"},
		{"sends a body where none belongs", "sensor/usage", "HTTP/2", "request 2, GET /v1/usage: has a body, and the case lists none"},
		{"stays on HTTP/1.1", "sensor/known-script-hash", "HTTP/2", "asks over HTTP/1.1 although Tamago offers HTTP/2"},
		{"does not squeeze", "sensor/known-script-hash", "HTTP/2", "request 1, POST /v1/sensor: the body is not squeezed with zstd"},
		{"does not squeeze", "sensor/known-script-hash", "HTTP/2", "request 1, POST /v1/sensor, header: `content-encoding` is \"\", not zstd"},
		{"calls every failure bad_request", "sensor/failures", "HTTP/2", "call 1, sensor: hands back {\"failure\":\"bad_request\",\"message\":\"API key refused.\",\"status\":401}, and the case lists {\"failure\":\"api_key_refused\",\"message\":\"API key refused.\",\"status\":401}"},
		{"tries a lost answer again", "sensor/no-answer", "HTTP/2", "request 3, POST /v1/sensor: the case lists 2"},
		{"tries every failure again", "sensor/by-hand/unknown-code", "HTTP/2", "request 2, POST /v1/sensor: the case lists 1"},
		{"sends a header of its own", "sensor/usage", "HTTP/2", "request 2, GET /v1/usage, header: `x-made-up-computer` with \"made-up\" is not in the case"},
		{"sends a header of its own", "sensor/usage", "HTTP/2", "rules request 1, header: `x-made-up-computer` with \"made-up\" is not in the case"},
		{"sends a field of its own", "sensor/preload", "HTTP/2", "request 1, POST /v1/preload, body: `made_up_field` is not in the case"},
		{"asks a busy Tamago too soon", "sensor/by-hand/busy-with-retry-after", "HTTP/2", "seconds after `busy`, before 5 have passed"},
		{"asks a busy Tamago too soon", "sensor/busy-without-retry-after", "HTTP/2", "seconds after `busy`, before 1 have passed"},
		{"asks a busy Tamago too late", "sensor/busy-without-retry-after", "HTTP/2", "seconds after `busy`, and 1 are enough"},
		{"takes 0 seconds as a time", "sensor/by-hand/busy-that-names-zero-seconds", "HTTP/2", "seconds after `busy`, before 1 have passed"},
		{"takes 0 seconds as a time", "sensor/by-hand/busy-that-names-zero-seconds", "HTTP/2", "request 3, POST /v1/sensor, body: `script` is missing"},
		{"hands 0 seconds on", "sensor/by-hand/busy-that-names-zero-seconds", "HTTP/2", "call 2, sensor: hands back {\"failure\":\"busy\",\"message\":\"Busy, try again later.\",\"retry_after\":0,\"status\":503}"},
		{"asks for the rules too often", "sensor/visit-changed-rule", "HTTP/2", "seconds after Tamago was made, sooner than every 1"},
		{"asks for the rules again when they fail", "sensor/visit-rules-address-fails", "HTTP/2", "seconds after Tamago was made, sooner than every 1"},
		{"tells about the computer", "sensor/usage", "HTTP/2", "request 2, GET /v1/usage, header: `user-agent` with \"tamagoapi/1.0 (made-up computer)\" is not in the case"},
		{"tries every failure again", "sensor/failures", "HTTP/2", "request 2, POST /v1/sensor, body: `ip` is not in the case"},
		{"sends the whole script again after a wait", "sensor/by-hand/busy-with-retry-after", "HTTP/2", "request 3, POST /v1/sensor, body: `script_hash` is missing"},
		{"forgets the script when busy", "sensor/busy-without-retry-after", "HTTP/2", "request 3, POST /v1/sensor, body: `script` is missing"},
		{"waits before it hands busy on", "sensor/by-hand/busy-for-longer-than-the-time-limit", "HTTP/2", "after Tamago's last answer, not at once"},
		{"sends the input lists each time", "sensor/visit-input-lists", "HTTP/2", "request 2, POST /v1/sensor, body: `page_inputs_later` is not in the case"},
		{"lets a line break through", "sensor/visit-address-with-a-line-break", "HTTP/2", "call 1, start_visit: hands back {\"step\":\"fetch_script\",\"url\":\"https://www.example.com/made-up/second.js\"}"},
		{"counts letters, not UTF-16 code units", "sensor/visit-names-outside-plain-english", "HTTP/2", "body: `page_inputs` is \"11,-17,18,20,233,128834,24;\""},
		{"keeps its first rules", "sensor/visit-changed-rule", "HTTP/2", "call 2, start_visit: hands back {\"step\":\"fetch_script\",\"url\":\"https://www.example.com/made-up/script.js\"}"},
		{"stops at a kind of another protection", "sensor/visit-unknown-kind-elsewhere", "HTTP/2", "call 1, start_visit: hands back {\"failure\":\"update_the_sdk\"}"},
		{"fetches the script itself", "sensor/visit-to-done", "HTTP/2", "opens a connection past Tamago: CONNECT www.example.com:443"},
		{"sends the script hash of any protection", "utmvc/payload", "HTTP/2", "request 1, POST /v1/utmvc, body: `script_hash` is not in the case"},
		{"sends the script hash of any protection", "utmvc/payload", "HTTP/2", "request 1, POST /v1/utmvc, body: `script` is missing"},
		{"sends a field of its own", "utmvc/payload", "HTTP/2", "request 1, POST /v1/utmvc, body: `made_up_field` is not in the case"},
		{"does not squeeze", "utmvc/payload", "HTTP/2", "request 1, POST /v1/utmvc: the body is not squeezed with zstd"},
		{"calls every failure bad_request", "utmvc/failures", "HTTP/2", "call 4, utmvc: hands back {\"failure\":\"bad_request\",\"message\":\"Script not handled.\",\"status\":422}"},
		{"tries every failure again", "utmvc/failures", "HTTP/2", "request 5, POST /v1/utmvc: the case lists 4"},
		{"tries a lost answer again", "utmvc/no-answer", "HTTP/2", "request 3, POST /v1/utmvc: the case lists 2"},
		{"leaves out a cookie", "utmvc/visit-several-cookies", "HTTP/2", "body: `session_ids` is [\"made-up-session-b\",\"made-up-session-c\"], and the case lists [\"made-up-session-b\",\"made-up-session-c\",\"made-up-session-a\"]"},
		{"sends every cookie", "utmvc/visit-several-cookies", "HTTP/2", "body: `session_ids` is [\"made-up-session-b\",\"made-up-visitor\",\"made-up-session-c\",\"made-up-other-session\",\"made-up-session-a\"]"},
		{"sorts the cookies", "utmvc/visit-several-cookies", "HTTP/2", "body: `session_ids` is [\"made-up-session-c\",\"made-up-session-a\",\"made-up-session-b\"]"},
		{"does not count the cookies", "utmvc/visit-without-the-cookies", "HTTP/2", "request 1, POST /v1/utmvc: the case lists 0"},
		{"does not count the cookies", "utmvc/visit-too-few-and-too-many-cookies", "HTTP/2", "request 2, POST /v1/utmvc: the case lists 0"},
		{"forgets the request after the cookie", "utmvc/visit-to-the-cookie", "HTTP/2", "call 2, script_fetched: hands back {\"name\":\"made_up_payload\",\"step\":\"set_cookie\",\"value\":\"made-up payload 1\"}, and the case lists {\"name\":\"made_up_payload\",\"step\":\"set_cookie\",\"then_fetch\":{"},
		{"leaves the number to the caller", "utmvc/visit-to-the-cookie", "HTTP/2", "call 2, script_fetched: the number in the address of `then_fetch` is \"{javascript_math_random}\", not written as JavaScript writes one drawn at random"},
		{"writes the number with an exponent", "utmvc/visit-to-the-cookie", "HTTP/2", "not written as JavaScript writes one drawn at random"},
		{"uses one number for every visit", "utmvc/visit-second-page", "HTTP/2", "call 4, script_fetched: the number in the address of `then_fetch` is the one of a visit before"},
		{"sends the whole script again after a wait", "reese84/unknown-script-hash", "HTTP/2", "request 4, POST /v1/reese84, body: `script_hash` is missing"},
		{"forgets the script when busy", "reese84/busy-without-retry-after", "HTTP/2", "request 3, POST /v1/reese84, body: `script` is missing"},
		{"asks a busy Tamago too soon", "reese84/unknown-script-hash", "HTTP/2", "seconds after `busy`, before 5 have passed"},
		{"asks a busy Tamago too soon", "reese84/busy-without-retry-after", "HTTP/2", "seconds after `busy`, before 1 have passed"},
		{"asks for a second payload by itself", "reese84/visit-to-the-cookie", "HTTP/2", "POST /v1/reese84: the case lists"},
		{"sends a field of its own", "reese84/known-script-hash", "HTTP/2", "request 1, POST /v1/reese84, body: `made_up_field` is not in the case"},
		{"sends the whole script first", "reese84/known-script-hash", "HTTP/2", "request 1, POST /v1/reese84, body: `script_hash` is missing"},
		{"does not squeeze", "reese84/known-script-hash", "HTTP/2", "request 1, POST /v1/reese84: the body is not squeezed with zstd"},
		{"calls every failure bad_request", "reese84/failures", "HTTP/2", "call 1, reese84: hands back {\"failure\":\"bad_request\""},
		{"tries every failure again", "reese84/failures", "HTTP/2", "POST /v1/reese84: the case lists"},
	} {
		t.Run(wrong.does+"/"+wrong.in+" over "+strings.ReplaceAll(wrong.over, "/", " "), func(t *testing.T) {
			t.Parallel()
			said, passed := playsAll(t, standIn(wrong.does), theCase(t, wrong.in))
			place := wrong.in + " over " + wrong.over + ": FAILS\n"
			_, after, named := strings.Cut(said, place)
			differences, _, _ := strings.Cut(after, "\n: ")
			if passed || !named || !strings.Contains(differences, wrong.difference) {
				t.Fatalf("wanted %q under %q, and the runner said:\n%s", wrong.difference, place, said)
			}
		})
	}
}

func TestAProgramThatBreaksItsWordIsCaught(t *testing.T) {
	for _, program := range []struct{ in, script, difference string }{
		{"sensor/known-script-hash", "exit 0", "starting: the program does not say that it is ready"},
		{"sensor/known-script-hash", "echo '{}'; cat > /dev/null", "starting: hands back {}, and the case lists {\"ready\":true}"},
		{"sensor/known-script-hash", "echo '{\"ready\":true}'; read -r line", "making Tamago: hands nothing back"},
		{"sensor/known-script-hash", "echo '{\"ready\":true}'; read -r line; echo hello", "making Tamago: the program prints a line that is not"},
		{"sensor/known-script-hash", "echo '{\"ready\":true}'; read -r line; echo '{}'; read -r line; echo '{}'; echo '{}'; cat > /dev/null", "the program prints one line too many"},
		{"sensor/known-script-hash", "echo '{\"ready\":true}'; read -r line; echo '{}'; echo made-up reason >&2; exit 3", "the program ends with exit status 3: made-up reason"},
		{"sensor/known-script-hash", "echo '{\"ready\":true}'; while read -r line; do echo '{}'; done", "request 1, POST /v1/sensor: never sent"},
		{"sensor/visit-the-rules-as-served", "echo '{\"ready\":true}'; while read -r line; do echo '{}'; done", "rules request 1: never sent"},
		{"sensor/known-script-hash", "echo '{\"ready\":true}'; while read -r line; do echo '{}'; done; exec sleep 60", "the program does not end after the last call"},
	} {
		t.Run(program.difference, func(t *testing.T) {
			t.Parallel()
			said, passed := playsAll(t, Language{Run: []string{"sh", "-c", program.script}}, theCase(t, program.in))
			if passed || !strings.Contains(said, program.difference) {
				t.Fatalf("wanted %q, and the runner said:\n%s", program.difference, said)
			}
		})
	}
}

func TestAWrongCallerThatStartsSlowlyIsCaught(t *testing.T) {
	t.Parallel()
	slow := Language{Run: []string{"sh", "-c", `sleep 3; exec "$0" "$1"`, filepath.Join(builtStandIn, "stand-in"), "asks for the rules too often"}}
	said, passed := playsAll(t, slow, theCase(t, "sensor/visit-changed-rule"))
	if passed || strings.Count(said, "sooner than every 1") < 2 {
		t.Fatalf("the runner said:\n%s", said)
	}
}

func TestAResultAfterTheTimeLimitIsCaught(t *testing.T) {
	t.Parallel()
	language := Language{Run: []string{"sh", "-c", "echo '{\"ready\":true}'; read -r line; echo '{}'; read -r line; sleep 4; echo '{}'; cat"}}
	said, passed := playsAll(t, language, theCase(t, "sensor/busy-again-and-again"))
	if passed || !strings.Contains(said, "longer than the time limit of 2.9") {
		t.Fatalf("the runner said:\n%s", said)
	}
}

func TestOnlyAPlayTheMachineMadeLateIsPlayedAgain(t *testing.T) {
	passes, late := outcome{waited: time.Hour}, outcome{differences: []string{"late"}, waited: waitThatMakesAPlayLate}
	onTime := outcome{differences: []string{"on time"}, waited: waitThatMakesAPlayLate - 1}
	tooSoon := outcome{differences: []string{"too soon"}, tooSoon: true, waited: time.Hour}
	for name, listed := range map[string]struct {
		plays         []outcome
		played, again int
		passes        bool
	}{
		"a pass counts, however late":              {[]outcome{passes}, 1, 0, true},
		"a difference on time counts at once":      {[]outcome{onTime, passes}, 1, 0, false},
		"a request too soon counts, however late":  {[]outcome{tooSoon, passes}, 1, 0, false},
		"a late difference is played again":        {[]outcome{late, late, passes}, 3, 2, true},
		"a difference on time ends the late plays": {[]outcome{late, onTime, passes}, 2, 1, false},
		"a caller that is late every time fails":   {slices.Repeat([]outcome{late}, mostPlays+1), mostPlays, mostPlays - 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			played := 0
			last, again, err := playUntilItCounts(func() (outcome, error) {
				played++
				return listed.plays[played-1], nil
			})
			if err != nil || played != listed.played || len(again) != listed.again || (len(last.differences) == 0) != listed.passes {
				t.Fatalf("played %d times, %d of them again, and ended with %v, %v", played, len(again), last, err)
			}
		})
	}
}

func TestTooSoonIsCertainOnlyWhileThePlayIsInStep(t *testing.T) {
	busy := Exchange{AnswersWith: "busy_without_retry_after", Answer: &notInTheCase}
	for name, listed := range map[string]struct {
		does    func(asksACall, asksForTheRules func(), tamago *Tamago)
		certain bool
	}{
		"a call asks a busy Tamago at once": {func(asksACall, _ func(), tamago *Tamago) {
			tamago.startsACall()
			asksACall()
			asksACall()
		}, true},
		"a call follows one that gave up": {func(asksACall, _ func(), tamago *Tamago) {
			tamago.startsACall()
			asksACall()
			tamago.endsACall(false)
			tamago.startsACall()
			asksACall()
			asksACall()
		}, false},
		"a call follows one that got what the case lists": {func(asksACall, _ func(), tamago *Tamago) {
			tamago.startsACall()
			asksACall()
			tamago.endsACall(true)
			tamago.startsACall()
			asksACall()
		}, false},
		"the rules are asked for twice between calls": {func(_, asksForTheRules func(), _ *Tamago) {
			asksForTheRules()
			asksForTheRules()
		}, true},
		"a call without rules asks for them itself": {func(_, asksForTheRules func(), tamago *Tamago) {
			asksForTheRules()
			tamago.startsACall()
			asksForTheRules()
			tamago.endsACall(true)
			asksForTheRules()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			tamago := &Tamago{rulesEvery: time.Minute, calls: []Exchange{busy, busy, busy}}
			tamago.isMadeNow()
			asksACall := func() {
				tamago.answerACall(httptest.NewRequest("POST", "/", nil), nil, time.Now())
				tamago.lastCallAnswered = time.Now()
			}
			asksForTheRules := func() {
				tamago.answerWithRules(httptest.NewRequest("GET", rulesPath, nil), nil, time.Now())
			}
			listed.does(asksACall, asksForTheRules, tamago)
			if certain := tamago.wasAskedTooSoon(); certain != listed.certain {
				t.Fatalf("certain: %v, after %v", certain, tamago.allDifferences())
			}
		})
	}
}

func TestAPlayCountsItsOwnWaits(t *testing.T) {
	began := time.Now()
	allBefore := func(seen waits, _ int) error {
		seen["runner"] = time.Hour
		return nil
	}
	allTheTime := func(seen waits, _ int) error {
		seen["program"] = time.Since(began)
		return nil
	}
	for name, listed := range map[string]struct {
		script        string
		look          look
		least, atMost time.Duration
	}{
		"not those before a program that fails at its start":  {"exit 0", allBefore, 0, 0},
		"not those before a program that answers wrongly":     {"echo '{\"ready\":true}'; while read -r line; do echo '{}'; done", allBefore, 0, 0},
		"also those of a program that does not end by itself": {"echo '{\"ready\":true}'; while read -r line; do echo '{}'; done; exec sleep 60", allTheTime, longestEnding, time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			trust, err := newTrust(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			got, err := play(theCase(t, "sensor/known-script-hash")[0], Language{Run: []string{"sh", "-c", listed.script}}, casesFolder, true, trust, listed.look)
			if err != nil || len(got.differences) == 0 || got.waited < listed.least || got.waited > listed.atMost {
				t.Fatalf("waited %v, %v, with %v", got.waited, err, got.differences)
			}
		})
	}
}

func TestAWaitCountsAlsoOnceItsThreadHasEnded(t *testing.T) {
	process := t.TempDir()
	thread := func(name, schedstat string) {
		if err := os.MkdirAll(filepath.Join(process, "task", name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(process, "task", name, "schedstat"), []byte(schedstat), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seen := waits{}
	look := func(wanted time.Duration) {
		t.Helper()
		if err := seen.lookAt(process); err != nil || seen.total() != wanted {
			t.Fatalf("wanted %v, got %v, %v", wanted, seen.total(), err)
		}
	}
	thread("1", "5 100 1\n")
	thread("2", "5 7000 1\n")
	look(7100)
	if err := os.RemoveAll(filepath.Join(process, "task", "2")); err != nil {
		t.Fatal(err)
	}
	thread("1", "5 400 1\n")
	look(7400)
}

func TestACallerKeptWaitingForAProcessorIsPlayedAgain(t *testing.T) {
	t.Parallel()
	starved := filepath.Join(t.TempDir(), "starved")
	language := Language{Run: []string{"sh", "-c", `
		mkdir "$1/$$" 2> /dev/null
		if [ "$(ls "$1" | wc -l)" -gt 2 ]; then exec "$0"; fi
		echo '{"ready":true}'; read -r line; echo '{}'; read -r line
		one=$(taskset -cp $$ | sed 's/.*[ ,-]//')
		taskset -cp "$one" $$ > /dev/null
		for each in 1 2 3 4; do timeout 3 sh -c 'while :; do :; done' > /dev/null & done
		turns=0; while [ $turns -lt 60000 ]; do turns=$((turns + 1)); done
		echo '{}'; cat > /dev/null`, filepath.Join(builtStandIn, "stand-in"), starved}}
	if err := os.Mkdir(starved, 0o700); err != nil {
		t.Fatal(err)
	}
	said, passed := playsAll(t, language, theCase(t, "sensor/known-script-hash"))
	if !passed || strings.Count(said, "played again, after ") != 2 {
		t.Fatalf("the runner said:\n%s", said)
	}
}

func TestAPartALanguageDoesNotPassIsNamed(t *testing.T) {
	t.Parallel()
	language := standIn()
	language.Passes = []string{"sensor calls"}
	cases := append(theCase(t, "sensor/usage"), theCase(t, "sensor/visit-to-done")...)
	said, passed := playsAll(t, language, cases)
	if !passed || !strings.Contains(said, "sensor/visit-to-done: not built yet\n") || !strings.Contains(said, "2 pass, 0 fail, 1 not built yet") {
		t.Fatalf("the runner said:\n%s", said)
	}
	language.Passes = []string{"sensor call"}
	if _, err := playEveryCase(new(strings.Builder), casesFolder, "", language, cases); err == nil {
		t.Fatal("a part that has no case was taken")
	}
}

func TestACaseThatDisagreesWithItselfIsRefused(t *testing.T) {
	for _, change := range []struct{ in, from, to, reason string }{
		{"sensor/visit-to-done", "Script = 1;\",\n        \"cookies\"", "Script = 2;\",\n        \"cookies\"", "call 2: the caller hands on something the site did not serve"},
		{"sensor/visit-to-done", `"set-cookie": "made_up_abck=made-up-abck-2"`, `"set-cookie": "made_up_abck=another"`, "call 3: the caller hands on the cookies"},
		{"sensor/visit-to-done", `"url": "https://www.example.com/made-up/script.js",`, `"url": "https://www.example.com/another.js",`, "call 3: the site is asked"},
		{"sensor/visit-to-done", `"shows"`, `"show"`, "unknown field"},
		{"sensor/visit-to-done", `"answers_with": "payload"`, `"answers_with": "no_answer"`, "request 3 has no answer, or one too many"},
		{"sensor/visit-page-without-the-script", `"calls": "start_visit"`, `"calls": "usage"`, "the site has 1 requests, and the caller makes 0"},
		{"sensor/connection-ends-between-calls", `"the_connection_ends"`, `"the_connection_end"`, "`then` is not known"},
		{"utmvc/visit-to-the-cookie", `"cookie": "made_up_session_1=made-up-session-1; `, `"cookie": "`, "call 2, `then_fetch`: the site is asked"},
		{"utmvc/visit-to-the-cookie", `"value": "made-up-session-2"`, `"value": "another"`, "call 2: the caller hands on the cookies"},
		{"utmvc/visit-to-the-cookie", `"then_fetch": {`, `"then_get": {`, "the site has 3 requests, and the caller makes 2"},
		{"reese84/visit-to-the-cookie", `"answer": "{\"made_up_value\"`, `"answer": "{\"made_up_other\"`, "call 3: the caller hands on something the site did not serve"},
	} {
		t.Run(change.reason, func(t *testing.T) {
			text, err := os.ReadFile(filepath.Join(casesFolder, change.in+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(text), change.from) {
				t.Fatalf("the case has no %s", change.from)
			}
			folder := t.TempDir()
			if err := os.Mkdir(filepath.Join(folder, "sensor"), 0o700); err != nil {
				t.Fatal(err)
			}
			changed := strings.Replace(string(text), change.from, change.to, 1)
			if err := os.WriteFile(filepath.Join(folder, "sensor", "changed.json"), []byte(changed), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := readCases(folder); err == nil || !strings.Contains(err.Error(), change.reason) {
				t.Fatalf("wanted %q, got %v", change.reason, err)
			}
		})
	}
}

func allCases(t *testing.T) []Case {
	t.Helper()
	cases, err := readCases(casesFolder)
	if err != nil {
		t.Fatal(err)
	}
	return cases
}

func theCase(t *testing.T, name string) []Case {
	t.Helper()
	for _, c := range allCases(t) {
		if c.Name == name {
			return []Case{c}
		}
	}
	t.Fatalf("there is no case %s", name)
	return nil
}

func playsAll(t *testing.T, language Language, cases []Case) (string, bool) {
	t.Helper()
	if len(cases) == 1 {
		language.Passes = []string{cases[0].Part}
	}
	var said strings.Builder
	passed, err := playEveryCase(&said, casesFolder, "", language, cases)
	if err != nil {
		t.Fatal(err)
	}
	return said.String(), passed
}
