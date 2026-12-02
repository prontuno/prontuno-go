package prontuno

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

var sendInput = &EmailInput{From: "a@x.com", To: []string{"b@x.com"}, Subject: "s", Text: "t"}

func TestStructuredAPIErrors(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.Header().Set("X-Request-Id", "req_123")
		w.Header().Set("Retry-After", "7")
		w.Header().Set("RateLimit-Limit", "10")
		w.Header().Set("RateLimit-Remaining", "0")
		w.Header().Set("RateLimit-Reset", "7.9")
		writeJSON(w, 422, map[string]any{
			"error": map[string]any{
				"code": "validation_failed", "message": "Request validation failed",
				"retryable": false, "suggested_action": "fix_input",
			},
			"errors": []any{
				map[string]any{"code": "missing_subject", "message": "Subject is required", "field": "subject"},
				map[string]any{"index": 1, "errors": []any{map[string]any{"code": "invalid_to", "message": "bad"}}},
				"not an object",
			},
		})
	})
	client, _ := newTestClient(t, ts)
	_, err := client.Emails.Send(context.Background(), sendInput)
	apiErr := asAPIError(t, err)
	if apiErr.StatusCode != 422 || apiErr.Code != "validation_failed" || apiErr.Message != "Request validation failed" {
		t.Fatalf("unexpected error: %+v", apiErr)
	}
	if apiErr.RequestID != "req_123" || apiErr.Retryable || apiErr.SuggestedAction != SuggestedActionFixInput {
		t.Fatalf("unexpected error metadata: %+v", apiErr)
	}
	if *apiErr.RetryAfter != 7 || *apiErr.RateLimit.Limit != 10 || *apiErr.RateLimit.Remaining != 0 || *apiErr.RateLimit.Reset != 7 {
		t.Fatalf("unexpected headers: %+v", apiErr)
	}
	if len(apiErr.Details) != 2 || apiErr.Details[0].Field != "subject" || *apiErr.Details[1].Index != 1 || apiErr.Details[1].Errors[0].Code != "invalid_to" {
		t.Fatalf("unexpected details: %+v", apiErr.Details)
	}
	if apiErr.Body["error"] == nil || apiErr.Header.Get("X-Request-Id") != "req_123" {
		t.Fatal("body and headers should be kept")
	}
	if got := apiErr.Error(); got != "prontuno: Request validation failed (status 422, code validation_failed)" {
		t.Fatalf("Error() = %q", got)
	}
	var perr Error
	if !errors.As(err, &perr) {
		t.Fatal("APIError should match the Error interface")
	}
}

func TestErrorBodyNormalization(t *testing.T) {
	cases := []struct {
		name, body, contentType string
		status                  int
		code, message           string
		retryable               bool
	}{
		{"empty", "", "", 500, "api_error", "Prontuno API request failed with status 500", true},
		{"non-JSON", "upstream exploded", "text/plain", 502, "invalid_response", "upstream exploded", false},
		{"array", `[1,2]`, "application/json", 400, "api_error", "Prontuno API request failed with status 400", false},
		{"no error key", `{"message":"x"}`, "application/json", 403, "api_error", "Prontuno API request failed with status 403", false},
		{"error not object", `{"error":"boom"}`, "application/json", 503, "api_error", "Prontuno API request failed with status 503", true},
		{"wrong field types", `{"error":{"code":"weird","message":"Odd","retry_after_seconds":"soon","retryable":true}}`, "application/json", 400, "weird", "Odd", true},
		{"retryable override", `{"error":{"code":"x","message":"y","retryable":false}}`, "application/json", 500, "x", "y", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			})
			client, _ := newTestClient(t, ts, WithMaxRetries(0))
			_, err := client.Domains.Retrieve(context.Background(), "dom_1")
			apiErr := asAPIError(t, err)
			if apiErr.Code != tc.code || apiErr.Message != tc.message || apiErr.Retryable != tc.retryable {
				t.Fatalf("got code=%q message=%q retryable=%v", apiErr.Code, apiErr.Message, apiErr.Retryable)
			}
			if apiErr.RequestID != "" || apiErr.RetryAfter != nil {
				t.Fatal("absent headers should be empty")
			}
		})
	}
}

