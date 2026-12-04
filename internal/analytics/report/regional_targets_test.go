package report

import (
	"errors"
	"testing"
)

func TestParseTargets(t *testing.T) {
	ok := []struct {
		pairs, def string
		region     string
		want       *float64
	}{
		{"", "", "s", nil},
		{"s=7500, n=9000", "", "n", f64(0.9)},
		{"s=7500", "", "n", nil},
		{"s=7500", "5000", "n", f64(0.5)},
		{"s=0,n=10000", "", "n", f64(1)},
		{" s = 7500 ,", "", "s", f64(0.75)},
	}
	for _, c := range ok {
		tg, err := ParseTargets(c.pairs, c.def)
		if err != nil {
			t.Errorf("ParseTargets(%q, %q): %v", c.pairs, c.def, err)
			continue
		}
		if got := tg.ForRegion(c.region); !near(got, c.want) {
			t.Errorf("ParseTargets(%q, %q).ForRegion(%q) = %v, want %v", c.pairs, c.def, c.region, got, c.want)
		}
	}
}

func TestParseTargetsRefusesMalformedSettings(t *testing.T) {
	bad := [][2]string{
		{"s", ""}, {"s=", ""}, {"=500", ""}, {"s=abc", ""}, {"s=-1", ""}, {"s=10001", ""},
		{"s=500,s=600", ""}, {"s=500=600", ""}, {"", "x"}, {"", "10001"}, {"", "-5"},
	}
	for _, c := range bad {
		if _, err := ParseTargets(c[0], c[1]); !errors.Is(err, ErrInvalidTargets) {
			t.Errorf("ParseTargets(%q, %q) = %v, want ErrInvalidTargets", c[0], c[1], err)
		}
	}
}

func TestNetworkTargetIsOnlyTheDefault(t *testing.T) {
	tg, _ := ParseTargets("s=7500", "")
	if tg.ForNetwork() != nil {
		t.Error("no default: no network line")
	}
	tg, _ = ParseTargets("s=7500", "6000")
	if !near(tg.ForNetwork(), f64(0.6)) {
		t.Errorf("network = %v", tg.ForNetwork())
	}
}

func TestZeroTargetsMeansNoLine(t *testing.T) {
	var tg Targets
	if tg.ForRegion("s") != nil || tg.ForNetwork() != nil {
		t.Fatal("legacy: empty targets draw no line")
	}
}
