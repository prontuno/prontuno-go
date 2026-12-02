package prontuno

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestSendEmailWithAttachments(t *testing.T) {
	ts := newTestServer(t, jsonHandler(202, map[string]any{"emails": []any{
		map[string]any{"id": "email_1", "to": "ada@example.com", "status": "queued", "rejection_code": nil, "rejection_reason": nil},
		map[string]any{"id": "email_2", "to": "grace@example.com", "status": "rejected", "rejection_code": "suppressed", "rejection_reason": "On the suppression list"},
	}}))
	client, _ := newTestClient(t, ts)
	pdf := []byte{0x25, 0x50, 0x44, 0x46, 0x00, 0xff}
	res, err := client.Emails.Send(context.Background(), &EmailInput{
		From:    "Acme <hello@mg.example.com>",
		To:      []string{"ada@example.com", "grace@example.com"},
		Cc:      []string{"team@example.com"},
		Bcc:     []string{"audit@example.com"},
		ReplyTo: "support@example.com",
		Subject: "Your report",
		Text:    "The report is attached.",
		HTML:    "<p>The report is attached.</p>",
		Headers: map[string]any{"X-Entity-Ref-ID": "order-1234", "X-Priority": 1},
		Attachments: []Attachment{
			{Filename: "report.pdf", Content: pdf, ContentType: "application/pdf"},
			{Filename: "logo.png", Content: []byte("png"), ContentID: "logo"},
		},
	}, WithIdempotencyKey("idem_1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Emails) != 2 || res.Emails[0].ID != "email_1" || res.Emails[1].Status != EmailStatusRejected || *res.Emails[1].RejectionCode != "suppressed" || res.Emails[0].RejectionCode != nil {
		t.Fatalf("unexpected response: %+v", res)
	}

	r := ts.Requests()[0]
	if r.Method != "POST" || r.Path != "/emails" {
		t.Fatalf("%s %s", r.Method, r.Path)
	}
	body := r.JSON(t)
	want := map[string]any{
		"from":     "Acme <hello@mg.example.com>",
		"to":       []any{"ada@example.com", "grace@example.com"},
		"cc":       []any{"team@example.com"},
		"bcc":      []any{"audit@example.com"},
		"reply_to": "support@example.com",
		"subject":  "Your report",
		"text":     "The report is attached.",
		"html":     "<p>The report is attached.</p>",
		"headers":  map[string]any{"X-Entity-Ref-ID": "order-1234", "X-Priority": float64(1)},
		"attachments": []any{
			map[string]any{"filename": "report.pdf", "content": base64.StdEncoding.EncodeToString(pdf), "encoding": "base64", "content_type": "application/pdf"},
			map[string]any{"filename": "logo.png", "content": "cG5n", "encoding": "base64", "content_id": "logo"},
		},
	}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("body mismatch:\n got %#v\nwant %#v", body, want)
	}

	// Optional fields are omitted.
	ts2 := newTestServer(t, jsonHandler(202, map[string]any{"emails": []any{}}))
	client2, _ := newTestClient(t, ts2)
	client2.Emails.Send(context.Background(), &EmailInput{From: "a@x.com", To: []string{"b@x.com"}, Subject: "s", HTML: "<p>h</p>"})
	if got := string(ts2.Requests()[0].Body); got != `{"from":"a@x.com","to":["b@x.com"],"subject":"s","html":"<p>h</p>"}` {
		t.Fatalf("unexpected minimal body %s", got)
	}
}

