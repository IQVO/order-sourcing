// Package http is the REST inbound adapter (apis/openapi.yaml): list and get
// assignments, the planner's reoptimise action and the sourcing policy. It maps wire shapes to
// use-case calls and typed errors to RFC 9457 problems; it holds no rules.
package http

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/riandyrn/otelchi"
	otelchimetric "github.com/riandyrn/otelchi/metric"

	"github.com/claudioed/order-sourcing/internal/adapters/inbound/requestlog"
	"github.com/claudioed/order-sourcing/internal/application/repository"
	"github.com/claudioed/order-sourcing/internal/application/views"
	"github.com/claudioed/order-sourcing/internal/domain/assignment"
	"github.com/claudioed/order-sourcing/internal/domain/shared"
)

// Lister, Getter and Reoptimiser are the use cases the adapter calls.
type (
	// Lister lists assignments.
	Lister interface {
		ListAssignments(ctx context.Context, f repository.AssignmentFilter) ([]views.Assignment, error)
	}
	// Getter reads one assignment.
	Getter interface {
		GetAssignment(ctx context.Context, id assignment.ID) (views.Assignment, error)
	}
	// Reoptimiser re-runs the search of a queued assignment.
	Reoptimiser interface {
		Execute(ctx context.Context, id assignment.ID, expectedVersion int64) (views.Assignment, error)
	}
)

// Server wires the use cases to HTTP.
type Server struct {
	List        Lister
	Get         Getter
	Reoptimise  Reoptimiser
	PolicyGet   PolicyReader
	PolicyPut   PolicyPublisher
	Readiness   *Readiness
	Idempotency func(http.Handler) http.Handler // nil = no key required (unit tests only)

	// Logger receives the access log (nil = slog.Default()); ServiceName names
	// the server spans and the HTTP metrics (empty = DefaultServiceName).
	Logger      *slog.Logger
	ServiceName string
}

// DefaultServiceName names the server spans and the HTTP metrics when the
// composition root sets no Server.ServiceName.
const DefaultServiceName = "order-sourcing"

// Handler builds the router.
//
// Middleware order is the fleet observability standard: RequestID, then otelchi
// (the server span, named after the chi route pattern, so one span name per
// route and not per assignment id), then the request-duration histogram, then
// RequestLogger (it runs inside the span, so its record carries trace_id and
// span_id), then Recoverer. telemetry.Setup must have run before this call:
// otelchimetric binds the global MeterProvider when it is constructed.
func (s *Server) Handler() http.Handler {
	serviceName := s.ServiceName
	if serviceName == "" {
		serviceName = DefaultServiceName
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	// Probe endpoints (/healthz) fire every few seconds per pod; excluding them
	// from otelchi spans and the otelchimetric RED histogram keeps dashboards and
	// traces free of health-check noise.
	r.Use(otelchi.Middleware(serviceName, otelchi.WithChiRoutes(r),
		otelchi.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/healthz" })))
	requestDuration := otelchimetric.NewServerRequestDuration(otelchimetric.NewBaseConfig(serviceName))
	r.Use(func(next http.Handler) http.Handler {
		instrumented := requestDuration(next)
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/healthz" {
				next.ServeHTTP(w, req)
				return
			}
			instrumented.ServeHTTP(w, req)
		})
	})
	r.Use(requestlog.RequestLogger(s.Logger))
	r.Use(middleware.Recoverer)
	r.Use(rejectNUL)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, statusBody{Status: "ok"}) })
	r.Get("/readyz", s.handleReadyz)
	r.Get("/assignments", s.handleList)
	r.Get("/assignments/{id}", s.handleGet)
	r.Get("/sourcing-policy", s.handleGetPolicy)
	r.Group(func(r chi.Router) {
		if s.Idempotency != nil {
			r.Use(s.Idempotency)
		}
		r.Post("/assignments/{id}/reoptimisations", s.handleReoptimise)
		// Every PUT publishes a NEW version, so a retry must not publish twice: it takes the key too (ADR 0014).
		r.Put("/sourcing-policy", s.handlePutPolicy)
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, r, notFoundResource, "no resource matches the requested path")
	})
	r.MethodNotAllowed(methodNotAllowedFor(r, "the method is not allowed on this path"))
	return r
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	v, err := s.Get.GetAssignment(r.Context(), assignment.ID(chi.URLParam(r, "id")))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toDTO(v))
}

type reoptimiseRequest struct {
	AssignmentVersion int64 `json:"assignmentVersion"`
}

func (s *Server) handleReoptimise(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body reoptimiseRequest
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	if body.AssignmentVersion < 0 {
		writeError(w, r, shared.Invalid("assignmentVersion must be at least 1"))
		return
	}
	v, err := s.Reoptimise.Execute(r.Context(), assignment.ID(id), body.AssignmentVersion)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toDTO(v))
}
