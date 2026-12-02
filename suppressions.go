package prontuno

import (
	"context"
	"iter"
	"net/http"
	"net/url"
)

// SuppressionsService manages the suppression list.
type SuppressionsService struct {
	client *Client
}

// Create adds an address to the suppression list.
func (s *SuppressionsService) Create(ctx context.Context, input *CreateSuppressionInput, opts ...RequestOption) (*Suppression, error) {
	if input == nil {
		return nil, configError("a suppression input is required")
	}
	return call[Suppression](ctx, s.client, apiRequest{method: http.MethodPost, path: "suppressions", body: input}, opts)
}

// Retrieve returns a suppression by ID or email address.
func (s *SuppressionsService) Retrieve(ctx context.Context, idOrEmail string, opts ...RequestOption) (*Suppression, error) {
	id, err := pathID("suppression", idOrEmail)
	if err != nil {
		return nil, err
	}
	return call[Suppression](ctx, s.client, apiRequest{method: http.MethodGet, path: "suppressions/" + id}, opts)
}

// Delete removes a suppression by ID or email address. Only manual suppressions can
// be deleted.
func (s *SuppressionsService) Delete(ctx context.Context, idOrEmail string, opts ...RequestOption) error {
	id, err := pathID("suppression", idOrEmail)
	if err != nil {
		return err
	}
	return s.client.do(ctx, apiRequest{method: http.MethodDelete, path: "suppressions/" + id}, nil, opts)
}

// List returns one page of suppressions. params may be nil.
func (s *SuppressionsService) List(ctx context.Context, params *SuppressionListParams, opts ...RequestOption) (*ListResponse[Suppression], error) {
	if params == nil {
		params = &SuppressionListParams{}
	}
	query := url.Values{}
	setQueryInt(query, "limit", params.Limit)
	setQuery(query, "cursor", params.Cursor)
	setQuery(query, "email", params.Email)
	return call[ListResponse[Suppression]](ctx, s.client, apiRequest{method: http.MethodGet, path: "suppressions", query: query}, opts)
}

// ListAll iterates over every suppression matching params. params may be nil.
func (s *SuppressionsService) ListAll(ctx context.Context, params *SuppressionListParams, opts ...RequestOption) iter.Seq2[Suppression, error] {
	p := SuppressionListParams{}
	if params != nil {
		p = *params
	}
	return listAll(ctx, p.MaxPages, p.Cursor, func(ctx context.Context, cursor string) (*ListResponse[Suppression], error) {
		page := p
		page.Cursor = cursor
		return s.List(ctx, &page, opts...)
	})
}