func TestSendBatch(t *testing.T) {
	ts := newTestServer(t, jsonHandler(202, map[string]any{"emails": []any{
		[]any{map[string]any{"id": "email_1", "to": "ada@example.com", "status": "queued"}},
		[]any{map[string]any{"id": "email_2", "to": "grace@example.com", "status": "queued"}},
	}}))
	client, _ := newTestClient(t, ts)
	res, err := client.Emails.SendBatch(context.Background(), []EmailInput{
		{From: "hello@mg.example.com", To: []string{"ada@example.com"}, Subject: "Hello", Text: "Hi Ada"},
		{From: "hello@mg.example.com", To: []string{"grace@example.com"}, Subject: "Hello", Text: "Hi Grace",
			Attachments: []Attachment{{Filename: "a.txt", Content: []byte("hi")}}},
	}, WithIdempotencyKey("batch_1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Emails) != 2 || res.Emails[1][0].ID != "email_2" {
		t.Fatalf("unexpected response: %+v", res)
	}
	r := ts.Requests()[0]
	body := r.JSON(t)
	emails := body["emails"].([]any)
	second := emails[1].(map[string]any)
	att := second["attachments"].([]any)[0].(map[string]any)
	if r.Path != "/emails/batch" || len(emails) != 2 || att["content"] != "aGk=" || att["encoding"] != "base64" || r.Header.Get("Idempotency-Key") != "batch_1" {
		t.Fatalf("unexpected request: %s %s", r.Path, r.Body)
	}
}

func emailJSON(id string) map[string]any {
	return map[string]any{
		"id": id, "domain_id": "dom_1", "from": "a@x.com", "to": "b@x.com", "subject": "Hi",
		"recipient_type": "to", "status": "delivered", "rejection_code": nil, "rejection_reason": nil,
		"sent_at": "2026-01-01T00:00:00Z", "delivered_at": "2026-01-01T00:00:01Z", "bounced_at": nil,
		"deferred_at": nil, "expired_at": nil, "rejected_at": nil,
	}
}

func attachmentJSON(id string) map[string]any {
	return map[string]any{
		"id": id, "filename": "report.pdf", "content_type": "application/pdf", "size": 1234,
		"sha256": strings.Repeat("a", 64), "content_id": nil, "content_disposition": "attachment",
		"download_url": "https://cdn.example.com/x", "expires_at": "2026-01-01T01:00:00Z",
	}
}

func TestEmailRetrieveAndList(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, n int) {
		switch {
		case r.URL.Path == "/emails/email_1":
			details := emailJSON("email_1")
			details["text"] = "Hello"
			details["html"] = nil
			details["attachments"] = []any{attachmentJSON("att_1")}
			writeJSON(w, 200, details)
		case r.URL.Query().Get("cursor") == "":
			writeJSON(w, 200, page([]any{emailJSON("email_1"), emailJSON("email_2")}, true, "next"))
		default:
			writeJSON(w, 200, page([]any{emailJSON("email_3")}, false, nil))
		}
	})
	client, _ := newTestClient(t, ts, WithAPIKey(""), WithSendingKey("send"), WithManagementKey("manage"))
	ctx := context.Background()

	email, err := client.Emails.Retrieve(ctx, "email_1")
	if err != nil {
		t.Fatal(err)
	}
	if email.ID != "email_1" || *email.Text != "Hello" || email.HTML != nil || email.Status != EmailStatusDelivered ||
		email.RecipientType != RecipientTypeTo || *email.Attachments[0].Size != 1234 || *email.DeliveredAt != "2026-01-01T00:00:01Z" {
		t.Fatalf("unexpected email: %+v", email)
	}

	list, err := client.Emails.List(ctx, &EmailListParams{Limit: 2, Status: EmailStatusDelivered, DomainID: "dom_1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Data) != 2 || !list.Pagination.HasMore || *list.Pagination.NextCursor != "next" || list.Pagination.Limit != 2 {
		t.Fatalf("unexpected page: %+v", list)
	}

	all, err := collect(t, client.Emails.ListAll(ctx, &EmailListParams{Limit: 2, Status: EmailStatusBounced}))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[2].ID != "email_3" {
		t.Fatalf("unexpected items: %+v", all)
	}

	reqs := ts.Requests()
	q := mustQuery(t, reqs[1].Query)
	if q.Get("limit") != "2" || q.Get("status") != "delivered" || q.Get("domain_id") != "dom_1" || q.Has("cursor") {
		t.Fatalf("unexpected list query %q", reqs[1].Query)
	}
	q3 := mustQuery(t, reqs[3].Query)
	if q3.Get("cursor") != "next" || q3.Get("status") != "bounced" || q3.Get("limit") != "2" {
		t.Fatalf("unexpected second page query %q", reqs[3].Query)
	}
	for _, r := range reqs {
		if r.Header.Get("Authorization") != "Bearer manage" {
			t.Fatal("reads should use the management key")
		}
	}
	if _, err := client.Emails.List(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := ts.Requests()[4].Query; got != "" {
		t.Fatalf("nil params should send no query, got %q", got)
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestEmailAttachments(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/attachments/att_1"):
			writeJSON(w, 200, attachmentJSON("att_1"))
		case r.URL.Query().Get("cursor") == "":
			writeJSON(w, 200, page([]any{attachmentJSON("att_1")}, true, "c2"))
		default:
			writeJSON(w, 200, page([]any{attachmentJSON("att_2")}, false, nil))
		}
	})
	client, _ := newTestClient(t, ts)
	ctx := context.Background()

	list, err := client.Emails.Attachments.List(ctx, "email_1", &ListParams{Limit: 1})
	if err != nil || len(list.Data) != 1 {
		t.Fatalf("list: %v %+v", err, list)
	}
	all, err := collect(t, client.Emails.Attachments.ListAll(ctx, "email_1", nil))
	if err != nil || len(all) != 2 || all[1].ID != "att_2" {
		t.Fatalf("listAll: %v %+v", err, all)
	}
	att, err := client.Emails.Attachments.Retrieve(ctx, "email 1", "att_1")
	if err != nil {
		t.Fatal(err)
	}
	if *att.DownloadURL != "https://cdn.example.com/x" || att.ContentDisposition != "attachment" || att.ContentID != nil {
		t.Fatalf("unexpected attachment %+v", att)
	}
	reqs := ts.Requests()
	if reqs[0].Path != "/emails/email_1/attachments" || reqs[0].Query != "limit=1" || reqs[3].Path != "/emails/email%201/attachments/att_1" {
		t.Fatalf("unexpected paths: %s?%s, %s", reqs[0].Path, reqs[0].Query, reqs[3].Path)
	}

	// Repeated cursors stop the iteration.
	loop := newTestServer(t, jsonHandler(200, page([]any{attachmentJSON("att_1")}, true, "same")))
	client2, _ := newTestClient(t, loop)
	_, err = collect(t, client2.Emails.Attachments.ListAll(ctx, "email_1", &ListParams{Cursor: "same"}))
	if !strings.Contains(asConnectionError(t, err).Message, "repeated pagination cursor") || loop.Count() != 1 {
		t.Fatalf("got %v after %d requests", err, loop.Count())
	}
}

