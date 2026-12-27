package network

import "testing"

func TestDisruptionConvergesInAnyOrder(t *testing.T) {
	var d Disruption
	if !d.ApplyForecast(Disruption{ID: "x", Revision: 2, LaneIDs: []string{"l2"}}) {
		t.Fatal("the first forecast is stored")
	}
	for _, r := range []int{1, 2} {
		if d.ApplyForecast(Disruption{ID: "x", Revision: r}) {
			t.Fatalf("revision %d must be ignored", r)
		}
	}
	if !d.ApplyEnded(3) || !d.Ended || d.Revision != 3 {
		t.Fatalf("ended = %+v", d)
	}
	if d.ApplyEnded(4) || d.ApplyForecast(Disruption{ID: "x", Revision: 9}) {
		t.Fatal("ended is terminal")
	}
}
