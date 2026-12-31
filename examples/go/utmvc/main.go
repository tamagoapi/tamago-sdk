package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"

	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

const (
	pageURL   = "https://www.example.com/"
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"
)

func main() {
	tamago := tamagoapi.NewTamago(os.Getenv("TAMAGO_API_KEY"))
	defer tamago.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		log.Fatal(err)
	}
	if err := walkAVisit(context.Background(), tamago, &http.Client{Jar: jar}); err != nil {
		log.Fatal(err)
	}
	fmt.Println("The cookie is set.")
}

func walkAVisit(ctx context.Context, tamago *tamagoapi.Tamago, site *http.Client) error {
	address, err := url.Parse(pageURL)
	if err != nil {
		return err
	}
	page, err := askTheSite(ctx, site, "GET", pageURL)
	if err != nil {
		return err
	}
	visit, step, err := tamago.StartVisit(ctx, tamagoapi.VisitRequest{
		Protection: "utmvc",
		PageURL:    pageURL,
		Page:       page,
		UserAgent:  userAgent,
	})
	for err == nil {
		switch next := step.(type) {
		case tamagoapi.FetchScript:
			script, asked := askTheSite(ctx, site, "GET", next.URL)
			if asked != nil {
				return asked
			}
			step, err = visit.ScriptFetchedInOrder(ctx, script, site.Jar.Cookies(address))
		case tamagoapi.SetCookie:
			site.Jar.SetCookies(address, []*http.Cookie{{Name: next.Name, Value: next.Value, Path: "/"}})
			if next.ThenFetch != nil {
				_, err = askTheSite(ctx, site, next.ThenFetch.Method, next.ThenFetch.URL)
			}
			return err
		default:
			return fmt.Errorf("this caller does not know the step %T", next)
		}
	}
	return err
}

func askTheSite(ctx context.Context, site *http.Client, method, address string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", userAgent)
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