func TestAttachmentStorageErrors(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			writeJSON(w, 503, map[string]any{"error": map[string]any{"code": "storage_unavailable", "message": "x", "retryable": true}})
			return
		}
		writeJSON(w, 200, attachmentJSON("att_1"))
	})
	client, _ := newTestClient(t, ts)
	if _, err := client.Emails.Attachments.Retrieve(context.Background(), "email_1", "att_1"); err != nil || ts.Count() != 2 {
		t.Fatalf("storage outages should be retried: %v", err)
	}

	pending := newTestServer(t, jsonHandler(403, errorBody("attachment_unavailable", "Not uploaded yet")))
	client2, _ := newTestClient(t, pending)
	_, err := client2.Emails.Attachments.Retrieve(context.Background(), "email_1", "att_1")
	if asAPIError(t, err).Code != "attachment_unavailable" || pending.Count() != 1 {
		t.Fatal("unavailable attachments should not be retried")
	}
}

func domainJSON(id string) map[string]any {
	return map[string]any{"id": id, "domain": "mg.example.com", "is_verified": false, "is_disabled": false, "disabled_reason": nil, "created_at": "2026-01-01T00:00:00Z"}
}

func TestDomains(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case r.Method == "POST" || r.URL.Path == "/domains/dom_1":
			d := domainJSON("dom_1")
			d["dns_records"] = []any{map[string]any{"status": "pending", "record_type": "TXT", "hostname": "x", "value": "v", "ttl": 3600}}
			writeJSON(w, 201, d)
		case r.URL.Query().Get("cursor") == "":
			writeJSON(w, 200, page([]any{domainJSON("dom_1")}, true, "c2"))
		default:
			writeJSON(w, 200, page([]any{domainJSON("dom_2")}, false, nil))
		}
	})
	client, _ := newTestClient(t, ts)
	ctx := context.Background()
	created, err := client.Domains.Create(ctx, &CreateDomainInput{Domain: "mg.example.com"})
	if err != nil || created.DNSRecords[0].TTL != 3600 || created.Domain != "mg.example.com" {
		t.Fatalf("create: %v %+v", err, created)
	}
	if _, err := client.Domains.Retrieve(ctx, "dom_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Domains.List(ctx, &ListParams{Limit: 50}); err != nil {
		t.Fatal(err)
	}
	all, err := collect(t, client.Domains.ListAll(ctx, nil))
	if err != nil || len(all) != 2 {
		t.Fatalf("listAll: %v %+v", err, all)
	}
	reqs := ts.Requests()
	if string(reqs[0].Body) != `{"domain":"mg.example.com"}` || reqs[2].Query != "limit=50" {
		t.Fatalf("unexpected requests: %s %s", reqs[0].Body, reqs[2].Query)
	}
}

