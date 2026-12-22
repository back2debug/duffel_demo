package duffel

import (
	"context"
	"errors"
	"net/url"
)

// Webhook is a URL that Duffel sends events to.
type Webhook struct {
	ID     string   `json:"id"`
	URL    string   `json:"url"`
	Events []string `json:"events"`
	Active bool     `json:"active"`
	// Secret signs the events. Duffel only sends it when the webhook is
	// created.
	Secret string `json:"secret"`
}

// CreateWebhook registers a public https URL to receive the given event types.
func (c *Client) CreateWebhook(ctx context.Context, webhookURL string, events []string) (Webhook, error) {
	body := struct {
		URL    string   `json:"url"`
		Events []string `json:"events"`
	}{webhookURL, events}
	var w Webhook
	_, err := c.do(ctx, requestTimeout, "POST", "/air/webhooks", nil, body, &w)
	return w, err
}

// ListWebhooks returns every test-mode webhook. Duffel allows at most 52, so
// one page of 200 holds them all.
func (c *Client) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	var ws []Webhook
	_, err := c.do(ctx, requestTimeout, "GET", "/air/webhooks", url.Values{"limit": {"200"}}, nil, &ws)
	return ws, err
}

// PingWebhook asks Duffel to send a test event to one webhook. It fails if
// the webhook doesn't accept the event.
func (c *Client) PingWebhook(ctx context.Context, id string) error {
	return c.webhookAction(ctx, "POST", id, "/actions/ping")
}

// DeleteWebhook removes a webhook, which frees its URL to be used again.
func (c *Client) DeleteWebhook(ctx context.Context, id string) error {
	return c.webhookAction(ctx, "DELETE", id, "")
}

func (c *Client) webhookAction(ctx context.Context, method, id, action string) error {
	if !idPattern.MatchString(id) {
		return errors.New("that isn't a webhook ID: it should look like end_0000A3tQSmKyqOrcySrGbo")
	}
	_, err := c.do(ctx, requestTimeout, method, "/air/webhooks/"+id+action, nil, nil, nil)
	return err
}
