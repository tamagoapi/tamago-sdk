package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

const (
	pageURL   = "https://www.example.com/"
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"
)

func main() {
	ctx := context.Background()
	tamago := tamagoapi.NewTamago(os.Getenv("TAMAGO_API_KEY"))
	defer tamago.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		log.Fatal(err)
	}
	site := &http.Client{Jar: jar}

	if err := preloadTheScript(ctx, tamago, site); err != nil {
		log.Fatal(err)
	}
	seconds, err := walkAVisit(ctx, tamago, site)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("The cookie is set. Its renewal is due in %d s.\n", seconds)

	time.Sleep(time.Duration(seconds) * time.Second)
	if _, err := walkAVisit(ctx, tamago, site); err != nil {
		log.Fatal(err)
	}
	fmt.Println("The cookie is renewed.")
}

func startAVisit(ctx context.Context, tamago *tamagoapi.Tamago, site *http.Client) (*tamagoapi.Visit, tamagoapi.Step, error) {
	page, err := askTheSite(ctx, site, "GET", pageURL, "", "")
	if err != nil {
		return nil, nil, err
	}
	return tamago.StartVisit(ctx, tamagoapi.VisitRequest{
		Protection: "reese84",
		PageURL:    pageURL,
		Page:       page,
		UserAgent:  userAgent,
	})
}

func preloadTheScript(ctx context.Context, tamago *tamagoapi.Tamago, site *http.Client) error {
	_, step, err := startAVisit(ctx, tamago, site)
	if err != nil {
		return err
	}
	fetch, is := step.(tamagoapi.FetchScript)
	if !is {
		return fmt.Errorf("this caller does not know the step %T", step)
	}
	script, err := askTheSite(ctx, site, "GET", fetch.URL, "", "")
	if err != nil {
		return err
	}
	return tamago.Preload(ctx, tamagoapi.PreloadRequest{Protection: "reese84", PageURL: pageURL, Script: script})
}

func walkAVisit(ctx context.Context, tamago *tamagoapi.Tamago, site *http.Client) (int64, error) {
	address, err := url.Parse(pageURL)
	if err != nil {
		return 0, err
	}
	visit, step, err := startAVisit(ctx, tamago, site)
	for err == nil {
		switch next := step.(type) {
		case tamagoapi.FetchScript:
			script, asked := askTheSite(ctx, site, "GET", next.URL, "", "")
			if asked != nil {
				return 0, asked
			}
			step, err = visit.ScriptFetched(ctx, script, nil)
		case tamagoapi.SendPayload:
			answer, asked := askTheSite(ctx, site, next.Method, next.URL, next.ContentType, next.Body)
			if asked != nil {
				return 0, asked
			}
			step, err = visit.PayloadSentWithAnswer(answer)
		case tamagoapi.SetCookie:
			site.Jar.SetCookies(address, []*http.Cookie{{Name: next.Name, Value: next.Value, Domain: next.Domain, Path: "/"}})
			if next.RenewInSeconds == 0 {
				return 0, errors.New("the site named no time to renew")
			}
			return next.RenewInSeconds, nil
		default:
			return 0, fmt.Errorf("this caller does not know the step %T", next)
		}
	}
	return 0, err
}

func askTheSite(ctx context.Context, site *http.Client, method, address, contentType, body string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", userAgent)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	answer, err := site.Do(request)
	if err != nil {
		return "", err
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		return "", err
	}
	if answer.StatusCode >= 400 {
		return "", fmt.Errorf("the site answers with status %d", answer.StatusCode)
	}
	return string(text), nil
}
