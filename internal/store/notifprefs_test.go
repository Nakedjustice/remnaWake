package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestNotificationPrefsDefaultUnmuted(t *testing.T) {
	st := newTrialStore(t)
	ctx := context.Background()

	prefs, err := st.GetNotificationPrefs(ctx, 777)
	if err != nil {
		t.Fatalf("get prefs: %v", err)
	}
	if prefs.ExpiryMuted || prefs.WinbackMuted || prefs.TrafficMuted {
		t.Fatalf("defaults should be unmuted, got %+v", prefs)
	}
	for _, kind := range []string{NotificationExpiry, NotificationWinback, NotificationTraffic} {
		if muted, _ := st.NotificationMuted(ctx, 777, kind); muted {
			t.Fatalf("%s should default to not muted", kind)
		}
	}
}

func TestSetNotificationPrefIndependent(t *testing.T) {
	st := newTrialStore(t)
	ctx := context.Background()

	if err := st.SetNotificationPref(ctx, 777, NotificationExpiry, true); err != nil {
		t.Fatalf("set expiry: %v", err)
	}
	prefs, _ := st.GetNotificationPrefs(ctx, 777)
	if !prefs.ExpiryMuted || prefs.WinbackMuted || prefs.TrafficMuted {
		t.Fatalf("after muting expiry: %+v", prefs)
	}

	// Muting winback must not change expiry or traffic.
	if err := st.SetNotificationPref(ctx, 777, NotificationWinback, true); err != nil {
		t.Fatalf("set winback: %v", err)
	}
	prefs, _ = st.GetNotificationPrefs(ctx, 777)
	if !prefs.ExpiryMuted || !prefs.WinbackMuted || prefs.TrafficMuted {
		t.Fatalf("after muting expiry+winback: %+v", prefs)
	}

	// Muting traffic must not change expiry or winback.
	if err := st.SetNotificationPref(ctx, 777, NotificationTraffic, true); err != nil {
		t.Fatalf("set traffic: %v", err)
	}
	prefs, _ = st.GetNotificationPrefs(ctx, 777)
	if !prefs.ExpiryMuted || !prefs.WinbackMuted || !prefs.TrafficMuted {
		t.Fatalf("after muting all three: %+v", prefs)
	}

	// Unmuting expiry must leave winback and traffic muted.
	if err := st.SetNotificationPref(ctx, 777, NotificationExpiry, false); err != nil {
		t.Fatalf("unset expiry: %v", err)
	}
	prefs, _ = st.GetNotificationPrefs(ctx, 777)
	if prefs.ExpiryMuted || !prefs.WinbackMuted || !prefs.TrafficMuted {
		t.Fatalf("after unmuting expiry: %+v", prefs)
	}
	if muted, _ := st.NotificationMuted(ctx, 777, NotificationWinback); !muted {
		t.Fatal("winback should be muted")
	}
	if muted, _ := st.NotificationMuted(ctx, 777, NotificationTraffic); !muted {
		t.Fatal("traffic should be muted")
	}

	// Unmuting traffic must leave winback muted.
	if err := st.SetNotificationPref(ctx, 777, NotificationTraffic, false); err != nil {
		t.Fatalf("unset traffic: %v", err)
	}
	prefs, _ = st.GetNotificationPrefs(ctx, 777)
	if prefs.ExpiryMuted || !prefs.WinbackMuted || prefs.TrafficMuted {
		t.Fatalf("after unmuting traffic: %+v", prefs)
	}
}

func TestNotificationPrefsLegacyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	if _, err := db.Exec(`
		CREATE TABLE notification_prefs (
			telegram_id   INTEGER PRIMARY KEY,
			expiry_muted  INTEGER NOT NULL DEFAULT 0,
			winback_muted INTEGER NOT NULL DEFAULT 0,
			updated_at    TEXT NOT NULL
		);
		INSERT INTO notification_prefs (telegram_id, expiry_muted, winback_muted, updated_at)
		VALUES (555, 1, 0, '2026-01-01T00:00:00Z');
	`); err != nil {
		_ = db.Close()
		t.Fatalf("seed legacy table: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	st, err := New(path)
	if err != nil {
		t.Fatalf("migrate via store.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	prefs, err := st.GetNotificationPrefs(ctx, 555)
	if err != nil {
		t.Fatalf("get migrated prefs: %v", err)
	}
	if !prefs.ExpiryMuted || prefs.WinbackMuted || prefs.TrafficMuted {
		t.Fatalf("migrated prefs = %+v, want {ExpiryMuted:true WinbackMuted:false TrafficMuted:false}", prefs)
	}

	if err := st.SetNotificationPref(ctx, 555, NotificationTraffic, true); err != nil {
		t.Fatalf("set traffic on migrated row: %v", err)
	}
	prefs, err = st.GetNotificationPrefs(ctx, 555)
	if err != nil {
		t.Fatalf("get updated prefs: %v", err)
	}
	if !prefs.ExpiryMuted || prefs.WinbackMuted || !prefs.TrafficMuted {
		t.Fatalf("updated prefs = %+v, want {ExpiryMuted:true WinbackMuted:false TrafficMuted:true}", prefs)
	}
}

func TestSetNotificationPrefUnknownKind(t *testing.T) {
	st := newTrialStore(t)
	if err := st.SetNotificationPref(context.Background(), 777, "bogus", true); err == nil {
		t.Fatal("expected error for unknown kind")
	}
}
