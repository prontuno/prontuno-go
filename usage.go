package prontuno

import (
	"context"
	"net/http"
)

// UsageService reads plan usage.
type UsageService struct {
	client *Client
}

// Retrieve returns the team's plan usage, prepaid credits and resource limits.
func (s *UsageService) Retrieve(ctx context.Context, opts ...RequestOption) (*Usage, error) {
	return call[Usage](ctx, s.client, apiRequest{method: http.MethodGet, path: "usage"}, opts)
}