func suppressionJSON(id string) map[string]any {
	return map[string]any{"id": id, "email": "user+tag@example.com", "type": "manual", "suppressed_at": nil}
}

func TestSuppressions(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case r.Method == "DELETE":
			w.WriteHeader(204)
		case r.Method == "POST" || strings.HasPrefix(r.URL.Path, "/suppressions/"):
			writeJSON(w, 200, suppressionJSON("sup_1"))
		case r.URL.Query().Get("cursor") == "":
			writeJSON(w, 200, page([]any{suppressionJSON("sup_1")}, true, "c2"))
		default:
			writeJSON(w, 200, page([]any{suppressionJSON("sup_2")}, false, nil))
		}
	})
	client, _ := newTestClient(t, ts)
	ctx := context.Background()
	created, err := client.Suppressions.Create(ctx, &CreateSuppressionInput{Email: "user+tag@example.com"})
	if err != nil || *created.Type != "manual" || created.SuppressedAt != nil {
		t.Fatalf("create: %v %+v", err, created)
	}
	if _, err := client.Suppressions.Retrieve(ctx, "user+tag@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := client.Suppressions.Delete(ctx, "user+tag@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Suppressions.List(ctx, &SuppressionListParams{Email: "user@example.com", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	all, err := collect(t, client.Suppressions.ListAll(ctx, &SuppressionListParams{Email: "x@example.com"}))
	if err != nil || len(all) != 2 {
		t.Fatalf("listAll: %v", err)
	}
	reqs := ts.Requests()
	if reqs[1].Path != "/suppressions/user%2Btag%40example.com" || reqs[2].Method != "DELETE" || reqs[2].Path != "/suppressions/user%2Btag%40example.com" {
		t.Fatalf("unexpected paths: %s %s %s", reqs[1].Path, reqs[2].Method, reqs[2].Path)
	}
	if q := mustQuery(t, reqs[3].Query); q.Get("email") != "user@example.com" || q.Get("limit") != "5" {
		t.Fatalf("unexpected query %q", reqs[3].Query)
	}
	if q := mustQuery(t, reqs[5].Query); q.Get("email") != "x@example.com" || q.Get("cursor") != "c2" {
		t.Fatalf("unexpected query %q", reqs[5].Query)
	}
}

func webhookJSON(id string) map[string]any {
	return map[string]any{
		"id": id, "name": "Production", "url": "https://example.com/hook",
		"events": []any{"email.delivered", "email.bounced"}, "domain_id": nil,
		"is_global": true, "is_enabled": true, "created_at": "2026-01-01T00:00:00Z",
	}
}

func TestWebhookManagement(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case r.Method == "DELETE":
			w.WriteHeader(204)
		case strings.HasSuffix(r.URL.Path, "/rotate-secret"):
			writeJSON(w, 200, map[string]any{"id": "wh_1", "secret": "whsec_new"})
		case r.Method == "POST":
			wh := webhookJSON("wh_1")
			wh["secret"] = "whsec_1"
			writeJSON(w, 201, wh)
		case r.URL.Path == "/webhooks":
			if r.URL.Query().Get("cursor") == "" {
				writeJSON(w, 200, page([]any{webhookJSON("wh_1")}, true, "c2"))
			} else {
				writeJSON(w, 200, page([]any{webhookJSON("wh_2")}, false, nil))
			}
		default:
			writeJSON(w, 200, webhookJSON("wh_1"))
		}
	})
	client, _ := newTestClient(t, ts)
	ctx := context.Background()

	created, err := client.Webhooks.Create(ctx, &CreateWebhookInput{
		Name: "Production", URL: "https://example.com/hook",
		Events: []WebhookEventType{EventEmailDelivered, EventEmailBounced},
	})
	if err != nil || created.Secret != "whsec_1" || created.ID != "wh_1" || created.Events[0] != EventEmailDelivered {
		t.Fatalf("create: %v %+v", err, created)
	}
	if _, err := client.Webhooks.Retrieve(ctx, "wh_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Webhooks.Update(ctx, "wh_1", &UpdateWebhookInput{IsEnabled: Bool(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Webhooks.Update(ctx, "wh_1", &UpdateWebhookInput{IsGlobal: Bool(false), DomainID: String("dom_1")}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Webhooks.Update(ctx, "wh_1", &UpdateWebhookInput{
		Name: String("New"), URL: String("https://example.com/new"), Events: []WebhookEventType{EventEmailSent},
		IsGlobal: Bool(true), ClearDomainID: true,
	}); err != nil {
		t.Fatal(err)
	}
	secret, err := client.Webhooks.RotateSecret(ctx, "wh_1")
	if err != nil || secret.Secret != "whsec_new" {
		t.Fatalf("rotate: %v %+v", err, secret)
	}
	if err := client.Webhooks.Delete(ctx, "wh_1"); err != nil {
		t.Fatal(err)
	}
	all, err := collect(t, client.Webhooks.ListAll(ctx, &ListParams{Limit: 1}))
	if err != nil || len(all) != 2 {
		t.Fatalf("listAll: %v", err)
	}

	reqs := ts.Requests()
	if got := string(reqs[0].Body); got != `{"name":"Production","url":"https://example.com/hook","events":["email.delivered","email.bounced"]}` {
		t.Fatalf("create body %s", got)
	}
	if reqs[2].Method != "PATCH" || string(reqs[2].Body) != `{"is_enabled":false}` {
		t.Fatalf("update: %s %s", reqs[2].Method, reqs[2].Body)
	}
	if string(reqs[3].Body) != `{"domain_id":"dom_1","is_global":false}` {
		t.Fatalf("scope switch body %s", reqs[3].Body)
	}
	if string(reqs[4].Body) != `{"domain_id":null,"events":["email.sent"],"is_global":true,"name":"New","url":"https://example.com/new"}` {
		t.Fatalf("full update body %s", reqs[4].Body)
	}
	if reqs[5].Method != "POST" || reqs[5].Path != "/webhooks/wh_1/rotate-secret" || len(reqs[5].Body) != 0 {
		t.Fatalf("rotate request: %s %s", reqs[5].Method, reqs[5].Path)
	}
	if reqs[6].Method != "DELETE" || reqs[6].Path != "/webhooks/wh_1" {
		t.Fatalf("delete request: %s %s", reqs[6].Method, reqs[6].Path)
	}

	// Scoped create sends domain_id and flags.
	ts2 := newTestServer(t, jsonHandler(201, webhookJSON("wh_3")))
	client2, _ := newTestClient(t, ts2)
	client2.Webhooks.Create(ctx, &CreateWebhookInput{Name: "n", URL: "u", Events: []WebhookEventType{EventEmailSent}, DomainID: String("dom_1"), IsGlobal: Bool(false), IsEnabled: Bool(true)})
	if got := string(ts2.Requests()[0].Body); got != `{"name":"n","url":"u","events":["email.sent"],"domain_id":"dom_1","is_global":false,"is_enabled":true}` {
		t.Fatalf("scoped create body %s", got)
	}
}

