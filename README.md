# Flight booking demo (Go + Duffel)

A small local flight booking site built on [Duffel's](https://duffel.com) test mode. You can search flights, pick extra bags and seats, and book. It uses only Go's standard library.

## Screenshots

Search results, the seat map, and a confirmed booking with seats, a bag and the tax breakdown. The tax names come from Duffel's test data.

![Search results](docs/screenshots/results.png)

![Choosing seats](docs/screenshots/seats.png)

![Booking confirmed](docs/screenshots/confirmation.png)

## Requirements

- Go 1.25 or newer
- A Duffel **test-mode** access token, which you can create in the Duffel dashboard. It starts with `duffel_test_`. The app refuses to start with any other kind of token, so it can never spend real money.

## Run it

```sh
export DUFFEL_DEMO_TOKEN=duffel_test_...   # keep it out of files and git
go run .
```

Then open http://127.0.0.1:8080. The app listens on your machine only.

| Variable | Effect |
|---|---|
| `DUFFEL_DEMO_TOKEN` | Your Duffel test token. Without it, the app uses made-up flights and shows a "Fake data" banner. |
| `DUFFEL_DEMO_DEBUG=1` | Shows a "Duffel API details" panel on each page with the requests and responses for that page. Your access token is never shown. |

Bookings made with a test token are test orders. They show up in your Duffel dashboard, but nobody flies and no real money is charged.

## Things to try

Duffel's test mode has special routes for trying things like price changes, failed bookings and timeouts. They're listed in Duffel's [test your integration](https://duffel.com/docs/api/overview/test-your-integration) guide.

## Checks

```sh
gofmt -l .
go vet ./...
go test -race ./...
staticcheck ./...    # go install honnef.co/go/tools/cmd/staticcheck@latest
govulncheck ./...    # go install golang.org/x/vuln/cmd/govulncheck@latest
```

The tests need no token or network. They use saved Duffel responses in `internal/duffel/testdata` and a fake Duffel server.

## Layout

```
main.go             startup: reads the env vars, picks Duffel or fake data
internal/flights/   the app's own types and rules (quotes, seats, times, booking)
internal/duffel/    Duffel API client: the only code that sees the token
internal/fake/      made-up flights for running without a token
internal/web/       pages, forms, templates and CSS
internal/apitrace/  records Duffel calls for the debug panel
```
