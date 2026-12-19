package duffel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"time"

	"duffel_demo/internal/apitrace"
)

// maxShownBody caps each body shown on a page. Seat maps can be large.
const maxShownBody = 1 << 20

// clientKeyPattern matches a client_key field and its value. The app never
// uses client keys, so they're blanked before anything is shown.
var clientKeyPattern = regexp.MustCompile(`"client_key"\s*:\s*(?:"(?:[^"\\]|\\.)*"|null)`)

// requestHeadersShown are the request headers that may be shown. The
// Authorization header carries the token and is listed with no value.
var requestHeadersShown = []string{"Accept", "Content-Type", "Duffel-Version"}

// record adds one call to the request's recorder, if it has one.
func (c *Client) record(r *apitrace.Recorder, req *http.Request, reqBody []byte, resp *http.Response, respBody []byte, took time.Duration, requestID string, err error) {
	if r == nil {
		return
	}
	e := apitrace.Exchange{
		Method:    req.Method,
		URL:       req.URL.String(), // built from baseURL, path and query; no token
		Duration:  took.Round(time.Millisecond),
		RequestID: requestID,
	}
	e.RequestHeaders = append(e.RequestHeaders, apitrace.Header{Name: "Authorization", Value: "Bearer (token not shown)"})
	for _, name := range requestHeadersShown {
		if v := req.Header.Get(name); v != "" {
			e.RequestHeaders = append(e.RequestHeaders, apitrace.Header{Name: name, Value: v})
		}
	}
	e.RequestBody, _ = c.shownBody(reqBody)
	if resp != nil {
		e.Status = resp.StatusCode
		names := make([]string, 0, len(resp.Header))
		for name := range resp.Header {
			if name != "Set-Cookie" {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			for _, v := range resp.Header[name] {
				e.ResponseHeaders = append(e.ResponseHeaders, apitrace.Header{Name: name, Value: c.scrub(v)})
			}
		}
		e.ResponseBody, e.Truncated = c.shownBody(respBody)
	}
	if err != nil {
		e.Err = c.scrub(err.Error())
	}
	r.Add(e)
}

// shownBody makes a body safe and readable for a page: client keys blanked,
// the token removed if it somehow appears, JSON indented, invalid UTF-8
// replaced, and cut to maxShownBody.
func (c *Client) shownBody(raw []byte) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	b := clientKeyPattern.ReplaceAll(raw, []byte(`"client_key":"(removed)"`))
	b = []byte(c.scrub(string(b)))
	var pretty bytes.Buffer
	if json.Indent(&pretty, b, "", "  ") == nil {
		b = pretty.Bytes()
	}
	truncated := len(b) > maxShownBody
	if truncated {
		b = b[:maxShownBody]
	}
	return string(bytes.ToValidUTF8(b, []byte("\uFFFD"))), truncated
}

// scrub removes the token from s. Duffel never sends it back; this is a
// second line of defence because whatever is recorded is shown in HTML.
func (c *Client) scrub(s string) string {
	if c.token == "" {
		return s
	}
	return string(bytes.ReplaceAll([]byte(s), []byte(c.token), []byte("(token removed)")))
}

// metaRequestID reads meta.request_id from a response body, for responses
// without an X-Request-Id header.
func metaRequestID(raw []byte) string {
	var envelope struct {
		Meta struct {
			RequestID string `json:"request_id"`
		} `json:"meta"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return ""
	}
	return envelope.Meta.RequestID
}
