// Command webhooks manages the app's Duffel webhooks in test mode.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"

	"duffel_demo/internal/duffel"
	"duffel_demo/internal/webhook"
)

const (
	tokenEnv = "DUFFEL_DEMO_TOKEN"

	usage = `usage:
  go run ./cmd/webhooks create https://<public host>` + webhook.Path + `
  go run ./cmd/webhooks list
  go run ./cmd/webhooks ping <webhook id>
  go run ./cmd/webhooks delete <webhook id>`
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(context.Background(), os.Args[1:], os.Getenv(tokenEnv), duffel.NewHTTPClient(), os.Stdout, logger); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, token string, httpClient *http.Client, out io.Writer, logger *slog.Logger) error {
	var command, arg string
	switch {
	case len(args) == 1 && args[0] == "list":
		command = args[0]
	case len(args) == 2 && (args[0] == "create" || args[0] == "ping" || args[0] == "delete"):
		command, arg = args[0], args[1]
	default:
		return errors.New(usage)
	}

	if token == "" {
		return errors.New(tokenEnv + " is not set: export your Duffel test token first")
	}
	client, err := duffel.New(token, httpClient, logger)
	if err != nil {
		return fmt.Errorf("%s: %w", tokenEnv, err)
	}

	switch command {
	case "create":
		return create(ctx, client, arg, out)
	case "list":
		return list(ctx, client, out)
	case "ping":
		if err := client.PingWebhook(ctx, arg); err != nil {
			return err
		}
		fmt.Fprintln(out, "Ping accepted by the webhook.")
	case "delete":
		if err := client.DeleteWebhook(ctx, arg); err != nil {
			return err
		}
		fmt.Fprintln(out, "Webhook deleted.")
	}
	return nil
}

func create(ctx context.Context, client *duffel.Client, rawURL string, out io.Writer) error {
	// Catches the easy mistake of passing ngrok's address without the path.
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != webhook.Path {
		return errors.New("the URL must look like https://<public host>" + webhook.Path)
	}
	w, err := client.CreateWebhook(ctx, rawURL, []string{webhook.OrderCreated, webhook.AirlineChangeDetected})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, `
Webhook created.

  ID:     %s
  Secret: %s

Save the secret now: Duffel won't show it again. Keep it private.
Set it with this line, then restart the app:

  export %s='%s'
`, w.ID, w.Secret, webhook.SecretEnv, w.Secret)
	return nil
}

func list(ctx context.Context, client *duffel.Client, out io.Writer) error {
	webhooks, err := client.ListWebhooks(ctx)
	if err != nil {
		return err
	}
	if len(webhooks) == 0 {
		fmt.Fprintln(out, "No webhooks.")
	}
	for _, w := range webhooks {
		fmt.Fprintf(out, "%s  active=%t\n  %s\n  %s\n", w.ID, w.Active, w.URL, strings.Join(w.Events, ", "))
	}
	return nil
}