func TestRejectsEmptyAndInvalidSuccessfulResponses(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "whitespace": "  ", "invalid": "{nope"} {
		t.Run(name, func(t *testing.T) {
			ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
				w.WriteHeader(200)
				w.Write([]byte(body))
			})
			client, _ := newTestClient(t, ts, WithMaxRetries(0))
			_, err := client.Domains.Retrieve(context.Background(), "dom_1")
			asConnectionError(t, err)
			if client.LastResponse() != nil {
				t.Fatal("unusable responses should not set LastResponse")
			}
		})
	}

	// Valid JSON with the wrong shape.
	ts := newTestServer(t, jsonHandler(200, map[string]any{"id": 123}))
	client, _ := newTestClient(t, ts)
	_, err := client.Domains.Retrieve(context.Background(), "dom_1")
	if !strings.Contains(asConnectionError(t, err).Message, "unexpected response") || ts.Count() != 1 {
		t.Fatalf("unexpected: %v (%d requests)", err, ts.Count())
	}
}

func TestRetriesInvalidSuccessfulReads(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			w.WriteHeader(200)
			return
		}
		writeJSON(w, 200, map[string]any{"id": "dom_1"})
	})
	client, sleeps := newTestClient(t, ts)
	if _, err := client.Domains.Retrieve(context.Background(), "dom_1"); err != nil {
		t.Fatal(err)
	}
	if ts.Count() != 2 || len(sleeps.Delays()) != 1 {
		t.Fatalf("expected one retry, got %d requests", ts.Count())
	}
}

func TestRetriesGETAfterTransientFailures(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		switch n {
		case 1:
			writeJSON(w, 503, errorBody("unavailable", "try later"))
		case 2:
			writeJSON(w, 429, errorBody("rate_limited", "slow down"))
		default:
			writeJSON(w, 200, map[string]any{"id": "dom_1", "domain": "mg.example.com"})
		}
	})
	client, sleeps := newTestClient(t, ts)
	domain, err := client.Domains.Retrieve(context.Background(), "dom_1")
	if err != nil {
		t.Fatal(err)
	}
	if domain.Domain != "mg.example.com" || ts.Count() != 3 {
		t.Fatalf("unexpected result after %d requests", ts.Count())
	}
	if d := sleeps.Delays(); len(d) != 2 || d[0] != 500*time.Millisecond || d[1] != time.Second {
		t.Fatalf("unexpected backoff: %v", d)
	}
}

func TestGivesUpAfterMaxRetries(t *testing.T) {
	ts := newTestServer(t, jsonHandler(500, errorBody("server_error", "boom")))
	client, _ := newTestClient(t, ts, WithMaxRetries(1))
	_, err := client.Domains.Retrieve(context.Background(), "dom_1")
	if asAPIError(t, err).StatusCode != 500 || ts.Count() != 2 {
		t.Fatalf("expected 2 attempts, got %d", ts.Count())
	}

	ts2 := newTestServer(t, jsonHandler(500, errorBody("server_error", "boom")))
	client2, _ := newTestClient(t, ts2)
	client2.Domains.Retrieve(context.Background(), "dom_1", WithRequestMaxRetries(0))
	if ts2.Count() != 1 {
		t.Fatalf("per-request maxRetries should apply, got %d", ts2.Count())
	}
}

func TestDoesNotRetryNonRetryableStatuses(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 422} {
		ts := newTestServer(t, jsonHandler(status, errorBody("nope", "nope")))
		client, _ := newTestClient(t, ts)
		client.Domains.Retrieve(context.Background(), "dom_1")
		if ts.Count() != 1 {
			t.Errorf("status %d was retried", status)
		}
	}
}

