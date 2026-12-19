package flights

import (
	"errors"
	"testing"
)

func testSeatMap() SeatMap {
	seat := func(d string, services ...SeatService) SeatElement {
		return SeatElement{Type: "seat", Designator: d, Services: services}
	}
	forA := SeatService{ID: "ase_1a", PassengerID: "pas_a", Amount: "20.00", Currency: "USD"}
	forB := SeatService{ID: "ase_1b", PassengerID: "pas_b", Amount: "20.00", Currency: "USD"}
	onlyA := SeatService{ID: "ase_2a", PassengerID: "pas_a", Amount: "0.00", Currency: "USD"}
	return SeatMap{SegmentID: "seg_1", Cabins: []SeatCabin{{Rows: []SeatRow{{Sections: []SeatSection{
		{Elements: []SeatElement{seat("1A", forA, forB), seat("1B"), {Type: "lavatory"}}},
		{Elements: []SeatElement{seat("1C", onlyA)}},
	}}}}}}
}

func TestResolveSeats(t *testing.T) {
	tests := []struct {
		name        string
		choices     []SeatChoice
		wantIDs     []string
		unavailable bool // want ErrSeatUnavailable
		wantErr     bool
	}{
		{"none", nil, nil, false, false},
		{"free seat", []SeatChoice{{"pas_a", "seg_1", "1A"}}, []string{"ase_1a"}, false, false},
		{"the other passenger's service", []SeatChoice{{"pas_b", "seg_1", "1A"}}, []string{"ase_1b"}, false, false},
		{"two passengers, two seats", []SeatChoice{{"pas_a", "seg_1", "1C"}, {"pas_b", "seg_1", "1A"}}, []string{"ase_2a", "ase_1b"}, false, false},
		{"taken (no services)", []SeatChoice{{"pas_a", "seg_1", "1B"}}, nil, true, true},
		{"not offered to this passenger", []SeatChoice{{"pas_b", "seg_1", "1C"}}, nil, true, true},
		{"not on the map", []SeatChoice{{"pas_a", "seg_1", "9Z"}}, nil, true, true},
		{"flight without a map", []SeatChoice{{"pas_a", "seg_2", "1A"}}, nil, true, true},
		{"same seat for two passengers", []SeatChoice{{"pas_a", "seg_1", "1A"}, {"pas_b", "seg_1", "1A"}}, nil, false, true},
		{"two seats for one passenger", []SeatChoice{{"pas_a", "seg_1", "1A"}, {"pas_a", "seg_1", "1C"}}, nil, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveSeats([]SeatMap{testSeatMap()}, tt.choices)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", err, tt.wantErr)
			}
			if errors.Is(err, ErrSeatUnavailable) != tt.unavailable {
				t.Errorf("unavailable = %v, want %v (%v)", errors.Is(err, ErrSeatUnavailable), tt.unavailable, err)
			}
			if len(got) != len(tt.wantIDs) {
				t.Fatalf("got %d services, want %d", len(got), len(tt.wantIDs))
			}
			for i, s := range got {
				if s.ID != tt.wantIDs[i] {
					t.Errorf("service %d = %s, want %s", i, s.ID, tt.wantIDs[i])
				}
			}
		})
	}
}
