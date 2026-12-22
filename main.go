// Command duffel_demo runs a small flight booking site on 127.0.0.1:8080.
//
// With DUFFEL_DEMO_TOKEN set (a duffel_test_ token) it searches Duffel's test
// mode. Without it, it uses fake data and says so on every page.
//
// It also receives Duffel's webhooks, once DUFFEL_WEBHOOK_SECRET is set.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"duffel_demo/internal/duffel"
	"duffel_demo/internal/fake"
	"duffel_demo/internal/flights"
	"duffel_demo/internal/web"
	"duffel_demo/internal/webhook"
)

// Listen on loopback only, so nothing else on the network can reach the app.
const addr = "127.0.0.1:8080"

const (
	tokenEnv = "DUFFEL_DEMO_TOKEN"
	// debugEnv set to 1 shows the Duffel API details panel on each page.
	debugEnv = "DUFFEL_DEMO_DEBUG"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("exit", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	handler, err := newApp(os.Getenv(tokenEnv), duffel.NewHTTPClient(), logger, time.Now, os.Getenv(debugEnv) == "1")
	if err != nil {
		return err
	}

	secret := os.Getenv(webhook.SecretEnv)
	if secret == "" {
		logger.Info("no " + webhook.SecretEnv + " set: webhooks will be refused")
	}
	handler = withWebhooks(handler, webhook.New(secret, os.Stdout, logger))

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// Longer than the slowest Duffel call (130s to create an order), so
		// the page saying how a booking went always reaches the browser.
		WriteTimeout:   150 * time.Second,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 64 << 10,
		ErrorLog:       slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	errc := make(chan error, 1)
	go func() {
		logger.Info("listening", "url", "http://"+addr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// newApp picks the provider and builds the site. The token goes only to the
// Duffel client; nothing else receives it. apiCalls turns on the Duffel API
// details panel.
func newApp(token string, duffelHTTP *http.Client, logger *slog.Logger, now func() time.Time, apiCalls bool) (http.Handler, error) {
	var provider flights.Provider
	fakeData := token == ""
	if fakeData {
		logger.Info("no " + tokenEnv + " set: using fake data")
		provider = fake.New(now)
	} else {
		client, err := duffel.New(token, duffelHTTP, logger)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", tokenEnv, err)
		}
		logger.Info("using Duffel test mode")
		provider = client
	}

	site, err := web.New(provider, logger, now, fakeData)
	if err != nil {
		return nil, fmt.Errorf("build site: %w", err)
	}
	if apiCalls {
		logger.Info(debugEnv + "=1: showing Duffel API details on each page")
		site.ShowAPICalls()
	}
	return site.Handler(), nil
}

// withWebhooks adds the webhook route next to the site. It sits outside the
// site's own middleware, which is for browsers.
func withWebhooks(site, receiver http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST "+webhook.Path, receiver)
	mux.Handle("/", site)
	return mux
}
