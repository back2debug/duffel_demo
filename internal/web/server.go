// Package web serves the booking site: handlers, templates and CSS. It knows
// about flights.Provider only, never about where the data comes from.
package web

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"duffel_demo/internal/flights"
)

// maxFormBytes caps the size of a submitted form.
const maxFormBytes = 64 << 10

//go:embed templates/*.html static/style.css
var assets embed.FS

// Server holds the site's dependencies. Create one with New.
type Server struct {
	provider flights.Provider
	log      *slog.Logger
	now      func() time.Time
	tokens   *formTokens
	fakeData bool
	apiCalls bool // show the Duffel API details panel; see ShowAPICalls
	pages    map[string]*template.Template
	css      []byte
}

// New builds the site. now is the clock, so tests can fix the date.
// fakeData shows a banner saying the flights aren't real.
func New(provider flights.Provider, log *slog.Logger, now func() time.Time, fakeData bool) (*Server, error) {
	s := &Server{
		provider: provider,
		log:      log,
		now:      now,
		tokens:   newFormTokens(now),
		fakeData: fakeData,
		pages:    make(map[string]*template.Template),
	}
	for _, name := range []string{"home.html", "results.html", "offer.html", "seats.html", "confirmation.html", "error.html"} {
		t, err := template.New(name).Funcs(templateFuncs(fakeData)).ParseFS(assets, "templates/layout.html", "templates/"+name)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	css, err := assets.ReadFile("static/style.css")
	if err != nil {
		return nil, fmt.Errorf("read stylesheet: %w", err)
	}
	s.css = css
	return s, nil
}

// ShowAPICalls turns on the Duffel API details panel at the bottom of each
// page. It's a debug view of raw requests and responses, so it's off unless
// asked for. Call it before Handler.
func (s *Server) ShowAPICalls() { s.apiCalls = true }

// Handler returns the site's routes wrapped in logging, security headers and
// cross-origin protection, plus a recorder for each request's Duffel calls
// when the API details panel is on.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /search", s.search)
	mux.HandleFunc("GET /offers/{id}", s.offer)
	mux.HandleFunc("POST /book", s.book)
	mux.HandleFunc("GET /static/style.css", s.stylesheet)
	mux.HandleFunc("/", s.notFound)

	// Rejects cross-site POSTs, so another website can't submit the booking form.
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.renderError(w, http.StatusForbidden, "Request blocked", "This form was submitted from another website, so it was ignored.")
	}))

	var routes http.Handler = mux
	if s.apiCalls {
		routes = traceCalls(mux)
	}
	return s.logRequests(securityHeaders(cop.Handler(routes)))
}

// today is the current date as midnight UTC, matching how dates are parsed.
func (s *Server) today() time.Time {
	y, m, d := s.now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "home.html", s.homePage(searchForm{Adults: "1", Cabin: string(flights.CabinEconomy)}, nil))
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	form := searchFormFrom(r.URL.Query())
	req, problems := parseSearch(form, s.today())
	if problems != nil {
		s.render(w, http.StatusBadRequest, "home.html", s.homePage(form, problems))
		return
	}

	offers, err := s.provider.Search(r.Context(), req)
	if errors.Is(err, flights.ErrTimeout) {
		s.log.WarnContext(r.Context(), "search timed out", "err", err)
		s.renderFailure(w, http.StatusGatewayTimeout, "Search timed out",
			"The airlines took too long to answer. Please try again, or try other dates.", err)
		return
	}
	if err != nil {
		s.log.ErrorContext(r.Context(), "search failed", "err", err)
		s.renderFailure(w, http.StatusBadGateway, "Search failed", "We couldn't search for flights just now. Please try again.", err)
		return
	}

	shown := flights.FilterByTime(offers, req)
	if dropped := len(offers) - len(shown); dropped > 0 {
		s.log.InfoContext(r.Context(), "offers outside the chosen times dropped", "dropped", dropped, "kept", len(shown))
	}
	page := resultsPage{
		Filtered:    len(offers) - len(shown),
		Times:       timesSummary(req),
		Origin:      req.Origin,
		Destination: req.Destination,
		Departure:   formatDate(req.DepartureDate),
		Adults:      req.Adults,
		Cabin:       req.Cabin.Label(),
	}
	if !req.ReturnDate.IsZero() {
		page.Return = formatDate(req.ReturnDate)
	}
	for _, o := range shown {
		page.Offers = append(page.Offers, newOfferView(o))
	}
	s.render(w, http.StatusOK, "results.html", page)
}

