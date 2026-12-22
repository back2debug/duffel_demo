package webhook

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testSecret = "dGVzdC1zZWNyZXQ=" // looks like base64, as Duffel's do
	timestamp  = "1616202842"
	orderEvent = `{"id":"wev_1","type":"order.created","live_mode":false,"idempotency_key":"ord_1","data":{"object":{"id":"ord_1"}}}`
)

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + body))
	return "t=" + timestamp + ",v2=" + hex.EncodeToString(mac.Sum(nil))
}

type fixture struct {
	rc        *Receiver
	out, logs bytes.Buffer
}

func newFixture(secret string) *fixture {
	f := &fixture{}
	f.rc = New(secret, &f.out, slog.New(slog.NewTextHandler(&f.logs, nil)))
	return f
}

func (f *fixture) post(header, body string) int {
	req := httptest.NewRequest("POST", Path, strings.NewReader(body))
	if header != "" {
		req.Header.Set(signatureHeader, header)
	}
	rec := httptest.NewRecorder()
	f.rc.ServeHTTP(rec, req)
	return rec.Code
}

// TestKnownSignature uses a signature worked out with openssl, so a mistake
// shared by sign and verify can't hide.
func TestKnownSignature(t *testing.T) {
	const signature = "7216f79d72bfceea27a2a1d31ab374b3aa4edf65bfaaf7468155bea7d0f44c8b"
	// Duffel's guide documents v1, but its real events use v2.
	for _, version := range []string{"v1", "v2"} {
		header := "t=1616202842," + version + "=" + signature
		if err := verify([]byte(testSecret), header, []byte(`{"a":1}`)); err != nil {
			t.Errorf("%s: %v", version, err)
		}
	}
}

func TestValidEvent(t *testing.T) {
	f := newFixture(testSecret)
	if got := f.post(sign(testSecret, orderEvent), orderEvent); got != 200 {
		t.Fatalf("status %d, want 200", got)
	}
	if !strings.Contains(f.out.String(), "\n  \"type\": \"order.created\"") {
		t.Errorf("event not pretty-printed: %s", f.out.String())
	}
	for _, want := range []string{"type=order.created", "id=wev_1", "idempotency_key=ord_1", "live_mode=false", `msg="order created"`} {
		if !strings.Contains(f.logs.String(), want) {
			t.Errorf("logs lack %q", want)
		}
	}
	if strings.Contains(f.logs.String(), testSecret) {
		t.Error("the secret was logged")
	}
}

func TestRefused(t *testing.T) {
	good := sign(testSecret, orderEvent)
	_, v2, _ := strings.Cut(good, ",")
	big := strings.Repeat("x", maxBodyBytes+1)
	tests := []struct {
		name, header, body string
		want               int
	}{
		{"tampered body", good, strings.Replace(orderEvent, "ord_1", "ord_2", 1), 400},
		{"changed timestamp", strings.Replace(good, timestamp, "1616202843", 1), orderEvent, 400},
		{"wrong secret", sign("another secret", orderEvent), orderEvent, 400},
		{"missing header", "", orderEvent, 400},
		{"no timestamp", v2, orderEvent, 400},
		{"timestamp not a number", "t=soon," + v2, orderEvent, 400},
		{"no signature", "t=" + timestamp, orderEvent, 400},
		{"signature not hex", "t=" + timestamp + ",v2=zz", orderEvent, 400},
		{"signature too short", "t=" + timestamp + ",v2=abcd", orderEvent, 400},
		{"unknown version", strings.Replace(good, "v2=", "v9=", 1), orderEvent, 400},
		{"nonsense header", "nonsense", orderEvent, 400},
		{"signed but not JSON", sign(testSecret, "hello"), "hello", 400},
		{"body too large", sign(testSecret, big), big, 413},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(testSecret)
			if got := f.post(tt.header, tt.body); got != tt.want {
				t.Errorf("status %d, want %d", got, tt.want)
			}
			if f.out.Len() > 0 {
				t.Error("a refused event was printed")
			}
		})
	}
}

func TestDuplicateSkipped(t *testing.T) {
	f := newFixture(testSecret)
	for range 2 {
		if got := f.post(sign(testSecret, orderEvent), orderEvent); got != 200 {
			t.Fatalf("status %d, want 200", got)
		}
	}
	if n := strings.Count(f.logs.String(), `msg="order created"`); n != 1 {
		t.Errorf("handled %d times, want 1", n)
	}
	if !strings.Contains(f.logs.String(), "duplicate event skipped") {
		t.Error("duplicate not logged")
	}
}

func TestEventTypes(t *testing.T) {
	for eventType, want := range map[string]string{
		PingTriggered:         "ping received",
		AirlineChangeDetected: "airline changed an order",
		"order.something_new": "unknown event type ignored",
	} {
		f := newFixture(testSecret)
		body := `{"id":"wev_2","type":"` + eventType + `","idempotency_key":"key_2"}`
		if got := f.post(sign(testSecret, body), body); got != 200 {
			t.Errorf("%s: status %d, want 200", eventType, got)
		}
		if !strings.Contains(f.logs.String(), want) {
			t.Errorf("%s: logs lack %q", eventType, want)
		}
	}
}

func TestNoSecret(t *testing.T) {
	f := newFixture("")
	if got := f.post(sign("", orderEvent), orderEvent); got != 503 {
		t.Errorf("status %d, want 503", got)
	}
	if !strings.Contains(f.logs.String(), SecretEnv) {
		t.Errorf("logs don't name %s", SecretEnv)
	}
}
