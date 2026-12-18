package reportshttp_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/claudioed/order-sourcing/internal/adapters/inbound/reportshttp"
)

// fzGet serves GET route?rawQuery; the query is set on the parsed URL, so any bytes reach the handler
// (httptest.NewRequest panics on a target with a space).
func fzGet(t *testing.T, rd *fakeReader, route, rawQuery string) (int, string, map[string]any) {
	t.Helper()
	srv := &reportshttp.Server{Reader: rd, Now: func() time.Time { return now }}
	req := httptest.NewRequest(http.MethodGet, route, nil)
	req.URL.RawQuery = rawQuery
	rec := httptest.NewRecorder()
	reportshttp.NewRouter(srv, slog.New(slog.NewTextHandler(io.Discard, nil)), "").ServeHTTP(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET %s?%s: body %q is not JSON: %v", route, rawQuery, rec.Body.String(), err)
	}
	return rec.Code, rec.Header().Get("Content-Type"), body
}

// FuzzReportsQueryString: any query string on any report route is answered with the report (200) or a
// 400 problem naming the bad parameter; never a 5xx while the reader works. An answered range report asked
// the reader for a range of 1..366 whole UTC days.
func FuzzReportsQueryString(f *testing.F) {
	for _, q := range []string{"", "from=2026-11-01&to=2026-11-08", "from=2026-11-08&to=2026-11-01", "from=x", "to=2026-13-40", "bucket=week", "bucket=day",
		"bucket=", "from=2025-01-01", "from=2026-11-01&from=2026-11-02", "%zz", "from=%00", "bucket=MONTH&from=2026-11-01"} {
		f.Add(q)
	}
	routes := []string{"/reports/sourcing-mix", "/reports/order-splits", "/reports/cost-to-serve", "/reports/regional-steering", "/reports/freshness"}
	f.Fuzz(func(t *testing.T, q string) {
		for _, route := range routes {
			fzCheckRoute(t, route, q)
		}
	})
}

func fzCheckRoute(t *testing.T, route, q string) {
	t.Helper()
	rd := &fakeReader{}
	code, ctype, body := fzGet(t, rd, route, q)
	switch code {
	case 200:
		if ctype != "application/json" {
			t.Fatalf("GET %s?%s: content type %q", route, q, ctype)
		}
		days := rd.asked.To.Sub(rd.asked.From).Hours() / 24
		if route != "/reports/freshness" && route != "/reports/regional-steering" && (days < 1 || days > 366 || rd.asked.From.Hour() != 0) {
			t.Fatalf("GET %s?%s asked the reader for %v..%v", route, q, rd.asked.From, rd.asked.To)
		}
	case 400:
		if body["type"] == nil || body["title"] == nil {
			t.Fatalf("GET %s?%s: 400 without a problem body: %v", route, q, body)
		}
	default:
		t.Fatalf("GET %s?%s: status %d body %v", route, q, code, body)
	}
}
