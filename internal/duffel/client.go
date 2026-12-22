// Package duffel is a flights.Provider that calls Duffel's REST API. It is
// the only package that talks to Duffel or sees the access token.
package duffel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"duffel_demo/internal/apitrace"
)

const (
	// The host is fixed here and never taken from input.
	baseURL = "https://api.duffel.com"
	version = "v2"

	// requestTimeout bounds searches and offer lookups, including reading
	// the body.
	requestTimeout = 30 * time.Second

	// orderTimeout bounds order creation. Duffel's docs say airlines can take
	// up to 120s and ask for a client timeout of at least 130s.
	orderTimeout = 130 * time.Second

	// maxResponseBytes caps how much of a response body is read. Searches
	// with many offers are the largest responses.
	maxResponseBytes = 16 << 20

	tokenPrefix = "duffel_test_"
)

// Client calls Duffel. Create one with New.
type Client struct {
	token string
	http  *http.Client
	log   *slog.Logger
	now   func() time.Time // for offer expiry checks
}

// NewHTTPClient returns the HTTP client to share for all Duffel calls. It uses
// Go's default transport, which checks TLS certificates and handles gzip.
func NewHTTPClient() *http.Client {
	return &http.Client{
		// A backstop only: each call sets its own, shorter deadline.
		Timeout: orderTimeout + 10*time.Second,
		// Duffel's API doesn't redirect; don't follow one anywhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// New returns a client. It refuses any token that isn't a test-mode token,
// so this app can never spend real money.
func New(token string, httpClient *http.Client, log *slog.Logger) (*Client, error) {
	if !strings.HasPrefix(token, tokenPrefix) {
		// Never include the token itself in this message.
		return nil, fmt.Errorf("access token must start with %q (test mode only)", tokenPrefix)
	}
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return nil, errors.New("access token contains spaces or control characters")
	}
	return &Client{token: token, http: httpClient, log: log, now: time.Now}, nil
}

// APIError is an error response from Duffel. It holds no token or request
// body, and its Error text leaves out Duffel's messages, so it is safe to log.
type APIError struct {
	Status int
	ReqID  string // Duffel's request ID, from x-request-id or meta.request_id
	Errors []ErrorDetail
}

// ErrorCode is the first error's code, such as "offer_no_longer_available".
func (e *APIError) ErrorCode() string {
	if len(e.Errors) == 0 {
		return ""
	}
	return e.Errors[0].Code
}

// RequestID is Duffel's ID for the failed request.
func (e *APIError) RequestID() string { return e.ReqID }

// hasCode reports whether any of the errors has the given code.
func (e *APIError) hasCode(code string) bool {
	for _, d := range e.Errors {
		if d.Code == code {
			return true
		}
	}
	return false
}

// ErrorDetail is one entry of Duffel's "errors" array.
type ErrorDetail struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Title   string `json:"title"`
	Message string `json:"message"`
	// Source is an object such as {"field":"email","pointer":"/passengers/0/email"}
	// for validation errors, but a string naming the airline for airline
	// errors, so it's decoded by pointer.
	Source json.RawMessage `json:"source"`
}

// pointer is the JSON pointer to the field the error is about, or "".
func (d ErrorDetail) pointer() string {
	var src struct {
		Pointer string `json:"pointer"`
	}
	if json.Unmarshal(d.Source, &src) != nil {
		return ""
	}
	return src.Pointer
}

// Error gives the status, each error's code and the field it points to, and
// the request ID. It leaves out Duffel's messages: they're free text that
// could repeat a value from the request, such as a passenger's email, and
// this string is logged.
func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "duffel status %d", e.Status)
	for _, d := range e.Errors {
		fmt.Fprintf(&b, "; %s", d.Code)
		if p := d.pointer(); p != "" {
			fmt.Fprintf(&b, " at %s", p)
		}
	}
	if e.ReqID != "" {
		fmt.Fprintf(&b, " (request_id %s)", e.ReqID)
	}
	return b.String()
}

// isTimeout reports whether a call failed by taking too long: our own
// deadline, or Duffel's 504 Gateway Timeout.
func isTimeout(status int, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || status == http.StatusGatewayTimeout {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// do sends one request to Duffel and decodes the response. It never retries.
//
// in, if not nil, is sent as {"data": in}. On a 2xx response the body's
// "data" object is decoded into out, except for 202 Accepted, which means
// Duffel is still working on it and has no data yet. A nil out means no data
// is expected, so the body is ignored. Anything else becomes an *APIError. It
// returns the HTTP status, or 0 if no response arrived.
func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, query url.Values, in, out any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	u := baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	var body io.Reader
	var reqBody []byte
	if in != nil {
		b, err := json.Marshal(struct {
			Data any `json:"data"`
		}{in})
		if err != nil {
			return 0, fmt.Errorf("encode request body: %w", err)
		}
		body, reqBody = bytes.NewReader(b), b
	}

	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Duffel-Version", version)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// No Accept-Encoding here: Go adds gzip itself and only unpacks the
	// response automatically when it did so.

	rec := apitrace.From(ctx)
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		c.record(rec, req, reqBody, nil, nil, time.Since(start), "", err)
		c.log.WarnContext(ctx, "duffel request failed",
			"method", method, "path", path, "duration", time.Since(start).Round(time.Millisecond), "err", err)
		// The error text contains the URL, which never holds the token.
		return 0, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	requestID := resp.Header.Get("X-Request-Id")
	if requestID == "" {
		requestID = metaRequestID(raw)
	}
	c.record(rec, req, reqBody, resp, raw, time.Since(start), requestID, readErr)
	c.log.InfoContext(ctx, "duffel request",
		"method", method,
		"path", path,
		"status", resp.StatusCode,
		"duration", time.Since(start).Round(time.Millisecond),
		"request_id", requestID,
	)
	if readErr != nil {
		return resp.StatusCode, fmt.Errorf("%s %s: read response: %w", method, path, readErr)
	}
	if len(raw) > maxResponseBytes {
		return resp.StatusCode, fmt.Errorf("%s %s: response larger than %d bytes", method, path, maxResponseBytes)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{Status: resp.StatusCode, ReqID: requestID}
		var envelope struct {
			Errors []ErrorDetail `json:"errors"`
			Meta   struct {
				RequestID string `json:"request_id"`
			} `json:"meta"`
		}
		// A body that isn't Duffel's error JSON still gives a useful status.
		if json.Unmarshal(raw, &envelope) == nil {
			apiErr.Errors = envelope.Errors
			if apiErr.ReqID == "" {
				apiErr.ReqID = envelope.Meta.RequestID
			}
		}
		return resp.StatusCode, fmt.Errorf("%s %s: %w", method, path, apiErr)
	}

	if resp.StatusCode == http.StatusAccepted || out == nil {
		return resp.StatusCode, nil
	}

	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return resp.StatusCode, fmt.Errorf("%s %s: decode response (request_id %s): %w", method, path, requestID, err)
	}
	if len(envelope.Data) == 0 {
		return resp.StatusCode, fmt.Errorf("%s %s: response has no data (request_id %s)", method, path, requestID)
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return resp.StatusCode, fmt.Errorf("%s %s: decode data (request_id %s): %w", method, path, requestID, err)
	}
	return resp.StatusCode, nil
}
