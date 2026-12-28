-- +goose Up
DELETE FROM referrals WHERE used_at IS NOT NULL OR expires_at <= CAST(strftime('%s', 'now') AS INTEGER);