func TestRetryPolicyByMethod(t *testing.T) {
	ctx := context.Background()
	failing := jsonHandler(503, errorBody("unavailable", "x"))
	cases := []struct {
		name string
		call func(*Client) error
		want int
	}{
		{"send without idempotency key", func(c *Client) error { _, err := c.Emails.Send(ctx, sendInput); return err }, 1},
		{"send with idempotency key", func(c *Client) error {
			_, err := c.Emails.Send(ctx, sendInput, WithIdempotencyKey("idem"))
			return err
		}, 3},
		{"batch with idempotency key", func(c *Client) error {
			_, err := c.Emails.SendBatch(ctx, []EmailInput{*sendInput}, WithIdempotencyKey("idem"))
			return err
		}, 3},
		{"domain create", func(c *Client) error {
			_, err := c.Domains.Create(ctx, &CreateDomainInput{Domain: "x.com"})
			return err
		}, 1},
		{"api key create", func(c *Client) error {
			_, err := c.APIKeys.Create(ctx, &CreateAPIKeyInput{Name: "k", Type: APIKeyTypeManagement})
			return err
		}, 1},
		{"password reset", func(c *Client) error { _, err := c.SMTPCredentials.ResetPassword(ctx, "smtp_1"); return err }, 1},
		{"webhook update", func(c *Client) error {
			_, err := c.Webhooks.Update(ctx, "wh_1", &UpdateWebhookInput{IsEnabled: Bool(false)})
			return err
		}, 1},
		{"delete", func(c *Client) error { return c.Webhooks.Delete(ctx, "wh_1") }, 3},
		{"get", func(c *Client) error { _, err := c.Usage.Retrieve(ctx); return err }, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t, failing)
			client, _ := newTestClient(t, ts)
			if err := tc.call(client); err == nil {
				t.Fatal("expected an error")
			}
			if ts.Count() != tc.want {
				t.Fatalf("got %d attempts, want %d", ts.Count(), tc.want)
			}
		})
	}
}

func TestIdempotencyKeyOnlyForSends(t *testing.T) {
	ts := newTestServer(t, jsonHandler(200, map[string]any{}))
	client, _ := newTestClient(t, ts)
	_, err := client.Domains.Create(context.Background(), &CreateDomainInput{Domain: "x.com"}, WithIdempotencyKey("idem"))
	asConfigError(t, err)
	if ts.Count() != 0 {
		t.Fatal("no request should be sent")
	}
}

func TestRetriesIdempotencyInProgressConflicts(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			writeJSON(w, 409, errorBody("idempotency_request_in_progress", "in progress"))
			return
		}
		writeJSON(w, 202, map[string]any{"emails": []any{map[string]any{"id": "email_1", "to": "b@x.com", "status": "queued", "rejection_code": nil, "rejection_reason": nil}}})
	})
	client, sleeps := newTestClient(t, ts)
	res, err := client.Emails.Send(context.Background(), sendInput, WithIdempotencyKey("idem_1"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Emails[0].ID != "email_1" || ts.Count() != 2 || sleeps.Delays()[0] != time.Second {
		t.Fatalf("unexpected: %+v after %d requests, delays %v", res, ts.Count(), sleeps.Delays())
	}
	for _, r := range ts.Requests() {
		if r.Header.Get("Idempotency-Key") != "idem_1" {
			t.Fatal("every attempt should send the same idempotency key")
		}
	}

	other := newTestServer(t, jsonHandler(409, errorBody("idempotency_key_reused", "reused")))
	client2, _ := newTestClient(t, other)
	_, err = client2.Emails.Send(context.Background(), sendInput, WithIdempotencyKey("idem_1"))
	if asAPIError(t, err).Code != "idempotency_key_reused" || other.Count() != 1 {
		t.Fatalf("other conflicts should not be retried (%d requests)", other.Count())
	}
}

func TestRetryAfterHandling(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"2":    2 * time.Second,
		"0.5":  500 * time.Millisecond,
		"0":    0,
		"3600": 60 * time.Second,
		now.Add(10 * time.Second).Format(http.TimeFormat): 10 * time.Second,
		now.Add(-time.Minute).Format(http.TimeFormat):     0,
		now.Add(time.Hour).Format(http.TimeFormat):        60 * time.Second,
		"garbage": 500 * time.Millisecond,
		"-1":      500 * time.Millisecond,
	}
	for header, want := range cases {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
			if n == 1 {
				w.Header().Set("Retry-After", header)
				writeJSON(w, 429, errorBody("rate_limited", "slow"))
				return
			}
			writeJSON(w, 200, map[string]any{"id": "dom_1"})
		})
		client, sleeps := newTestClient(t, ts)
		client.now = func() time.Time { return now }
		if _, err := client.Domains.Retrieve(context.Background(), "dom_1"); err != nil {
			t.Fatal(err)
		}
		if got := sleeps.Delays(); len(got) != 1 || got[0] != want {
			t.Errorf("Retry-After %q: delays %v, want %v", header, got, want)
		}
	}
}

