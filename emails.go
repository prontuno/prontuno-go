package prontuno

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"iter"
	"net/http"
	"net/url"
)

// EmailInput is one email to send. It needs a Text body, an HTML body, or both.
type EmailInput struct {
	// From is the sender, such as "Acme <hello@mg.example.com>".
	From string   `json:"from"`
	To   []string `json:"to"`
	Cc   []string `json:"cc,omitempty"`
	Bcc  []string `json:"bcc,omitempty"`
	// Subject is the subject line.
	Subject string `json:"subject"`
	ReplyTo string `json:"reply_to,omitempty"`
	Text    string `json:"text,omitempty"`
	HTML    string `json:"html,omitempty"`
	// Headers are custom message headers. Values must be strings, numbers, booleans
	// or nil.
	Headers     map[string]any `json:"headers,omitempty"`
	Attachments []Attachment   `json:"attachments,omitempty"`
}

// Attachment is a file attached to an outgoing email. Content holds the raw bytes;
// the SDK base64-encodes them.
type Attachment struct {
	Filename    string
	Content     []byte
	ContentType string
	// ContentID makes the attachment available inline, as cid:<ContentID>.
	ContentID string
}

// MarshalJSON encodes the attachment with base64 content.
func (a Attachment) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Filename    string `json:"filename"`
		Content     string `json:"content"`
		Encoding    string `json:"encoding"`
		ContentType string `json:"content_type,omitempty"`
		ContentID   string `json:"content_id,omitempty"`
	}{
		Filename:    a.Filename,
		Content:     base64.StdEncoding.EncodeToString(a.Content),
		Encoding:    "base64",
		ContentType: a.ContentType,
		ContentID:   a.ContentID,
	})
}

// EmailsService sends emails and reads sent emails.
type EmailsService struct {
	client *Client
	// Attachments reads the attachments of sent emails.
	Attachments *EmailAttachmentsService
}

// Send sends one email using the sending key. Pass WithIdempotencyKey so the send
// can be retried safely.
func (s *EmailsService) Send(ctx context.Context, email *EmailInput, opts ...RequestOption) (*SendEmailResponse, error) {
	if email == nil {
		return nil, configError("an email is required")
	}
	return call[SendEmailResponse](ctx, s.client, apiRequest{method: http.MethodPost, path: "emails", body: email, sending: true, idempotent: true}, opts)
}

// SendBatch sends up to 1,000 separate emails in one request using the sending key.
// If any item is invalid, nothing is sent.
func (s *EmailsService) SendBatch(ctx context.Context, emails []EmailInput, opts ...RequestOption) (*SendBatchResponse, error) {
	if emails == nil {
		emails = []EmailInput{}
	}
	body := struct {
		Emails []EmailInput `json:"emails"`
	}{emails}
	return call[SendBatchResponse](ctx, s.client, apiRequest{method: http.MethodPost, path: "emails/batch", body: body, sending: true, idempotent: true}, opts)
}

// Retrieve returns one email with its status, timestamps, stored bodies and attachments.
func (s *EmailsService) Retrieve(ctx context.Context, emailID string, opts ...RequestOption) (*EmailDetails, error) {
	id, err := pathID("email", emailID)
	if err != nil {
		return nil, err
	}
	return call[EmailDetails](ctx, s.client, apiRequest{method: http.MethodGet, path: "emails/" + id}, opts)
}

// List returns one page of sent emails. params may be nil.
func (s *EmailsService) List(ctx context.Context, params *EmailListParams, opts ...RequestOption) (*ListResponse[Email], error) {
	if params == nil {
		params = &EmailListParams{}
	}
	query := url.Values{}
	setQueryInt(query, "limit", params.Limit)
	setQuery(query, "cursor", params.Cursor)
	setQuery(query, "domain_id", params.DomainID)
	setQuery(query, "status", string(params.Status))
	return call[ListResponse[Email]](ctx, s.client, apiRequest{method: http.MethodGet, path: "emails", query: query}, opts)
}

// ListAll iterates over every sent email matching params, fetching pages as needed.
// params may be nil.
func (s *EmailsService) ListAll(ctx context.Context, params *EmailListParams, opts ...RequestOption) iter.Seq2[Email, error] {
	p := EmailListParams{}
	if params != nil {
		p = *params
	}
	return listAll(ctx, p.MaxPages, p.Cursor, func(ctx context.Context, cursor string) (*ListResponse[Email], error) {
		page := p
		page.Cursor = cursor
		return s.List(ctx, &page, opts...)
	})
}

// EmailAttachmentsService reads the attachments of sent emails.
type EmailAttachmentsService struct {
	client *Client
}

// List returns one page of a sent email's attachments, each with a fresh one-hour
// download URL. params may be nil.
func (s *EmailAttachmentsService) List(ctx context.Context, emailID string, params *ListParams, opts ...RequestOption) (*ListResponse[SentEmailAttachment], error) {
	id, err := pathID("email", emailID)
	if err != nil {
		return nil, err
	}
	if params == nil {
		params = &ListParams{}
	}
	query := url.Values{}
	setQueryInt(query, "limit", params.Limit)
	setQuery(query, "cursor", params.Cursor)
	return call[ListResponse[SentEmailAttachment]](ctx, s.client, apiRequest{method: http.MethodGet, path: "emails/" + id + "/attachments", query: query}, opts)
}

// ListAll iterates over every attachment of a sent email. params may be nil.
func (s *EmailAttachmentsService) ListAll(ctx context.Context, emailID string, params *ListParams, opts ...RequestOption) iter.Seq2[SentEmailAttachment, error] {
	p := ListParams{}
	if params != nil {
		p = *params
	}
	return listAll(ctx, p.MaxPages, p.Cursor, func(ctx context.Context, cursor string) (*ListResponse[SentEmailAttachment], error) {
		page := p
		page.Cursor = cursor
		return s.List(ctx, emailID, &page, opts...)
	})
}

// Retrieve returns attachment metadata with a fresh signed download URL that expires
// after one hour. It fails with a 403 attachment_unavailable *APIError while the
// file hasn't finished uploading.
func (s *EmailAttachmentsService) Retrieve(ctx context.Context, emailID, attachmentID string, opts ...RequestOption) (*SentEmailAttachment, error) {
	eid, err := pathID("email", emailID)
	if err != nil {
		return nil, err
	}
	aid, err := pathID("attachment", attachmentID)
	if err != nil {
		return nil, err
	}
	return call[SentEmailAttachment](ctx, s.client, apiRequest{method: http.MethodGet, path: "emails/" + eid + "/attachments/" + aid}, opts)
}
