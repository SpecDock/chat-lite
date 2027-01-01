package httpapi

import (
	"context"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chatlite/internal/platform/idgen"
)

const (
	sessionGCInterval     = 6 * time.Hour
	sessionGCStartupDelay = time.Minute
)

// StartSessionCleanup 定期清理过期 session 与邮箱验证码，避免只靠访问时惰性删除导致表长期膨胀。
func StartSessionCleanup(ctx context.Context, pool *pgxpool.Pool) {
	if pool == nil {
		return
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(sessionGCStartupDelay):
		}
		for {
			runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			now := idgen.NowISO()
			if _, err := pool.Exec(runCtx, `DELETE FROM sessions WHERE expires_at < $1`, now); err != nil {
				log.Printf("[session-gc] sessions failed: %v", err)
			}
			if _, err := pool.Exec(runCtx, `DELETE FROM email_codes WHERE expires_at < $1`, now); err != nil {
				log.Printf("[session-gc] email_codes failed: %v", err)
			}
			cancel()
			timer := time.NewTimer(sessionGCInterval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}