func TestBackoffWithJitter(t *testing.T) {
	client, err := NewClient(WithAPIKey("key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		attempt int
		random  float64
		want    time.Duration
	}{
		{0, 0, 375 * time.Millisecond},
		{0, 1, 625 * time.Millisecond},
		{1, 0.5, time.Second},
		{2, 0.5, 2 * time.Second},
		{3, 0.5, 4 * time.Second},
		{4, 0.5, 5 * time.Second},
		{50, 1, 6250 * time.Millisecond},
	} {
		client.random = func() float64 { return tc.random }
		if got := client.retryDelay(tc.attempt, http.Header{}); got != tc.want {
			t.Errorf("attempt %d random %v: %v, want %v", tc.attempt, tc.random, got, tc.want)
		}
	}
	// The real random source stays within the jitter range.
	client.random = defaultClientRandom(t)
	for range 100 {
		d := client.retryDelay(0, nil)
		if d < 375*time.Millisecond || d > 625*time.Millisecond {
			t.Fatalf("jittered delay out of range: %v", d)
		}
	}
}

func defaultClientRandom(t *testing.T) func() float64 {
	t.Helper()
	c, err := NewClient(WithAPIKey("key"))
	if err != nil {
		t.Fatal(err)
	}
	return c.random
}

func TestTimeoutAppliesPerAttemptAndRetriesReads(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if n == 1 {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
			return
		}
		writeJSON(w, 200, map[string]any{"id": "dom_1"})
	})
	client, _ := newTestClient(t, ts, WithTimeout(50*time.Millisecond))
	if _, err := client.Domains.Retrieve(context.Background(), "dom_1"); err != nil {
		t.Fatal(err)
	}
	if ts.Count() != 2 {
		t.Fatalf("expected a retry after the timeout, got %d requests", ts.Count())
	}
}

func TestTimeoutErrorForUnretriedSends(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	client, _ := newTestClient(t, ts)
	_, err := client.Emails.Send(context.Background(), sendInput, WithRequestTimeout(50*time.Millisecond))
	var timeoutErr *TimeoutError
	if !errors.As(err, &timeoutErr) || timeoutErr.Timeout != 50*time.Millisecond {
		t.Fatalf("expected *TimeoutError, got %T: %v", err, err)
	}
	connErr := asConnectionError(t, err)
	if !strings.Contains(connErr.Message, "timed out") {
		t.Fatalf("connection error message = %q", connErr.Message)
	}
	if !strings.Contains(err.Error(), "timed out after 50ms") || ts.Count() != 1 {
		t.Fatalf("unexpected: %v (%d requests)", err, ts.Count())
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("TimeoutError should unwrap to the context deadline")
	}
	var perr Error
	if !errors.As(err, &perr) {
		t.Fatal("TimeoutError should match the Error interface")
	}
	var webhookErr *WebhookPayloadError
	if errors.As(err, &webhookErr) {
		t.Fatal("TimeoutError should not match unrelated types")
	}
}

