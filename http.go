package prontuno

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// RequestOption customizes a single API request.
type RequestOption func(*requestOptions)

type requestOptions struct {
	timeout         *time.Duration
	maxRetries      *int
	maxResponseSize *int64
	header          http.Header
	idempotencyKey  string
}

// WithIdempotencyKey sets the Idempotency-Key header. It is supported by
// Emails.Send and Emails.SendBatch, and makes those sends safe to retry
// automatically. Other methods return a *ConfigError when it is set.
func WithIdempotencyKey(key string) RequestOption {
	return func(o *requestOptions) { o.idempotencyKey = key }
}

// WithHeader adds an extra header to the request. The SDK's own Accept,
// Authorization, User-Agent, Content-Type and Idempotency-Key headers take precedence.
func WithHeader(key, value string) RequestOption {
	return func(o *requestOptions) {
		if o.header == nil {
			o.header = http.Header{}
		}
		o.header.Add(key, value)
	}
}

// WithRequestTimeout overrides the client's per-attempt timeout for one request.
func WithRequestTimeout(timeout time.Duration) RequestOption {
	return func(o *requestOptions) { o.timeout = &timeout }
}

// WithRequestMaxRetries overrides the client's retry count for one request.
func WithRequestMaxRetries(maxRetries int) RequestOption {
	return func(o *requestOptions) { o.maxRetries = &maxRetries }
}

// WithRequestMaxResponseSize overrides the client's maximum response size, in bytes,
// for one request.
func WithRequestMaxResponseSize(bytes int64) RequestOption {
	return func(o *requestOptions) { o.maxResponseSize = &bytes }
}

type apiRequest struct {
	method string
	path   string
	query  url.Values
	body   any
	// sending authenticates with the sending key instead of the management key.
	sending bool
	// idempotent allows WithIdempotencyKey.
	idempotent bool
}

type attemptResult struct {
	status int
	header http.Header
	body   []byte
}

func (c *Client) do(ctx context.Context, r apiRequest, out any, opts []RequestOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var ro requestOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&ro)
		}
	}
	timeout := c.cfg.timeout
	if ro.timeout != nil {
		timeout = *ro.timeout
	}
	maxRetries := c.cfg.maxRetries
	if ro.maxRetries != nil {
		maxRetries = *ro.maxRetries
	}
	maxResponseSize := c.cfg.maxResponseSize
	if ro.maxResponseSize != nil {
		maxResponseSize = *ro.maxResponseSize
	}
	if timeout <= 0 {
		return configError("timeout must be a positive duration")
	}
	if maxRetries < 0 {
		return configError("maxRetries must be a non-negative integer")
	}
	if maxResponseSize <= 0 {
		return configError("maxResponseSize must be a positive integer")
	}
	if ro.idempotencyKey != "" && !r.idempotent {
		return configError("WithIdempotencyKey is only supported by Emails.Send and Emails.SendBatch")
	}

	apiKey, role, option := c.cfg.managementKey, "management", "WithManagementKey"
	if r.sending {
		apiKey, role, option = c.cfg.sendingKey, "sending", "WithSendingKey"
	}
	if apiKey == "" {
		return configError("%s /%s requires a %s API key; pass %s (or WithAPIKey) when creating the client", r.method, r.path, role, option)
	}

	fullURL := c.cfg.baseURL + "/" + strings.TrimPrefix(r.path, "/")
	if len(r.query) > 0 {
		fullURL += "?" + r.query.Encode()
	}

	header := http.Header{}
	for key, values := range ro.header {
		header[http.CanonicalHeaderKey(key)] = append([]string(nil), values...)
	}
	header.Set("Accept", "application/json")
	header.Set("Authorization", "Bearer "+apiKey)
	header.Set("User-Agent", c.cfg.userAgent)

	var body []byte
	if r.body != nil {
		// Like JSON.stringify, leave <, > and & unescaped in HTML bodies.
		var buf bytes.Buffer
		encoder := json.NewEncoder(&buf)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(r.body); err != nil {
			return configError("request body could not be encoded as JSON: %v", err)
		}
		body = bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
		header.Set("Content-Type", "application/json")
	}
	if ro.idempotencyKey != "" {
		header.Set("Idempotency-Key", ro.idempotencyKey)
	}

	safeToRetry := r.method == http.MethodGet || r.method == http.MethodDelete || ro.idempotencyKey != ""
	// Set once an attempt may have reached the API without a usable response, so a
	// retried DELETE that finds the resource already gone counts as success.
	mayHaveApplied := false

	for attempt := 0; ; attempt++ {
		result, err := c.attempt(ctx, r.method, fullURL, header, body, timeout, maxResponseSize)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if errors.Is(err, ErrResponseTooLarge) || attempt >= maxRetries || !safeToRetry {
				return err
			}
			mayHaveApplied = true
			if err := c.sleep(ctx, c.retryDelay(attempt, nil)); err != nil {
				return err
			}
			continue
		}

		c.setLastResponse(&ResponseMetadata{
			RequestID: result.header.Get("X-Request-Id"),
			RateLimit: rateLimitFromHeader(result.header),
		})

		if result.status >= 200 && result.status < 300 {
			if out == nil || result.body == nil {
				return nil
			}
			if err := json.Unmarshal(result.body, out); err != nil {
				return &ConnectionError{Message: "Prontuno API returned an unexpected response", Err: err}
			}
			return nil
		}

		apiErr := newAPIError(result.status, result.body, result.header)
		if mayHaveApplied && r.method == http.MethodDelete && isAlreadyDeleted(apiErr) {
			return nil
		}
		if attempt >= maxRetries || !safeToRetry || !isRetryableStatus(apiErr) {
			return apiErr
		}
		mayHaveApplied = mayHaveApplied || apiErr.StatusCode == http.StatusRequestTimeout || apiErr.StatusCode >= 500
		if err := c.sleep(ctx, c.retryDelay(attempt, result.header)); err != nil {
			return err
		}
	}
}

