package prontuno

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Error is implemented by every error the SDK returns, so
//
//	var perr prontuno.Error
//	if errors.As(err, &perr) { ... }
//
// matches any Prontuno error. Use the concrete types (*APIError, *ConfigError,
// *ConnectionError, *TimeoutError, *WebhookSignatureVerificationError and
// *WebhookPayloadError) for details.
type Error interface {
	error
	prontunoError()
}

// ErrResponseTooLarge matches (with errors.Is) the *ConnectionError returned when a
// response exceeds the maximum response size. Such responses are never retried.
var ErrResponseTooLarge = errors.New("prontuno: response exceeded the maximum size")

// ConfigError reports invalid client configuration or request input, detected
// before any request is sent.
type ConfigError struct {
	Message string
}

func (e *ConfigError) Error() string { return "prontuno: " + e.Message }
func (*ConfigError) prontunoError()  {}

func configError(format string, args ...any) *ConfigError {
	if len(args) == 0 {
		return &ConfigError{Message: format}
	}
	return &ConfigError{Message: fmt.Sprintf(format, args...)}
}

// ConnectionError reports a failure to get a usable response from the API: a network
// error, an empty or invalid successful response, an oversized response, or
// inconsistent pagination metadata.
type ConnectionError struct {
	Message string
	// Err is the underlying error, when there is one.
	Err error

	tooLarge bool
}

func (e *ConnectionError) Error() string {
	if e.Err != nil {
		return "prontuno: " + e.Message + ": " + e.Err.Error()
	}
	return "prontuno: " + e.Message
}

func (e *ConnectionError) Unwrap() error { return e.Err }

// Is reports whether target is ErrResponseTooLarge for an oversized response.
func (e *ConnectionError) Is(target error) bool {
	return e.tooLarge && target == ErrResponseTooLarge
}

func (*ConnectionError) prontunoError() {}

// TimeoutError reports that one attempt of a request exceeded the configured timeout.
// errors.As also matches it as a *ConnectionError.
type TimeoutError struct {
	// Timeout is the per-attempt timeout that was exceeded.
	Timeout time.Duration
	Err     error
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("prontuno: Prontuno API request timed out after %s", e.Timeout)
}

func (e *TimeoutError) Unwrap() error { return e.Err }

// As lets errors.As match a *TimeoutError as a *ConnectionError.
func (e *TimeoutError) As(target any) bool {
	if t, ok := target.(**ConnectionError); ok {
		*t = &ConnectionError{
			Message: fmt.Sprintf("Prontuno API request timed out after %s", e.Timeout),
			Err:     e.Err,
		}
		return true
	}
	return false
}

func (*TimeoutError) prontunoError() {}

// WebhookSignatureVerificationError reports a webhook whose signature is missing,
// malformed, doesn't match the payload, or is outside the tolerance window.
type WebhookSignatureVerificationError struct {
	Message string
}

func (e *WebhookSignatureVerificationError) Error() string { return "prontuno: " + e.Message }
func (*WebhookSignatureVerificationError) prontunoError()  {}

// WebhookPayloadError reports a correctly signed webhook whose payload isn't a valid
// Prontuno event.
type WebhookPayloadError struct {
	Message string
	Err     error
}

func (e *WebhookPayloadError) Error() string {
	if e.Err != nil {
		return "prontuno: " + e.Message + ": " + e.Err.Error()
	}
	return "prontuno: " + e.Message
}

func (e *WebhookPayloadError) Unwrap() error { return e.Err }
func (*WebhookPayloadError) prontunoError()  {}

// SuggestedAction is the API's hint for handling an error.
type SuggestedAction string

// Suggested actions returned by the API.
const (
	SuggestedActionFixInput                 SuggestedAction = "fix_input"
	SuggestedActionRetryLater               SuggestedAction = "retry_later"
	SuggestedActionContactSupport           SuggestedAction = "contact_support"
	SuggestedActionReauthenticate           SuggestedAction = "reauthenticate"
	SuggestedActionCheckPermissions         SuggestedAction = "check_permissions"
	SuggestedActionCheckServerConfiguration SuggestedAction = "check_server_configuration"
	SuggestedActionCheckEndpoint            SuggestedAction = "check_endpoint"
	SuggestedActionUseNewIdempotencyKey     SuggestedAction = "use_new_idempotency_key"
	SuggestedActionTopUpCredits             SuggestedAction = "top_up_credits"
)