func TestNetworkErrors(t *testing.T) {
	// Reserve a port, then close it so connections are refused.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()

	client, err := NewClient(WithAPIKey("key"), WithBaseURL("http://"+addr))
	if err != nil {
		t.Fatal(err)
	}
	sleeps := &sleepRecorder{}
	client.sleep = sleeps.sleep
	client.random = func() float64 { return 0.5 }

	_, err = client.Emails.Send(context.Background(), sendInput)
	connErr := asConnectionError(t, err)
	if connErr.Err == nil || !strings.Contains(err.Error(), "could not connect") || len(sleeps.Delays()) != 0 {
		t.Fatalf("unexpected: %v", err)
	}

	_, err = client.Domains.Retrieve(context.Background(), "dom_1")
	asConnectionError(t, err)
	if d := sleeps.Delays(); len(d) != 2 || d[0] != 500*time.Millisecond || d[1] != time.Second {
		t.Fatalf("expected exponential backoff, got %v", d)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCustomHTTPClient(t *testing.T) {
	calls := 0
	httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("transport down")
	})}
	client, err := NewClient(WithAPIKey("key"), WithHTTPClient(httpClient), WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Domains.Retrieve(context.Background(), "dom_1")
	if !strings.Contains(asConnectionError(t, err).Error(), "transport down") || calls != 1 {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestResponseSizeLimits(t *testing.T) {
	big := `{"id":"dom_1","domain":"` + strings.Repeat("a", 200) + `"}`
	t.Run("content-length", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(big))
		})
		client, _ := newTestClient(t, ts, WithMaxResponseSize(100))
		_, err := client.Domains.Retrieve(context.Background(), "dom_1")
		if !errors.Is(err, ErrResponseTooLarge) || ts.Count() != 1 {
			t.Fatalf("expected an unretried size error, got %v after %d requests", err, ts.Count())
		}
		if !strings.Contains(asConnectionError(t, err).Message, "maximum size of 100 bytes") {
			t.Fatalf("unexpected message: %v", err)
		}
	})
	t.Run("streamed", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			for i := 0; i < 5; i++ {
				w.Write([]byte(strings.Repeat(" ", 40)))
				w.(http.Flusher).Flush()
			}
			w.Write([]byte(`{}`))
		})
		client, _ := newTestClient(t, ts)
		_, err := client.Domains.Retrieve(context.Background(), "dom_1", WithRequestMaxResponseSize(100))
		if !errors.Is(err, ErrResponseTooLarge) || ts.Count() != 1 {
			t.Fatalf("expected an unretried size error, got %v after %d requests", err, ts.Count())
		}
	})
	t.Run("error bodies too", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
			w.WriteHeader(500)
			w.Write([]byte(big))
		})
		client, _ := newTestClient(t, ts, WithMaxResponseSize(100))
		_, err := client.Domains.Retrieve(context.Background(), "dom_1")
		if !errors.Is(err, ErrResponseTooLarge) || ts.Count() != 1 {
			t.Fatalf("got %v after %d requests", err, ts.Count())
		}
	})
	t.Run("exact size is fine", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) { w.Write([]byte(big)) })
		client, _ := newTestClient(t, ts, WithMaxResponseSize(int64(len(big))))
		if _, err := client.Domains.Retrieve(context.Background(), "dom_1"); err != nil {
			t.Fatal(err)
		}
	})
	if errors.Is(&ConnectionError{Message: "x"}, ErrResponseTooLarge) {
		t.Fatal("other connection errors should not match ErrResponseTooLarge")
	}
}

func TestInvalidPerRequestOptions(t *testing.T) {
	ts := newTestServer(t, jsonHandler(200, map[string]any{}))
	client, _ := newTestClient(t, ts)
	for name, opt := range map[string]RequestOption{
		"timeout":  WithRequestTimeout(0),
		"retries":  WithRequestMaxRetries(-1),
		"response": WithRequestMaxResponseSize(0),
	} {
		_, err := client.Domains.Retrieve(context.Background(), "dom_1", opt, nil)
		if err == nil {
			t.Errorf("%s: expected an error", name)
			continue
		}
		asConfigError(t, err)
	}
	if ts.Count() != 0 {
		t.Fatal("no request should be sent")
	}
}

func TestRequestHeaders(t *testing.T) {
	ts := newTestServer(t, jsonHandler(202, map[string]any{"emails": []any{}}))
	client, _ := newTestClient(t, ts)
	_, err := client.Emails.Send(context.Background(), sendInput,
		WithIdempotencyKey("idem_1"),
		WithHeader("X-Correlation-Id", "job_123"),
		WithHeader("Authorization", "Bearer spoofed"),
		WithHeader("User-Agent", "spoofed"),
	)
	if err != nil {
		t.Fatal(err)
	}
	h := ts.Requests()[0].Header
	checks := map[string]string{
		"Accept":           "application/json",
		"Authorization":    "Bearer test_key",
		"User-Agent":       "prontuno-go/0.1.0",
		"Content-Type":     "application/json",
		"Idempotency-Key":  "idem_1",
		"X-Correlation-Id": "job_123",
	}
	for k, want := range checks {
		if got := h.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}

	// GET requests have no body, no Content-Type and no Idempotency-Key.
	ts2 := newTestServer(t, jsonHandler(200, map[string]any{"id": "dom_1"}))
	client2, _ := newTestClient(t, ts2)
	client2.Domains.Retrieve(context.Background(), "dom_1", WithIdempotencyKey(""))
	h2 := ts2.Requests()[0].Header
	if h2.Get("Content-Type") != "" || h2.Get("Idempotency-Key") != "" || len(ts2.Requests()[0].Body) != 0 {
		t.Fatal("GET requests should not send a body")
	}
}

