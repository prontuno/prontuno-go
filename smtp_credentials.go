package prontuno

import (
	"context"
	"iter"
	"net/http"
	"net/url"
)

// SMTPCredentialsService manages SMTP credentials. It requires a management key.
type SMTPCredentialsService struct {
	client *Client
}

// Create creates an SMTP credential. The Password is returned only once, so store it
// securely. Creation is never retried automatically.
func (s *SMTPCredentialsService) Create(ctx context.Context, input *CreateSMTPCredentialInput, opts ...RequestOption) (*SMTPCredentialWithPassword, error) {
	if input == nil {
		return nil, configError("an SMTP credential input is required")
	}
	return call[SMTPCredentialWithPassword](ctx, s.client, apiRequest{method: http.MethodPost, path: "smtp-credentials", body: input}, opts)
}

// Retrieve returns an SMTP credential.
func (s *SMTPCredentialsService) Retrieve(ctx context.Context, smtpCredentialID string, opts ...RequestOption) (*SMTPCredential, error) {
	id, err := pathID("SMTP credential", smtpCredentialID)
	if err != nil {
		return nil, err
	}
	return call[SMTPCredential](ctx, s.client, apiRequest{method: http.MethodGet, path: "smtp-credentials/" + id}, opts)
}

// Revoke permanently revokes an SMTP credential. SMTP logins using it fail immediately.
func (s *SMTPCredentialsService) Revoke(ctx context.Context, smtpCredentialID string, opts ...RequestOption) error {
	id, err := pathID("SMTP credential", smtpCredentialID)
	if err != nil {
		return err
	}
	return s.client.do(ctx, apiRequest{method: http.MethodDelete, path: "smtp-credentials/" + id}, nil, opts)
}

// ResetPassword replaces the password. The old password stops working immediately.
// It is never retried automatically.
func (s *SMTPCredentialsService) ResetPassword(ctx context.Context, smtpCredentialID string, opts ...RequestOption) (*SMTPCredentialWithPassword, error) {
	id, err := pathID("SMTP credential", smtpCredentialID)
	if err != nil {
		return nil, err
	}
	return call[SMTPCredentialWithPassword](ctx, s.client, apiRequest{method: http.MethodPost, path: "smtp-credentials/" + id + "/reset-password"}, opts)
}

// List returns one page of SMTP credentials (active credentials unless Status says
// otherwise). params may be nil.
func (s *SMTPCredentialsService) List(ctx context.Context, params *SMTPCredentialListParams, opts ...RequestOption) (*ListResponse[SMTPCredential], error) {
	if params == nil {
		params = &SMTPCredentialListParams{}
	}
	query := url.Values{}
	setQueryInt(query, "limit", params.Limit)
	setQuery(query, "cursor", params.Cursor)
	setQuery(query, "status", string(params.Status))
	return call[ListResponse[SMTPCredential]](ctx, s.client, apiRequest{method: http.MethodGet, path: "smtp-credentials", query: query}, opts)
}

// ListAll iterates over every SMTP credential matching params. params may be nil.
func (s *SMTPCredentialsService) ListAll(ctx context.Context, params *SMTPCredentialListParams, opts ...RequestOption) iter.Seq2[SMTPCredential, error] {
	p := SMTPCredentialListParams{}
	if params != nil {
		p = *params
	}
	return listAll(ctx, p.MaxPages, p.Cursor, func(ctx context.Context, cursor string) (*ListResponse[SMTPCredential], error) {
		page := p
		page.Cursor = cursor
		return s.List(ctx, &page, opts...)
	})
}