// ErrorDetail is one error from an API error body. Batch validation errors set Index
// and Errors instead of Code and Message.
type ErrorDetail struct {
	Code              string          `json:"code,omitempty"`
	Message           string          `json:"message,omitempty"`
	Field             string          `json:"field,omitempty"`
	Value             any             `json:"value,omitempty"`
	Path              string          `json:"path,omitempty"`
	Detail            string          `json:"detail,omitempty"`
	Retryable         *bool           `json:"retryable,omitempty"`
	SuggestedAction   SuggestedAction `json:"suggested_action,omitempty"`
	RetryAfterSeconds *float64        `json:"retry_after_seconds,omitempty"`
	RetryStrategy     string          `json:"retry_strategy,omitempty"`
	AvailableCredits  *float64        `json:"available_credits,omitempty"`
	Meta              map[string]any  `json:"meta,omitempty"`

	// Index is the position of the invalid item in a batch.
	Index *int `json:"index,omitempty"`
	// Errors lists the errors for the batch item at Index.
	Errors []ErrorDetail `json:"errors,omitempty"`
}

// APIError is an error response from the Prontuno API.
type APIError struct {
	// StatusCode is the HTTP status code.
	StatusCode int
	// Code is the machine-readable error code, such as "not_found".
	Code    string
	Message string
	// RequestID is the x-request-id response header, or "" when absent.
	RequestID string
	// Retryable reports whether the request may succeed if retried. It comes from the
	// body's error.retryable, defaulting to true for 5xx statuses.
	Retryable       bool
	SuggestedAction SuggestedAction
	// Details holds validation or batch errors from the body's errors array.
	Details []ErrorDetail
	// Body is the decoded response body.
	Body   map[string]any
	Header http.Header
	// RetryAfter is the Retry-After header in seconds, or nil when absent or a date.
	RetryAfter *int
	RateLimit  RateLimit
}

func (e *APIError) Error() string {
	return fmt.Sprintf("prontuno: %s (status %d, code %s)", e.Message, e.StatusCode, e.Code)
}

func (*APIError) prontunoError() {}

func newAPIError(status int, body []byte, header http.Header) *APIError {
	parsed := parseErrorBody(body)
	err := &APIError{
		StatusCode: status,
		Code:       "api_error",
		Message:    fmt.Sprintf("Prontuno API request failed with status %d", status),
		RequestID:  header.Get("X-Request-Id"),
		Retryable:  status >= 500,
		Body:       parsed,
		Header:     header,
		RetryAfter: parseIntHeader(header, "Retry-After"),
		RateLimit:  rateLimitFromHeader(header),
	}

	if raw, ok := parsed["error"].(map[string]any); ok {
		primary := decodeErrorDetail(raw)
		if primary.Code != "" {
			err.Code = primary.Code
		}
		if primary.Message != "" {
			err.Message = primary.Message
		}
		if primary.Retryable != nil {
			err.Retryable = *primary.Retryable
		}
		err.SuggestedAction = primary.SuggestedAction
	}
	if list, ok := parsed["errors"].([]any); ok {
		err.Details = make([]ErrorDetail, 0, len(list))
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				err.Details = append(err.Details, decodeErrorDetail(m))
			}
		}
	}
	return err
}

// parseErrorBody decodes an error response body. Empty or non-object bodies become an
// empty map, and non-JSON text becomes an invalid_response error.
func parseErrorBody(body []byte) map[string]any {
	if len(strings.TrimSpace(string(body))) == 0 {
		return map[string]any{}
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return map[string]any{"error": map[string]any{
			"code":      "invalid_response",
			"message":   string(body),
			"retryable": false,
		}}
	}
	if m, ok := value.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// decodeErrorDetail converts a decoded error object, keeping the fields whose types
// match when others don't.
func decodeErrorDetail(raw map[string]any) ErrorDetail {
	var detail ErrorDetail
	if encoded, err := json.Marshal(raw); err == nil && json.Unmarshal(encoded, &detail) == nil {
		return detail
	}
	detail = ErrorDetail{}
	detail.Code, _ = raw["code"].(string)
	detail.Message, _ = raw["message"].(string)
	detail.Field, _ = raw["field"].(string)
	detail.Detail, _ = raw["detail"].(string)
	detail.Path, _ = raw["path"].(string)
	detail.Value = raw["value"]
	if action, ok := raw["suggested_action"].(string); ok {
		detail.SuggestedAction = SuggestedAction(action)
	}
	if retryable, ok := raw["retryable"].(bool); ok {
		detail.Retryable = &retryable
	}
	return detail
}

func parseIntHeader(header http.Header, name string) *int {
	value := header.Get(name)
	if value == "" {
		return nil
	}
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || math.Abs(parsed) > math.MaxInt32 {
		return nil
	}
	n := int(parsed)
	return &n
}

func rateLimitFromHeader(header http.Header) RateLimit {
	return RateLimit{
		Limit:     parseIntHeader(header, "RateLimit-Limit"),
		Remaining: parseIntHeader(header, "RateLimit-Remaining"),
		Reset:     parseIntHeader(header, "RateLimit-Reset"),
	}
}
