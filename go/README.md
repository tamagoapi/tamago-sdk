# Tamago SDK for Go

Walk a sensor visit with [Tamago](https://tamagoapi.com), from the page to the
last payload, or get one payload with one call. Your own code makes every
request to the site.

```sh
go get github.com/tamagoapi/tamago-sdk/go
```

Version 0.1.1 covers sensor only. The other protections follow in later versions.
Tested on Go 1.26 and Go 1.27.

## Walk a visit

Make an API key on your dashboard, and put the site on your allow list. Then
fetch the page and hand it over. Each step says what to do next, until `Done`.
Hand over the cookies as you hold them after each of the site's answers.

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"

	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

const (
	pageURL      = "https://www.example.com/"
	userAgent    = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"
	mostPayloads = 5
)

func main() {
	tamago := tamagoapi.NewTamago(os.Getenv("TAMAGO_API_KEY"))
	defer tamago.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		log.Fatal(err)
	}
	payloads, err := walkAVisit(context.Background(), tamago, &http.Client{Jar: jar})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("The visit is done after %d payloads.\n", payloads)
}

func walkAVisit(ctx context.Context, tamago *tamagoapi.Tamago, site *http.Client) (int, error) {
	page, _, err := askTheSite(ctx, site, "GET", pageURL, "", "")
	if err != nil {
		return 0, err
	}
	visit, step, err := tamago.StartVisit(ctx, tamagoapi.VisitRequest{
		Protection: "sensor",
		PageURL:    pageURL,
		Page:       page,
		UserAgent:  userAgent,
		IP:         "203.0.113.7",
	})
	for payloads := 0; err == nil; {
		switch next := step.(type) {
		case tamagoapi.FetchScript:
			script, cookies, asked := askTheSite(ctx, site, "GET", next.URL, "", "")
			if asked != nil {
				return payloads, asked
			}
			step, err = visit.ScriptFetched(ctx, script, cookies)
		case tamagoapi.SendPayload:
			payloads++
			_, cookies, asked := askTheSite(ctx, site, next.Method, next.URL, next.ContentType, next.Body)
			if asked != nil {
				return payloads, asked
			}
			if payloads >= mostPayloads && !visit.IsDone(cookies) {
				return payloads, errors.New("the site still asks for more payloads")
			}
			step, err = visit.PayloadSent(ctx, cookies)
		case tamagoapi.Done:
			return payloads, nil
		default:
			return payloads, fmt.Errorf("this caller does not know the step %T", next)
		}
	}
	return 0, err
}

func askTheSite(ctx context.Context, site *http.Client, method, address, contentType, body string) (string, map[string]string, error) {
	request, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	request.Header.Set("User-Agent", userAgent)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	answer, err := site.Do(request)
	if err != nil {
		return "", nil, err
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		return "", nil, err
	}
	if answer.StatusCode >= 400 {
		return "", nil, fmt.Errorf("the site answers with status %d", answer.StatusCode)
	}
	cookies := map[string]string{}
	for _, cookie := range site.Jar.Cookies(answer.Request.URL) {
		cookies[cookie.Name] = cookie.Value
	}
	return string(text), cookies, nil
}
```

- Sensor needs `IP`, even though Go lets you leave it out: without it Tamago
  answers `bad_request`. It is the public address the site sees you at, the
  proxy's when you use one. The one here is made up: make yours a setting of your
  program.
- Each payload uses one of your requests, and the SDK never ends a visit by
  itself. Set your own limit, as `mostPayloads` does here.
- `PayloadSent` asks for the next payload unless the visit is done. At your limit,
  ask `IsDone` first: it uses none of your requests. Version 0.1.0 does not
  have it.
- After a failure, you can make the same call on the visit again.
- Keep the `default` in your `switch`, because a later version can add a step.
- One visit is for one caller at a time.

## Get a payload

For a caller that reads the site's pages itself. Hand over what your code read
from the page. `IP` is needed here too: the public address the site sees you at.
Every value below is made up.

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

func main() {
	tamago := tamagoapi.NewTamago(os.Getenv("TAMAGO_API_KEY"))

	answer, err := tamago.Sensor(context.Background(), tamagoapi.SensorRequest{
		PageURL:         "https://www.example.com/",
		UserAgent:       "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
		Abck:            "the value of the cookie _abck",
		BmSz:            "the value of the cookie bm_sz",
		IP:              "203.0.113.7",
		ScriptURL:       "https://www.example.com/made-up/script.js",
		Script:          "the whole script, as the site served it",
		PageInputs:      "11,-17,18,20,97,197,24;",
		PageInputsLater: "11,-17,18,20,97,197,24;",
	})

	var notAllowed *tamagoapi.SiteNotOnAllowList
	if errors.As(err, &notAllowed) {
		log.Fatal("Put the site on your allow list first.")
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer.Payload)
}
```

The answer also has `Context`. For the next payload of the same visit, send
`PageURL`, `UserAgent`, the two cookies as they are then, `IP` and that
`Context`.

## The calls

| Call | What it does |
|---|---|
| `NewTamago` | Takes the API key and opens the connection. `TimeLimit` changes the 30 seconds one call may take. Make one and use it everywhere: many callers may share it |
| `StartVisit` | Reads the page you fetched, and gives a visit and its first step |
| `ScriptFetched`, on a visit | Gets the first payload, and gives the next step |
| `PayloadSent`, on a visit | Gives the next step: another payload, or `Done` |
| `Sensor` | Gets a payload |
| `Preload` | Hands Tamago a script ahead of time. When it returns, the script is ready |
| `Usage` | Gives the remaining requests, and the used ones for each vendor |
| `PageParsingRules` | Gives the page-parsing rules as Tamago served them |
| `Close` | Stops asking for the page-parsing rules, and closes the connection when no call uses it. Call it after your last call |

Each call that asks Tamago takes a context first, and ends when that context
ends.

## What it does by itself

- It keeps one connection open for every call, and opens a new one after it
  has closed.
- It sends the script hash first, and the whole script only when Tamago asks
  for it.
- It squeezes what it sends.
- When Tamago is busy, it waits and tries again, within your time limit. It
  tries again on no other failure.
- It asks for the page-parsing rules when you make `Tamago`, and every five
  minutes after that until you call `Close`. The next visit uses the new rules,
  with no restart. No call waits for newer ones.
- It writes no log. Printing `Tamago`, a visit, a step, a request or a failure
  shows no API key, cookie, page or script. One exception: when you keep a
  request in an unexported field of your own struct, `%+v` on that struct prints
  all of it.

## Failures

Each failure has a type of its own, such as `Busy` or `OutOfRequests`, and the
example shows how to find one. [The list of failures](https://github.com/tamagoapi/tamago-sdk/blob/main/NAMES.md#failures) says
when each arrives. Those with a status there have `Code`, `Message` and
`Status`, and so has `Other`. `Busy` has `RetryAfter`. When your context ends a
call, the failure also holds that context's error.

`NotFoundOnPage` names in `Missing` the rule that finds nothing on the page or
in your cookies. `UpdateTheSDK` means that this version cannot read the rules
of the protection you asked for. The other calls go on working.
