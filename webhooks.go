package prontuno

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"iter"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// WebhookEventType is the type of a webhook event.
type WebhookEventType string

// Webhook event types.
const (
	EventEmailSent       WebhookEventType = "email.sent"
	EventEmailRejected   WebhookEventType = "email.rejected"
	EventEmailDeferred   WebhookEventType = "email.deferred"
	EventEmailDelivered  WebhookEventType = "email.delivered"
	EventEmailBounced    WebhookEventType = "email.bounced"
	EventEmailExpired    WebhookEventType = "email.expired"
	EventEmailComplained WebhookEventType = "email.complained"
)

// Webhook is a webhook endpoint.
type Webhook struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	URL       string             `json:"url"`
	Events    []WebhookEventType `json:"events"`
	DomainID  *string            `json:"domain_id"`
	IsGlobal  bool               `json:"is_global"`
	IsEnabled bool               `json:"is_enabled"`
	CreatedAt string             `json:"created_at"`
}

// WebhookWithSecret is a newly created webhook. Secret is returned only once.
type WebhookWithSecret struct {
	Webhook
	Secret string `json:"secret"`
}

// WebhookSecret is a webhook's new signing secret.
type WebhookSecret struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

// CreateWebhookInput is the input to Webhooks.Create. Leave DomainID nil for a
// webhook that covers every domain.
type CreateWebhookInput struct {
	Name      string             `json:"name"`
	URL       string             `json:"url"`
	Events    []WebhookEventType `json:"events"`
	DomainID  *string            `json:"domain_id,omitempty"`
	IsGlobal  *bool              `json:"is_global,omitempty"`
	IsEnabled *bool              `json:"is_enabled,omitempty"`
}

// UpdateWebhookInput is the input to Webhooks.Update. Only set fields are sent.
//
// To switch between all domains and one domain, set IsGlobal too: IsGlobal true with
// ClearDomainID, or IsGlobal false with a DomainID.
type UpdateWebhookInput struct {
	Name     *string
	URL      *string
	Events   []WebhookEventType
	DomainID *string
	// ClearDomainID sends "domain_id": null. It is ignored when DomainID is set.
	ClearDomainID bool
	IsGlobal      *bool
	IsEnabled     *bool
}

// MarshalJSON encodes only the fields that are set.
func (u UpdateWebhookInput) MarshalJSON() ([]byte, error) {
	body := map[string]any{}
	if u.Name != nil {
		body["name"] = *u.Name
	}
	if u.URL != nil {
		body["url"] = *u.URL
	}
	if u.Events != nil {
		body["events"] = u.Events
	}
	if u.DomainID != nil {
		body["domain_id"] = *u.DomainID
	} else if u.ClearDomainID {
		body["domain_id"] = nil
	}
	if u.IsGlobal != nil {
		body["is_global"] = *u.IsGlobal
	}
	if u.IsEnabled != nil {
		body["is_enabled"] = *u.IsEnabled
	}
	return json.Marshal(body)
}

// WebhooksService manages webhook endpoints and verifies webhook signatures.
type WebhooksService struct {
	client *Client
}

// Create creates a webhook. The signing Secret is returned only once.
func (s *WebhooksService) Create(ctx context.Context, input *CreateWebhookInput, opts ...RequestOption) (*WebhookWithSecret, error) {
	if input == nil {
		return nil, configError("a webhook input is required")
	}
	return call[WebhookWithSecret](ctx, s.client, apiRequest{method: http.MethodPost, path: "webhooks", body: input}, opts)
}

// Retrieve returns a webhook.
func (s *WebhooksService) Retrieve(ctx context.Context, webhookID string, opts ...RequestOption) (*Webhook, error) {
	id, err := pathID("webhook", webhookID)
	if err != nil {
		return nil, err
	}
	return call[Webhook](ctx, s.client, apiRequest{method: http.MethodGet, path: "webhooks/" + id}, opts)
}

// Update changes a webhook. Updates are never retried automatically.
func (s *WebhooksService) Update(ctx context.Context, webhookID string, input *UpdateWebhookInput, opts ...RequestOption) (*Webhook, error) {
	id, err := pathID("webhook", webhookID)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, configError("a webhook update input is required")
	}
	return call[Webhook](ctx, s.client, apiRequest{method: http.MethodPatch, path: "webhooks/" + id, body: input}, opts)
}

// Delete deletes a webhook.
func (s *WebhooksService) Delete(ctx context.Context, webhookID string, opts ...RequestOption) error {
	id, err := pathID("webhook", webhookID)
	if err != nil {
		return err
	}
	return s.client.do(ctx, apiRequest{method: http.MethodDelete, path: "webhooks/" + id}, nil, opts)
}