func (s *Server) offer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validOfferID(id) {
		s.renderError(w, http.StatusNotFound, "Offer not found", "That offer link isn't valid. Please search again.")
		return
	}
	offer, err := s.provider.GetOffer(r.Context(), id)
	if err != nil {
		s.offerError(w, r, err)
		return
	}
	// The results page links here with the price it showed. If the fresh
	// offer costs something else, say so. The query is only compared and
	// displayed, never used as a price.
	notice := ""
	q := r.URL.Query()
	if seenAmount, seenCurrency := q.Get("shown_amount"), q.Get("shown_currency"); validAmount(seenAmount) && validCurrency(seenCurrency) {
		if flights.CheckPrice(offer, nil, nil, seenAmount, seenCurrency) != nil {
			s.log.InfoContext(r.Context(), "price changed since search", "offer_id", offer.ID)
			notice = fmt.Sprintf("The price has changed since your search, from %s to %s.",
				formatMoney(seenAmount, seenCurrency), formatMoney(offer.TotalAmount, offer.TotalCurrency))
		}
	}
	s.render(w, http.StatusOK, "offer.html", s.offerPage(offer, offerState{
		Forms:  make([]passengerForm, len(offer.Passengers)),
		Token:  s.tokens.issue(offer.ID),
		Notice: notice,
	}))
}