func TestDeleteAfterUncertainAttempt(t *testing.T) {
	ctx := context.Background()
	t.Run("404 after a server error succeeds", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
			if n == 1 {
				writeJSON(w, 502, errorBody("bad_gateway", "x"))
				return
			}
			writeJSON(w, 404, errorBody("not_found", "gone"))
		})
		client, _ := newTestClient(t, ts)
		if err := client.Webhooks.Delete(ctx, "wh_1"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("404 after a 408 succeeds", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
			if n == 1 {
				writeJSON(w, 408, errorBody("timeout", "x"))
				return
			}
			writeJSON(w, 404, errorBody("not_found", "gone"))
		})
		client, _ := newTestClient(t, ts)
		if err := client.Suppressions.Delete(ctx, "sup_1"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("already_revoked after a timeout succeeds", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, n int) {
			if n == 1 {
				<-r.Context().Done()
				return
			}
			writeJSON(w, 409, errorBody("already_revoked", "revoked"))
		})
		client, _ := newTestClient(t, ts, WithTimeout(50*time.Millisecond))
		if err := client.APIKeys.Revoke(ctx, "key_1"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("404 on the first attempt fails", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(404, errorBody("not_found", "gone")))
		client, _ := newTestClient(t, ts)
		if asAPIError(t, client.SMTPCredentials.Revoke(ctx, "smtp_1")).StatusCode != 404 {
			t.Fatal("expected 404")
		}
	})
	t.Run("404 after a rate limit fails", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
			if n == 1 {
				writeJSON(w, 429, errorBody("rate_limited", "x"))
				return
			}
			writeJSON(w, 404, errorBody("not_found", "gone"))
		})
		client, _ := newTestClient(t, ts)
		if asAPIError(t, client.Webhooks.Delete(ctx, "wh_1")).StatusCode != 404 {
			t.Fatal("expected 404")
		}
	})
	t.Run("other conflicts after a server error fail", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
			if n == 1 {
				writeJSON(w, 500, errorBody("server_error", "x"))
				return
			}
			writeJSON(w, 409, errorBody("conflict", "x"))
		})
		client, _ := newTestClient(t, ts)
		if asAPIError(t, client.APIKeys.Revoke(ctx, "key_1")).Code != "conflict" {
			t.Fatal("expected conflict")
		}
	})
}

