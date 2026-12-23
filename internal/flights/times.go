package flights

import "time"

// TimeWindow is a range of local departure times, such as 00:00 to 11:59,
// both ends included. The zero value means any time.
type TimeWindow struct {
	Name     string // e.g. "am"; "" for any time
	Label    string // e.g. "AM (00:00–11:59)"
	From, To string // "HH:MM", local to the airport
}

// TimeWindows are the windows the search form offers, after "Any time".
func TimeWindows() []TimeWindow {
	return []TimeWindow{
		{"am", "AM (00:00–11:59)", "00:00", "11:59"},
		{"pm", "PM (12:00–23:59)", "12:00", "23:59"},
	}
}

// Any reports whether the window allows any time.
func (w TimeWindow) Any() bool { return w.From == "" }

// Contains reports whether t's clock time is in the window. Departure times
// hold the airport's local clock, so no time zone is involved.
func (w TimeWindow) Contains(t time.Time) bool {
	if w.Any() {
		return true
	}
	hm := t.Format("15:04")
	return hm >= w.From && hm <= w.To
}

// filterByTime keeps the offers whose outbound (and return, if any) leave
// inside the requested windows. Duffel narrows the search with the same
// windows but some airlines ignore them, so this makes sure.
func filterByTime(offers []Offer, req SearchRequest) []Offer {
	if req.DepartureTime.Any() && req.ReturnTime.Any() {
		return offers
	}
	var kept []Offer
	for _, o := range offers {
		if len(o.Slices) == 0 || !req.DepartureTime.Contains(o.Slices[0].DepartingAt()) {
			continue
		}
		if len(o.Slices) > 1 && !req.ReturnTime.Contains(o.Slices[1].DepartingAt()) {
			continue
		}
		kept = append(kept, o)
	}
	return kept
}
