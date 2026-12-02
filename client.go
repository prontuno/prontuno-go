// Package prontuno is the official Go client for the Prontuno email API.
//
// Create a client with a sending key (for Emails.Send and Emails.SendBatch) and a
// management key (for everything else):
//
//	client, err := prontuno.NewClient(
//		prontuno.WithSendingKey(os.Getenv("PRONTUNO_SENDING_KEY")),
//		prontuno.WithManagementKey(os.Getenv("PRONTUNO_MANAGEMENT_KEY")),
//	)
//
// Request and response types use the API's snake_case JSON field names, so they
// match the Prontuno API reference directly.
package prontuno

import (
	"context"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Version is the version of this SDK.
const Version = "0.1.0"

const (
	// DefaultBaseURL is the API endpoint used when no base URL is configured.
	DefaultBaseURL = "https://api.prontuno.net/v1"
	// DefaultTimeout applies to each attempt of a request, including reading the response.
	DefaultTimeout = 30 * time.Second
	// DefaultMaxRetries is the number of automatic retries for retryable requests.
	DefaultMaxRetries = 2
	// DefaultMaxResponseSize is the largest response body the client reads, in bytes.
	DefaultMaxResponseSize int64 = 10 * 1024 * 1024

	baseURLEnv       = "PRONTUNO_BASE_URL"
	maxRetryDelay    = 60 * time.Second
	defaultUserAgent = "prontuno-go/" + Version
)

// Client is a Prontuno API client. It is safe for concurrent use.
type Client struct {
	// Emails sends emails and reads sent emails and their attachments.
	Emails *EmailsService
	// Domains manages sending domains.
	Domains *DomainsService
	// Suppressions manages the suppression list.
	Suppressions *SuppressionsService
	// Webhooks manages webhook endpoints.
	Webhooks *WebhooksService
	// APIKeys manages API keys. It requires a management key.
	APIKeys *APIKeysService
	// SMTPCredentials manages SMTP credentials. It requires a management key.
	SMTPCredentials *SMTPCredentialsService
	// Usage reads plan usage, prepaid credits and resource limits.
	Usage *UsageService

	cfg clientConfig

	mu   sync.Mutex
	last *ResponseMetadata

	// Hooks replaced in tests.
	sleep  func(ctx context.Context, d time.Duration) error
	random func() float64
	now    func() time.Time
}

type clientConfig struct {
	apiKey          string
	sendingKey      string
	managementKey   string
	baseURL         string
	baseURLSet      bool
	timeout         time.Duration
	maxRetries      int
	maxResponseSize int64
	httpClient      *http.Client
	appInfo         string
	userAgent       string
}

// Option configures a Client created with NewClient.
type Option func(*clientConfig) error

// WithAPIKey sets one key for every request. WithSendingKey and WithManagementKey
// take precedence over it. A blank key counts as unset.
func WithAPIKey(key string) Option {
	return func(c *clientConfig) error {
		c.apiKey = key
		return nil
	}
}

// WithSendingKey sets the domain-bound sending key used by Emails.Send and
// Emails.SendBatch. A blank key counts as unset.
func WithSendingKey(key string) Option {
	return func(c *clientConfig) error {
		c.sendingKey = key
		return nil
	}
}

// WithManagementKey sets the key used for every request other than sends. A blank
// key counts as unset.
func WithManagementKey(key string) Option {
	return func(c *clientConfig) error {
		c.managementKey = key
		return nil
	}
}

// WithBaseURL sets the API endpoint. It takes precedence over the PRONTUNO_BASE_URL
// environment variable. The URL must use https; plain http is allowed only for
// loopback hosts (localhost, 127.0.0.1 and [::1]).
func WithBaseURL(baseURL string) Option {
	return func(c *clientConfig) error {
		c.baseURL = baseURL
		c.baseURLSet = true
		return nil
	}
}

// WithTimeout sets the timeout for each attempt of a request (default 30s). Waiting
// between retries doesn't count against it.
func WithTimeout(timeout time.Duration) Option {
	return func(c *clientConfig) error {
		if timeout <= 0 {
			return configError("timeout must be a positive duration")
		}
		c.timeout = timeout
		return nil
	}
}

// WithMaxRetries sets how many times a retryable request is retried (default 2).
func WithMaxRetries(maxRetries int) Option {
	return func(c *clientConfig) error {
		if maxRetries < 0 {
			return configError("maxRetries must be a non-negative integer")
		}
		c.maxRetries = maxRetries
		return nil
	}
}

// WithMaxResponseSize sets the largest response body the client reads, in bytes
// (default 10 MiB).
func WithMaxResponseSize(bytes int64) Option {
	return func(c *clientConfig) error {
		if bytes <= 0 {
			return configError("maxResponseSize must be a positive integer")
		}
		c.maxResponseSize = bytes
		return nil
	}
}

// WithHTTPClient sets the HTTP client used to send requests. The SDK applies its own
// per-attempt timeout through the request context.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *clientConfig) error {
		if httpClient == nil {
			return configError("httpClient must not be nil")
		}
		c.httpClient = httpClient
		return nil
	}
}