// attempt sends one HTTP request. The timeout covers the request and reading the body.
func (c *Client) attempt(ctx context.Context, method, fullURL string, header http.Header, body []byte, timeout time.Duration, maxResponseSize int64) (*attemptResult, error) {
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(attemptCtx, method, fullURL, reader)
	if err != nil {
		return nil, &ConnectionError{Message: "could not create the request", Err: err}
	}
	req.Header = header.Clone()

	resp, err := c.cfg.httpClient.Do(req)
	if err != nil {
		return nil, attemptError(ctx, attemptCtx, err, timeout)
	}
	defer resp.Body.Close()

	result := &attemptResult{status: resp.StatusCode, header: resp.Header}
	if resp.StatusCode == http.StatusNoContent {
		return result, nil
	}
	if resp.ContentLength > maxResponseSize {
		return nil, responseSizeError(maxResponseSize)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize+1))
	if err != nil {
		return nil, attemptError(ctx, attemptCtx, err, timeout)
	}
	if int64(len(data)) > maxResponseSize {
		return nil, responseSizeError(maxResponseSize)
	}

	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	if ok {
		if len(bytes.TrimSpace(data)) == 0 {
			return nil, &ConnectionError{Message: "Prontuno API returned an empty response"}
		}
		if !json.Valid(data) {
			return nil, &ConnectionError{Message: "Prontuno API returned invalid JSON"}
		}
	}
	result.body = data
	return result, nil
}

func attemptError(ctx, attemptCtx context.Context, err error, timeout time.Duration) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(attemptCtx.Err(), context.DeadlineExceeded) {
		return &TimeoutError{Timeout: timeout, Err: err}
	}
	return &ConnectionError{Message: "could not connect to the Prontuno API", Err: err}
}

func responseSizeError(maxResponseSize int64) *ConnectionError {
	return &ConnectionError{
		Message:  fmt.Sprintf("Prontuno API response exceeded the maximum size of %d bytes", maxResponseSize),
		tooLarge: true,
	}
}

// isAlreadyDeleted reports whether a DELETE retried after an attempt that may have
// succeeded found the resource gone.
func isAlreadyDeleted(err *APIError) bool {
	return err.StatusCode == http.StatusNotFound ||
		(err.StatusCode == http.StatusConflict && err.Code == "already_revoked")
}

func isRetryableStatus(err *APIError) bool {
	return err.StatusCode == http.StatusRequestTimeout ||
		err.StatusCode == http.StatusTooManyRequests ||
		err.StatusCode >= 500 ||
		(err.StatusCode == http.StatusConflict && err.Code == "idempotency_request_in_progress")
}

// retryDelay honours Retry-After (seconds or an HTTP date) up to 60 seconds, and
// otherwise backs off exponentially with jitter.
func (c *Client) retryDelay(attempt int, header http.Header) time.Duration {
	if header != nil {
		if value := strings.TrimSpace(header.Get("Retry-After")); value != "" {
			if seconds, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds >= 0 {
				return min(time.Duration(seconds*float64(time.Second)), maxRetryDelay)
			}
			if date, err := http.ParseTime(value); err == nil {
				return min(max(date.Sub(c.now()), 0), maxRetryDelay)
			}
		}
	}
	base := 5 * time.Second
	if attempt < 4 {
		base = min(500*time.Millisecond<<attempt, 5*time.Second)
	}
	return time.Duration(float64(base) * (0.75 + c.random()*0.5))
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// pathID encodes one identifier as a path segment, rejecting values that would
// change the path.
func pathID(label, id string) (string, error) {
	if strings.TrimSpace(id) == "" || id == "." || id == ".." {
		return "", configError("a %s identifier is required", label)
	}
	return encodeURIComponent(id), nil
}

// encodeURIComponent matches JavaScript's encodeURIComponent, so identifiers such as
// email addresses are encoded the same way by every Prontuno SDK.
func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ('a' <= ch && ch <= 'z') || ('A' <= ch && ch <= 'Z') || ('0' <= ch && ch <= '9') ||
			strings.IndexByte("-_.!~*'()", ch) >= 0 {
			b.WriteByte(ch)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[ch>>4])
		b.WriteByte(hex[ch&15])
	}
	return b.String()
}

func setQuery(query url.Values, key, value string) {
	if value != "" {
		query.Set(key, value)
	}
}

func setQueryInt(query url.Values, key string, value int) {
	if value != 0 {
		query.Set(key, strconv.Itoa(value))
	}
}

func call[T any](ctx context.Context, c *Client, r apiRequest, opts []RequestOption) (*T, error) {
	var out T
	if err := c.do(ctx, r, &out, opts); err != nil {
		return nil, err
	}
	return &out, nil
}
