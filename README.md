# Prontuno Go SDK

Official Go client for the [Prontuno API](https://prontuno.com/api-reference/general/introduction/). It supports email delivery, sending domains, suppressions, webhook endpoints, API keys, SMTP credentials, usage, cursor pagination, and signed webhook events.

## Installation

```bash
go get github.com/prontuno/prontuno-go
```

Go 1.23 or newer is required. The SDK uses only the standard library.

## Quick start

Prontuno has two kinds of API key: a **sending key**, which can only send email from one verified domain, and a **management key**, which can do everything else. Give the client both and it uses the right one for each call:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/prontuno/prontuno-go"
)

func main() {
	client, err := prontuno.NewClient(
		prontuno.WithSendingKey(os.Getenv("PRONTUNO_SENDING_KEY")),       // Emails.Send and Emails.SendBatch
		prontuno.WithManagementKey(os.Getenv("PRONTUNO_MANAGEMENT_KEY")), // everything else
	)
	if err != nil {
		log.Fatal(err)
	}

	result, err := client.Emails.Send(context.Background(), &prontuno.EmailInput{
		From:    "Acme <hello@mg.example.com>",
		To:      []string{"ada@example.com"},
		Subject: "Welcome to Acme",
		HTML:    "<h1>Welcome!</h1>",
	}, prontuno.WithIdempotencyKey("welcome-ada-2026-01-01"))
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println(result.Emails)
}
```

Request and response types use the API's snake_case JSON field names, so they match the Prontuno API directly. Fields the API can return as `null` are pointers, and timestamps are the API's ISO 8601 strings.

## API keys and routing

| Method                                                             | Key used        |
| ------------------------------------------------------------------ | --------------- |
| `Emails.Send`, `Emails.SendBatch`                                  | sending key     |
| Everything else, including `Emails.List` and `Emails.Retrieve`     | management key  |

- **One key for everything:** `prontuno.NewClient(prontuno.WithAPIKey(key))` uses that key for every request, for example a send-only app with just a sending key. `WithSendingKey` and `WithManagementKey` take precedence over `WithAPIKey`.
- **Missing keys fail early:** calling a method whose key isn't configured returns a `*prontuno.ConfigError` before any request is made. A send-only client calling `Domains.List` gets "GET /domains requires a management API key; pass WithManagementKey (or WithAPIKey) when creating the client" instead of a `403` from the API.
- **Blank keys count as unset**, so an empty environment variable doesn't send an empty `Authorization` header. At least one key is required.
- **Several sending domains:** each sending key belongs to one domain. Use the client's `WithSendingKey` method to get a client for another domain that keeps all other settings, including the management key:

```go
billing, err := client.WithSendingKey(os.Getenv("PRONTUNO_BILLING_SENDING_KEY"))
if err != nil {
	log.Fatal(err)
}
_, err = billing.Emails.Send(ctx, &prontuno.EmailInput{From: "billing@billing.example.com" /* ... */})
```

## Configuration

```go
client, err := prontuno.NewClient(
	prontuno.WithSendingKey(os.Getenv("PRONTUNO_SENDING_KEY")),
	prontuno.WithManagementKey(os.Getenv("PRONTUNO_MANAGEMENT_KEY")),
	prontuno.WithBaseURL("https://api.prontuno.net/v1"),
	prontuno.WithTimeout(30*time.Second),
	prontuno.WithMaxRetries(2),
	prontuno.WithMaxResponseSize(10*1024*1024),
	prontuno.WithHTTPClient(&http.Client{Transport: myTransport}),
	prontuno.WithAppInfo("my-app/1.2.0"),
)
```

`WithAppInfo` identifies your application in Prontuno's logs. It's added after the SDK's own User-Agent, so requests are sent as `prontuno-go/0.1.0 my-app/1.2.0`.

The base URL defaults to `https://api.prontuno.net/v1`. To point every client at a different endpoint without code changes, set `PRONTUNO_BASE_URL` in the environment; `WithBaseURL` takes precedence, and a blank value falls back to the default.

Custom API endpoints must use HTTPS. Plain HTTP is accepted only for loopback hosts (`localhost`, `127.0.0.1` and `[::1]`).

