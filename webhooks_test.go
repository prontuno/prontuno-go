package prontuno

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

const testSecret = "whsec_test"

var testNow = time.Unix(1_767_225_600, 0)

func sign(payload string, timestamp int64, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.%s", timestamp, payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func signatureHeader(payload string, timestamp int64) string {
	return fmt.Sprintf("t=%d,v1=%s", timestamp, sign(payload, timestamp, testSecret))
}

const deliveredPayload = `{"event_id":"evt_1","webhook_id":"wh_1","type":"email.delivered","created_at":"2026-01-01T00:00:00Z","data":{"email_id":"email_1","domain_id":"dom_1","message_id":"<m@x>","subject":"Hi","from_email":"a@x.com","from_name":"Acme","to_email":"b@x.com","recipient_type":"to","domain":"x.com","sent_at":"2026-01-01T00:00:00Z","delivered_at":"2026-01-01T00:00:01Z"}}`

func asSignatureError(t *testing.T, err error) *WebhookSignatureVerificationError {
	t.Helper()
	var sigErr *WebhookSignatureVerificationError
	if !errors.As(err, &sigErr) {
		t.Fatalf("expected *WebhookSignatureVerificationError, got %T: %v", err, err)
	}
	return sigErr
}

func asPayloadError(t *testing.T, err error) *WebhookPayloadError {
	t.Helper()
	var payloadErr *WebhookPayloadError
	if !errors.As(err, &payloadErr) {
		t.Fatalf("expected *WebhookPayloadError, got %T: %v", err, err)
	}
	return payloadErr
}

func TestConstructWebhookEvent(t *testing.T) {
	header := signatureHeader(deliveredPayload, testNow.Unix())
	event, err := ConstructWebhookEvent([]byte(deliveredPayload), header, testSecret, WithCurrentTime(testNow))
	if err != nil {
		t.Fatal(err)
	}
	if event.EventID != "evt_1" || event.WebhookID != "wh_1" || event.Type != EventEmailDelivered || event.CreatedAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("unexpected event %+v", event)
	}
	data, err := event.EmailData()
	if err != nil {
		t.Fatal(err)
	}
	if data.EmailID != "email_1" || *data.DeliveredAt != "2026-01-01T00:00:01Z" || data.FromName != "Acme" || data.RecipientType != RecipientTypeTo || data.Bounce != nil {
		t.Fatalf("unexpected data %+v", data)
	}
}

func TestBouncedAndOtherEventData(t *testing.T) {
	cases := map[WebhookEventType]string{
		EventEmailBounced:    `{"email_id":"e","from_name":"","recipient_type":"to","bounced_at":"x","reason":"mailbox full","bounce":{"type":"permanent","enhanced_status_code":"5.1.1","diagnostic_code":null}}`,
		EventEmailRejected:   `{"email_id":"e","from_name":"","recipient_type":"cc","rejected_at":"x","reason_code":"suppressed","reason":null}`,
		EventEmailExpired:    `{"email_id":"e","from_name":"","recipient_type":"bcc","expired_at":"x","reason":"retry window ended","extra":1}`,
		EventEmailComplained: `{"email_id":"e","from_name":"","recipient_type":"to","complained_at":"x"}`,
		EventEmailDeferred:   `{"email_id":"e","from_name":"","recipient_type":"to","deferred_at":"x"}`,
		EventEmailSent:       `{"email_id":"e","from_name":"","recipient_type":"to","sent_at":"x"}`,
	}
	client, err := NewClient(WithSendingKey("send_only"))
	if err != nil {
		t.Fatal(err)
	}
	for eventType, data := range cases {
		payload := fmt.Sprintf(`{"event_id":"evt","webhook_id":"wh","type":%q,"created_at":"now","data":%s}`, eventType, data)
		event, err := client.Webhooks.ConstructEvent([]byte(payload), signatureHeader(payload, testNow.Unix()), testSecret, WithCurrentTime(testNow))
		if err != nil {
			t.Fatalf("%s: %v", eventType, err)
		}
		d, err := event.EmailData()
		if err != nil {
			t.Fatalf("%s: %v", eventType, err)
		}
		switch eventType {
		case EventEmailBounced:
			if d.Bounce.Type != "permanent" || *d.Bounce.EnhancedStatusCode != "5.1.1" || d.Bounce.DiagnosticCode != nil || *d.Reason != "mailbox full" {
				t.Fatalf("bounce data %+v", d)
			}
		case EventEmailRejected:
			if *d.ReasonCode != "suppressed" || d.Reason != nil || d.RecipientType != RecipientTypeCc {
				t.Fatalf("rejected data %+v", d)
			}
		case EventEmailExpired:
			if *d.ExpiredAt != "x" || *d.Reason != "retry window ended" {
				t.Fatalf("expired data %+v", d)
			}
		case EventEmailComplained:
			if *d.ComplainedAt != "x" {
				t.Fatalf("complained data %+v", d)
			}
		case EventEmailDeferred:
			if *d.DeferredAt != "x" {
				t.Fatalf("deferred data %+v", d)
			}
		case EventEmailSent:
			if *d.SentAt != "x" {
				t.Fatalf("sent data %+v", d)
			}
		}
	}
}