// WithAppInfo identifies your application in Prontuno's logs, for example
// "my-app/1.2.0". It is added after the SDK's own User-Agent, never instead of it.
func WithAppInfo(appInfo string) Option {
	return func(c *clientConfig) error {
		for _, r := range appInfo {
			if r < 0x20 || r == 0x7f {
				return configError("appInfo must be a single-line string")
			}
		}
		c.appInfo = strings.TrimSpace(appInfo)
		return nil
	}
}

// NewClient creates a Prontuno client. At least one of WithAPIKey, WithSendingKey or
// WithManagementKey is required.
func NewClient(opts ...Option) (*Client, error) {
	cfg := clientConfig{
		timeout:         DefaultTimeout,
		maxRetries:      DefaultMaxRetries,
		maxResponseSize: DefaultMaxResponseSize,
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cfg); err != nil {
			return nil, err
		}
	}
	return newClientFromConfig(cfg)
}

func newClientFromConfig(cfg clientConfig) (*Client, error) {
	apiKey := strings.TrimSpace(cfg.apiKey)
	cfg.apiKey = apiKey
	cfg.sendingKey = strings.TrimSpace(cfg.sendingKey)
	if cfg.sendingKey == "" {
		cfg.sendingKey = apiKey
	}
	cfg.managementKey = strings.TrimSpace(cfg.managementKey)
	if cfg.managementKey == "" {
		cfg.managementKey = apiKey
	}
	if cfg.sendingKey == "" && cfg.managementKey == "" {
		return nil, configError("a non-empty Prontuno API key is required (WithAPIKey, WithSendingKey, or WithManagementKey)")
	}

	rawBaseURL := cfg.baseURL
	if !cfg.baseURLSet {
		rawBaseURL = strings.TrimSpace(os.Getenv(baseURLEnv))
		if rawBaseURL == "" {
			rawBaseURL = DefaultBaseURL
		}
	}
	baseURL, err := normalizeBaseURL(rawBaseURL)
	if err != nil {
		return nil, err
	}
	cfg.baseURL = baseURL
	cfg.baseURLSet = true

	if cfg.httpClient == nil {
		cfg.httpClient = &http.Client{}
	}
	cfg.userAgent = defaultUserAgent
	if cfg.appInfo != "" {
		cfg.userAgent += " " + cfg.appInfo
	}

	c := &Client{
		cfg:    cfg,
		sleep:  sleepContext,
		random: rand.Float64,
		now:    time.Now,
	}
	c.Emails = &EmailsService{client: c, Attachments: &EmailAttachmentsService{client: c}}
	c.Domains = &DomainsService{client: c}
	c.Suppressions = &SuppressionsService{client: c}
	c.Webhooks = &WebhooksService{client: c}
	c.APIKeys = &APIKeysService{client: c}
	c.SMTPCredentials = &SMTPCredentialsService{client: c}
	c.Usage = &UsageService{client: c}
	return c, nil
}

// WithSendingKey returns a copy of the client that sends with a different domain's
// sending key, keeping every other setting, including the management key.
func (c *Client) WithSendingKey(sendingKey string) (*Client, error) {
	if strings.TrimSpace(sendingKey) == "" {
		return nil, configError("WithSendingKey requires a non-empty sending key")
	}
	cfg := c.cfg
	cfg.sendingKey = sendingKey
	clone, err := newClientFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	clone.sleep, clone.random, clone.now = c.sleep, c.random, c.now
	return clone, nil
}

// BaseURL returns the API endpoint the client sends requests to.
func (c *Client) BaseURL() string { return c.cfg.baseURL }

// UserAgent returns the User-Agent header the client sends.
func (c *Client) UserAgent() string { return c.cfg.userAgent }

// ResponseMetadata describes the most recently completed API response.
type ResponseMetadata struct {
	// RequestID is the x-request-id header, or "" when absent.
	RequestID string
	RateLimit RateLimit
}

// RateLimit holds the ratelimit-* response headers. Each is nil when absent or invalid.
type RateLimit struct {
	Limit     *int
	Remaining *int
	Reset     *int
}

// LastResponse returns metadata for the most recently completed response, or nil
// before any response has been received.
func (c *Client) LastResponse() *ResponseMetadata {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		return nil
	}
	copied := *c.last
	return &copied
}

func (c *Client) setLastResponse(meta *ResponseMetadata) {
	c.mu.Lock()
	c.last = meta
	c.mu.Unlock()
}

// normalizeBaseURL requires HTTPS so the API key is never sent in plain text. Plain
// HTTP is accepted only for loopback hosts, whose traffic never leaves the machine.
func normalizeBaseURL(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return "", configError("baseURL must be a valid absolute URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", configError("baseURL must use https (plain http is only allowed for loopback hosts)")
		}
	default:
		return "", configError("baseURL must use https")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimSuffix(u.String(), "/"), nil
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// String returns a pointer to v, for optional string fields.
func String(v string) *string { return &v }

// Bool returns a pointer to v, for optional boolean fields.
func Bool(v bool) *bool { return &v }