GET and DELETE requests are retried for transient responses (`408`, `429`, `5xx`), network errors, and timeouts. Sends are retried only when they have an idempotency key; other POST and PATCH requests are never automatically retried. Retries back off exponentially with jitter. The timeout applies to each attempt, so waiting between retries doesn't count against it; `Retry-After` is honoured up to 60 seconds. If a DELETE is retried after an attempt whose outcome is unknown (a network error, timeout, `408` or `5xx`) and the retry finds the resource already gone (`404`, or `409 already_revoked`), the call succeeds. Cancelling the context stops the request and any wait between retries, and returns the context's error.

Identifiers are checked before any request, so an empty ID returns a `*prontuno.ConfigError`. Responses are limited to 10 MiB by default; larger responses fail with an error matching `prontuno.ErrResponseTooLarge` and are not retried.

The metadata for the most recently completed response is available from `client.LastResponse()`, including the request ID and rate-limit values. The client is safe for concurrent use.

## Emails

### Send one email

```go
report, _ := os.ReadFile("report.pdf")

_, err := client.Emails.Send(ctx, &prontuno.EmailInput{
	From:    "Acme <hello@mg.example.com>",
	To:      []string{"ada@example.com", "grace@example.com"},
	Cc:      []string{"team@example.com"},
	ReplyTo: "support@example.com",
	Subject: "Your report",
	Text:    "The report is attached.",
	Headers: map[string]any{"X-Entity-Ref-ID": "order-1234"},
	Attachments: []prontuno.Attachment{
		{Filename: "report.pdf", Content: report, ContentType: "application/pdf"},
	},
}, prontuno.WithIdempotencyKey(orderID))
```

Attachment `Content` is the raw file bytes; the SDK base64-encodes it. Set `ContentID` to reference an inline attachment as `cid:<ContentID>`. Every email needs a `Text` body, an `HTML` body, or both. Each email can have up to 100 recipients across `To`, `Cc`, and `Bcc`, and must be 25 MB or less once encoded with its attachments. A batch holds up to 1,000 emails; if any item is invalid, nothing is sent.

### Send a batch

```go
result, err := client.Emails.SendBatch(ctx, []prontuno.EmailInput{
	{From: "hello@mg.example.com", To: []string{"ada@example.com"}, Subject: "Hello", Text: "Hi Ada"},
	{From: "hello@mg.example.com", To: []string{"grace@example.com"}, Subject: "Hello", Text: "Hi Grace"},
}, prontuno.WithIdempotencyKey(batchID))
// result.Emails[i] lists the accepted emails for item i.
```

### Retrieve and list

```go
email, err := client.Emails.Retrieve(ctx, "email_01kx...")
// email.Text and email.HTML are nil when absent or unavailable.

page, err := client.Emails.List(ctx, &prontuno.EmailListParams{
	Limit:    50,
	Status:   prontuno.EmailStatusDelivered,
	DomainID: "dom_01kx...",
})
// page.Data, page.Pagination.HasMore, page.Pagination.NextCursor

for email, err := range client.Emails.ListAll(ctx, &prontuno.EmailListParams{Status: prontuno.EmailStatusBounced}) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(email.ID, email.RejectionReason)
}
```

`ListAll` methods return an `iter.Seq2[T, error]` that fetches pages as you range over it. An error is yielded once and ends the iteration; breaking out of the loop stops fetching. Automatic pagination rejects repeated cursors and inconsistent pagination metadata, and reads at most 1,000 pages by default; set `MaxPages` in the params to choose a different limit. Set `Cursor` to resume from a previous page.

`Retrieve` returns the full email, including its stored `Text` and `HTML` bodies and its `Attachments`. List results contain only the status and metadata, so call `Retrieve` when you need the content.

### Attachments

Attachments on a sent email come with a short-lived signed `DownloadURL` that is valid for one hour, until `ExpiresAt`. Both are `nil` while a file hasn't finished uploading, and `Emails.Attachments.Retrieve` returns a `403 attachment_unavailable` `*prontuno.APIError` until it has.

```go
page, err := client.Emails.Attachments.List(ctx, "email_01kx...", &prontuno.ListParams{Limit: 20})

for attachment, err := range client.Emails.Attachments.ListAll(ctx, "email_01kx...", nil) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(*attachment.Filename, *attachment.Size)
}

// Fetch a fresh link for one attachment, then download it.
attachment, err := client.Emails.Attachments.Retrieve(ctx, "email_01kx...", "att_01kx...")
if err == nil && attachment.DownloadURL != nil {
	resp, err := http.Get(*attachment.DownloadURL)
	// ...
}
```

