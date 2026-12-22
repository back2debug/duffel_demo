package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

const testToken = "duffel_test_cli"

// fakeDuffel answers every request with one canned response.
type fakeDuffel struct {
	status    int
	response  string
	got, body string
}

func (f *fakeDuffel) RoundTrip(req *http.Request) (*http.Response, error) {
	f.got = req.Method + " " + req.URL.String()
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		f.body = string(b)
	}
	if req.Header.Get("Duffel-Version") != "v2" || req.Header.Get("Authorization") != "Bearer "+testToken {
		f.got += " with wrong headers"
	}
	return &http.Response{StatusCode: f.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(f.response)), Request: req}, nil
}

func TestCommands(t *testing.T) {
	const (
		base = "https://api.duffel.com/air/webhooks"
		hook = "https://abc.example.com/webhooks/duffel"
	)
	tests := []struct {
		name, args       string
		status           int
		response         string
		wantReq, wantOut string
	}{
		{"create", "create " + hook, 201, `{"data":{"id":"end_1","secret":"c2VjcmV0=="}}`, "POST " + base, "export DUFFEL_WEBHOOK_SECRET='c2VjcmV0=='"},
		{"list", "list", 200, `{"data":[{"id":"end_1","url":"` + hook + `","events":["order.created"],"active":true}]}`, "GET " + base + "?limit=200", "end_1  active=true\n  " + hook},
		{"list none", "list", 200, `{"data":[]}`, "GET " + base + "?limit=200", "No webhooks."},
		{"ping", "ping end_1", 204, "", "POST " + base + "/end_1/actions/ping", "Ping accepted"},
		{"delete", "delete end_1", 204, "", "DELETE " + base + "/end_1", "deleted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeDuffel{status: tt.status, response: tt.response}
			var out, logs bytes.Buffer
			err := run(t.Context(), strings.Fields(tt.args), testToken, &http.Client{Transport: fake}, &out, slog.New(slog.NewTextHandler(&logs, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if fake.got != tt.wantReq {
				t.Errorf("sent %q, want %q", fake.got, tt.wantReq)
			}
			if !strings.Contains(out.String(), tt.wantOut) {
				t.Errorf("output lacks %q:\n%s", tt.wantOut, out.String())
			}
			if tt.name == "create" {
				want := `{"data":{"url":"` + hook + `","events":["order.created","order.airline_initiated_change_detected"]}}`
				if fake.body != want {
					t.Errorf("body %s, want %s", fake.body, want)
				}
			}
			if strings.Contains(logs.String(), testToken) || strings.Contains(logs.String(), "c2VjcmV0") {
				t.Error("logs contain a secret")
			}
		})
	}
}

func TestCommandErrors(t *testing.T) {
	tests := []struct {
		name, args, token, want string
		sends                   bool
	}{
		{"no command", "", testToken, "usage:", false},
		{"unknown command", "destroy end_1", testToken, "usage:", false},
		{"no token", "list", "", "DUFFEL_DEMO_TOKEN is not set", false},
		{"live token", "list", "duffel_live_x", "test mode only", false},
		{"URL without path", "create https://abc.example.com", testToken, "must look like", false},
		{"http URL", "create http://abc.example.com/webhooks/duffel", testToken, "must look like", false},
		{"bad ID", "ping ../orders", testToken, "isn't a webhook ID", false},
		{"Duffel refuses", "ping end_1", testToken, "not_found", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeDuffel{status: 404, response: `{"errors":[{"code":"not_found"}]}`}
			err := run(t.Context(), strings.Fields(tt.args), tt.token, &http.Client{Transport: fake}, io.Discard, slog.New(slog.DiscardHandler))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
			if (fake.got != "") != tt.sends {
				t.Errorf("request sent: %q", fake.got)
			}
		})
	}
}
