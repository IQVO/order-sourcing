# ADR 0026: Observability standard v2

## Status

Accepted (2026-12-25). Extends [ADR 0008](0008-fleet-observability-standard.md);
replaces its statement that the relay adds no span of its own.

## Context

ADR 0008 gave every binary traces, metrics and trace-correlated logs. Gaps
remained: database queries and publishes were invisible in a trace, MCP tool
calls had no span, `/readyz` probes filled traces and request metrics, a
client-chosen A2A skill id became a span name, and a payload that failed to
decode was quoted in full (the CloudEvents SDK's `DataAs` error embeds it) in
logs, spans and dead-letter headers.

## Decision

1. **HTTP.** One chain, `httpobs.UseObservability`, on every router. `/healthz`
   and `/readyz` get no span, no request metric and no request log.
2. **Postgres.** Every pool has the `otelpgx` tracer (statement text, never
   bound values) and reports pool statistics.
3. **Kafka.** Each published message has a `<topic> publish` producer span: the
   relay parents it to the trace stored in the outbox row, a dead-letter writer
   to the failed consume span. Only the trace-context header values change. The
   consume loop logs failures under the attempt's span.
4. **Agents.** One span per MCP `tools/call` and per A2A skill run. Span names
   come from the fixed tool and skill ids (`unknown` otherwise); the status
   never carries client text.
5. **No payload in errors.** Decode errors name at most the field and expected
   type. This also applies to the `x-dlq-error` header; the dead-letter value
   still holds the original bytes.

This service makes no outbound HTTP calls, so there is no client transport to
instrument. A first one must use `otelhttp.NewTransport` and keep query strings
out of `url.full`.

## Consequences

- A trace now reads request, queries, publish, consume.
- The consumer of an event is a child of the publish span, not of the span that
  wrote the outbox row.
- More spans per request and per relayed message; the sampler is set with
  `OTEL_TRACES_SAMPLER`.