Download links expire, so request a fresh one with `Emails.Attachments.Retrieve` (or `Emails.Retrieve`) instead of storing them. Treat `DownloadURL` as opaque: it may be served from Prontuno's CDN or directly from storage, so don't parse it or depend on its host or path. Fetch it directly, without your API key. `ContentDisposition` (`inline` or `attachment`) describes how the file was attached to the email, not how the link is served. A temporary storage outage returns a retryable `503 storage_unavailable`, which the SDK retries automatically.

## Domains

```go
domain, err := client.Domains.Create(ctx, &prontuno.CreateDomainInput{Domain: "mg.example.com"})
fmt.Println(domain.DNSRecords)

current, err := client.Domains.Retrieve(ctx, domain.ID)
page, err := client.Domains.List(ctx, &prontuno.ListParams{Limit: 50})

for domain, err := range client.Domains.ListAll(ctx, nil) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(domain.Domain, domain.IsVerified)
}
```

## Suppressions

```go
suppression, err := client.Suppressions.Create(ctx, &prontuno.CreateSuppressionInput{Email: "user@example.com"})

_, err = client.Suppressions.Retrieve(ctx, suppression.ID)
_, err = client.Suppressions.Retrieve(ctx, "user@example.com")
err = client.Suppressions.Delete(ctx, suppression.ID)

for s, err := range client.Suppressions.ListAll(ctx, &prontuno.SuppressionListParams{Email: "user@example.com"}) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(s.Email, s.Type)
}
```

Only manual suppressions can be deleted through the API.

## Webhook endpoints

```go
webhook, err := client.Webhooks.Create(ctx, &prontuno.CreateWebhookInput{
	Name:   "Production app",
	URL:    "https://example.com/webhooks/prontuno",
	Events: []prontuno.WebhookEventType{prontuno.EventEmailDelivered, prontuno.EventEmailBounced, prontuno.EventEmailComplained},
	// Leave DomainID nil for a team-wide webhook, or scope it to one verified domain:
	// DomainID: prontuno.String("dom_01kx..."),
})

// The signing secret is returned only once. Store it securely.
fmt.Println(webhook.Secret)

_, err = client.Webhooks.Retrieve(ctx, webhook.ID)
_, err = client.Webhooks.Update(ctx, webhook.ID, &prontuno.UpdateWebhookInput{IsEnabled: prontuno.Bool(false)})
// Switching scope needs IsGlobal as well as the domain:
_, err = client.Webhooks.Update(ctx, webhook.ID, &prontuno.UpdateWebhookInput{IsGlobal: prontuno.Bool(false), DomainID: prontuno.String("dom_01kx...")})
_, err = client.Webhooks.Update(ctx, webhook.ID, &prontuno.UpdateWebhookInput{IsGlobal: prontuno.Bool(true), ClearDomainID: true})

secret, err := client.Webhooks.RotateSecret(ctx, webhook.ID)

for item, err := range client.Webhooks.ListAll(ctx, nil) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(item.Name, item.Events)
}

err = client.Webhooks.Delete(ctx, webhook.ID)
```

`UpdateWebhookInput` sends only the fields you set. Webhook updates are never retried automatically.

### Event types

| Event              | Constant                        | Sent when                                                                                                   |
| ------------------ | ------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `email.sent`       | `prontuno.EventEmailSent`       | Prontuno's outbound mail server accepted the email for delivery.                                            |
| `email.delivered`  | `prontuno.EventEmailDelivered`  | The recipient's mail server accepted the email.                                                             |
| `email.deferred`   | `prontuno.EventEmailDeferred`   | The recipient's mail server temporarily refused the email. Delivery is retried.                             |
| `email.bounced`    | `prontuno.EventEmailBounced`    | The recipient's mail server permanently refused the email.                                                  |
| `email.expired`    | `prontuno.EventEmailExpired`    | Delivery was retried until the retry period ran out without success.                                        |
| `email.rejected`   | `prontuno.EventEmailRejected`   | Prontuno refused the email before sending it, for example because the recipient is on the suppression list. |
| `email.complained` | `prontuno.EventEmailComplained` | The recipient reported the email as spam to their mailbox provider.                                         |

Subscribe to any combination with `Events`. Each event's data describes the email it relates to.

