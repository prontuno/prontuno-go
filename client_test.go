package prontuno

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNewClientRequiresAKey(t *testing.T) {
	for name, opts := range map[string][]Option{
		"none":       nil,
		"empty":      {WithAPIKey("")},
		"whitespace": {WithAPIKey("   "), WithSendingKey("\t"), WithManagementKey(" ")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewClient(opts...)
			cfgErr := asConfigError(t, err)
			if !strings.Contains(cfgErr.Message, "API key is required") {
				t.Fatalf("unexpected message %q", cfgErr.Message)
			}
			var perr Error
			if !errors.As(err, &perr) {
				t.Fatal("ConfigError should match the Error interface")
			}
		})
	}
}

func TestNewClientRejectsInvalidOptions(t *testing.T) {
	cases := map[string]Option{
		"zero timeout":          WithTimeout(0),
		"negative timeout":      WithTimeout(-time.Second),
		"negative retries":      WithMaxRetries(-1),
		"zero response size":    WithMaxResponseSize(0),
		"nil http client":       WithHTTPClient(nil),
		"multi-line app info":   WithAppInfo("my-app\n1.0"),
		"control char app info": WithAppInfo("my-app\x7f"),
		"not a url":             WithBaseURL("not a url"),
		"empty url":             WithBaseURL(""),
		"ftp url":               WithBaseURL("ftp://api.example.com/v1"),
		"relative url":          WithBaseURL("api.example.com/v1"),
		"http non-loopback":     WithBaseURL("http://api.example.com/v1"),
		"http lookalike host":   WithBaseURL("http://localhost.example.com/v1"),
		"bad escape":            WithBaseURL("https://api.example.com/%zz"),
	}
	for name, opt := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := NewClient(WithAPIKey("key"), opt)
			asConfigError(t, err)
		})
	}
}

func TestNewClientAcceptsHTTPSAndLoopbackHTTP(t *testing.T) {
	cases := map[string]string{
		"https://api.example.com/v1/":   "https://api.example.com/v1",
		"HTTPS://api.example.com/v1":    "https://api.example.com/v1",
		"http://localhost:8080/v1":      "http://localhost:8080/v1",
		"http://LOCALHOST/v1":           "http://LOCALHOST/v1",
		"http://127.0.0.1:3000":         "http://127.0.0.1:3000",
		"http://[::1]:3000/v1/":         "http://[::1]:3000/v1",
		"https://api.example.com/v1?x#": "https://api.example.com/v1",
	}
	for input, want := range cases {
		client, err := NewClient(WithAPIKey("key"), WithBaseURL(input))
		if err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if client.BaseURL() != want {
			t.Errorf("BaseURL(%q) = %q, want %q", input, client.BaseURL(), want)
		}
	}
}

func TestBaseURLFromEnvironment(t *testing.T) {
	t.Setenv("PRONTUNO_BASE_URL", "  https://env.example.com/v1/  ")
	client, err := NewClient(WithAPIKey("key"))
	if err != nil {
		t.Fatal(err)
	}
	if client.BaseURL() != "https://env.example.com/v1" {
		t.Fatalf("got %q", client.BaseURL())
	}

	explicit, err := NewClient(WithAPIKey("key"), WithBaseURL("https://explicit.example.com/v1"))
	if err != nil {
		t.Fatal(err)
	}
	if explicit.BaseURL() != "https://explicit.example.com/v1" {
		t.Fatalf("explicit base URL should win, got %q", explicit.BaseURL())
	}

	t.Setenv("PRONTUNO_BASE_URL", "   ")
	blank, err := NewClient(WithAPIKey("key"))
	if err != nil {
		t.Fatal(err)
	}
	if blank.BaseURL() != DefaultBaseURL {
		t.Fatalf("blank env should fall back to the default, got %q", blank.BaseURL())
	}

	t.Setenv("PRONTUNO_BASE_URL", "http://api.example.com")
	if _, err := NewClient(WithAPIKey("key")); err == nil {
		t.Fatal("env base URL must also be validated")
	}
}

