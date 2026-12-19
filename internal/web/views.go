package web

import (
	"errors"
	"fmt"
	"html/template"
	"time"

	"duffel_demo/internal/flights"
)

// Page data. Templates get only these structs: the fields they display and
// nothing else.

type homePage struct {
	Form     searchForm
	Problems []string
	Cabins   []option
	Times    []option // departure time windows, "Any time" first
	Today    string
}

type resultsPage struct {
	Origin, Destination string
	Departure, Return   string
	Adults              int
	Cabin               string
	Times               string // e.g. "out AM (00:00–11:59)"; "" for any time
	Filtered            int    // offers dropped for leaving outside the chosen times
	Offers              []offerView
}

type offerView struct {
	ID       string
	Airline  string
	Cabin    string
	Price    string // for display: "USD 524.10"
	Amount   string // raw, for the shown_amount field
	Currency string
	Adults   int
	Slices   []sliceView
}

type sliceView struct {
	Origin, Destination string
	Depart, Arrive      string
	Duration            string
	Stops               string
	Segments            []segmentView
}

type segmentView struct {
	FlightNumber, Airline string
	OperatedBy            string // set only when another airline flies it
	Origin, Destination   string
	Depart, Arrive        string
}

type offerPage struct {
	Notice     string // e.g. a price change, shown above the form
	Offer      offerView
	Passengers []passengerFields
	Titles     []option
	Genders    []option
	Token      string
	Problems   []string

	Included   []includedView // bags already in the fare
	Bags       []bagView      // extra bags for sale; empty means none
	Summary    []summaryLine
	ShownTotal string // the total in Summary, raw; sent back as shown_amount
	Total      string // the same, for display
}

// offerState is what the passenger page shows besides the offer itself.
type offerState struct {
	Forms    []passengerForm
	Bags     []flights.BagSelection
	Token    string
	Problems []string
	Notice   string
}

type passengerFields struct {
	Index  int // used in field names: p0_given_name
	Number int // shown to the user: Passenger 1
	Form   passengerForm
}

type confirmationPage struct {
	Reference  string
	OrderID    string
	Price      string
	Slices     []sliceView
	Passengers []string
	Bags       []bookedBagView
	Seats      []string
	Taxes      []summaryLine // what the total includes in tax; may be empty
}

type errorPage struct {
	Title, Message string
	Code           string // provider error code, e.g. "offer_no_longer_available"
	RequestID      string // provider request ID, for support
}

func (s *Server) homePage(f searchForm, problems []string) homePage {
	var cabins []option
	for _, c := range flights.Cabins() {
		cabins = append(cabins, option{Value: string(c), Label: c.Label()})
	}
	times := []option{{Value: "", Label: "Any time"}}
	for _, w := range flights.TimeWindows() {
		times = append(times, option{Value: w.Name, Label: w.Label})
	}
	return homePage{Form: f, Problems: problems, Cabins: cabins, Times: times, Today: s.today().Format(dateLayout)}
}

func (s *Server) offerPage(o flights.Offer, st offerState) offerPage {
	page := offerPage{
		Notice:   st.Notice,
		Offer:    newOfferView(o),
		Titles:   titleOptions(),
		Genders:  genderOptions(),
		Token:    st.Token,
		Problems: st.Problems,
		Included: newIncludedViews(o),
		Bags:     newBagViews(o, st.Bags),
	}
	for i, f := range st.Forms {
		page.Passengers = append(page.Passengers, passengerFields{Index: i, Number: i + 1, Form: f})
	}

	total, err := flights.Total(o, st.Bags, nil)
	if err != nil {
		// A bag that can't be added (another currency, say): show the
		// problem and price the flight alone.
		page.Problems = append(page.Problems, "Extra bags: "+bagProblem(err))
		st.Bags = nil
		total = o.TotalAmount
	}
	page.Summary = newSummary(o, st.Bags, total)
	page.ShownTotal = total
	page.Total = formatMoney(total, o.TotalCurrency)
	return page
}

func bagProblem(err error) string {
	if errors.Is(err, flights.ErrCurrencyMismatch) {
		return "a bag you chose is priced in a different currency from the flight, so it can't be added."
	}
	return "that choice of bags can't be added."
}

func newOfferView(o flights.Offer) offerView {
	v := offerView{
		ID:       o.ID,
		Airline:  o.Airline,
		Cabin:    o.Cabin.Label(),
		Price:    formatMoney(o.TotalAmount, o.TotalCurrency),
		Amount:   o.TotalAmount,
		Currency: o.TotalCurrency,
		Adults:   len(o.Passengers),
	}
	for _, sl := range o.Slices {
		v.Slices = append(v.Slices, newSliceView(sl))
	}
	return v
}

func newSliceView(sl flights.Slice) sliceView {
	v := sliceView{
		Origin:      sl.Origin,
		Destination: sl.Destination,
		Depart:      formatDateTime(sl.DepartingAt()),
		Arrive:      formatDateTime(sl.ArrivingAt()),
		Duration:    formatDuration(sl.Duration),
		Stops:       formatStops(sl.Stops()),
	}
	for _, seg := range sl.Segments {
		operatedBy := ""
		if seg.OperatingAirline != "" && seg.OperatingAirline != seg.Airline {
			operatedBy = seg.OperatingAirline
		}
		v.Segments = append(v.Segments, segmentView{
			FlightNumber: seg.FlightNumber,
			Airline:      seg.Airline,
			OperatedBy:   operatedBy,
			Origin:       seg.Origin,
			Destination:  seg.Destination,
			Depart:       formatDateTime(seg.DepartingAt),
			Arrive:       formatDateTime(seg.ArrivingAt),
		})
	}
	return v
}

func templateFuncs(fakeData bool) template.FuncMap {
	return template.FuncMap{
		"fakeData": func() bool { return fakeData },
		"plural": func(n int, one, many string) string {
			if n == 1 {
				return one
			}
			return many
		},
	}
}

// formatMoney shows the amount exactly as given; it is never parsed as a float.
func formatMoney(amount, currency string) string {
	return currency + " " + amount
}

func formatDate(t time.Time) string {
	return t.Format("Mon 2 Jan 2006")
}

func formatDateTime(t time.Time) string {
	return t.Format("Mon 2 Jan, 15:04")
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "duration unknown"
	}
	d = d.Round(time.Minute)
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

func formatStops(n int) string {
	switch n {
	case 0:
		return "Direct"
	case 1:
		return "1 stop"
	}
	return fmt.Sprintf("%d stops", n)
}