// book handles both steps of the booking form. The passenger page and the
// seat page post here, and action says what to do:
//
//	review       recalculate the passenger page's total (bags); books nothing
//	seats        check the passenger details, then show the seat page
//	seat_review  recalculate the seat page's total; books nothing
//	back         return from the seat page to the passenger page
//	book         create the order
//
// Every step re-reads the offer (and seat maps) from the provider, and
// re-checks everything the browser sent.
func (s *Server) book(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.log.WarnContext(r.Context(), "unreadable booking form", "err", err)
		s.renderError(w, http.StatusBadRequest, "Form not accepted", "The booking form couldn't be read. Please go back and try again.")
		return
	}

	offerID := r.PostForm.Get("offer_id")
	if !validOfferID(offerID) {
		s.renderError(w, http.StatusBadRequest, "Form not accepted", "The booking form was missing its offer. Please search again.")
		return
	}
	token := r.PostForm.Get("form_token")
	if !s.tokens.valid(token, offerID) {
		s.renderError(w, http.StatusConflict, "Form already used",
			"This booking form was already submitted, or it has expired. Search again to start a new booking.")
		return
	}

	// Fresh offer from the provider: passenger IDs, bags and seats come from
	// here, never from the form.
	offer, err := s.provider.GetOffer(r.Context(), offerID)
	if err != nil {
		s.offerError(w, r, err)
		return
	}
	if len(offer.Slices) == 0 || len(offer.Passengers) == 0 {
		s.log.ErrorContext(r.Context(), "offer has no slices or passengers", "offer_id", offerID)
		s.renderError(w, http.StatusBadGateway, "Offer unavailable", "This offer is incomplete, so it can't be booked. Please search again.")
		return
	}

	forms := passengerFormsFrom(r.PostForm, len(offer.Passengers))
	bags, bagProblems := parseBagSelection(r.PostForm, offer)
	st := offerState{Forms: forms, Bags: bags, Token: token}
	action := r.PostForm.Get("action")

	switch action {
	case "review", "back":
		// Nothing is booked; the same token stays valid.
		st.Problems = bagProblems
		s.render(w, http.StatusOK, "offer.html", s.offerPage(offer, st))
		return
	}

	req, problems := s.bookingRequest(offer, forms, bags)
	problems = append(bagProblems, problems...)
	if problems != nil {
		st.Problems = problems
		s.render(w, http.StatusBadRequest, "offer.html", s.offerPage(offer, st))
		return
	}

	maps, mapsNotice, err := s.seatMaps(r, offer)
	if err != nil {
		s.offerError(w, r, err)
		return
	}
	l := newLabels(passengerIDs(offer), passengerNames(forms), offer.Slices)
	seats, seatProblems := parseSeatChoices(r.PostForm, offer, maps, l)
	if mapsNotice != "" && anySeatChosen(r.PostForm) {
		seatProblems = append(seatProblems, "Your seats couldn't be checked, so none were added. Book without seats, or try again.")
	}

	switch action {
	case "seats", "seat_review":
		if action == "seats" {
			seatProblems = nil // nothing chosen yet
		}
		s.renderSeats(w, http.StatusOK, offer, maps, st, seats, seatProblems, mapsNotice)
		return
	}
	if seatProblems != nil {
		s.renderSeats(w, http.StatusBadRequest, offer, maps, st, seats, seatProblems, mapsNotice)
		return
	}

	// The total the page showed above the Book button. It only decides
	// whether to ask again; the payment is always worked out from the
	// provider's prices at booking time.
	req.Seats = seats
	req.ExpectedAmount = r.PostForm.Get("shown_amount")
	req.ExpectedCurrency = r.PostForm.Get("shown_currency")

	if !s.tokens.consume(token, offerID) {
		s.renderError(w, http.StatusConflict, "Form already used", "This booking form was already submitted. Search again to start a new booking.")
		return
	}

	booking, err := flights.Book(r.Context(), s.provider, req)
	var priceChanged *flights.PriceChangedError
	switch {
	case errors.As(err, &priceChanged), errors.Is(err, flights.ErrSeatUnavailable):
		// A price moved, a seat was taken, or the choices changed after the
		// total was shown. Show the seat page again with fresh data.
		s.log.InfoContext(r.Context(), "total or seats changed before booking", "offer_id", offerID, "err", err)
		s.reshowSeats(w, r, req, st, priceChanged)
		return
	case errors.Is(err, flights.ErrCurrencyMismatch):
		s.log.ErrorContext(r.Context(), "booking stopped: extra priced in another currency", "offer_id", offerID, "err", err)
		s.renderError(w, http.StatusUnprocessableEntity, "Extra can't be added",
			"A bag or seat you chose is priced in a different currency from the flight, so the booking was stopped. Nothing was booked.")
		return
	case errors.Is(err, flights.ErrOutcomeUnknown):
		s.log.ErrorContext(r.Context(), "booking outcome unknown", "offer_id", offerID, "err", err)
		s.renderFailure(w, http.StatusBadGateway, "Booking not confirmed",
			"We didn't get a clear answer, so this booking may or may not have gone through. Check the orders in your Duffel dashboard before trying again.", err)
		return
	case errors.Is(err, flights.ErrInsufficientBalance):
		s.log.ErrorContext(r.Context(), "booking failed: insufficient balance", "offer_id", offerID, "err", err)
		s.renderFailure(w, http.StatusPaymentRequired, "Payment failed",
			"The Duffel account balance is too low to pay for this booking, so nothing was booked. Top up the balance in the Duffel dashboard, then search again.", err)
		return
	case err != nil && (errors.Is(err, flights.ErrOfferNotFound) || errors.Is(err, flights.ErrUnsupportedOffer)):
		s.offerError(w, r, err)
		return
	case err != nil:
		s.log.ErrorContext(r.Context(), "booking failed", "offer_id", offerID, "err", err)
		s.renderFailure(w, http.StatusBadGateway, "Booking failed", "The booking was refused, so nothing was booked. Please search again.", err)
		return
	}
	s.log.InfoContext(r.Context(), "booking created", "order_id", booking.ID, "offer_id", offerID,
		"extra_bags", len(booking.Bags), "seats", len(booking.Seats))

	page := confirmationPage{
		Reference: booking.BookingReference,
		OrderID:   booking.ID,
		Price:     formatMoney(booking.TotalAmount, booking.TotalCurrency),
		Bags:      newBookedBagViews(booking),
		Seats:     bookedSeatLines(booking),
		Taxes:     bookedTaxLines(booking),
	}
	for _, sl := range booking.Slices {
		page.Slices = append(page.Slices, newSliceView(sl))
	}
	for _, p := range booking.Passengers {
		page.Passengers = append(page.Passengers, p.GivenName+" "+p.FamilyName)
	}
	s.render(w, http.StatusOK, "confirmation.html", page)
}

