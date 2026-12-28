package workers

import (
	"context"
	"database/sql"
	"goUp/store"
	"log/slog"
	"time"
)

// StartReferralPurger deletes expired referral links every hour. Those that
// expired while the server was down are deleted by db/startup.
func StartReferralPurger(ctx context.Context, db *sql.DB) {
	startReferralPurger(ctx, db, time.Hour)
}

func startReferralPurger(ctx context.Context, db *sql.DB, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := store.DeleteExpiredReferrals(ctx, db); err != nil {
				slog.Error("Failed to delete expired referrals", "error", err)
			}
		case <-ctx.Done():
			slog.Info("Referral purger received termination signal")
			return
		}
	}
}
