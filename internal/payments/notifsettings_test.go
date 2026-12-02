package payments

import (
	"context"
	"testing"

	"github.com/Nakedjustice/remnaWake/internal/store"
	tg "github.com/Nakedjustice/remnaWake/internal/telegram"
)

func TestNotifTogglePersistsAndRerenders(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()
	cb := &tg.CallbackQuery{ID: "c", From: tg.User{ID: 777},
		Message: &tg.Message{MessageID: 5, Chat: tg.Chat{ID: 777}}, Data: "notif:expiry"}

	if !svc.HandleCallback(ctx, cb) {
		t.Fatal("notif:expiry should be handled")
	}
	if prefs, _ := st.GetNotificationPrefs(ctx, 777); !prefs.ExpiryMuted {
		t.Fatal("expiry should be muted after the first toggle")
	}
	if len(bot.edits) == 0 {
		t.Fatal("expected the card to be re-rendered in place")
	}
	last := bot.edits[len(bot.edits)-1]
	if last.Keyboard == nil || len(last.Keyboard.InlineKeyboard) != 3 || last.Keyboard.InlineKeyboard[0][0].CallbackData != "notif:expiry" {
		t.Fatalf("unexpected re-rendered keyboard: %+v", last.Keyboard)
	}

	// A second toggle flips it back; winback and traffic remain untouched.
	if !svc.HandleCallback(ctx, cb) {
		t.Fatal("second notif:expiry should be handled")
	}
	prefs, _ := st.GetNotificationPrefs(ctx, 777)
	if prefs.ExpiryMuted {
		t.Fatal("expiry should be unmuted after the second toggle")
	}
	if prefs.WinbackMuted || prefs.TrafficMuted {
		t.Fatalf("winback and traffic should remain unmuted, got %+v", prefs)
	}
}

func TestNotifTrafficToggleAndWebPref(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()
	cb := &tg.CallbackQuery{ID: "c2", From: tg.User{ID: 888},
		Message: &tg.Message{MessageID: 9, Chat: tg.Chat{ID: 888}}, Data: "notif:traffic"}

	if !svc.HandleCallback(ctx, cb) {
		t.Fatal("notif:traffic should be handled")
	}
	prefs, _ := st.GetNotificationPrefs(ctx, 888)
	if !prefs.TrafficMuted || prefs.ExpiryMuted || prefs.WinbackMuted {
		t.Fatalf("after first notif:traffic toggle: %+v", prefs)
	}
	last := bot.edits[len(bot.edits)-1]
	if last.Keyboard == nil || len(last.Keyboard.InlineKeyboard) != 3 || last.Keyboard.InlineKeyboard[2][0].CallbackData != "notif:traffic" {
		t.Fatalf("unexpected re-rendered keyboard for traffic toggle: %+v", last.Keyboard)
	}

	// Second toggle flips traffic back to unmuted.
	if !svc.HandleCallback(ctx, cb) {
		t.Fatal("second notif:traffic should be handled")
	}
	if prefs, _ = st.GetNotificationPrefs(ctx, 888); prefs.TrafficMuted {
		t.Fatal("traffic should be unmuted after the second toggle")
	}

	// Mini App API SetNotificationPref also accepts store.NotificationTraffic.
	if err := svc.SetNotificationPref(ctx, 888, store.NotificationTraffic, true); err != nil {
		t.Fatalf("SetNotificationPref(traffic): %v", err)
	}
	if prefs, _ = st.GetNotificationPrefs(ctx, 888); !prefs.TrafficMuted {
		t.Fatal("traffic should be muted via SetNotificationPref")
	}
}