// bookingRequest validates the passengers and builds the request. Passenger
// IDs come from the offer.
func (s *Server) bookingRequest(offer flights.Offer, forms []passengerForm, bags []flights.BagSelection) (flights.BookingRequest, []string) {
	travelDate := offer.Slices[0].DepartingAt()
	req := flights.BookingRequest{OfferID: offer.ID, Bags: bags}
	var problems []string
	for i, f := range forms {
		p, errs := parsePassenger(f, fmt.Sprintf("Passenger %d", i+1), s.today(), travelDate)
		problems = append(problems, errs...)
		p.ID = offer.Passengers[i].ID
		req.Passengers = append(req.Passengers, p)
	}
	return req, problems
}

// seatMaps loads the offer's seat maps. If they can't be loaded, booking can
// still go ahead without seats: it returns no maps and a notice saying so.
// Only an offer that's gone is returned as an error.
func (s *Server) seatMaps(r *http.Request, offer flights.Offer) ([]flights.SeatMap, string, error) {
	maps, err := s.provider.SeatMaps(r.Context(), offer)
	if errors.Is(err, flights.ErrOfferNotFound) {
		return nil, "", err
	}
	if err != nil {
		s.log.WarnContext(r.Context(), "seat maps unavailable", "offer_id", offer.ID, "err", err)
		return nil, "Seat maps couldn't be loaded just now, so seats can't be chosen. You can still book without them.", nil
	}
	return maps, "", nil
}

// renderSeats shows the seat page. The total includes the bags and the
// seats chosen so far.
func (s *Server) renderSeats(w http.ResponseWriter, status int, offer flights.Offer, maps []flights.SeatMap,
	st offerState, seats []flights.SeatChoice, problems []string, notice string) {
	l := newLabels(passengerIDs(offer), passengerNames(st.Forms), offer.Slices)

	services, err := flights.ResolveSeats(maps, seats)
	if err != nil {
		seats, services = nil, nil
	}
	total, err := flights.Total(offer, st.Bags, services)
	if err != nil {
		problems = append(problems, "Seats: a seat you chose is priced in a different currency from the flight, so it can't be added.")
		seats, services = nil, nil
		total, err = flights.Total(offer, st.Bags, nil)
	}
	if err != nil {
		problems = append(problems, "Extra bags: "+bagProblem(err))
		st.Bags = nil
		total = offer.TotalAmount
	}

	// Seat lines go just above the total line.
	summary := newSummary(offer, st.Bags, total)
	totalLine := summary[len(summary)-1]
	summary = append(summary[:len(summary)-1], seatSummaryLines(seats, services, l)...)
	summary = append(summary, totalLine)

	page := seatPage{
		Offer:      newOfferView(offer),
		Hidden:     carriedFields(offer, st.Forms, st.Bags, st.Token),
		Flights:    newSeatFlights(offer, maps, seats, l),
		Summary:    summary,
		ShownTotal: total,
		Total:      formatMoney(total, offer.TotalCurrency),
		Currency:   offer.TotalCurrency,
		Problems:   problems,
		Notice:     notice,
	}
	if st.Notice != "" {
		page.Notice = st.Notice
	}
	s.render(w, status, "seats.html", page)
}

