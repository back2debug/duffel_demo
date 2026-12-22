// Package webhook receives event notifications from Duffel. It checks each
// one's signature, prints it, and logs what happened.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
)

const (
	// Path is where the app receives webhooks.
	Path = "/webhooks/duffel"

	// SecretEnv is the environment variable holding the webhook's secret.
	SecretEnv = "DUFFEL_WEBHOOK_SECRET"

	signatureHeader = "X-Duffel-Signature"

	// maxBodyBytes caps how much of a request is read before its signature
	// is checked. Events are small.
	maxBodyBytes = 1 << 20
)

// The event types the app handles.
const (
	PingTriggered         = "ping.triggered"
	OrderCreated          = "order.created"
	AirlineChangeDetected = "order.airline_initiated_change_detected"
)

// event holds the fields the app reads from a Duffel event.
type event struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	IdempotencyKey string `json:"idempotency_key"`
	LiveMode       bool   `json:"live_mode"`
}

// Receiver is the http.Handler for Duffel's webhooks. Create one with New.
type Receiver struct {
	secret []byte
	out    io.Writer
	log    *slog.Logger

	mu   sync.Mutex      // guards seen, and keeps printed events whole
	seen map[string]bool // idempotency keys received since startup
}

// New returns a receiver that prints verified events to out. With no secret
// it refuses every request, because Duffel only gives out the secret once the
// webhook exists, so the app has to be able to start without it.
func New(secret string, out io.Writer, log *slog.Logger) *Receiver {
	// The secret looks like base64, but Duffel uses its text as the key as is.
	return &Receiver{secret: []byte(secret), out: out, log: log, seen: make(map[string]bool)}
}

func (rc *Receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if len(rc.secret) == 0 {
		rc.log.ErrorContext(ctx, "webhook refused: "+SecretEnv+" is not set")
		http.Error(w, "webhook secret not configured", http.StatusServiceUnavailable)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		rc.log.WarnContext(ctx, "webhook refused: unreadable body", "err", err)
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, "unreadable body", status)
		return
	}

	if err := verify(rc.secret, r.Header.Get(signatureHeader), body); err != nil {
		rc.log.WarnContext(ctx, "webhook refused: bad signature", "err", err)
		http.Error(w, "invalid signature", http.StatusBadRequest)
		return
	}

	var ev event
	if err := json.Unmarshal(body, &ev); err != nil {
		rc.log.ErrorContext(ctx, "webhook refused: signed body is not an event", "err", err)
		http.Error(w, "invalid event", http.StatusBadRequest)
		return
	}

	duplicate := rc.record(ctx, ev, body)
	log := rc.log.With("type", ev.Type, "id", ev.ID, "idempotency_key", ev.IdempotencyKey, "live_mode", ev.LiveMode)
	log.InfoContext(ctx, "webhook event")
	if duplicate {
		log.InfoContext(ctx, "duplicate event skipped")
	} else {
		handle(ctx, log, ev)
	}
	w.WriteHeader(http.StatusOK)
}

// record prints the event and reports whether its key was seen before. An
// event without a key is never a duplicate.
func (rc *Receiver) record(ctx context.Context, ev event, body []byte) bool {
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, body, "", "  ") // body has already been parsed as JSON
	pretty.WriteByte('\n')

	rc.mu.Lock()
	defer rc.mu.Unlock()
	if _, err := rc.out.Write(pretty.Bytes()); err != nil {
		rc.log.WarnContext(ctx, "print webhook event", "err", err)
	}
	if ev.IdempotencyKey == "" {
		return false
	}
	duplicate := rc.seen[ev.IdempotencyKey]
	rc.seen[ev.IdempotencyKey] = true
	return duplicate
}

func handle(ctx context.Context, log *slog.Logger, ev event) {
	switch ev.Type {
	case PingTriggered:
		log.InfoContext(ctx, "ping received: the webhook works")
	case OrderCreated:
		log.InfoContext(ctx, "order created")
	case AirlineChangeDetected:
		log.InfoContext(ctx, "airline changed an order")
	default:
		log.WarnContext(ctx, "unknown event type ignored")
	}
}

// verify checks a signature header of the form "t=<unix seconds>,v2=<hex>".
// Duffel's guide calls the signature v1, but Duffel really sends v2, worked
// out the same way. Either is accepted.
// Its errors never include the expected signature.
func verify(secret []byte, header string, body []byte) error {
	if header == "" {
		return errors.New("no " + signatureHeader + " header")
	}
	var timestamp string
	var signatures []string
	for part := range strings.SplitSeq(header, ",") {
		name, value, _ := strings.Cut(part, "=")
		switch name {
		case "t":
			timestamp = value
		case "v1", "v2":
			signatures = append(signatures, value)
		}
	}
	if timestamp == "" || strings.Trim(timestamp, "0123456789") != "" {
		return errors.New("malformed timestamp")
	}
	if len(signatures) == 0 {
		return errors.New("no v1 or v2 signature")
	}

	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "%s.", timestamp)
	mac.Write(body)
	want := mac.Sum(nil)
	for _, signature := range signatures {
		got, err := hex.DecodeString(signature)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return errors.New("signature does not match")
}
