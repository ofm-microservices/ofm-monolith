// Package observability wires the monolith's production logging, tracing and
// metrics without coupling application code to a telemetry backend.
package observability

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	sharedmetrics "github.com/ofm-microservices/ofm-common/pkg/observability/metrics"
	sharedtracing "github.com/ofm-microservices/ofm-common/pkg/observability/tracing"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// Runtime owns process-wide telemetry providers and the structured logger.
type Runtime struct {
	Logger   logging.Logger
	Meter    sharedmetrics.Meter
	Tracer   trace.Tracer
	Provider interface{ Shutdown(context.Context) error }
}

// New initializes the shared OFM logger, Prometheus meter and OTLP tracer.
func New(ctx context.Context) (*Runtime, error) {
	env := envOrDefault("APP_ENV", "local")
	level := envOrDefault("LOG_LEVEL", "info")
	lg, err := logging.New("ofm-monolith", env, level)
	if err != nil {
		return nil, err
	}
	lg = lg.With(logging.String("environment", env))
	meter := sharedmetrics.New("ofm-monolith", env)
	sharedmetrics.SetGlobal(meter)
	tcfg := sharedtracing.DefaultConfig("ofm-monolith", env)
	tcfg.Enabled = envBool("TRACING_ENABLED", true)
	tcfg.Endpoint = envOrDefault("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
	tcfg.Protocol = envOrDefault("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	tcfg.ServiceVersion = envOrDefault("SERVICE_VERSION", "dev")
	if raw := strings.TrimSpace(os.Getenv("TRACING_SAMPLE_RATIO")); raw != "" {
		if value, parseErr := strconv.ParseFloat(raw, 64); parseErr == nil {
			tcfg.SampleRatio = value
		}
	}
	tp, err := sharedtracing.NewTracerProvider(ctx, tcfg)
	if err != nil {
		_ = lg.Sync()
		return nil, err
	}
	sharedtracing.SetGlobal(tp)
	tracer := otel.Tracer("ofm-monolith")
	return &Runtime{Logger: lg, Meter: meter, Tracer: tracer, Provider: tp}, nil
}

// Shutdown flushes telemetry exporters and structured logs.
func (r *Runtime) Shutdown(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if r.Provider != nil {
		_ = r.Provider.Shutdown(ctx)
	}
	return r.Logger.Sync()
}

// HTTPMiddleware creates request spans and emits structured request logs.
func (r *Runtime) HTTPMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		started := time.Now()
		requestID := strings.Clone(strings.TrimSpace(c.Get("X-Request-ID")))
		if requestID == "" {
			requestID = uuid.NewString()
		}
		c.Set("X-Request-ID", requestID)
		parent := otel.GetTextMapPropagator().Extract(c.UserContext(), fiberHeaderCarrier{header: &c.Request().Header})
		method := strings.Clone(c.Method())
		path := strings.Clone(c.Path())
		ctx, span := r.Tracer.Start(parent, method+" "+path, trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(
			attribute.String("http.request_id", requestID), attribute.String("http.method", method),
		))
		c.SetUserContext(ctx)
		err := c.Next()
		status := c.Response().StatusCode()
		route := strings.Clone(c.Route().Path)
		if route == "" {
			route = path
		}
		span.SetName(method + " " + route)
		span.SetAttributes(attribute.String("http.route", route), attribute.Int("http.status_code", status), attribute.Int64("http.duration_ms", time.Since(started).Milliseconds()))
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
		if r.Meter != nil {
			r.Meter.ObserveHTTP(method, route, fmt.Sprintf("%dxx", status/100), time.Since(started), len(c.Body()), len(c.Response().Body()))
		}
		if r.Logger != nil {
			fields := []logging.Field{
				logging.String("request_id", requestID),
				logging.Operation(method + " " + route),
				logging.Int("status", status),
				logging.DurationMS(time.Since(started)),
			}
			fields = append(fields, sharedtracing.Fields(ctx)...)
			r.Logger.Info("http request", fields...)
		}
		return err
	}
}

type fiberHeaderCarrier struct {
	header interface{ Peek(string) []byte }
}

func (c fiberHeaderCarrier) Get(key string) string { return strings.Clone(string(c.header.Peek(key))) }
func (c fiberHeaderCarrier) Set(string, string)    {}
func (c fiberHeaderCarrier) Keys() []string        { return []string{"traceparent", "tracestate", "baggage"} }

// DBSpan instruments one PostgreSQL operation and records its result.
func (r *Runtime) DBSpan(ctx context.Context, operation, table string) (context.Context, trace.Span, func(error)) {
	ctx, span := r.Tracer.Start(ctx, "postgres."+operation, trace.WithAttributes(attribute.String("db.system", "postgresql"), attribute.String("db.operation", operation), attribute.String("db.table", table)))
	started := time.Now()
	return ctx, span, func(err error) {
		status := "ok"
		if err != nil {
			status = "error"
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
		if r.Meter != nil {
			r.Meter.ObserveDB("postgres", operation, table, status, time.Since(started))
		}
	}
}

var _ propagation.TextMapCarrier = fiberHeaderCarrier{}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}