Rotating a secret invalidates the previous one immediately, so update your receiver right away.

## API keys

Managing API keys requires a `management` API key.

```go
// Key permissions (scopes) come from its type and can't be chosen individually.
sendingKey, err := client.APIKeys.Create(ctx, &prontuno.CreateAPIKeyInput{
	Name:     "Production sender",
	Type:     prontuno.APIKeyTypeSending, // email:send from one verified domain
	DomainID: "dom_01kx...",
})

// The plaintext key is returned only once. Store it securely.
fmt.Println(sendingKey.Key)

_, err = client.APIKeys.Create(ctx, &prontuno.CreateAPIKeyInput{Name: "Support agent", Type: prontuno.APIKeyTypeMCP})
_, err = client.APIKeys.Create(ctx, &prontuno.CreateAPIKeyInput{
	Name:              "Agent that sends",
	Type:              prontuno.APIKeyTypeMCP,
	AllowEmailSending: true,
	DomainID:          "dom_01kx...",
})
_, err = client.APIKeys.Create(ctx, &prontuno.CreateAPIKeyInput{Name: "Ops automation", Type: prontuno.APIKeyTypeManagement})

_, err = client.APIKeys.Retrieve(ctx, sendingKey.ID) // includes revoked keys

for key, err := range client.APIKeys.ListAll(ctx, &prontuno.APIKeyListParams{
	Status: prontuno.CredentialStatusFilterAll,
	Type:   prontuno.APIKeyTypeSending,
}) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(key.Name, key.Status, key.LastUsedAt)
}

// Requests using a revoked key fail immediately. Revoking twice returns 409 already_revoked.
err = client.APIKeys.Revoke(ctx, sendingKey.ID)
```

| Type         | Scopes                                                                                                        |
| ------------ | ------------------------------------------------------------------------------------------------------------- |
| `sending`    | `email:send` for one verified domain (`DomainID` required)                                                    |
| `mcp`        | Account read and management scopes, plus `email:send` with `AllowEmailSending: true` and a `DomainID`        |
| `management` | The `mcp` account scopes without `email:send`, plus `api_keys:*` and `smtp_credentials:*`                     |

`List` and `ListAll` return active keys by default; set `Status` to `prontuno.CredentialStatusFilterRevoked` or `prontuno.CredentialStatusFilterAll` to include others.

## SMTP credentials

```go
credential, err := client.SMTPCredentials.Create(ctx, &prontuno.CreateSMTPCredentialInput{
	Name:     "Legacy CRM",
	DomainID: "dom_01kx...",
})

// Use these as the SMTP login. The password is returned only once.
fmt.Println(credential.Username, credential.Password)

reset, err := client.SMTPCredentials.ResetPassword(ctx, credential.ID) // old password stops working

_, err = client.SMTPCredentials.Retrieve(ctx, credential.ID)
for item, err := range client.SMTPCredentials.ListAll(ctx, &prontuno.SMTPCredentialListParams{Status: prontuno.CredentialStatusFilterAll}) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(item.Username, item.Status)
}

err = client.SMTPCredentials.Revoke(ctx, credential.ID) // SMTP logins fail immediately
```

Creating API keys and SMTP credentials, and resetting passwords, are never retried automatically, so a timeout can't create a duplicate secret.

## Usage

```go
usage, err := client.Usage.Retrieve(ctx)

if usage.Subscription != nil && usage.Subscription.IsActive {
	fmt.Println(usage.Subscription.RecipientsRemaining) // nil on the unlimited plan
}
fmt.Println(usage.Credits.Balance)        // prepaid credits; one covers one recipient
fmt.Println(usage.Limits.Domains.Used)    // Limit is nil when unlimited
```

Sends draw on the subscription allowance first while it's active, then on prepaid credits. `Subscription` is `nil` when the team has no plan, and `RecipientsRemaining` is `0` while the subscription isn't active.

## Errors

Every error the SDK returns implements `prontuno.Error`. Use `errors.As` with the concrete types for details:

```go
_, err := client.Emails.Retrieve(ctx, "email_missing")

var apiErr *prontuno.APIError
if errors.As(err, &apiErr) {
	fmt.Println(apiErr.StatusCode)      // 404
	fmt.Println(apiErr.Code)            // "not_found"
	fmt.Println(apiErr.Message)
	fmt.Println(apiErr.RequestID)       // x-request-id
	fmt.Println(apiErr.Retryable)
	fmt.Println(apiErr.SuggestedAction)
	fmt.Println(apiErr.Details)         // validation/batch details, when present
	fmt.Println(apiErr.RetryAfter)      // seconds, when the API sends Retry-After
	fmt.Println(apiErr.RateLimit)
}
```

