package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// NotificationPrefs holds the per-user notification mute flags. All fields
// default to false (notifications enabled) when no row exists.
type NotificationPrefs struct {
	ExpiryMuted  bool
	WinbackMuted bool
	TrafficMuted bool
}

// GetNotificationPrefs returns the per-user mute flags. All flags default to
// false (notifications enabled) when no row exists for telegramID.
func (s *Store) GetNotificationPrefs(ctx context.Context, telegramID int64) (NotificationPrefs, error) {
	var em, wm, tm int
	err := s.db.QueryRowContext(ctx,
		`SELECT expiry_muted, winback_muted, traffic_muted FROM notification_prefs WHERE telegram_id = ?`,
		telegramID).Scan(&em, &wm, &tm)
	if errors.Is(err, sql.ErrNoRows) {
		return NotificationPrefs{}, nil
	}
	if err != nil {
		return NotificationPrefs{}, err
	}
	return NotificationPrefs{
		ExpiryMuted:  em == 1,
		WinbackMuted: wm == 1,
		TrafficMuted: tm == 1,
	}, nil
}

// SetNotificationPref upserts a single mute flag for telegramID, leaving the
// other flags unchanged. kind must be NotificationExpiry, NotificationWinback,
// or NotificationTraffic.
func (s *Store) SetNotificationPref(ctx context.Context, telegramID int64, kind string, muted bool) error {
	var col string
	val := boolToInt(muted)
	// On insert, default the non-target columns to 0; on conflict, update only
	// the target column. col is a fixed string (never user input), safe to inline.
	var em, wm, tm int
	switch kind {
	case NotificationExpiry:
		col = "expiry_muted"
		em = val
	case NotificationWinback:
		col = "winback_muted"
		wm = val
	case NotificationTraffic:
		col = "traffic_muted"
		tm = val
	default:
		return fmt.Errorf("unknown notification kind: %q", kind)
	}
	now := formatTime(time.Now())
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO notification_prefs (telegram_id, expiry_muted, winback_muted, traffic_muted, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(telegram_id) DO UPDATE SET `+col+` = ?, updated_at = ?
	`, telegramID, em, wm, tm, now, val, now)
	return err
}

// NotificationMuted reports whether telegramID has muted notifications of the
// given kind. Unknown kinds are treated as not muted.
func (s *Store) NotificationMuted(ctx context.Context, telegramID int64, kind string) (bool, error) {
	prefs, err := s.GetNotificationPrefs(ctx, telegramID)
	if err != nil {
		return false, err
	}
	switch kind {
	case NotificationExpiry:
		return prefs.ExpiryMuted, nil
	case NotificationWinback:
		return prefs.WinbackMuted, nil
	case NotificationTraffic:
		return prefs.TrafficMuted, nil
	default:
		return false, nil
	}
}