// RotateSecret replaces the webhook's signing secret. The previous secret stops
// working immediately.
func (s *WebhooksService) RotateSecret(ctx context.Context, webhookID string, opts ...RequestOption) (*WebhookSecret, error) {
	id, err := pathID("webhook", webhookID)
	if err != nil {
		return nil, err
	}
	return call[WebhookSecret](ctx, s.client, apiRequest{method: http.MethodPost, path: "webhooks/" + id + "/rotate-secret"}, opts)
}

// List returns one page of webhooks. params may be nil.
func (s *WebhooksService) List(ctx context.Context, params *ListParams, opts ...RequestOption) (*ListResponse[Webhook], error) {
	if params == nil {
		params = &ListParams{}
	}
	query := url.Values{}
	setQueryInt(query, "limit", params.Limit)
	setQuery(query, "cursor", params.Cursor)
	return call[ListResponse[Webhook]](ctx, s.client, apiRequest{method: http.MethodGet, path: "webhooks", query: query}, opts)
}

// ListAll iterates over every webhook. params may be nil.
func (s *WebhooksService) ListAll(ctx context.Context, params *ListParams, opts ...RequestOption) iter.Seq2[Webhook, error] {
	p := ListParams{}
	if params != nil {
		p = *params
	}
	return listAll(ctx, p.MaxPages, p.Cursor, func(ctx context.Context, cursor string) (*ListResponse[Webhook], error) {
		page := p
		page.Cursor = cursor
		return s.List(ctx, &page, opts...)
	})
}

// VerifySignature is VerifyWebhookSignature. It doesn't use the client's API keys.
func (s *WebhooksService) VerifySignature(payload []byte, signature, secret string, opts ...WebhookOption) error {
	return VerifyWebhookSignature(payload, signature, secret, opts...)
}

// ConstructEvent is ConstructWebhookEvent. It doesn't use the client's API keys.
func (s *WebhooksService) ConstructEvent(payload []byte, signature, secret string, opts ...WebhookOption) (*WebhookEvent, error) {
	return ConstructWebhookEvent(payload, signature, secret, opts...)
}

// SignatureHeader is the header that carries a webhook's signature.
const SignatureHeader = "Prontuno-Signature"

// DefaultWebhookTolerance is the maximum signature age accepted by default.
const DefaultWebhookTolerance = 5 * time.Minute

// WebhookOption configures webhook verification.
type WebhookOption func(*webhookConfig)

type webhookConfig struct {
	tolerance time.Duration
	now       func() time.Time
}

// WithTolerance sets the maximum signature age (default 5 minutes). Zero disables
// the timestamp check; a negative tolerance is rejected.
func WithTolerance(tolerance time.Duration) WebhookOption {
	return func(c *webhookConfig) { c.tolerance = tolerance }
}

// WithCurrentTime sets the time signatures are checked against, instead of time.Now.
func WithCurrentTime(now time.Time) WebhookOption {
	return func(c *webhookConfig) { c.now = func() time.Time { return now } }
}

// VerifyWebhookSignature checks that signature, the Prontuno-Signature header value,
// is a valid HMAC-SHA256 signature of the exact raw request body made with secret,
// and that it is recent. It returns a *WebhookSignatureVerificationError otherwise.
func VerifyWebhookSignature(payload []byte, signature, secret string, opts ...WebhookOption) error {
	cfg := webhookConfig{tolerance: DefaultWebhookTolerance, now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if signature == "" {
		return &WebhookSignatureVerificationError{Message: "missing Prontuno-Signature header"}
	}
	if secret == "" {
		return &WebhookSignatureVerificationError{Message: "a webhook signing secret is required"}
	}

	timestamp, signatures, ok := parseSignatureHeader(signature)
	if !ok {
		return &WebhookSignatureVerificationError{Message: "Prontuno-Signature header has an invalid format"}
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10) + "."))
	mac.Write(payload)
	expected := mac.Sum(nil)

	matched := false
	for _, candidate := range signatures {
		if len(candidate) != 64 {
			continue
		}
		decoded, err := hex.DecodeString(candidate)
		if err != nil {
			continue
		}
		if hmac.Equal(decoded, expected) {
			matched = true
		}
	}
	if !matched {
		return &WebhookSignatureVerificationError{Message: "webhook signature does not match the payload"}
	}

	if cfg.tolerance < 0 {
		return &WebhookSignatureVerificationError{Message: "webhook tolerance must not be negative"}
	}
	if cfg.tolerance > 0 {
		age := cfg.now().Sub(time.Unix(timestamp, 0))
		if age < 0 {
			age = -age
		}
		if age > cfg.tolerance {
			return &WebhookSignatureVerificationError{Message: "webhook signature timestamp is outside the tolerance window"}
		}
	}
	return nil
}