// reshowSeats is used when Book refuses because the total or a seat changed.
// It fetches everything again, keeps the choices that are still possible,
// and asks the customer to check and book again with a new form token.
func (s *Server) reshowSeats(w http.ResponseWriter, r *http.Request, req flights.BookingRequest, st offerState, pc *flights.PriceChangedError) {
	offer, err := s.provider.GetOffer(r.Context(), req.OfferID)
	if err != nil {
		s.offerError(w, r, err)
		return
	}
	maps, mapsNotice, err := s.seatMaps(r, offer)
	if err != nil {
		s.offerError(w, r, err)
		return
	}
	// Re-check the seats against the fresh maps; taken ones become problems.
	form := url.Values{}
	for _, c := range req.Seats {
		for i, p := range offer.Passengers {
			if p.ID == c.PassengerID {
				form.Set(seatField(c.SegmentID, i), c.Designator)
			}
		}
	}
	l := newLabels(passengerIDs(offer), passengerNames(st.Forms), offer.Slices)
	seats, problems := parseSeatChoices(form, offer, maps, l)

	st.Token = s.tokens.issue(offer.ID)
	if pc != nil {
		st.Notice = fmt.Sprintf("The total for your choices is %s, not the %s shown before. Nothing has been booked. Check the total and press Book again.",
			formatMoney(pc.Total, pc.Currency), formatMoney(req.ExpectedAmount, req.ExpectedCurrency))
	} else {
		st.Notice = "A seat you chose is no longer available. Nothing has been booked. Choose again, then press Book."
	}
	s.renderSeats(w, http.StatusConflict, offer, maps, st, seats, problems, mapsNotice)
}

func passengerIDs(o flights.Offer) []string {
	ids := make([]string, len(o.Passengers))
	for i, p := range o.Passengers {
		ids[i] = p.ID
	}
	return ids
}

func anySeatChosen(form url.Values) bool {
	for k, v := range form {
		if strings.HasPrefix(k, "seat_") && len(v) > 0 && strings.TrimSpace(v[0]) != "" {
			return true
		}
	}
	return false
}

func (s *Server) stylesheet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	if _, err := w.Write(s.css); err != nil {
		s.log.WarnContext(r.Context(), "write stylesheet", "err", err)
	}
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, http.StatusNotFound, "Page not found", "There's nothing at this address.")
}

// offerError shows the right page for a failed offer lookup.
func (s *Server) offerError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, flights.ErrOfferNotFound) {
		s.log.InfoContext(r.Context(), "offer no longer available", "err", err)
		s.renderFailure(w, http.StatusNotFound, "Offer no longer available",
			"This offer has expired or is no longer available, so it can't be booked. Please search again for the latest flights and prices.", err)
		return
	}
	if errors.Is(err, flights.ErrUnsupportedOffer) {
		s.log.InfoContext(r.Context(), "offer not supported", "err", err)
		s.renderFailure(w, http.StatusUnprocessableEntity, "Offer not supported",
			"This flight needs passport details, which this demo doesn't collect. Please choose another flight.", err)
		return
	}
	s.log.ErrorContext(r.Context(), "get offer failed", "err", err)
	s.renderFailure(w, http.StatusBadGateway, "Offer unavailable", "We couldn't load this offer just now. Please try again.", err)
}

func (s *Server) renderError(w http.ResponseWriter, status int, title, message string) {
	s.render(w, status, "error.html", errorPage{Title: title, Message: message})
}

// renderFailure is renderError plus, in small print, the provider's error
// code and request ID when err carries them. Nothing else from err (no
// messages, no raw responses) reaches the page.
func (s *Server) renderFailure(w http.ResponseWriter, status int, title, message string, err error) {
	page := errorPage{Title: title, Message: message}
	var d flights.Diagnostics
	if errors.As(err, &d) {
		page.Code = safeDetail(d.ErrorCode())
		page.RequestID = safeDetail(d.RequestID())
	}
	s.render(w, status, "error.html", page)
}

// render executes the page into a buffer first, so a template error never
// sends half a page.
func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", layoutData{Page: data, Calls: apiCalls(w)}); err != nil {
		s.log.Error("render template", "template", name, "err", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := buf.WriteTo(w); err != nil {
		s.log.Warn("write response", "template", name, "err", err)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	const csp = "default-src 'none'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
		"form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// Pages can hold passenger details; don't keep them in the browser cache.
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests logs method, path, status and duration. It logs the path only,
// not the query string or body.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.InfoContext(r.Context(), "request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration", time.Since(start).Round(time.Microsecond),
		)
	})
}

// timesSummary describes the chosen departure times for the results page.
func timesSummary(req flights.SearchRequest) string {
	var parts []string
	if !req.DepartureTime.Any() {
		parts = append(parts, "out "+req.DepartureTime.Label)
	}
	if !req.ReturnTime.Any() {
		parts = append(parts, "back "+req.ReturnTime.Label)
	}
	return strings.Join(parts, ", ")
}
