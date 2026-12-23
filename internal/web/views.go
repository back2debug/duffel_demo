package web

import (
	"fmt"
	"html/template"
	"strings"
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
	Ages     []ageChoice // one list per child or infant
}

// ageChoice is one of the search form's age lists.
type ageChoice struct {
	Name     string
	Selected string
	Options  []option
}

type resultsPage struct {
	Origin, Destination string
	Departure, Return   string
	Travellers          string // "2 adults, 1 child"
	Cabin               string
	Times               string // e.g. "out AM (00:00–11:59)"; "" for any time
	Filtered            int    // offers dropped for leaving outside the chosen times
	SeatedInfants       int    // offers dropped for giving an infant their own seat
	Offers              []offerView
}

type offerView struct {
	ID         string
	Airline    string
	Cabin      string
	Price      string // for display: "USD 524.10"
	Amount     string // raw, for the shown_amount field
	Currency   string
	Travellers string // "2 adults, 1 child"
	Slices     []sliceView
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
	Problems   []string
	Hidden     []hiddenField // the rest of the draft, carried along
	SeatsKept  bool          // seats were chosen; their price isn't in Total

	Included []includedView // bags already in the fare
	Bags     []bagView      // extra bags for sale; empty means none
	Summary  []summaryLine
}

// draftState is what the passenger page shows besides the offer.
type draftState struct {
	Draft    bookingDraft
	Token    string
	Problems []string
	Notice   string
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
	ageOptions := []option{{"", "None"}, {"0", "Under 1"}}
	for age := 1; age <= 17; age++ {
		ageOptions = append(ageOptions, option{fmt.Sprint(age), fmt.Sprint(age)})
	}
	var ages []ageChoice
	for i, v := range f.Ages {
		ages = append(ages, ageChoice{Name: ageField(i), Selected: v, Options: ageOptions})
	}
	return homePage{Form: f, Problems: problems, Cabins: cabins, Times: times, Ages: ages, Today: s.today().Format(dateLayout)}
}

// newOfferPage builds the passenger page. Its price covers flights and bags;
// seats are only carried along. It fails only if the offer can't be priced.
func newOfferPage(o flights.Offer, st draftState) (offerPage, error) {
	quote, err := flights.NewQuote(o, nil, st.Draft.Bags, nil)
	if err != nil {
		return offerPage{}, err
	}
	c := st.Draft.check(quote)
	d := c.Draft
	d.Seats = st.Draft.Seats

	page := offerPage{
		Notice:    st.Notice,
		Offer:     newOfferView(o),
		Titles:    titleOptions(),
		Genders:   genderOptions(),
		Problems:  append(st.Problems, c.Problems...),
		Included:  newIncludedViews(o),
		Bags:      newBagViews(o, d.Bags),
		SeatsKept: len(d.Seats) > 0,
		Summary:   newSummary(o, c.Quote, offerLabels(o)),
		Hidden:    d.passengerPageFields(o, st.Token, c.Quote.Total),
	}
	page.Passengers = d.fields(o)
	return page, nil
}

func newOfferView(o flights.Offer) offerView {
	v := offerView{
		ID:         o.ID,
		Airline:    o.Airline,
		Cabin:      o.Cabin.Label(),
		Price:      formatMoney(o.TotalAmount, o.TotalCurrency),
		Amount:     o.TotalAmount,
		Currency:   o.TotalCurrency,
		Travellers: offerTravellers(o),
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

// travellers describes a group, such as "2 adults, 1 child, 1 infant".
func travellers(adults, children, infants int) string {
	parts := []string{plural(adults, "adult", "adults")}
	if children > 0 {
		parts = append(parts, plural(children, "child", "children"))
	}
	if infants > 0 {
		parts = append(parts, plural(infants, "infant", "infants"))
	}
	return strings.Join(parts, ", ")
}

func offerTravellers(o flights.Offer) string {
	var n [3]int
	for _, p := range o.Passengers {
		switch p.Searched() {
		case flights.PassengerAdult:
			n[0]++
		case flights.PassengerChild:
			n[1]++
		default:
			n[2]++
		}
	}
	return travellers(n[0], n[1], n[2])
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func templateFuncs(fakeData bool) template.FuncMap {
	return template.FuncMap{
		"fakeData": func() bool { return fakeData },
		"add":      func(a, b int) int { return a + b },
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
