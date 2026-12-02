package prontuno

// Timestamps are returned as the API's ISO 8601 strings. Fields the API may return
// as null are pointers.

// EmailStatus is the delivery status of a sent email.
type EmailStatus string

// Email statuses.
const (
	EmailStatusQueued     EmailStatus = "queued"
	EmailStatusSent       EmailStatus = "sent"
	EmailStatusDeferred   EmailStatus = "deferred"
	EmailStatusDelivered  EmailStatus = "delivered"
	EmailStatusBounced    EmailStatus = "bounced"
	EmailStatusExpired    EmailStatus = "expired"
	EmailStatusRejected   EmailStatus = "rejected"
	EmailStatusComplained EmailStatus = "complained"
)

// RecipientType says how a recipient was addressed.
type RecipientType string

// Recipient types.
const (
	RecipientTypeTo  RecipientType = "to"
	RecipientTypeCc  RecipientType = "cc"
	RecipientTypeBcc RecipientType = "bcc"
)

// AcceptedEmail is the outcome for one recipient of a send.
type AcceptedEmail struct {
	ID string `json:"id"`
	To string `json:"to"`
	// Status is "queued" or "rejected".
	Status          EmailStatus `json:"status"`
	RejectionCode   *string     `json:"rejection_code"`
	RejectionReason *string     `json:"rejection_reason"`
}

// SendEmailResponse lists one accepted email per recipient.
type SendEmailResponse struct {
	Emails []AcceptedEmail `json:"emails"`
}

// SendBatchResponse lists the accepted emails for each item of a batch, in order.
type SendBatchResponse struct {
	Emails [][]AcceptedEmail `json:"emails"`
}

// Email is a sent email as returned by list methods.
type Email struct {
	ID              string        `json:"id"`
	DomainID        *string       `json:"domain_id"`
	From            *string       `json:"from"`
	To              *string       `json:"to"`
	Subject         *string       `json:"subject"`
	RecipientType   RecipientType `json:"recipient_type"`
	Status          EmailStatus   `json:"status"`
	RejectionCode   *string       `json:"rejection_code"`
	RejectionReason *string       `json:"rejection_reason"`
	SentAt          *string       `json:"sent_at"`
	DeliveredAt     *string       `json:"delivered_at"`
	BouncedAt       *string       `json:"bounced_at"`
	DeferredAt      *string       `json:"deferred_at"`
	ExpiredAt       *string       `json:"expired_at"`
	RejectedAt      *string       `json:"rejected_at"`
}

// EmailDetails is a single email including its content, as returned by Emails.Retrieve.
type EmailDetails struct {
	Email
	// Text is the stored plain-text body, or nil when absent or unavailable.
	Text *string `json:"text"`
	// HTML is the stored HTML body, or nil when absent or unavailable.
	HTML        *string               `json:"html"`
	Attachments []SentEmailAttachment `json:"attachments"`
}

// SentEmailAttachment is an attachment on a sent email.
type SentEmailAttachment struct {
	ID          string  `json:"id"`
	Filename    *string `json:"filename"`
	ContentType string  `json:"content_type"`
	Size        *int64  `json:"size"`
	// SHA256 is the hex digest, or nil for attachments stored before hashes were recorded.
	SHA256    *string `json:"sha256"`
	ContentID *string `json:"content_id"`
	// ContentDisposition is how the file was attached to the email ("inline" or
	// "attachment"), not how the link is served.
	ContentDisposition string `json:"content_disposition"`
	// DownloadURL is a short-lived signed link, valid until ExpiresAt, or nil while
	// the file hasn't finished uploading. Treat it as opaque.
	DownloadURL *string `json:"download_url"`
	// ExpiresAt is when DownloadURL stops working, or nil with it.
	ExpiresAt *string `json:"expires_at"`
}

// EmailListParams filters Emails.List and Emails.ListAll.
type EmailListParams struct {
	Limit    int
	Cursor   string
	DomainID string
	Status   EmailStatus
	// MaxPages bounds how many pages ListAll reads (default 1000).
	MaxPages int
}

