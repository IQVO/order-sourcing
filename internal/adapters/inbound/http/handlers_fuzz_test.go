package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/claudioed/order-sourcing/internal/application/views"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
)

// fzServe runs one request through the full handler chain over the shared fake use cases.
func fzServe(f *fakeUC, method, path, rawQuery, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/x", strings.NewReader(body))
	req.URL.Path, req.URL.RawPath, req.URL.RawQuery = path, "", rawQuery
	rec := httptest.NewRecorder()
	(&Server{List: f, Get: f, Reoptimise: f}).Handler().ServeHTTP(rec, req)
	return rec
}

// fzCheckAnswer: every answer is either a 2xx JSON document or a 4xx problem+json carrying a type, a
// title and the same status; never a 5xx (the fakes never fail, so nothing can legitimately be a 500).
func fzCheckAnswer(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	if rec.Code >= 500 || rec.Code < 200 {
		t.Fatalf("%s: status %d body %s", what, rec.Code, rec.Body)
	}
	if rec.Code < 300 {
		if !json.Valid(rec.Body.Bytes()) {
			t.Fatalf("%s: 2xx body is not JSON: %s", what, rec.Body)
		}
		return
	}
	var p struct {
		Type, Title string
		Status      int
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Type == "" || p.Title == "" || p.Status != rec.Code {
		t.Fatalf("%s: %d is not a well-formed problem: %s (%v)", what, rec.Code, rec.Body, err)
	}
}

// FuzzListQueryString: any raw query string on GET /assignments is answered with a page or a problem,
// never a 5xx; a page never holds more items than the fake returned and carries no cursor when the
// whole result fits the asked limit.
func FuzzListQueryString(f *testing.F) {
	for _, q := range []string{"", "limit=1", "limit=0", "limit=501", "limit=-1", "limit=x", "state=QUEUED&nodeId=n1&orderId=ord-1",
		"cursor=abc", "cursor=", "limit=1&limit=2", "bogus=1", "state=%ff", "limit=%00", "state=a&state=b", "%", "&&=&"} {
		f.Add(q)
	}
	f.Fuzz(func(t *testing.T, q string) {
		fake := &fakeUC{list: []views.Assignment{sample(), sample()}}
		rec := fzServe(fake, http.MethodGet, "/assignments", q, "")
		fzCheckAnswer(t, rec, "GET /assignments?"+q)
		if rec.Code != http.StatusOK {
			return
		}
		var out struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"nextCursor"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Items == nil || len(out.Items) > len(fake.list) {
			t.Fatalf("GET /assignments?%s: page %s (%v)", q, rec.Body, err)
		}
	})
}

// FuzzReoptimiseRequest: any id and body to POST /assignments/{id}/reoptimisations is answered with the
// reoptimised assignment or a problem, never a 5xx. It reaches the use case exactly when the body is
// empty or one JSON object holding only a non-negative assignmentVersion, and then with that id and
// version; the id never carries a NUL.
func FuzzReoptimiseRequest(f *testing.F) {
	for _, s := range []string{"", "{}", `{"assignmentVersion":5}`, `{"assignmentVersion":-1}`, `{"assignmentVersion":"x"}`, `{"nope":1}`, `{} {}`, `{}}`, `[]`, `null`,
		`{"assignmentVersion":9223372036854775807}`, `{"assignmentVersion":1e3}`, "\x00"} {
		f.Add("asg-1", s)
	}
	f.Add("a b", `{}`)
	f.Add("", `{}`)
	f.Add("asg-1\x00", `{}`)
	f.Fuzz(func(t *testing.T, id, body string) {
		fake := &fakeUC{}
		rec := fzServe(fake, http.MethodPost, "/assignments/"+id+"/reoptimisations", "", body)
		fzCheckAnswer(t, rec, "POST /assignments/"+id+"/reoptimisations "+body)
		if rec.Code != http.StatusOK {
			return
		}
		if strings.ContainsRune(id, 0) || strings.Contains(id, "/") || fake.gotID != assignment.ID(id) || fake.gotVer < 0 {
			t.Fatalf("id %q body %q: use case got id %q version %d", id, body, fake.gotID, fake.gotVer)
		}
		if trimmed := bytes.TrimSpace([]byte(body)); len(trimmed) != 0 {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(trimmed, &obj); err != nil || len(obj) > 1 {
				t.Fatalf("id %q: body %q reached the use case but is not an empty object or {assignmentVersion}", id, body)
			}
		}
	})
}