func apiKeyJSON(id string) map[string]any {
	return map[string]any{
		"id": id, "name": "Production sender", "type": "sending", "scopes": []any{"email:send"},
		"domain_id": "dom_1", "domain": "mg.example.com", "status": "active", "created_via": "api",
		"created_at": "2026-01-01T00:00:00Z", "last_used_at": nil, "expires_at": nil, "revoked_at": nil,
	}
}

func TestAPIKeys(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case r.Method == "DELETE":
			w.WriteHeader(204)
		case r.Method == "POST":
			k := apiKeyJSON("key_1")
			k["key"] = "pk_secret"
			writeJSON(w, 201, k)
		case r.URL.Path == "/api-keys":
			if r.URL.Query().Get("cursor") == "" {
				writeJSON(w, 200, page([]any{apiKeyJSON("key_1")}, true, "c2"))
			} else {
				writeJSON(w, 200, page([]any{apiKeyJSON("key_2")}, false, nil))
			}
		default:
			writeJSON(w, 200, apiKeyJSON("key_1"))
		}
	})
	client, _ := newTestClient(t, ts)
	ctx := context.Background()

	created, err := client.APIKeys.Create(ctx, &CreateAPIKeyInput{Name: "Production sender", Type: APIKeyTypeSending, DomainID: "dom_1"})
	if err != nil || created.Key != "pk_secret" || created.Type != APIKeyTypeSending || created.Scopes[0] != "email:send" {
		t.Fatalf("create: %v %+v", err, created)
	}
	client.APIKeys.Create(ctx, &CreateAPIKeyInput{Name: "Support agent", Type: APIKeyTypeMCP})
	client.APIKeys.Create(ctx, &CreateAPIKeyInput{Name: "Agent", Type: APIKeyTypeMCP, AllowEmailSending: true, DomainID: "dom_1"})
	key, err := client.APIKeys.Retrieve(ctx, "key_1")
	if err != nil || key.Status != CredentialStatusActive || *key.Domain != "mg.example.com" {
		t.Fatalf("retrieve: %v %+v", err, key)
	}
	if err := client.APIKeys.Revoke(ctx, "key_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.APIKeys.List(ctx, &APIKeyListParams{Status: CredentialStatusFilterAll, Type: APIKeyTypeSending, Limit: 10}); err != nil {
		t.Fatal(err)
	}
	all, err := collect(t, client.APIKeys.ListAll(ctx, &APIKeyListParams{Status: CredentialStatusFilterRevoked}))
	if err != nil || len(all) != 2 {
		t.Fatalf("listAll: %v", err)
	}

	reqs := ts.Requests()
	bodies := []string{
		`{"name":"Production sender","type":"sending","domain_id":"dom_1"}`,
		`{"name":"Support agent","type":"mcp"}`,
		`{"name":"Agent","type":"mcp","domain_id":"dom_1","allow_email_sending":true}`,
	}
	for i, want := range bodies {
		if got := string(reqs[i].Body); got != want {
			t.Errorf("create %d body %s, want %s", i, got, want)
		}
	}
	if reqs[4].Method != "DELETE" || reqs[4].Path != "/api-keys/key_1" {
		t.Fatal("revoke should DELETE the key")
	}
	if q := mustQuery(t, reqs[5].Query); q.Get("status") != "all" || q.Get("type") != "sending" || q.Get("limit") != "10" {
		t.Fatalf("list query %q", reqs[5].Query)
	}
	if q := mustQuery(t, reqs[7].Query); q.Get("status") != "revoked" || q.Get("cursor") != "c2" {
		t.Fatalf("listAll query %q", reqs[7].Query)
	}

	conflict := newTestServer(t, jsonHandler(409, errorBody("already_revoked", "Already revoked")))
	client2, _ := newTestClient(t, conflict)
	if asAPIError(t, client2.APIKeys.Revoke(ctx, "key_1")).Code != "already_revoked" || conflict.Count() != 1 {
		t.Fatal("already_revoked on the first attempt should surface")
	}
}

