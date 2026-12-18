package shared

import (
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"pgregory.net/rapid"
)

var pbtIDShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// TestValidIDProp: ValidID accepts exactly the strings of 1..64 bytes from A-Z a-z 0-9 . _ : - that start
// with a letter or a digit (the documented shape), whatever bytes it is given.
func TestValidIDProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		alphabet := rapid.SampledFrom([]rune("aZ09._:- /\x00\u00e9\n"))
		s := rapid.StringOfN(alphabet, 0, 70, -1).Draw(t, "id")
		if got, want := ValidID(s), pbtIDShape.MatchString(s); got != want {
			t.Fatalf("ValidID(%q) = %v, the documented shape says %v", s, got, want)
		}
		if raw := rapid.String().Draw(t, "any"); ValidID(raw) != pbtIDShape.MatchString(raw) {
			t.Fatalf("ValidID(%q) disagrees with the documented shape", raw)
		}
	})
}

// TestValidTextNProp: a text built from printable runes, with no space at either end and within the limit
// is accepted; each way of breaking one rule (empty, blank edge, one rune too long, control character) is refused.
func TestValidTextNProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limit := rapid.IntRange(1, 30).Draw(t, "limit")
		printable := rapid.SampledFrom([]rune("abcXYZ019-_.:/ \u00e9\u4e2d"))
		body := rapid.StringOfN(printable, 1, limit, limit).Draw(t, "body")
		body = strings.TrimSpace(body)
		if body == "" {
			t.Skip()
		}
		if !ValidTextN(body, limit) {
			t.Fatalf("ValidTextN(%q, %d) refuses a printable, trimmed text within the limit", body, limit)
		}
		runes := []rune(body)
		breakers := map[string]string{
			"empty":    "",
			"leading":  " " + body,
			"trailing": body + "\t",
			"long":     body + strings.Repeat("x", limit-utf8.RuneCountInString(body)+1),
			"control":  string(runes[:1]) + "\x01" + string(runes[1:]),
			"del":      string(runes[:1]) + "\x7f" + string(runes[1:]),
			"newline":  body + "\n" + "x",
		}
		for name, s := range breakers {
			if ValidTextN(s, limit) {
				t.Fatalf("ValidTextN accepted the %s variant %q (limit %d)", name, s, limit)
			}
		}
	})
}

// TestUTCProp: UTC keeps the instant, is idempotent and puts every non-zero time in UTC; the zero time stays zero.
func TestUTCProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sec := rapid.Int64Range(-1<<33, 1<<35).Draw(t, "unix")
		zone := time.FixedZone("z", rapid.IntRange(-12*3600, 14*3600).Draw(t, "offset"))
		in := time.Unix(sec, int64(rapid.IntRange(0, 999999999).Draw(t, "nanos"))).In(zone)
		got := UTC(in)
		if !got.Equal(in) || got.Location() != time.UTC || !UTC(got).Equal(got) || UTC(got).Location() != time.UTC {
			t.Fatalf("UTC(%v) = %v", in, got)
		}
		if z := UTC(time.Time{}); !z.IsZero() {
			t.Fatalf("UTC(zero) = %v", z)
		}
	})
}
