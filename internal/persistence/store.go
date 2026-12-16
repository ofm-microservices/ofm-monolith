// Package persistence owns the monolith PostgreSQL access boundary shared by
// HTTP compatibility handlers and inbound Kafka projections.
package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/resilience"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"ofm_backend/internal/observability"
)

type transactionContextKey struct{}

const transactionCarrierKey = "migration.fallback.transaction"

// TransactionState carries the request-scoped SQL transaction used by a
// fallback write. It lets legacy handlers and the recovery boundary share one
// commit without exposing transaction plumbing through every application API.
type TransactionState struct {
	Tx        *sqlx.Tx
	Committed bool
}

// WithTransaction binds an existing transaction to a request context.
func WithTransaction(ctx context.Context, state *TransactionState) context.Context {
	return context.WithValue(ctx, transactionContextKey{}, state)
}

// BindTransactionCarrier stores transaction state on a transport context that
// cannot carry Go context values, such as Fiber's fasthttp request context.
func BindTransactionCarrier(carrier interface{ SetUserValue(any, any) }, state *TransactionState) {
	if carrier != nil {
		carrier.SetUserValue(transactionContextKey{}, state)
		// Fiber/fasthttp may clone routing-local values during RestartRouting;
		// keep a stable string key as a transport-carrier fallback as well.
		carrier.SetUserValue(transactionCarrierKey, state)
	}
}

// TransactionFromContext returns the fallback transaction state, if present.
func TransactionFromContext(ctx context.Context) (*TransactionState, bool) {
	state, ok := ctx.Value(transactionContextKey{}).(*TransactionState)
	if !ok {
		if carrier, carriesValues := ctx.(interface{ UserValue(any) any }); carriesValues {
			state, ok = carrier.UserValue(transactionContextKey{}).(*TransactionState)
			if !ok {
				state, ok = carrier.UserValue(transactionCarrierKey).(*TransactionState)
			}
		}
	}
	return state, ok && state != nil && state.Tx != nil
}

// CommitContext commits the request transaction and records ownership state.
func CommitContext(ctx context.Context, tx *sqlx.Tx) error {
	ctx, span := otel.Tracer("ofm-monolith").Start(ctx, "db.transaction.commit", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", "commit"),
	))
	defer span.End()
	if state, ok := TransactionFromContext(ctx); ok && state.Tx == tx {
		if state.Committed {
			return nil
		}
		if err := tx.Commit(); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "database transaction commit failed")
			return err
		}
		state.Committed = true
		return nil
	}
	err := tx.Commit()
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "database transaction commit failed")
	}
	return err
}

// Store exposes the PostgreSQL operations needed by monolith application
// services and projection adapters without exposing connection setup details.
type Store struct {
	db      *sqlx.DB
	obs     *observability.Runtime
	breaker *resilience.Breaker
}

// NumericIDs returns the shared numeric identity boundary for HTTP services.
func (s *Store) NumericIDs() (*NumericIDResolver, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("numeric ID store is unavailable")
	}
	return NewNumericIDResolver(s.db)
}

// SetObservability attaches tracing and metrics to the PostgreSQL boundary.
func (s *Store) SetObservability(obs *observability.Runtime) {
	if s != nil {
		s.obs = obs
	}
}

// New constructs a PostgreSQL store. A nil database is rejected so wiring
// errors cannot become runtime panics in HTTP or Kafka paths.
func New(db *sqlx.DB) *Store {
	if db == nil {
		return nil
	}
	return &Store{db: db, breaker: resilience.NewBreaker(resilience.BreakerConfigFromEnv())}
}

// ExecContext executes a write statement through the shared store.
func (s *Store) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if state, ok := TransactionFromContext(ctx); ok {
		return state.Tx.ExecContext(ctx, query, args...)
	}
	var result sql.Result
	err := s.breaker.DoClassified(ctx, func(callCtx context.Context) error {
		if s.obs == nil {
			var err error
			result, err = s.db.ExecContext(callCtx, query, args...)
			return err
		}
		spanCtx, _, done := s.obs.DBSpan(callCtx, "exec", "unknown")
		var err error
		result, err = s.db.ExecContext(spanCtx, query, args...)
		done(err)
		return err
	}, resilience.IsTransientDependencyError)
	return result, err
}

// GetContext loads one row into a destination through the shared store.
func (s *Store) GetContext(ctx context.Context, dest any, query string, args ...any) error {
	if state, ok := TransactionFromContext(ctx); ok {
		return state.Tx.GetContext(ctx, dest, query, args...)
	}
	return s.breaker.DoClassified(ctx, func(callCtx context.Context) error {
		if s.obs == nil {
			return s.db.GetContext(callCtx, dest, query, args...)
		}
		spanCtx, _, done := s.obs.DBSpan(callCtx, "get", "unknown")
		err := s.db.GetContext(spanCtx, dest, query, args...)
		done(err)
		return err
	}, resilience.IsTransientDependencyError)
}

