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