// DNSRecord is a DNS record a domain needs for verification.
type DNSRecord struct {
	// Status is "pending" or "verified".
	Status string `json:"status"`
	// RecordType is "CNAME" or "TXT".
	RecordType string `json:"record_type"`
	Hostname   string `json:"hostname"`
	Value      string `json:"value"`
	TTL        int    `json:"ttl"`
}

// Domain is a sending domain.
type Domain struct {
	ID             string  `json:"id"`
	Domain         string  `json:"domain"`
	IsVerified     bool    `json:"is_verified"`
	IsDisabled     bool    `json:"is_disabled"`
	DisabledReason *string `json:"disabled_reason"`
	CreatedAt      *string `json:"created_at"`
}

// DomainDetails is a domain with its DNS records.
type DomainDetails struct {
	ID             string      `json:"id"`
	Domain         string      `json:"domain"`
	IsVerified     bool        `json:"is_verified"`
	IsDisabled     bool        `json:"is_disabled"`
	DisabledReason *string     `json:"disabled_reason"`
	CreatedAt      *string     `json:"created_at"`
	DNSRecords     []DNSRecord `json:"dns_records"`
}

// CreateDomainInput is the input to Domains.Create.
type CreateDomainInput struct {
	Domain string `json:"domain"`
}

// Suppression is an address on the suppression list.
type Suppression struct {
	ID           string  `json:"id"`
	Email        string  `json:"email"`
	Type         *string `json:"type"`
	SuppressedAt *string `json:"suppressed_at"`
}

// CreateSuppressionInput is the input to Suppressions.Create.
type CreateSuppressionInput struct {
	Email string `json:"email"`
}

// SuppressionListParams filters Suppressions.List and Suppressions.ListAll.
type SuppressionListParams struct {
	Limit  int
	Cursor string
	Email  string
	// MaxPages bounds how many pages ListAll reads (default 1000).
	MaxPages int
}

// APIKeyType is the kind of API key. Its scopes are derived from the type.
type APIKeyType string

// API key types.
const (
	APIKeyTypeSending    APIKeyType = "sending"
	APIKeyTypeReceiving  APIKeyType = "receiving"
	APIKeyTypeMCP        APIKeyType = "mcp"
	APIKeyTypeManagement APIKeyType = "management"
)

// CredentialStatus is the status of an API key or SMTP credential.
type CredentialStatus string

// Credential statuses.
const (
	CredentialStatusActive   CredentialStatus = "active"
	CredentialStatusRevoked  CredentialStatus = "revoked"
	CredentialStatusDisabled CredentialStatus = "disabled"
)

// CredentialStatusFilter filters API key and SMTP credential lists.
type CredentialStatusFilter string

// Credential status filters. Lists return active credentials by default.
const (
	CredentialStatusFilterActive  CredentialStatusFilter = "active"
	CredentialStatusFilterRevoked CredentialStatusFilter = "revoked"
	CredentialStatusFilterAll     CredentialStatusFilter = "all"
)

// APIKey is an API key, without its secret.
type APIKey struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Type       APIKeyType       `json:"type"`
	Scopes     []string         `json:"scopes"`
	DomainID   *string          `json:"domain_id"`
	Domain     *string          `json:"domain"`
	Status     CredentialStatus `json:"status"`
	CreatedVia *string          `json:"created_via"`
	CreatedAt  string           `json:"created_at"`
	LastUsedAt *string          `json:"last_used_at"`
	ExpiresAt  *string          `json:"expires_at"`
	RevokedAt  *string          `json:"revoked_at"`
}

// APIKeyWithSecret is a newly created API key. Key is returned only once.
type APIKeyWithSecret struct {
	APIKey
	Key string `json:"key"`
}

// CreateAPIKeyInput is the input to APIKeys.Create.
//
// A "sending" key needs DomainID. An "mcp" key may set AllowEmailSending with a
// DomainID to also send email. A "management" key needs only a name.
type CreateAPIKeyInput struct {
	Name              string     `json:"name"`
	Type              APIKeyType `json:"type"`
	DomainID          string     `json:"domain_id,omitempty"`
	AllowEmailSending bool       `json:"allow_email_sending,omitempty"`
}

