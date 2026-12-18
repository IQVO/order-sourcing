package report

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// FuzzParseRange: any from/to text and any clock never panic; a rejection is one of the documented
// parameter errors; an accepted range starts and ends on a UTC midnight, spans 1..MaxDays days, and echoes
// back every bound that was given (FirstDay is `from`, LastDay is `to`).
func FuzzParseRange(f *testing.F) {
	f.Add("", "", int64(1794000000))
	f.Add("2026-11-01", "2026-11-08", int64(1794000000))
	f.Add("2026-11-08", "2026-11-01", int64(0))
	f.Add("2025-01-01", "2026-12-31", int64(1794000000))
	f.Add("2026-2-1", "x", int64(-5))
	f.Add("0000-01-01", "9999-12-31", int64(1<<40))
	f.Add("2026-11-01 ", "2026-11-01\x00", int64(1794000000))
	f.Fuzz(func(t *testing.T, from, to string, sec int64) {
		now := time.Unix(sec, 0).UTC()
		rg, err := ParseRange(from, to, now)
		if err != nil {
			if !IsParameterError(err) {
				t.Fatalf("ParseRange(%q, %q): %v is not a parameter error", from, to, err)
			}
			return
		}
		days := int(rg.To.Sub(rg.From) / day())
		if rg.From != rg.From.Truncate(day()) || rg.To != rg.To.Truncate(day()) || days < 1 || days > MaxDays() {
			t.Fatalf("ParseRange(%q, %q) = %v..%v", from, to, rg.From, rg.To)
		}
		if (from != "" && rg.FirstDay() != from) || (to != "" && rg.LastDay() != to) {
			t.Fatalf("ParseRange(%q, %q) = %s..%s does not echo its bounds", from, to, rg.FirstDay(), rg.LastDay())
		}
	})
}

// TestParseRangeDefaultsAndLimitsProp: with valid days the range is accepted exactly when from <= to and it
// spans at most MaxDays days; an omitted bound gives a range DefaultDays long ending on `to` (or today).
func TestParseRangeDefaultsAndLimitsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC).Add(time.Duration(rapid.IntRange(0, 86399).Draw(t, "secondsIntoToday")) * time.Second)
		last := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC).AddDate(0, 0, rapid.IntRange(-400, 400).Draw(t, "lastOffset"))
		span := rapid.IntRange(-3, 400).Draw(t, "span")
		first := last.AddDate(0, 0, 1-span)
		switch rapid.IntRange(0, 3).Draw(t, "omit") {
		case 0:
			rg, err := ParseRange("", "", now)
			today := now.Truncate(day())
			if err != nil || rg.LastDay() != FormatDay(today) || int(rg.To.Sub(rg.From)/day()) != DefaultDays() {
				t.Fatalf("no bounds: %v %v", rg, err)
			}
		case 1:
			rg, err := ParseRange("", FormatDay(last), now)
			if err != nil || rg.LastDay() != FormatDay(last) || int(rg.To.Sub(rg.From)/day()) != DefaultDays() {
				t.Fatalf("only to: %v %v", rg, err)
			}
		default:
			rg, err := ParseRange(FormatDay(first), FormatDay(last), now)
			ok := span >= 1 && span <= MaxDays()
			if ok != (err == nil) || (ok && int(rg.To.Sub(rg.From)/day()) != span) {
				t.Fatalf("span %d: %v %v", span, rg, err)
			}
		}
	})
}