func smtpJSON(id string) map[string]any {
	return map[string]any{
		"id": id, "name": "Legacy CRM", "domain_id": "dom_1", "domain": "mg.example.com",
		"username": "smtp_user", "status": "active", "created_via": nil,
		"created_at": "2026-01-01T00:00:00Z", "last_used_at": nil, "revoked_at": nil,
	}
}

func TestSMTPCredentials(t *testing.T) {
	ts := newTestServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		switch {
		case r.Method == "DELETE":
			w.WriteHeader(204)
		case r.Method == "POST":
			c := smtpJSON("smtp_1")
			c["password"] = "pw"
			writeJSON(w, 200, c)
		case r.URL.Path == "/smtp-credentials":
			if r.URL.Query().Get("cursor") == "" {
				writeJSON(w, 200, page([]any{smtpJSON("smtp_1")}, true, "c2"))
			} else {
				writeJSON(w, 200, page([]any{smtpJSON("smtp_2")}, false, nil))
			}
		default:
			writeJSON(w, 200, smtpJSON("smtp_1"))
		}
	})
	client, _ := newTestClient(t, ts)
	ctx := context.Background()
	created, err := client.SMTPCredentials.Create(ctx, &CreateSMTPCredentialInput{Name: "Legacy CRM", DomainID: "dom_1"})
	if err != nil || created.Password != "pw" || created.Username != "smtp_user" {
		t.Fatalf("create: %v %+v", err, created)
	}
	reset, err := client.SMTPCredentials.ResetPassword(ctx, "smtp_1")
	if err != nil || reset.Password != "pw" {
		t.Fatalf("reset: %v", err)
	}
	if _, err := client.SMTPCredentials.Retrieve(ctx, "smtp_1"); err != nil {
		t.Fatal(err)
	}
	if err := client.SMTPCredentials.Revoke(ctx, "smtp_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SMTPCredentials.List(ctx, &SMTPCredentialListParams{Status: CredentialStatusFilterAll}); err != nil {
		t.Fatal(err)
	}
	all, err := collect(t, client.SMTPCredentials.ListAll(ctx, nil))
	if err != nil || len(all) != 2 {
		t.Fatalf("listAll: %v", err)
	}
	reqs := ts.Requests()
	if string(reqs[0].Body) != `{"name":"Legacy CRM","domain_id":"dom_1"}` ||
		reqs[1].Path != "/smtp-credentials/smtp_1/reset-password" || reqs[1].Method != "POST" ||
		reqs[3].Method != "DELETE" || reqs[4].Query != "status=all" {
		t.Fatalf("unexpected requests: %+v", reqs[:5])
	}
}