// QueryxContext executes a query through the shared store.
func (s *Store) QueryxContext(ctx context.Context, query string, args ...any) (*sqlx.Rows, error) {
	if state, ok := TransactionFromContext(ctx); ok {
		return state.Tx.QueryxContext(ctx, query, args...)
	}
	// QueryxContext returns a live rows iterator. A breaker child context must
	// not be cancelled here because database/sql continues using it while the
	// caller scans and closes the rows. Materialized operations (Get/Select)
	// remain breaker-protected; streaming reads use the request context for the
	// full iterator lifetime.
	return s.db.QueryxContext(ctx, query, args...)
}

// QueryRowxContext returns one row through the shared store.
func (s *Store) QueryRowxContext(ctx context.Context, query string, args ...any) *sqlx.Row {
	if state, ok := TransactionFromContext(ctx); ok {
		return state.Tx.QueryRowxContext(ctx, query, args...)
	}
	return s.db.QueryRowxContext(ctx, query, args...)
}

// QueryRowContext returns one standard database row through the shared store.
func (s *Store) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if state, ok := TransactionFromContext(ctx); ok {
		return state.Tx.QueryRowContext(ctx, query, args...)
	}
	return s.db.QueryRowContext(ctx, query, args...)
}

// SelectContext loads all rows into a destination through the shared store.
func (s *Store) SelectContext(ctx context.Context, dest any, query string, args ...any) error {
	if state, ok := TransactionFromContext(ctx); ok {
		return state.Tx.SelectContext(ctx, dest, query, args...)
	}
	return s.breaker.DoClassified(ctx, func(callCtx context.Context) error {
		if s.obs == nil {
			return s.db.SelectContext(callCtx, dest, query, args...)
		}
		spanCtx, _, done := s.obs.DBSpan(callCtx, "select", "unknown")
		err := s.db.SelectContext(spanCtx, dest, query, args...)
		done(err)
		return err
	}, resilience.IsTransientDependencyError)
}

// BeginTxx starts a transaction for an atomic HTTP or projection operation.
func (s *Store) BeginTxx(ctx context.Context, opts *sql.TxOptions) (*sqlx.Tx, error) {
	if state, ok := TransactionFromContext(ctx); ok {
		return state.Tx, nil
	}
	// A transaction retains the context for its entire lifetime. The breaker
	// call context is intentionally not used here because Breaker.Do cancels
	// its child context when the wrapped operation returns, which would cancel
	// every subsequent statement in an otherwise valid transaction. Individual
	// statements are protected by the store breaker instead.
	return s.db.BeginTxx(ctx, opts)
}

// CommitFallbackTransaction commits a gateway fallback write transaction and
// traces the commit separately from the preceding handler and SQL statements.
func (s *Store) CommitFallbackTransaction(ctx context.Context, tx *sqlx.Tx) error {
	if tx == nil {
		return fmt.Errorf("fallback transaction is nil")
	}
	if s == nil || s.obs == nil {
		return tx.Commit()
	}
	_, _, done := s.obs.DBSpan(ctx, "transaction.commit", "migration_fallback_outbox")
	err := tx.Commit()
	done(err)
	return err
}

// EnsureNumericUserReference materializes the minimal legacy user row needed
// by a numeric foreign key when a fallback command precedes user projection.
// Existing profile data is never overwritten.
func (s *Store) EnsureNumericUserReference(ctx context.Context, userID, email, username, role string) error {
	if s == nil {
		return fmt.Errorf("user reference store is unavailable")
	}
	if strings.TrimSpace(role) == "" {
		role = "user"
	}
	numericID, err := strconv.ParseInt(strings.TrimSpace(userID), 10, 64)
	if err != nil || numericID <= 0 {
		return fmt.Errorf("invalid numeric user ID: %q", userID)
	}
	_, err = s.ExecContext(ctx, `
		INSERT INTO users (user_id, email, username, role, is_active, status)
		VALUES ($1::bigint, COALESCE(NULLIF($2::text, ''), $1::text || '@migration.invalid'), COALESCE(NULLIF($3::text, ''), 'migration-' || $1::text), $4::text, TRUE, 'active')
		ON CONFLICT (user_id) DO NOTHING
	`, numericID, strings.TrimSpace(email), strings.TrimSpace(username), role)
	return err
}

// DB exposes the underlying connection only to legacy adapters that still
// require sqlx-specific APIs during the staged migration.
func (s *Store) DB() *sqlx.DB {
	if s == nil {
		return nil
	}
	return s.db
}