// APIKeyListParams filters APIKeys.List and APIKeys.ListAll.
type APIKeyListParams struct {
	Limit  int
	Cursor string
	Status CredentialStatusFilter
	Type   APIKeyType
	// MaxPages bounds how many pages ListAll reads (default 1000).
	MaxPages int
}

// SMTPCredential is an SMTP login, without its password.
type SMTPCredential struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	DomainID   *string          `json:"domain_id"`
	Domain     *string          `json:"domain"`
	Username   string           `json:"username"`
	Status     CredentialStatus `json:"status"`
	CreatedVia *string          `json:"created_via"`
	CreatedAt  string           `json:"created_at"`
	LastUsedAt *string          `json:"last_used_at"`
	RevokedAt  *string          `json:"revoked_at"`
}

// SMTPCredentialWithPassword is an SMTP credential with its password, which is
// returned only once.
type SMTPCredentialWithPassword struct {
	SMTPCredential
	Password string `json:"password"`
}

// CreateSMTPCredentialInput is the input to SMTPCredentials.Create.
type CreateSMTPCredentialInput struct {
	Name     string `json:"name"`
	DomainID string `json:"domain_id"`
}

// SMTPCredentialListParams filters SMTPCredentials.List and SMTPCredentials.ListAll.
type SMTPCredentialListParams struct {
	Limit  int
	Cursor string
	Status CredentialStatusFilter
	// MaxPages bounds how many pages ListAll reads (default 1000).
	MaxPages int
}

// SubscriptionPlan is a Prontuno plan.
type SubscriptionPlan string

// Subscription plans.
const (
	SubscriptionPlanStandard  SubscriptionPlan = "standard"
	SubscriptionPlanPlus      SubscriptionPlan = "plus"
	SubscriptionPlanUnlimited SubscriptionPlan = "unlimited"
)

// UsageSubscription is the team's subscription and its allowance.
type UsageSubscription struct {
	Plan SubscriptionPlan `json:"plan"`
	// Status is the billing status, such as "active", "past_due" or "canceled".
	Status *string `json:"status"`
	// IsActive reports whether sends currently draw on this plan's allowance.
	IsActive    bool    `json:"is_active"`
	PeriodStart *string `json:"period_start"`
	// PeriodEnd is when the allowance resets.
	PeriodEnd         *string `json:"period_end"`
	CancelAtPeriodEnd bool    `json:"cancel_at_period_end"`
	// RecipientsIncluded is nil on the unlimited plan.
	RecipientsIncluded *int64 `json:"recipients_included"`
	RecipientsUsed     int64  `json:"recipients_used"`
	// RecipientsRemaining is 0 while the subscription isn't active and nil on the
	// unlimited plan.
	RecipientsRemaining *int64 `json:"recipients_remaining"`
}

// UsageLimit is a resource count against its limit.
type UsageLimit struct {
	Used int64 `json:"used"`
	// Limit is nil when unlimited.
	Limit *int64 `json:"limit"`
}

// UsageCredits describes prepaid credits.
type UsageCredits struct {
	// Balance is the prepaid credits available. One credit covers one recipient.
	Balance   int64   `json:"balance"`
	ExpiresAt *string `json:"expires_at"`
}

// UsageLimits lists resource counts against the team's limits.
type UsageLimits struct {
	Domains UsageLimit `json:"domains"`
	// SharedTeams is nil when the key has no owning user.
	SharedTeams     *UsageLimit `json:"shared_teams"`
	APIKeys         UsageLimit  `json:"api_keys"`
	SMTPCredentials UsageLimit  `json:"smtp_credentials"`
}

// Usage is the team's plan usage, prepaid credits and resource limits.
type Usage struct {
	// Subscription is nil when the team has no plan.
	Subscription *UsageSubscription `json:"subscription"`
	Credits      UsageCredits       `json:"credits"`
	Limits       UsageLimits        `json:"limits"`
}
