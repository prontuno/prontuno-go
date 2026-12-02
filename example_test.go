package prontuno_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"github.com/prontuno/prontuno-go"
)

func ExampleNewClient() {
	client, err := prontuno.NewClient(
		prontuno.WithSendingKey(os.Getenv("PRONTUNO_SENDING_KEY")),
		prontuno.WithManagementKey(os.Getenv("PRONTUNO_MANAGEMENT_KEY")),
	)
	if err != nil {
		log.Fatal(err)
	}

	result, err := client.Emails.Send(context.Background(), &prontuno.EmailInput{
		From:    "Acme <hello@mg.example.com>",
		To:      []string{"ada@example.com"},
		Subject: "Welcome to Acme",
		HTML:    "<h1>Welcome!</h1>",
	}, prontuno.WithIdempotencyKey("welcome-ada"))
	if err != nil {
		var apiErr *prontuno.APIError
		if errors.As(err, &apiErr) {
			log.Fatalf("%d %s %s", apiErr.StatusCode, apiErr.Code, apiErr.RequestID)
		}
		log.Fatal(err)
	}
	fmt.Println(result.Emails[0].ID)
}

func ExampleEmailsService_ListAll() {
	client, err := prontuno.NewClient(prontuno.WithAPIKey(os.Getenv("PRONTUNO_MANAGEMENT_KEY")))
	if err != nil {
		log.Fatal(err)
	}
	for email, err := range client.Emails.ListAll(context.Background(), &prontuno.EmailListParams{Status: prontuno.EmailStatusBounced}) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(email.ID, email.RejectionReason)
	}
}

func ExampleConstructWebhookEvent() {
	secret := os.Getenv("PRONTUNO_WEBHOOK_SIGNING_SECRET")

	http.HandleFunc("POST /webhooks/prontuno", func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "could not read body", http.StatusBadRequest)
			return
		}
		event, err := prontuno.ConstructWebhookEvent(payload, r.Header.Get(prontuno.SignatureHeader), secret)
		if err != nil {
			http.Error(w, "invalid webhook", http.StatusBadRequest)
			return
		}
		switch event.Type {
		case prontuno.EventEmailBounced:
			data, err := event.EmailData()
			if err == nil && data.Bounce != nil {
				log.Println(data.EmailID, data.Bounce.Type)
			}
		default:
			// Event types added after this SDK version arrive here; acknowledge them.
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