| Type                                          | Returned when                                                                                           |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------------- |
| `*prontuno.APIError`                          | The API returned an error response.                                                                     |
| `*prontuno.ConfigError`                       | The client options, a request option, an identifier, or a required key is invalid. No request was sent. |
| `*prontuno.ConnectionError`                   | The API couldn't be reached or returned an unusable response.                                           |
| `*prontuno.TimeoutError`                      | An attempt exceeded the timeout. `errors.As` also matches it as a `*prontuno.ConnectionError`.          |
| `*prontuno.WebhookSignatureVerificationError` | A webhook signature is missing, malformed, doesn't match, or is too old.                                |
| `*prontuno.WebhookPayloadError`               | A correctly signed webhook payload isn't a valid event.                                                 |

When the context is cancelled or its deadline passes, the SDK returns the context's error (`context.Canceled` or `context.DeadlineExceeded`).

## Webhooks

Prontuno signs the exact raw request body with HMAC-SHA256. Read the body as bytes and verify it before parsing; don't decode and re-encode it first.

```go
secret := strings.TrimSpace(os.Getenv("PRONTUNO_WEBHOOK_SIGNING_SECRET"))
if secret == "" {
	log.Fatal("PRONTUNO_WEBHOOK_SIGNING_SECRET is required")
}

http.HandleFunc("POST /webhooks/prontuno", func(w http.ResponseWriter, r *http.Request) {
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "could not read body", http.StatusBadRequest)
		return
	}

	event, err := prontuno.ConstructWebhookEvent(payload, r.Header.Get(prontuno.SignatureHeader), secret)
	if err != nil {
		// *prontuno.WebhookSignatureVerificationError or *prontuno.WebhookPayloadError
		http.Error(w, "invalid webhook", http.StatusBadRequest)
		return
	}

	switch event.Type {
	case prontuno.EventEmailDelivered:
		data, _ := event.EmailData()
		log.Println(data.EmailID, *data.DeliveredAt)
	case prontuno.EventEmailBounced:
		data, _ := event.EmailData()
		log.Println(*data.Reason, data.Bounce.Type)
	case prontuno.EventEmailComplained:
		data, _ := event.EmailData()
		log.Println("Recipient marked the email as spam", *data.ToEmail)
	default:
		// Event types added after this SDK version arrive here; acknowledge them.
	}

	w.WriteHeader(http.StatusNoContent)
})
```

`event.Data` holds the raw `data` object; `event.EmailData()` decodes it for the `email.*` events, leaving fields that don't apply to the event's type `nil`.

The default timestamp tolerance is five minutes. Pass `prontuno.WithTolerance(0)` to skip the timestamp check, or another duration to change it. To verify without parsing, call `prontuno.VerifyWebhookSignature(payload, signature, secret)` or `client.Webhooks.VerifySignature(...)`. The standalone functions don't need an API key.

Webhook requests include these useful headers:

- `Prontuno-Event`
- `Prontuno-Event-Id`
- `Prontuno-Webhook-Id`
- `Prontuno-Signature` (`t=<unix-seconds>,v1=<hex-hmac>`)
- `Prontuno-Delivery-Attempt`
- `Idempotency-Key` (the event ID)

See [Event types](#event-types) for every event and when it's sent.

Respond with any `2xx` status after processing. Use the event ID to make your handler idempotent because deliveries can be retried.

## Request options

Every method takes a `context.Context` first and accepts per-request options:

```go
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()

email, err := client.Emails.Retrieve(ctx, "email_01kx...",
	prontuno.WithRequestTimeout(10*time.Second),
	prontuno.WithRequestMaxRetries(1),
	prontuno.WithRequestMaxResponseSize(2*1024*1024),
	prontuno.WithHeader("X-Correlation-Id", "job_123"),
)
```

`WithIdempotencyKey` is accepted by `Emails.Send` and `Emails.SendBatch`; other methods return a `*prontuno.ConfigError` when it's set.

## License

The Prontuno Go SDK is open-sourced software licensed under the [MIT license](LICENSE.md).