func TestCallerCancellation(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(200, map[string]any{}))
		client, _ := newTestClient(t, ts)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := client.Domains.Retrieve(ctx, "dom_1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
	t.Run("canceled during a request is not retried", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
			cancel()
			<-r.Context().Done()
		})
		client, _ := newTestClient(t, ts)
		_, err := client.Domains.Retrieve(ctx, "dom_1")
		if !errors.Is(err, context.Canceled) || ts.Count() != 1 {
			t.Fatalf("got %v after %d requests", err, ts.Count())
		}
	})
	t.Run("canceled while waiting to retry", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
			w.Header().Set("Retry-After", "30")
			writeJSON(w, 503, errorBody("unavailable", "x"))
		})
		client, _ := newTestClient(t, ts)
		client.sleep = sleepContext
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(50*time.Millisecond, cancel)
		start := time.Now()
		_, err := client.Domains.Retrieve(ctx, "dom_1")
		if !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second || ts.Count() != 1 {
			t.Fatalf("got %v after %v and %d requests", err, time.Since(start), ts.Count())
		}
	})
	t.Run("nil context", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(200, map[string]any{"id": "dom_1"}))
		client, _ := newTestClient(t, ts)
		var nilCtx context.Context // Exercises the nil-context fallback.
		if _, err := client.Domains.Retrieve(nilCtx, "dom_1"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSleepContext(t *testing.T) {
	if err := sleepContext(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if err := sleepContext(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestIdentifiers(t *testing.T) {
	ts := newTestServer(t, jsonHandler(200, map[string]any{}))
	client, _ := newTestClient(t, ts)
	ctx := context.Background()
	for _, id := range []string{"", "   ", ".", ".."} {
		calls := []error{
			func() error { _, err := client.Emails.Retrieve(ctx, id); return err }(),
			func() error { _, err := client.Emails.Attachments.List(ctx, id, nil); return err }(),
			func() error { _, err := client.Emails.Attachments.Retrieve(ctx, id, "att_1"); return err }(),
			func() error { _, err := client.Emails.Attachments.Retrieve(ctx, "email_1", id); return err }(),
			func() error { _, err := client.Domains.Retrieve(ctx, id); return err }(),
			func() error { _, err := client.Suppressions.Retrieve(ctx, id); return err }(),
			client.Suppressions.Delete(ctx, id),
			func() error { _, err := client.Webhooks.Retrieve(ctx, id); return err }(),
			func() error { _, err := client.Webhooks.Update(ctx, id, &UpdateWebhookInput{}); return err }(),
			client.Webhooks.Delete(ctx, id),
			func() error { _, err := client.Webhooks.RotateSecret(ctx, id); return err }(),
			func() error { _, err := client.APIKeys.Retrieve(ctx, id); return err }(),
			client.APIKeys.Revoke(ctx, id),
			func() error { _, err := client.SMTPCredentials.Retrieve(ctx, id); return err }(),
			client.SMTPCredentials.Revoke(ctx, id),
			func() error { _, err := client.SMTPCredentials.ResetPassword(ctx, id); return err }(),
		}
		for i, err := range calls {
			if err == nil {
				t.Errorf("id %q call %d: expected an error", id, i)
				continue
			}
			asConfigError(t, err)
		}
		_, err := collect(t, client.Emails.Attachments.ListAll(ctx, id, nil))
		asConfigError(t, err)
	}
	if ts.Count() != 0 {
		t.Fatalf("no request should be sent, got %d", ts.Count())
	}
}

func TestNilInputs(t *testing.T) {
	ts := newTestServer(t, jsonHandler(200, map[string]any{}))
	client, _ := newTestClient(t, ts)
	ctx := context.Background()
	errs := []error{
		func() error { _, err := client.Emails.Send(ctx, nil); return err }(),
		func() error { _, err := client.Domains.Create(ctx, nil); return err }(),
		func() error { _, err := client.Suppressions.Create(ctx, nil); return err }(),
		func() error { _, err := client.Webhooks.Create(ctx, nil); return err }(),
		func() error { _, err := client.Webhooks.Update(ctx, "wh_1", nil); return err }(),
		func() error { _, err := client.APIKeys.Create(ctx, nil); return err }(),
		func() error { _, err := client.SMTPCredentials.Create(ctx, nil); return err }(),
	}
	for i, err := range errs {
		if err == nil {
			t.Errorf("call %d: expected an error", i)
			continue
		}
		asConfigError(t, err)
	}
}

func TestUnencodableBody(t *testing.T) {
	ts := newTestServer(t, jsonHandler(202, map[string]any{}))
	client, _ := newTestClient(t, ts)
	_, err := client.Emails.Send(context.Background(), &EmailInput{Headers: map[string]any{"X": make(chan int)}})
	asConfigError(t, err)
}

func TestEncodeURIComponent(t *testing.T) {
	cases := map[string]string{
		"user+tag@example.com": "user%2Btag%40example.com",
		"a/b?c#d":              "a%2Fb%3Fc%23d",
		"-_.!~*'()":            "-_.!~*'()",
		"é ":                   "%C3%A9%20",
	}
	for in, want := range cases {
		if got := encodeURIComponent(in); got != want {
			t.Errorf("encodeURIComponent(%q) = %q, want %q", in, got, want)
		}
	}
}
