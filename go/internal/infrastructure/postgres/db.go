package postgres

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	if databaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	// 低配双机共用一台 PostgreSQL：显式控制连接池上限并保留少量空闲连接，
	// 避免默认按 CPU 数推导出的 4 连接在高并发上传/聊天时排队，也不会占满数据库连接。
	config.MaxConns = 8
	config.MinConns = 1
	config.MaxConnLifetime = 30 * time.Minute
	config.MaxConnIdleTime = 5 * time.Minute
	config.HealthCheckPeriod = time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func ApplySchema(ctx context.Context, pool *pgxpool.Pool, schemaPath string) error {
	if schemaPath == "" {
		schemaPath = filepath.Join("go", "schema.sql")
		if _, err := os.Stat(schemaPath); err != nil {
			schemaPath = "schema.sql"
		}
	}
	body, err := os.ReadFile(schemaPath)
	if err != nil {
		return err
	}
	if _, err = pool.Exec(ctx, string(body)); err != nil {
		return err
	}
	if _, err = pool.Exec(ctx, `ALTER TABLE conversation_context_snapshots ADD COLUMN IF NOT EXISTS source_version INTEGER`); err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `ALTER TABLE attachments ADD COLUMN IF NOT EXISTS pdf_status TEXT`)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `ALTER TABLE attachments ADD COLUMN IF NOT EXISTS pdf_chars INTEGER`)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `ALTER TABLE attachments ADD COLUMN IF NOT EXISTS pdf_inline TEXT`)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `ALTER TABLE studio_images ADD COLUMN IF NOT EXISTS pinned BOOLEAN NOT NULL DEFAULT FALSE`)
	return err
}
