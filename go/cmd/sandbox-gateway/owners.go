package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	ownershipStartupTimeout = 5 * time.Second
	ownershipOpTimeout      = 2 * time.Second
	selectOwnerSQL          = `SELECT worker_id FROM public.sandbox_ownership WHERE conversation_id = $1`
)

// PostgreSQL is the sole runtime source of ownership for all gateways.
type ownership struct {
	pool *pgxpool.Pool
}

func openOwners(databaseURL string) (*ownership, error) {
	if !strings.HasPrefix(databaseURL, "postgres://") && !strings.HasPrefix(databaseURL, "postgresql://") {
		return nil, errors.New("databaseURL: expected a PostgreSQL URL")
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("databaseURL: invalid PostgreSQL connection configuration")
	}
	cfg.MaxConns, cfg.MinConns, cfg.MinIdleConns = 2, 0, 0
	cfg.ConnConfig.ConnectTimeout = ownershipOpTimeout
	cfg.ConnConfig.RuntimeParams["default_transaction_isolation"] = "read committed"
	cfg.ConnConfig.RuntimeParams["synchronous_commit"] = "on"

	ctx, cancel := context.WithTimeout(context.Background(), ownershipStartupTimeout)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, ownershipError("initialize ownership database pool", err)
	}
	// Exec acquires a connection and verifies read access to the expected table
	// and columns before the gateway starts serving; no data is needed.
	if _, err := pool.Exec(ctx, `SELECT conversation_id, worker_id FROM public.sandbox_ownership LIMIT 0`); err != nil {
		pool.Close()
		return nil, ownershipError("check ownership database table", err)
	}
	return &ownership{pool: pool}, nil
}

func (o *ownership) lookup(ctx context.Context, id string) (workerID string, found bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, ownershipOpTimeout)
	defer cancel()
	err = o.pool.QueryRow(ctx, selectOwnerSQL, id).Scan(&workerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, ownershipError("look up sandbox owner", err)
	}
	return workerID, true, nil
}

func (o *ownership) bind(ctx context.Context, id, candidate string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ownershipOpTimeout)
	defer cancel()
	var winner string
	err := o.pool.QueryRow(ctx, `INSERT INTO public.sandbox_ownership (conversation_id, worker_id)
		VALUES ($1, $2) ON CONFLICT (conversation_id) DO NOTHING RETURNING worker_id`, id, candidate).Scan(&winner)
	if errors.Is(err, pgx.ErrNoRows) {
		// The unique index can detect a committed winner that wasn't visible
		// in the INSERT snapshot. A separate autocommit statement reads it
		// with a fresh snapshot. Ownership rows are never updated or deleted.
		if err := o.pool.QueryRow(ctx, selectOwnerSQL, id).Scan(&winner); err != nil {
			return "", ownershipError("read winning sandbox owner", err)
		}
	} else if err != nil {
		return "", ownershipError("bind sandbox owner", err)
	}
	return winner, nil
}

// Never retain or log the original driver error: it can embed connection
// parameters, server error details, or query data.
func ownershipError(operation string, err error) error {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: %w", operation, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", operation, context.DeadlineExceeded)
	case errors.As(err, &pgErr):
		return fmt.Errorf("%s: PostgreSQL SQLSTATE %s", operation, pgErr.SQLState())
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("%s: no ownership row found", operation)
	default:
		return fmt.Errorf("%s: PostgreSQL operation failed", operation)
	}
}