func TestUsage(t *testing.T) {
	body := map[string]any{
		"subscription": map[string]any{
			"plan": "standard", "status": "active", "is_active": true,
			"period_start": "2026-01-01T00:00:00Z", "period_end": "2026-02-01T00:00:00Z",
			"cancel_at_period_end": false, "recipients_included": 50000, "recipients_used": 1200,
			"recipients_remaining": 48800,
		},
		"credits": map[string]any{"balance": 250, "expires_at": nil},
		"limits": map[string]any{
			"domains":          map[string]any{"used": 12, "limit": 1000},
			"shared_teams":     nil,
			"api_keys":         map[string]any{"used": 3, "limit": nil},
			"smtp_credentials": map[string]any{"used": 1, "limit": 10},
		},
	}
	ts := newTestServer(t, jsonHandler(200, body))
	client, _ := newTestClient(t, ts, WithAPIKey(""), WithManagementKey("manage"))
	usage, err := client.Usage.Retrieve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if usage.Subscription.Plan != SubscriptionPlanStandard || *usage.Subscription.RecipientsRemaining != 48800 ||
		usage.Credits.Balance != 250 || *usage.Limits.Domains.Limit != 1000 || usage.Limits.SharedTeams != nil ||
		usage.Limits.APIKeys.Limit != nil || usage.Limits.SMTPCredentials.Used != 1 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
	r := ts.Requests()[0]
	if r.Method != "GET" || r.Path != "/usage" || r.Header.Get("Authorization") != "Bearer manage" {
		t.Fatalf("unexpected request %+v", r)
	}

	sendOnly, err := NewClient(WithBaseURL(ts.URL), WithSendingKey("send"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = sendOnly.Usage.Retrieve(context.Background())
	if !strings.HasPrefix(asConfigError(t, err).Message, "GET /usage requires a management API key") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestPaginationGuards(t *testing.T) {
	ctx := context.Background()
	t.Run("max pages", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
			writeJSON(w, 200, page([]any{domainJSON("dom")}, true, "c"+string(rune('0'+n))))
		})
		client, _ := newTestClient(t, ts)
		items, err := collect(t, client.Domains.ListAll(ctx, &ListParams{MaxPages: 2}))
		if !strings.Contains(asConnectionError(t, err).Message, "maximum of 2 pages") || len(items) != 2 || ts.Count() != 2 {
			t.Fatalf("got %v, %d items, %d requests", err, len(items), ts.Count())
		}
	})
	t.Run("last page within max pages", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(200, page([]any{domainJSON("dom")}, false, nil)))
		client, _ := newTestClient(t, ts)
		items, err := collect(t, client.Domains.ListAll(ctx, &ListParams{MaxPages: 1}))
		if err != nil || len(items) != 1 {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("invalid max pages", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(200, page(nil, false, nil)))
		client, _ := newTestClient(t, ts)
		_, err := collect(t, client.Webhooks.ListAll(ctx, &ListParams{MaxPages: -1}))
		asConfigError(t, err)
		if ts.Count() != 0 {
			t.Fatal("no request should be sent")
		}
	})
	t.Run("has_more without cursor", func(t *testing.T) {
		for _, next := range []any{nil, ""} {
			ts := newTestServer(t, jsonHandler(200, page([]any{domainJSON("dom")}, true, next)))
			client, _ := newTestClient(t, ts)
			_, err := collect(t, client.Domains.ListAll(ctx, nil))
			if !strings.Contains(asConnectionError(t, err).Message, "without a next cursor") {
				t.Fatalf("got %v", err)
			}
		}
	})
	t.Run("repeated cursor", func(t *testing.T) {
		ts := newTestServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
			cursors := []string{"a", "b", "a"}
			writeJSON(w, 200, page([]any{domainJSON("dom")}, true, cursors[n-1]))
		})
		client, _ := newTestClient(t, ts)
		_, err := collect(t, client.Domains.ListAll(ctx, nil))
		if !strings.Contains(asConnectionError(t, err).Message, "repeated pagination cursor") || ts.Count() != 3 {
			t.Fatalf("got %v after %d requests", err, ts.Count())
		}
	})
	t.Run("repeated initial cursor", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(200, page([]any{domainJSON("dom")}, true, "start")))
		client, _ := newTestClient(t, ts)
		_, err := collect(t, client.Domains.ListAll(ctx, &ListParams{Cursor: "start"}))
		asConnectionError(t, err)
		if ts.Requests()[0].Query != "cursor=start" {
			t.Fatalf("should resume from the starting cursor, got %q", ts.Requests()[0].Query)
		}
	})
	t.Run("errors stop iteration", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(403, errorBody("forbidden", "no")))
		client, _ := newTestClient(t, ts)
		_, err := collect(t, client.Suppressions.ListAll(ctx, nil))
		if asAPIError(t, err).StatusCode != 403 {
			t.Fatal("expected 403")
		}
	})
	t.Run("early break", func(t *testing.T) {
		ts := newTestServer(t, jsonHandler(200, page([]any{domainJSON("a"), domainJSON("b")}, true, "next")))
		client, _ := newTestClient(t, ts)
		for range client.Domains.ListAll(ctx, nil) {
			break
		}
		if ts.Count() != 1 {
			t.Fatalf("breaking should stop fetching, got %d requests", ts.Count())
		}
	})
}

func TestAttachmentMarshalJSON(t *testing.T) {
	encoded, err := json.Marshal(Attachment{Filename: "a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"filename":"a.txt","content":"","encoding":"base64"}` {
		t.Fatalf("got %s", encoded)
	}
}