func TestEnvBaseURLIsUsedForRequests(t *testing.T) {
	ts := newTestServer(t, jsonHandler(200, map[string]any{"id": "dom_1"}))
	t.Setenv("PRONTUNO_BASE_URL", ts.URL+"/v1")
	client, err := NewClient(WithAPIKey("key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Domains.Retrieve(context.Background(), "dom_1"); err != nil {
		t.Fatal(err)
	}
	if got := ts.Requests()[0].Path; got != "/v1/domains/dom_1" {
		t.Fatalf("path = %q", got)
	}
}

func TestDefaults(t *testing.T) {
	client, err := NewClient(WithAPIKey("key"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if client.cfg.timeout != 30*time.Second || client.cfg.maxRetries != 2 || client.cfg.maxResponseSize != 10<<20 {
		t.Fatalf("unexpected defaults: %+v", client.cfg)
	}
	if client.BaseURL() != "https://api.prontuno.net/v1" {
		t.Fatalf("base URL = %q", client.BaseURL())
	}
	if client.UserAgent() != "prontuno-go/"+Version {
		t.Fatalf("user agent = %q", client.UserAgent())
	}
	if client.LastResponse() != nil {
		t.Fatal("LastResponse should be nil before any request")
	}
}

func TestUserAgentWithAppInfo(t *testing.T) {
	cases := map[string]string{
		"":                 "prontuno-go/0.1.0",
		"   ":              "prontuno-go/0.1.0",
		" my-app/1.2.0 ":   "prontuno-go/0.1.0 my-app/1.2.0",
		"my-app/1.2.0 (x)": "prontuno-go/0.1.0 my-app/1.2.0 (x)",
	}
	for appInfo, want := range cases {
		ts := newTestServer(t, jsonHandler(200, map[string]any{"id": "dom_1"}))
		client, _ := newTestClient(t, ts, WithAppInfo(appInfo))
		if _, err := client.Domains.Retrieve(context.Background(), "dom_1"); err != nil {
			t.Fatal(err)
		}
		if got := ts.Requests()[0].Header.Get("User-Agent"); got != want {
			t.Errorf("appInfo %q: User-Agent = %q, want %q", appInfo, got, want)
		}
	}
}

func TestKeyRouting(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch r.URL.Path {
		case "/emails":
			writeJSON(w, 202, map[string]any{"emails": []any{}})
		case "/emails/batch":
			writeJSON(w, 202, map[string]any{"emails": []any{}})
		default:
			writeJSON(w, 200, page(nil, false, nil))
		}
	})
	client, err := NewClient(WithBaseURL(ts.URL), WithSendingKey("send_key"), WithManagementKey("manage_key"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := client.Emails.Send(ctx, &EmailInput{From: "a@x.com", To: []string{"b@x.com"}, Subject: "s", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Emails.SendBatch(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Emails.List(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Domains.List(ctx, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"Bearer send_key", "Bearer send_key", "Bearer manage_key", "Bearer manage_key"}
	for i, r := range ts.Requests() {
		if got := r.Header.Get("Authorization"); got != want[i] {
			t.Errorf("request %d (%s): Authorization = %q, want %q", i, r.Path, got, want[i])
		}
	}
	if body := ts.Requests()[1].JSON(t); body["emails"] == nil {
		t.Fatalf("nil batch should be sent as an empty array: %v", body)
	}
}

func TestSingleAPIKeyAndOverrides(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.Method == http.MethodPost {
			writeJSON(w, 202, map[string]any{"emails": []any{}})
			return
		}
		writeJSON(w, 200, page(nil, false, nil))
	})
	ctx := context.Background()
	email := &EmailInput{From: "a@x.com", To: []string{"b@x.com"}, Subject: "s", Text: "t"}

	single, _ := newTestClient(t, ts, WithAPIKey("  shared  "))
	single.Emails.Send(ctx, email)
	single.Domains.List(ctx, nil)

	override, _ := newTestClient(t, ts, WithAPIKey("shared"), WithManagementKey("manage"))
	override.Emails.Send(ctx, email)
	override.Domains.List(ctx, nil)

	override2, _ := newTestClient(t, ts, WithAPIKey("shared"), WithSendingKey("send"), WithManagementKey("  "))
	override2.Emails.Send(ctx, email)
	override2.Domains.List(ctx, nil)

	want := []string{"shared", "shared", "shared", "manage", "send", "shared"}
	for i, r := range ts.Requests() {
		if got := r.Header.Get("Authorization"); got != "Bearer "+want[i] {
			t.Errorf("request %d: Authorization = %q, want Bearer %s", i, got, want[i])
		}
	}
}

func TestMissingKeyFailsBeforeRequest(t *testing.T) {
	ts := newTestServer(t, jsonHandler(200, map[string]any{}))
	ctx := context.Background()

	sendOnly, err := NewClient(WithBaseURL(ts.URL), WithSendingKey("send"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = sendOnly.Domains.Create(ctx, &CreateDomainInput{Domain: "mg.example.com"})
	cfgErr := asConfigError(t, err)
	if cfgErr.Message != "POST /domains requires a management API key; pass WithManagementKey (or WithAPIKey) when creating the client" {
		t.Fatalf("message = %q", cfgErr.Message)
	}
	_, err = sendOnly.Domains.List(ctx, nil)
	if !strings.HasPrefix(asConfigError(t, err).Message, "GET /domains requires a management API key") {
		t.Fatalf("unexpected: %v", err)
	}

	manageOnly, err := NewClient(WithBaseURL(ts.URL), WithManagementKey("manage"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = manageOnly.Emails.Send(ctx, &EmailInput{})
	if asConfigError(t, err).Message != "POST /emails requires a sending API key; pass WithSendingKey (or WithAPIKey) when creating the client" {
		t.Fatalf("unexpected: %v", err)
	}
	_, err = manageOnly.Emails.SendBatch(ctx, []EmailInput{{}})
	if !strings.HasPrefix(asConfigError(t, err).Message, "POST /emails/batch requires a sending API key") {
		t.Fatalf("unexpected: %v", err)
	}
	if ts.Count() != 0 {
		t.Fatalf("no request should be sent, got %d", ts.Count())
	}
}

func TestClientWithSendingKey(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.Method == http.MethodPost {
			writeJSON(w, 202, map[string]any{"emails": []any{}})
			return
		}
		writeJSON(w, 200, page(nil, false, nil))
	})
	ctx := context.Background()
	email := &EmailInput{From: "a@x.com", To: []string{"b@x.com"}, Subject: "s", Text: "t"}

	client, _ := newTestClient(t, ts, WithAPIKey(""), WithSendingKey("send_a"), WithManagementKey("manage"), WithAppInfo("app/1"), WithTimeout(5*time.Second))
	billing, err := client.WithSendingKey("send_b")
	if err != nil {
		t.Fatal(err)
	}
	billing.Emails.Send(ctx, email)
	billing.Domains.List(ctx, nil)
	client.Emails.Send(ctx, email)

	reqs := ts.Requests()
	for i, want := range []string{"send_b", "manage", "send_a"} {
		if got := reqs[i].Header.Get("Authorization"); got != "Bearer "+want {
			t.Errorf("request %d: %q, want %q", i, got, want)
		}
	}
	if reqs[0].Header.Get("User-Agent") != "prontuno-go/0.1.0 app/1" || billing.cfg.timeout != 5*time.Second {
		t.Fatal("WithSendingKey should keep other settings")
	}

	if _, err := client.WithSendingKey("  "); err == nil {
		t.Fatal("blank sending key should fail")
	} else {
		asConfigError(t, err)
	}

	// A single-key client keeps that key for management requests.
	single, _ := newTestClient(t, ts, WithAPIKey("shared"))
	other, err := single.WithSendingKey("send_other")
	if err != nil {
		t.Fatal(err)
	}
	other.Domains.List(ctx, nil)
	other.Emails.Send(ctx, email)
	reqs = ts.Requests()
	if reqs[3].Header.Get("Authorization") != "Bearer shared" || reqs[4].Header.Get("Authorization") != "Bearer send_other" {
		t.Fatalf("unexpected keys: %q %q", reqs[3].Header.Get("Authorization"), reqs[4].Header.Get("Authorization"))
	}
}

func TestLastResponseMetadata(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		w.Header().Set("X-Request-Id", "req_"+string(rune('0'+n)))
		w.Header().Set("RateLimit-Limit", "100")
		w.Header().Set("RateLimit-Remaining", "99")
		w.Header().Set("RateLimit-Reset", "not-a-number")
		if n == 2 {
			writeJSON(w, 404, errorBody("not_found", "Not found"))
			return
		}
		writeJSON(w, 200, map[string]any{"id": "dom_1"})
	})
	client, _ := newTestClient(t, ts)
	ctx := context.Background()
	if _, err := client.Domains.Retrieve(ctx, "dom_1"); err != nil {
		t.Fatal(err)
	}
	meta := client.LastResponse()
	if meta.RequestID != "req_1" || *meta.RateLimit.Limit != 100 || *meta.RateLimit.Remaining != 99 || meta.RateLimit.Reset != nil {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	client.Domains.Retrieve(ctx, "dom_1")
	if client.LastResponse().RequestID != "req_2" {
		t.Fatal("error responses should update LastResponse")
	}
}

func TestClientIsSafeForConcurrentUse(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("X-Request-Id", "req")
		writeJSON(w, 200, map[string]any{"id": "dom_1"})
	})
	client, _ := newTestClient(t, ts)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := client.Domains.Retrieve(context.Background(), "dom_1"); err != nil {
				t.Error(err)
			}
			_ = client.LastResponse()
		}()
	}
	wg.Wait()
	if ts.Count() != 20 {
		t.Fatalf("got %d requests", ts.Count())
	}
}

func TestPointerHelpers(t *testing.T) {
	if *String("x") != "x" || *Bool(true) != true {
		t.Fatal("helpers should return pointers to their values")
	}
}
