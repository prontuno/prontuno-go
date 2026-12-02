package prontuno

import (
	"context"
	"iter"
	"net/http"
	"net/url"
)

// DomainsService manages sending domains.
type DomainsService struct {
	client *Client
}

// Create adds a sending domain and returns the DNS records it needs.
func (s *DomainsService) Create(ctx context.Context, input *CreateDomainInput, opts ...RequestOption) (*DomainDetails, error) {
	if input == nil {
		return nil, configError("a domain input is required")
	}
	return call[DomainDetails](ctx, s.client, apiRequest{method: http.MethodPost, path: "domains", body: input}, opts)
}

// Retrieve returns a domain with its DNS records.
func (s *DomainsService) Retrieve(ctx context.Context, domainID string, opts ...RequestOption) (*DomainDetails, error) {
	id, err := pathID("domain", domainID)
	if err != nil {
		return nil, err
	}
	return call[DomainDetails](ctx, s.client, apiRequest{method: http.MethodGet, path: "domains/" + id}, opts)
}

// List returns one page of domains. params may be nil.
func (s *DomainsService) List(ctx context.Context, params *ListParams, opts ...RequestOption) (*ListResponse[Domain], error) {
	if params == nil {
		params = &ListParams{}
	}
	query := url.Values{}
	setQueryInt(query, "limit", params.Limit)
	setQuery(query, "cursor", params.Cursor)
	return call[ListResponse[Domain]](ctx, s.client, apiRequest{method: http.MethodGet, path: "domains", query: query}, opts)
}

// ListAll iterates over every domain. params may be nil.
func (s *DomainsService) ListAll(ctx context.Context, params *ListParams, opts ...RequestOption) iter.Seq2[Domain, error] {
	p := ListParams{}
	if params != nil {
		p = *params
	}
	return listAll(ctx, p.MaxPages, p.Cursor, func(ctx context.Context, cursor string) (*ListResponse[Domain], error) {
		page := p
		page.Cursor = cursor
		return s.List(ctx, &page, opts...)
	})
}
