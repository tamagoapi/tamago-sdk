package examples_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	tamagosName  = "api.tamagoapi.com"
	sitesName    = "www.example.com"
	rules        = "../../cases/sensor/rules/made-up.json"
	utmvcRules   = "../../cases/utmvc/rules/made-up.json"
	reese84Rules = "../../cases/reese84/rules/made-up.json"
	page         = `<input type="color"><script type="application/made-up" src="/made-up/script.js"></script>`
	aPayload     = `{"payload":"made-up payload 1","context":"made-up visit context 1"}`
)

func TestThePayloadExampleGetsAPayload(t *testing.T) {
	t.Parallel()
	said, _, err := runExample(t, "payload", http.StatusOK, aPayload, http.NotFound)
	if err != nil || said != "made-up payload 1\n" {
		t.Fatalf("it ends with %v and says %q", err, said)
	}
}

func TestThePayloadExampleSaysWhatFailed(t *testing.T) {
	t.Parallel()
	said, _, err := runExample(t, "payload", http.StatusForbidden, `{"error":{"code":"site_not_on_allow_list","message":"Site not on the allow list."}}`, http.NotFound)
	if err == nil || !strings.HasSuffix(said, "Put the site on your allow list first.\n") {
		t.Fatalf("it ends with %v and says %q", err, said)
	}
}

func TestTheVisitExampleWalksAWholeVisit(t *testing.T) {
	t.Parallel()
	site := &standInSite{payloadsUntilDone: 2}
	said, _, err := runExample(t, "visit", http.StatusOK, aPayload, site.answer)
	if err != nil || said != "The visit is done after 2 payloads.\n" {
		t.Fatalf("it ends with %v and says %q", err, said)
	}
	payload := `POST /made-up/script.js text/made-up {"made_up_member":"made-up payload 1"}`
	if seen := []string{"GET /", "GET /made-up/script.js", payload, payload}; !slices.Equal(site.seen, seen) {
		t.Errorf("the site was asked for %q", site.seen)
	}
}

func TestTheVisitExampleGivesUpByItself(t *testing.T) {
	t.Parallel()
	site := &standInSite{payloadsUntilDone: 100}
	said, counted, err := runExample(t, "visit", http.StatusOK, aPayload, site.answer)
	if err == nil || !strings.HasSuffix(said, "the site still asks for more payloads\n") {
		t.Fatalf("it ends with %v and says %q", err, said)
	}
	if len(site.seen) != 7 {
		t.Errorf("the site was asked for %q", site.seen)
	}
	if counted != 5 {
		t.Errorf("Tamago was asked for %d payloads", counted)
	}
}

func TestAVisitThatEndsWithItsLastAllowedPayloadIsDone(t *testing.T) {
	t.Parallel()
	site := &standInSite{payloadsUntilDone: 5}
	said, counted, err := runExample(t, "visit", http.StatusOK, aPayload, site.answer)
	if err != nil || said != "The visit is done after 5 payloads.\n" {
		t.Fatalf("it ends with %v and says %q", err, said)
	}
	if counted != 5 {
		t.Errorf("Tamago was asked for %d payloads", counted)
	}
}

