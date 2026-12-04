package report

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrInvalidTargets refuses a malformed IN_REGION_TARGETS or
// IN_REGION_TARGET_DEFAULT_BPS: the reports process does not start (ADR 0020).
var ErrInvalidTargets = errors.New("report: invalid in-region targets")

// maxBps is 100 % in basis points.
func maxBps() int { return 10000 }

// Targets are the in-region share targets of the reports process (chart
// values, not policy: ADR 0020). The zero value draws no target line.
type Targets struct {
	byRegion map[string]int
	def      *int
}

// ParseTargets reads IN_REGION_TARGETS (`region=bps` pairs, comma separated;
// empty = none) and IN_REGION_TARGET_DEFAULT_BPS (empty = no default). A bps
// is a whole number 0..10000; a region may be listed once.
func ParseTargets(pairs, def string) (Targets, error) {
	t := Targets{byRegion: map[string]int{}}
	for _, raw := range strings.Split(pairs, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		name, bpsRaw, found := strings.Cut(raw, "=")
		name = strings.TrimSpace(name)
		bps, err := parseBps(bpsRaw)
		if !found || name == "" || err != nil || strings.Contains(bpsRaw, "=") {
			return Targets{}, fmt.Errorf("%w: pair %q is not region=bps (bps 0..10000)", ErrInvalidTargets, raw)
		}
		if _, dup := t.byRegion[name]; dup {
			return Targets{}, fmt.Errorf("%w: region %q is listed twice", ErrInvalidTargets, name)
		}
		t.byRegion[name] = bps
	}
	if def = strings.TrimSpace(def); def != "" {
		bps, err := parseBps(def)
		if err != nil {
			return Targets{}, fmt.Errorf("%w: default %q is not bps 0..10000", ErrInvalidTargets, def)
		}
		t.def = &bps
	}
	return t, nil
}

func parseBps(raw string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 || n > maxBps() {
		return 0, ErrInvalidTargets
	}
	return n, nil
}

// ForRegion is the target share (0..1) of a destination region: its own pair,
// else the default, else nil (no line).
func (t Targets) ForRegion(region string) *float64 {
	if bps, ok := t.byRegion[region]; ok {
		return share(bps)
	}
	return t.ForNetwork()
}

// ForNetwork is the target of the network row: the default only.
func (t Targets) ForNetwork() *float64 {
	if t.def == nil {
		return nil
	}
	return share(*t.def)
}

func share(bps int) *float64 {
	v := float64(bps) / float64(maxBps())
	return &v
}
