package flights

import (
	"testing"
	"time"
)

func TestFilterByTime(t *testing.T) {
	at := func(hm string) Slice {
		d, _ := time.Parse("15:04", hm)
		return Slice{Segments: []Segment{{DepartingAt: d}}}
	}
	offer := func(id string, slices ...Slice) Offer { return Offer{ID: id, Slices: slices} }
	offers := []Offer{
		offer("midnight", at("00:00")),
		offer("end", at("11:59"), at("19:00")),
		offer("noon", at("12:00"), at("08:00")),
		offer("late", at("23:59")),
	}
	am, pm := TimeWindows()[0], TimeWindows()[1]

	tests := []struct {
		name string
		req  SearchRequest
		want []string
	}{
		{"any time", SearchRequest{}, []string{"midnight", "end", "noon", "late"}},
		{"AM, both ends included", SearchRequest{DepartureTime: am}, []string{"midnight", "end"}},
		{"PM, both ends included", SearchRequest{DepartureTime: pm}, []string{"noon", "late"}},
		{"AM out, PM back", SearchRequest{DepartureTime: am, ReturnTime: pm}, []string{"midnight", "end"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, o := range filterByTime(offers, tt.req) {
				got = append(got, o.ID)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}