func TestEmailDataRejectsMismatchedData(t *testing.T) {
	event := &WebhookEvent{Data: []byte(`{"email_id":123}`)}
	_, err := event.EmailData()
	asPayloadError(t, err)
	if !strings.Contains(err.Error(), "not valid email event data") {
		t.Fatalf("got %v", err)
	}
}

func TestUnknownEventTypesPassThrough(t *testing.T) {
	payload := `{"event_id":"evt","webhook_id":"wh","type":"email.future","created_at":"now","data":{"anything":true}}`
	event, err := ConstructWebhookEvent([]byte(payload), signatureHeader(payload, testNow.Unix()), testSecret, WithCurrentTime(testNow))
	if err != nil {
		t.Fatal(err)
	}
	if event.Type != "email.future" || string(event.Data) != `{"anything":true}` {
		t.Fatalf("unexpected event %+v", event)
	}
}

func TestVerifyRejectsChangedPayloadsAndStaleSignatures(t *testing.T) {
	header := signatureHeader(deliveredPayload, testNow.Unix())

	err := VerifyWebhookSignature([]byte(deliveredPayload+" "), header, testSecret, WithCurrentTime(testNow))
	if asSignatureError(t, err).Message != "webhook signature does not match the payload" {
		t.Fatalf("got %v", err)
	}
	err = VerifyWebhookSignature([]byte(deliveredPayload), header, "whsec_other", WithCurrentTime(testNow))
	asSignatureError(t, err)

	stale := testNow.Add(301 * time.Second)
	err = VerifyWebhookSignature([]byte(deliveredPayload), header, testSecret, WithCurrentTime(stale))
	if !strings.Contains(asSignatureError(t, err).Message, "outside the tolerance window") {
		t.Fatalf("got %v", err)
	}
	// Signatures from the future are also checked.
	err = VerifyWebhookSignature([]byte(deliveredPayload), header, testSecret, WithCurrentTime(testNow.Add(-301*time.Second)))
	asSignatureError(t, err)

	// Exactly at the tolerance boundary passes.
	if err := VerifyWebhookSignature([]byte(deliveredPayload), header, testSecret, WithCurrentTime(testNow.Add(300*time.Second))); err != nil {
		t.Fatal(err)
	}
	// A custom tolerance.
	if err := VerifyWebhookSignature([]byte(deliveredPayload), header, testSecret, WithCurrentTime(stale), WithTolerance(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Zero disables the timestamp check.
	if err := VerifyWebhookSignature([]byte(deliveredPayload), header, testSecret, WithCurrentTime(testNow.Add(24*time.Hour)), WithTolerance(0)); err != nil {
		t.Fatal(err)
	}
	// Negative tolerances are rejected.
	err = VerifyWebhookSignature([]byte(deliveredPayload), header, testSecret, WithCurrentTime(testNow), WithTolerance(-time.Second))
	if !strings.Contains(asSignatureError(t, err).Message, "tolerance") {
		t.Fatalf("got %v", err)
	}
}

func TestVerifyUsesCurrentTimeByDefault(t *testing.T) {
	now := time.Now().Unix()
	if err := VerifyWebhookSignature([]byte(deliveredPayload), signatureHeader(deliveredPayload, now), testSecret, nil); err != nil {
		t.Fatal(err)
	}
	err := VerifyWebhookSignature([]byte(deliveredPayload), signatureHeader(deliveredPayload, now-3600), testSecret)
	asSignatureError(t, err)
}

func TestVerifyValidatesInputsAndFormat(t *testing.T) {
	body := []byte(deliveredPayload)
	ts := testNow.Unix()
	good := sign(deliveredPayload, ts, testSecret)
	cases := map[string]struct {
		header, secret, message string
	}{
		"missing header":       {"", testSecret, "missing Prontuno-Signature header"},
		"missing secret":       {signatureHeader(deliveredPayload, ts), "", "a webhook signing secret is required"},
		"no timestamp":         {"v1=" + good, testSecret, "invalid format"},
		"no signature":         {fmt.Sprintf("t=%d", ts), testSecret, "invalid format"},
		"bad timestamp":        {"t=abc,v1=" + good, testSecret, "invalid format"},
		"zero timestamp":       {"t=0,v1=" + good, testSecret, "invalid format"},
		"negative timestamp":   {"t=-5,v1=" + good, testSecret, "invalid format"},
		"garbage":              {"nonsense", testSecret, "invalid format"},
		"v1 without value":     {fmt.Sprintf("t=%d,v1", ts), testSecret, "does not match"},
		"empty v1":             {fmt.Sprintf("t=%d,v1=", ts), testSecret, "does not match"},
		"non-hex signature":    {fmt.Sprintf("t=%d,v1=%s", ts, strings.Repeat("z", 64)), testSecret, "does not match"},
		"short signature":      {fmt.Sprintf("t=%d,v1=%s", ts, good[:62]), testSecret, "does not match"},
		"wrong-length decoded": {fmt.Sprintf("t=%d,v1=%s", ts, good+"00"), testSecret, "does not match"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := VerifyWebhookSignature(body, tc.header, tc.secret, WithCurrentTime(testNow))
			if !strings.Contains(asSignatureError(t, err).Message, tc.message) {
				t.Fatalf("got %v, want %q", err, tc.message)
			}
			var perr Error
			if !errors.As(err, &perr) {
				t.Fatal("signature errors should match the Error interface")
			}
		})
	}
}

func TestVerifyAcceptsAnyMatchingSignature(t *testing.T) {
	ts := testNow.Unix()
	good := sign(deliveredPayload, ts, testSecret)
	headers := []string{
		fmt.Sprintf("t=%d,v1=%s,v1=%s", ts, strings.Repeat("0", 64), good),
		fmt.Sprintf(" v1=%s , t=%d ", strings.ToUpper(good), ts),
		fmt.Sprintf("t=%d,t=1,v0=abc,v1=%s", ts, good),
	}
	for _, header := range headers {
		if err := VerifyWebhookSignature([]byte(deliveredPayload), header, testSecret, WithCurrentTime(testNow)); err != nil {
			t.Errorf("header %q: %v", header, err)
		}
	}
	client, err := NewClient(WithManagementKey("m"))
	if err != nil {
		t.Fatal(err)
	}
	binary := []byte{0x00, 0xff, 0x10}
	if err := client.Webhooks.VerifySignature(binary, signatureHeader(string(binary), ts), testSecret, WithCurrentTime(testNow)); err != nil {
		t.Fatal(err)
	}
}

func TestConstructEventRejectsInvalidPayloads(t *testing.T) {
	cases := map[string]struct{ payload, message string }{
		"not JSON":           {`{nope`, "not valid JSON"},
		"array":              {`[1]`, "does not match"},
		"null":               {`null`, "does not match"},
		"string":             {`"x"`, "does not match"},
		"missing event_id":   {`{"webhook_id":"wh","type":"email.sent","created_at":"x","data":{}}`, "does not match"},
		"numeric event_id":   {`{"event_id":1,"webhook_id":"wh","type":"email.sent","created_at":"x","data":{}}`, "does not match"},
		"missing webhook_id": {`{"event_id":"e","type":"email.sent","created_at":"x","data":{}}`, "does not match"},
		"empty type":         {`{"event_id":"e","webhook_id":"wh","type":"","created_at":"x","data":{}}`, "does not match"},
		"missing created_at": {`{"event_id":"e","webhook_id":"wh","type":"email.sent","data":{}}`, "does not match"},
		"missing data":       {`{"event_id":"e","webhook_id":"wh","type":"email.sent","created_at":"x"}`, "does not match"},
		"null data":          {`{"event_id":"e","webhook_id":"wh","type":"email.sent","created_at":"x","data":null}`, "does not match"},
		"array data":         {`{"event_id":"e","webhook_id":"wh","type":"email.sent","created_at":"x","data":[]}`, "does not match"},
		"string data":        {`{"event_id":"e","webhook_id":"wh","type":"email.sent","created_at":"x","data":"x"}`, "does not match"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ConstructWebhookEvent([]byte(tc.payload), signatureHeader(tc.payload, testNow.Unix()), testSecret, WithCurrentTime(testNow))
			if !strings.Contains(asPayloadError(t, err).Message, tc.message) {
				t.Fatalf("got %v, want %q", err, tc.message)
			}
			var perr Error
			if !errors.As(err, &perr) {
				t.Fatal("payload errors should match the Error interface")
			}
		})
	}
	// The signature is checked before the payload is parsed.
	_, err := ConstructWebhookEvent([]byte(`{nope`), "t=1,v1=00", testSecret)
	asSignatureError(t, err)
}

func TestErrorStrings(t *testing.T) {
	cases := map[string]error{
		"prontuno: bad config":           &ConfigError{Message: "bad config"},
		"prontuno: offline":              &ConnectionError{Message: "offline"},
		"prontuno: offline: dial failed": &ConnectionError{Message: "offline", Err: errors.New("dial failed")},
		"prontuno: sig":                  &WebhookSignatureVerificationError{Message: "sig"},
		"prontuno: payload":              &WebhookPayloadError{Message: "payload"},
		"prontuno: payload: inner":       &WebhookPayloadError{Message: "payload", Err: errors.New("inner")},
	}
	for want, err := range cases {
		if err.Error() != want {
			t.Errorf("Error() = %q, want %q", err.Error(), want)
		}
	}
	inner := errors.New("inner")
	if !errors.Is(&WebhookPayloadError{Message: "p", Err: inner}, inner) || !errors.Is(&ConnectionError{Message: "c", Err: inner}, inner) {
		t.Fatal("errors should unwrap")
	}
}