func parseSignatureHeader(value string) (int64, []string, bool) {
	var timestampValue string
	foundTimestamp := false
	var signatures []string
	for _, part := range strings.Split(value, ",") {
		pieces := strings.Split(strings.TrimSpace(part), "=")
		key, val := pieces[0], ""
		if len(pieces) > 1 {
			val = pieces[1]
		}
		switch key {
		case "t":
			if !foundTimestamp {
				timestampValue, foundTimestamp = val, true
			}
		case "v1":
			signatures = append(signatures, val)
		}
	}
	timestamp, err := strconv.ParseInt(timestampValue, 10, 64)
	if err != nil || timestamp <= 0 || len(signatures) == 0 {
		return 0, nil, false
	}
	return timestamp, signatures, true
}

// WebhookEvent is a verified webhook event. Data holds the event's data object; use
// EmailData to decode it for the email.* events.
type WebhookEvent struct {
	EventID   string           `json:"event_id"`
	WebhookID string           `json:"webhook_id"`
	Type      WebhookEventType `json:"type"`
	CreatedAt string           `json:"created_at"`
	Data      json.RawMessage  `json:"data"`
}

// EmailEventBounce describes a bounce.
type EmailEventBounce struct {
	// Type is "permanent", "transient" or "undetermined".
	Type               string  `json:"type"`
	EnhancedStatusCode *string `json:"enhanced_status_code"`
	DiagnosticCode     *string `json:"diagnostic_code"`
}

// EmailEventData is the data of an email.* webhook event. Fields that don't apply to
// an event's type are nil.
type EmailEventData struct {
	EmailID       string        `json:"email_id"`
	DomainID      *string       `json:"domain_id"`
	MessageID     *string       `json:"message_id"`
	Subject       *string       `json:"subject"`
	FromEmail     *string       `json:"from_email"`
	FromName      string        `json:"from_name"`
	ToEmail       *string       `json:"to_email"`
	RecipientType RecipientType `json:"recipient_type"`
	Domain        *string       `json:"domain"`

	SentAt       *string `json:"sent_at"`
	DeliveredAt  *string `json:"delivered_at"`
	DeferredAt   *string `json:"deferred_at"`
	BouncedAt    *string `json:"bounced_at"`
	RejectedAt   *string `json:"rejected_at"`
	ExpiredAt    *string `json:"expired_at"`
	ComplainedAt *string `json:"complained_at"`

	// Reason explains a bounce, rejection or expiry.
	Reason *string `json:"reason"`
	// ReasonCode is set on email.rejected events.
	ReasonCode *string `json:"reason_code"`
	// Bounce is set on email.bounced events.
	Bounce *EmailEventBounce `json:"bounce"`
}

// EmailData decodes Data for an email.* event.
func (e *WebhookEvent) EmailData() (*EmailEventData, error) {
	var data EmailEventData
	if err := json.Unmarshal(e.Data, &data); err != nil {
		return nil, &WebhookPayloadError{Message: "webhook event data is not valid email event data", Err: err}
	}
	return &data, nil
}

// ConstructWebhookEvent verifies the signature, then parses the event. Event types
// added to Prontuno after this SDK version are returned as they are, so handle
// unrecognized Type values with a default branch instead of failing the delivery.
func ConstructWebhookEvent(payload []byte, signature, secret string, opts ...WebhookOption) (*WebhookEvent, error) {
	if err := VerifyWebhookSignature(payload, signature, secret, opts...); err != nil {
		return nil, err
	}

	if !json.Valid(payload) {
		return nil, &WebhookPayloadError{Message: "webhook payload is not valid JSON"}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return nil, &WebhookPayloadError{Message: "webhook payload does not match the Prontuno event schema"}
	}

	var event WebhookEvent
	ok := jsonString(fields["event_id"], &event.EventID) &&
		jsonString(fields["webhook_id"], &event.WebhookID) &&
		jsonString(fields["type"], (*string)(&event.Type)) && event.Type != "" &&
		jsonString(fields["created_at"], &event.CreatedAt)
	data := bytes.TrimSpace(fields["data"])
	if !ok || len(data) == 0 || data[0] != '{' {
		return nil, &WebhookPayloadError{Message: "webhook payload does not match the Prontuno event schema"}
	}
	event.Data = append(json.RawMessage(nil), data...)
	return &event, nil
}

func jsonString(raw json.RawMessage, out *string) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' {
		return false
	}
	return json.Unmarshal(raw, out) == nil
}
