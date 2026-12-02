package prontuno

import (
	"context"
	"iter"
	"net/http"
	"net/url"
)

// APIKeysService manages API keys. It requires a management key.
type APIKeysService struct {
	client *Client
}

// Create creates an API key. The plaintext Key is returned only once, so store it
// securely. Creation is never retried automatically.
func (s *APIKeysService) Create(ctx context.Context, input *CreateAPIKeyInput, opts ...RequestOption) (*APIKeyWithSecret, error) {
	if input == nil {
		return nil, configError("an API key input is required")
	}
	return call[APIKeyWithSecret](ctx, s.client, apiRequest{method: http.MethodPost, path: "api-keys", body: input}, opts)
}

// Retrieve returns an API key, including revoked keys.
func (s *APIKeysService) Retrieve(ctx context.Context, apiKeyID string, opts ...RequestOption) (*APIKey, error) {
	id, err := pathID("API key", apiKeyID)
	if err != nil {
		return nil, err
	}
	return call[APIKey](ctx, s.client, apiRequest{method: http.MethodGet, path: "api-keys/" + id}, opts)
}

// Revoke permanently revokes an API key. Requests using it fail immediately.
func (s *APIKeysService) Revoke(ctx context.Context, apiKeyID string, opts ...RequestOption) error {
	id, err := pathID("API key", apiKeyID)
	if err != nil {
		return err
	}
	return s.client.do(ctx, apiRequest{method: http.MethodDelete, path: "api-keys/" + id}, nil, opts)
}

// List returns one page of API keys (active keys unless Status says otherwise).
// params may be nil.
func (s *APIKeysService) List(ctx context.Context, params *APIKeyListParams, opts ...RequestOption) (*ListResponse[APIKey], error) {
	if params == nil {
		params = &APIKeyListParams{}
	}
	query := url.Values{}
	setQueryInt(query, "limit", params.Limit)
	setQuery(query, "cursor", params.Cursor)
	setQuery(query, "status", string(params.Status))
	setQuery(query, "type", string(params.Type))
	return call[ListResponse[APIKey]](ctx, s.client, apiRequest{method: http.MethodGet, path: "api-keys", query: query}, opts)
}

// ListAll iterates over every API key matching params. params may be nil.
func (s *APIKeysService) ListAll(ctx context.Context, params *APIKeyListParams, opts ...RequestOption) iter.Seq2[APIKey, error] {
	p := APIKeyListParams{}
	if params != nil {
		p = *params
	}
	return listAll(ctx, p.MaxPages, p.Cursor, func(ctx context.Context, cursor string) (*ListResponse[APIKey], error) {
		page := p
		page.Cursor = cursor
		return s.List(ctx, &page, opts...)
	})
}
