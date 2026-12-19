package duffel

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/apitrace"
)

func TestRecordsCalls(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "req_rec")
		w.Header().Set("Set-Cookie", "session=abc")
		w.Header().Set("X-Echo", r.Header.Get("Authorization")) // a server echoing the token
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"data":{"b":1,"a":"` + testToken + `","client_key":"ck_x","nested":{"client_key":null}}}`))
	})
	rec := &apitrace.Recorder{}
	var out map[string]any
	if _, err := c.do(apitrace.With(context.Background(), rec), time.Second, "POST", "/air/orders", nil, map[string]string{"k": "v"}, &out); err != nil {
		t.Fatal(err)
	}
	calls := rec.Exchanges()
	if len(calls) != 1 {
		t.Fatalf("recorded %d calls", len(calls))
	}
	e := calls[0]
	if e.Method != "POST" || e.URL != "https://api.duffel.com/air/orders" || e.Status != 201 || e.RequestID != "req_rec" {
		t.Errorf("exchange = %+v", e)
	}
	if e.RequestBody != "{\n  \"data\": {\n    \"k\": \"v\"\n  }\n}" {
		t.Errorf("request body = %q", e.RequestBody)
	}
	// Key order is kept; the token and client keys are gone.
	if !strings.Contains(e.ResponseBody, "\"b\": 1,\n    \"a\": \"(token removed)\"") ||
		strings.Count(e.ResponseBody, `"client_key": "(removed)"`) != 2 {
		t.Errorf("response body = %s", e.ResponseBody)
	}
	var all strings.Builder
	for _, h := range append(e.RequestHeaders, e.ResponseHeaders...) {
		all.WriteString(h.Name + ": " + h.Value + "\n")
	}
	for _, want := range []string{"Authorization: Bearer (token not shown)", "Duffel-Version: v2", "X-Echo: Bearer (token removed)", "X-Request-Id: req_rec"} {
		if !strings.Contains(all.String(), want) {
			t.Errorf("headers lack %q:\n%s", want, all.String())
		}
	}
	if strings.Contains(all.String(), "Set-Cookie") {
		t.Error("Set-Cookie shown")
	}
	if strings.Contains(e.RequestBody+e.ResponseBody+all.String()+e.Err, testToken) {
		t.Error("token recorded")
	}
}