func TestTheUtmvcExampleSetsTheCookieAndMakesTheRequestThatCarriesIt(t *testing.T) {
	t.Parallel()
	var seen []string
	said, counted, err := runExample(t, "utmvc", http.StatusOK, `{"payload":"bWFkZSB1cA+/=="}`, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "Mozilla/5.0 ") {
			http.Error(w, "This is not the caller.", http.StatusForbidden)
			return
		}
		seen = append(seen, strings.Join([]string{r.Method, r.URL.Path, r.Header.Get("cookie")}, " "))
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "made_up_session_2", Value: "b"})
			_, _ = io.WriteString(w, `<script type="application/made-up" src="/made-up?made=one"></script>`)
		case "/made-up":
			http.SetCookie(w, &http.Cookie{Name: "made_up_session_1", Value: "a", Path: "/"})
			_, _ = io.WriteString(w, "var madeUpUtmvcScript = 1;")
		default:
			if !strings.HasPrefix(r.URL.RawQuery, "made=up&chance=0.") {
				t.Errorf("the last request has the query %s", r.URL.RawQuery)
			}
		}
	})
	if err != nil || said != "The cookie is set.\n" {
		t.Fatalf("it ends with %v and says %q", err, said)
	}
	last := "GET /made-up/resource made_up_session_2=b; made_up_session_1=a; made_up_payload=bWFkZSB1cA+/=="
	if expected := []string{"GET / ", "GET /made-up made_up_session_2=b", last}; !slices.Equal(seen, expected) {
		t.Errorf("the site was asked for %q", seen)
	}
	if counted != 1 {
		t.Errorf("Tamago was asked for %d payloads", counted)
	}
}

func TestTheReese84ExamplePreloadsTheScriptSetsTheCookieAndRenewsItOnce(t *testing.T) {
	t.Parallel()
	var seen []string
	said, counted, err := runExample(t, "reese84", http.StatusOK, `{"payload":"made-up payload"}`, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if _, typed := r.Header["Content-Type"]; typed || !strings.HasPrefix(r.UserAgent(), "Mozilla/5.0 ") {
			http.Error(w, "This is not the caller.", http.StatusForbidden)
			return
		}
		seen = append(seen, strings.TrimSpace(strings.Join([]string{r.Method, r.URL.String(), r.Header.Get("cookie"), string(body)}, " ")))
		switch {
		case r.URL.Path == "/":
			_, _ = io.WriteString(w, `<script>madeUpAddress = '/made-up/one?made=up'</script>`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, "var madeUpReese84Script = 1;")
		default:
			_, _ = io.WriteString(w, `{"made_up_value":"made-up-token","made_up_domain":"example.com","made_up_seconds":1}`)
		}
	})
	if err != nil || said != "The cookie is set. Its renewal is due in 1 s.\nThe cookie is renewed.\n" {
		t.Fatalf("it ends with %v and says %q", err, said)
	}
	if expected := []string{
		"GET /", "GET /made-up/one?made=up",
		"GET /", "GET /made-up/one?made=up", "POST /made-up/one?made=www.example.com  made-up payload",
		"GET / made_up_cookie=made-up-token", "GET /made-up/one?made=up made_up_cookie=made-up-token",
		"POST /made-up/one?made=www.example.com made_up_cookie=made-up-token made-up payload",
	}; !slices.Equal(seen, expected) {
		t.Errorf("the site was asked for %q", seen)
	}
	if counted != 2 {
		t.Errorf("Tamago was asked for %d payloads", counted)
	}
}

type standInSite struct {
	payloadsUntilDone int
	seen              []string
}

func (s *standInSite) answer(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.seen = append(s.seen, strings.TrimSpace(strings.Join([]string{r.Method, r.URL.Path, r.Header.Get("content-type"), string(body)}, " ")))
	if !strings.HasPrefix(r.UserAgent(), "Mozilla/5.0 ") {
		http.Error(w, "This is not the caller.", http.StatusForbidden)
		return
	}
	switch {
	case r.URL.Path == "/":
		http.SetCookie(w, &http.Cookie{Name: "made_up_abck", Value: "made-up-1"})
		http.SetCookie(w, &http.Cookie{Name: "made_up_bm_sz", Value: "made-up-2"})
		_, _ = io.WriteString(w, page)
	case r.Method == http.MethodGet:
		_, _ = io.WriteString(w, "var madeUpSensorScript = 1;")
	case len(s.seen) == 2+s.payloadsUntilDone:
		http.SetCookie(w, &http.Cookie{Name: "made_up_abck", Value: "made-up-done", Path: "/"})
	}
}

func TestTheFrontPageShowsTheExamples(t *testing.T) {
	page, err := os.ReadFile("../../go/README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"payload/main.go", "visit/main.go", "utmvc/main.go", "reese84/main.go"} {
		example, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), "```go\n"+string(example)+"```\n") {
			t.Errorf("the front page of the Go SDK does not show %s as it is", name)
		}
	}
}

func runExample(t *testing.T, name string, status int, answer string, site http.HandlerFunc) (string, int32, error) {
	t.Helper()
	folder := t.TempDir()
	built := filepath.Join(folder, name)
	if said, err := exec.Command("go", "build", "-o", built, "./"+name).CombinedOutput(); err != nil {
		t.Fatalf("it does not build: %v\n%s", err, said)
	}
	certificate, trusted := certificateForBoth(t, folder)
	var counted, preloaded atomic.Int32
	tamago := startServer(t, certificate, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != tamagosName || r.Header.Get("x-api-key") != "made-up API key" {
			t.Errorf("%s was asked with the API key %q", r.Host, r.Header.Get("x-api-key"))
		}
		if r.URL.Path == "/v1/page-parsing-rules" {
			switch name {
			case "utmvc":
				http.ServeFile(w, r, utmvcRules)
			case "reese84":
				http.ServeFile(w, r, reese84Rules)
			default:
				http.ServeFile(w, r, rules)
			}
			return
		}
		if r.URL.Path == "/v1/preload" {
			if asked := squeezedIn(t, r); asked["protection"] == name && asked["script"] == "var madeUpReese84Script = 1;" {
				preloaded.Add(1)
			}
			_, _ = io.WriteString(w, `{"ready":true}`)
			return
		}
		counted.Add(1)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	})
	way := httptest.NewServer(leadsTo(map[string]string{
		tamagosName + ":443": tamago,
		sitesName + ":443":   startServer(t, certificate, site),
	}))
	t.Cleanup(way.Close)

	example := exec.Command(built)
	example.Env = append(os.Environ(), "TAMAGO_API_KEY=made-up API key", "SSL_CERT_FILE="+trusted,
		"HTTPS_PROXY="+way.URL, "https_proxy="+way.URL, "NO_PROXY=", "no_proxy=")
	said, err := example.CombinedOutput()
	if preloads := preloaded.Load(); name == "reese84" && preloads != 1 {
		t.Errorf("the script was preloaded %d times", preloads)
	}
	return string(said), counted.Load(), err
}

func squeezedIn(t *testing.T, r *http.Request) map[string]string {
	t.Helper()
	reader, err := zstd.NewReader(r.Body)
	if err != nil {
		t.Error(err)
		return nil
	}
	defer reader.Close()
	var asked map[string]string
	if err := json.NewDecoder(reader).Decode(&asked); err != nil {
		t.Error(err)
	}
	return asked
}

func startServer(t *testing.T, certificate tls.Certificate, answers http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewUnstartedServer(answers)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{certificate}}
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	return server.Listener.Addr().String()
}

func leadsTo(addresses map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address, known := addresses[r.Host]
		if r.Method != http.MethodConnect || !known {
			http.Error(w, "This way leads to Tamago and the site only.", http.StatusForbidden)
			return
		}
		server, err := net.Dial("tcp", address)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer server.Close()
		w.WriteHeader(http.StatusOK)
		caller, through, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer caller.Close()
		go func() {
			_, _ = io.Copy(server, through)
			_ = server.Close()
		}()
		_, _ = io.Copy(caller, server)
	})
}

func certificateForBoth(t *testing.T, folder string) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	made := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{tamagosName, sitesName},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
	}
	signed, err := x509.CreateCertificate(rand.Reader, made, made, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	trusted := filepath.Join(folder, "trusted")
	if err := os.WriteFile(trusted, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: signed}), 0o600); err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{signed}, PrivateKey: key}, trusted
}
