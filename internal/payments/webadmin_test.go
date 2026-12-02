package payments

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/store"
)

// adminTG is the admin ID configured by newTestService; userTG is a regular user.
const (
	adminTG int64 = 1000
	userTG  int64 = 555
)

func TestWebAdminRejectsNonAdmin(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	calls := map[string]error{}
	_, err := runOp[*WebAdminPanel](t, ctx, svc, userTG, "panel.get", nil)
	calls["AdminPanelData"] = err
	calls["AdminSetTariff"] = runOpErr(ctx, svc, userTG, "tariff.set", &AdminTariffInput{Plan: "", Months: 3, Price: 300})
	calls["AdminDeleteTariff"] = runOpErr(ctx, svc, userTG, "tariff.delete", &AdminTariffDeleteInput{Plan: "", Months: 3})
	calls["AdminSetPlan"] = runOpErr(ctx, svc, userTG, "plan.set", &WebAdminPlan{Code: "x", Name: "X"})
	calls["AdminDeletePlan"] = runOpErr(ctx, svc, userTG, "plan.delete", &AdminPlanDeleteInput{Code: "x"})
	calls["AdminSetRequisites"] = runOpErr(ctx, svc, userTG, "requisites.set", &AdminTextInput{Text: "x"})
	calls["AdminRevokeGiftCode"] = runOpErr(ctx, svc, userTG, "gift.revoke", &AdminIDInput{ID: 1})
	calls["AdminConfirmRequest"] = runOpErr(ctx, svc, userTG, "request.confirm", &AdminIDInput{ID: 1})
	calls["AdminRejectRequest"] = runOpErr(ctx, svc, userTG, "request.reject", &AdminIDInput{ID: 1})
	calls["AdminDeletePaymentRequest"] = runOpErr(ctx, svc, userTG, "request.delete", &AdminIDInput{ID: 1})
	calls["AdminDeleteGiftCode"] = runOpErr(ctx, svc, userTG, "gift.delete", &AdminIDInput{ID: 1})
	calls["AdminDeleteInviteRequest"] = runOpErr(ctx, svc, userTG, "invite.delete", &AdminIDInput{ID: 1})
	calls["AdminConfirmGiftRequest"] = runOpErr(ctx, svc, userTG, "gift_request.confirm", &AdminIDInput{ID: 1})
	calls["AdminRejectGiftRequest"] = runOpErr(ctx, svc, userTG, "gift_request.reject", &AdminIDInput{ID: 1})
	calls["AdminApproveInviteRequest"] = runOpErr(ctx, svc, userTG, "invite_request.approve", &AdminIDInput{ID: 1})
	calls["AdminRejectInviteRequest"] = runOpErr(ctx, svc, userTG, "invite_request.reject", &AdminIDInput{ID: 1})
	calls["AdminSetDefaultTrafficReset"] = runOpErr(ctx, svc, userTG, "traffic_reset.set", &AdminStrategyInput{Strategy: "WEEK"})
	calls["AdminSetBackupSchedule"] = runOpErr(ctx, svc, userTG, "backup.schedule.set", &AdminBackupScheduleInput{Enabled: true, IntervalDays: 7})
	_, err = runOp[[]WebUserRow](t, ctx, svc, userTG, "users.list", nil)
	calls["AdminListUsers"] = err
	_, err = runOp[*WebManagedUser](t, ctx, svc, userTG, "user.find", &AdminFindUserInput{Query: "alice"})
	calls["AdminFindUser"] = err
	calls["AdminUpdateUser"] = runOpErr(ctx, svc, userTG, "user.update", &WebUserUpdate{RemnawaveID: 1})
	for name, err := range calls {
		if !errors.Is(err, ErrNotAdmin) {
			t.Errorf("%s: err = %v, want ErrNotAdmin", name, err)
		}
	}
}

func TestAdminSetDefaultTrafficReset(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	if err := runOpErr(ctx, svc, adminTG, "traffic_reset.set", &AdminStrategyInput{Strategy: "MONTH"}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got := svc.getDefaultTrafficReset(); got != "MONTH" {
		t.Fatalf("strategy = %q, want MONTH", got)
	}
	// It surfaces in the panel payload.
	panel, err := runOp[*WebAdminPanel](t, ctx, svc, adminTG, "panel.get", nil)
	if err != nil {
		t.Fatalf("panel: %v", err)
	}
	if panel.DefaultTrafficResetStrategy != "MONTH" {
		t.Fatalf("panel strategy = %q", panel.DefaultTrafficResetStrategy)
	}
	// Bad enum.
	if err := runOpErr(ctx, svc, adminTG, "traffic_reset.set", &AdminStrategyInput{Strategy: "NOPE"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("bad enum: err = %v, want ErrBadInput", err)
	}
}

func TestAdminListUsers(t *testing.T) {
	finder := &fakeFinder{all: []Subscriber{
		{Username: "alice", Status: "ACTIVE", ExpireAt: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)},
		{Username: "bob", Status: "DISABLED", ExpireAt: time.Date(2026, 8, 15, 0, 0, 0, 0, time.UTC)},
	}}
	svc, _ := newUserCtlService(t, finder, &fakeUpdater{})
	rows, err := runOp[[]WebUserRow](t, context.Background(), svc, adminTG, "users.list", nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].Username != "alice" || rows[0].Status != "ACTIVE" || rows[0].ExpireAt != "01.07.2026" {
		t.Fatalf("row0: %+v", rows[0])
	}
	if rows[1].Username != "bob" || rows[1].ExpireAt != "15.08.2026" {
		t.Fatalf("row1: %+v", rows[1])
	}
}

func TestAdminListUsersByCohort(t *testing.T) {
	now := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	finder := &fakeFinder{all: []Subscriber{
		{Username: "alice", Status: "ACTIVE", ExpireAt: now.Add(30 * 24 * time.Hour), TelegramID: 111},
		{Username: "bob", Status: "ACTIVE", ExpireAt: now.Add(3 * 24 * time.Hour), TelegramID: 222},
		{Username: "carol", Status: "ACTIVE", ExpireAt: now.Add(7 * 24 * time.Hour)},
		{Username: "dave", Status: "EXPIRED", ExpireAt: now.Add(-5 * 24 * time.Hour)},
		{Username: "erin", Status: "ACTIVE", ExpireAt: now.Add(-24 * time.Hour)}, // past expiry => expired
		{Username: "frank", Status: "DISABLED", ExpireAt: now.Add(30 * 24 * time.Hour)},
	}}
	svc, _ := newUserCtlService(t, finder, &fakeUpdater{})
	svc.now = func() time.Time { return now }
	ctx := context.Background()

	names := func(rows []WebUserRow) string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.Username
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		cohort string
		want   string
	}{
		{"", "alice,bob,carol,dave,erin,frank"},
		{"total", "alice,bob,carol,dave,erin,frank"},
		{"active", "alice,bob,carol"},
		{"expiring_soon", "bob,carol"},
		{"expired", "dave,erin"},
		{"linked", "alice,bob"},
	}
	for _, tc := range cases {
		rows, err := runOp[[]WebUserRow](t, ctx, svc, adminTG, "users.list", &AdminCohortInput{Cohort: tc.cohort})
		if err != nil {
			t.Fatalf("cohort %q: %v", tc.cohort, err)
		}
		if got := names(rows); got != tc.want {
			t.Errorf("cohort %q: got [%s], want [%s]", tc.cohort, got, tc.want)
		}
	}

	// Unknown cohort is rejected (before reaching the panel).
	if _, err := runOp[[]WebUserRow](t, ctx, svc, adminTG, "users.list", &AdminCohortInput{Cohort: "bogus"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("bogus cohort: err = %v, want ErrBadInput", err)
	}
	// Non-admin is rejected.
	if _, err := runOp[[]WebUserRow](t, ctx, svc, userTG, "users.list", &AdminCohortInput{Cohort: "active"}); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("non-admin: err = %v, want ErrNotAdmin", err)
	}

	// Each cohort list length must equal its dashboard tile count exactly.
	stats, err := runOp[*WebAdminStats](t, ctx, svc, adminTG, "stats.get", nil)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	tiles := []struct {
		cohort string
		count  int
	}{
		{"total", stats.UsersTotal},
		{"active", stats.UsersActive},
		{"expiring_soon", stats.UsersExpiringSoon},
		{"expired", stats.UsersExpired},
		{"linked", stats.UsersLinked},
	}
	for _, tile := range tiles {
		rows, err := runOp[[]WebUserRow](t, ctx, svc, adminTG, "users.list", &AdminCohortInput{Cohort: tile.cohort})
		if err != nil {
			t.Fatalf("cohort %q: %v", tile.cohort, err)
		}
		if len(rows) != tile.count {
			t.Errorf("cohort %q: list len %d != tile count %d", tile.cohort, len(rows), tile.count)
		}
	}
}

func TestAdminFindAndUpdateUser(t *testing.T) {
	finder := &fakeFinder{byName: map[string]*Subscriber{
		"alice": {
			RemnawaveID:          11,
			Username:             "alice",
			Status:               "ACTIVE",
			ExpireAt:             time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
			TrafficLimitBytes:    2 * bytesPerGB,
			TrafficLimitStrategy: "NO_RESET",
			SquadUUIDs:           []string{"default-squad-uuid"},
			SquadNames:           []string{"Default-Squad"},
		},
	}}
	updater := &fakeUpdater{}
	svc, _ := newUserCtlService(t, finder, updater)
	ctx := context.Background()

	// Find returns the card with squads marked.
	card, err := runOp[*WebManagedUser](t, ctx, svc, adminTG, "user.find", &AdminFindUserInput{Query: "alice"})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if card.RemnawaveID != 11 || card.TrafficLimitGB != 2 || card.ResetStrategy != "NO_RESET" {
		t.Fatalf("card: %+v", card)
	}
	var selected bool
	for _, sq := range card.Squads {
		if sq.UUID == "default-squad-uuid" && sq.Selected {
			selected = true
		}
	}
	if !selected {
		t.Fatalf("squad not marked selected: %+v", card.Squads)
	}

	// Update several fields at once.
	hwid := 4
	var gb int64 = 10
	status := "DISABLED"
	if err := runOpErr(ctx, svc, adminTG, "user.update", &WebUserUpdate{
		RemnawaveID: 11, HwidLimit: &hwid, TrafficGB: &gb, Status: &status,
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(updater.calls) != 1 {
		t.Fatalf("update calls = %d, want 1", len(updater.calls))
	}
	p := updater.calls[0]
	if p.HwidDeviceLimit == nil || *p.HwidDeviceLimit != 4 ||
		p.TrafficLimitBytes == nil || *p.TrafficLimitBytes != 10*bytesPerGB ||
		p.Status == nil || *p.Status != "DISABLED" {
		t.Fatalf("patch: %+v", p)
	}

	// Bad enum strategy → ErrBadInput, no panel call.
	bad := "NOPE"
	if err := runOpErr(ctx, svc, adminTG, "user.update", &WebUserUpdate{RemnawaveID: 11, ResetStrategy: &bad}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("bad strategy: err = %v, want ErrBadInput", err)
	}

	// Expiry delta re-reads the user and floors at now.
	svc.now = func() time.Time { return time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC) }
	days := 5
	if err := runOpErr(ctx, svc, adminTG, "user.update", &WebUserUpdate{RemnawaveID: 11, Username: "alice", ExpireDays: &days}); err != nil {
		t.Fatalf("expiry: %v", err)
	}
	last := updater.calls[len(updater.calls)-1]
	if last.ExpireAt == nil || !last.ExpireAt.Equal(time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("expiry patch = %v", last.ExpireAt)
	}
}

func TestCabinetDataSetsIsAdmin(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	data, err := svc.CabinetData(ctx, adminTG)
	if err != nil || !data.IsAdmin {
		t.Fatalf("admin cabinet: is_admin=%v err=%v", data.IsAdmin, err)
	}
	data, err = svc.CabinetData(ctx, userTG)
	if err != nil || data.IsAdmin {
		t.Fatalf("user cabinet: is_admin=%v err=%v", data.IsAdmin, err)
	}
}

func TestAdminPanelData(t *testing.T) {
	svc, _, _, st := newTestService(t)
	ctx := context.Background()

	if err := runOpErr(ctx, svc, adminTG, "tariff.set", &AdminTariffInput{Plan: "", Months: 3, Price: 450}); err != nil {
		t.Fatalf("set tariff: %v", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "requisites.set", &AdminTextInput{Text: "card 1234"}); err != nil {
		t.Fatalf("set requisites: %v", err)
	}

	giftID, err := st.CreateGiftCode(ctx, store.GiftCode{
		Code: "GIFT1", BuyerTelegramID: userTG, BuyerUsername: "alice", Months: 3, Price: 450,
	})
	if err != nil {
		t.Fatalf("create gift: %v", err)
	}
	if ok, err := st.IssueGiftCode(ctx, giftID, svc.now()); err != nil || !ok {
		t.Fatalf("issue gift: %v %v", ok, err)
	}

	exp := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	reqID, err := st.CreatePaymentRequest(ctx, store.PaymentRequest{
		RemnawaveID: 42, Username: "alice", TelegramID: userTG,
		Months: 3, Price: 450, ExpireAt: exp, Status: "pending",
	})
	if err != nil {
		t.Fatalf("create request: %v", err)
	}

	pendingGiftID, err := st.CreateGiftCode(ctx, store.GiftCode{
		Code: "GIFT2", BuyerTelegramID: userTG, BuyerUsername: "alice", Months: 1, Price: 150,
	})
	if err != nil {
		t.Fatalf("create pending gift: %v", err)
	}

	invID, err := st.CreateInviteRequest(ctx, store.InviteRequest{
		InviterTelegramID: userTG, InviterUsername: "alice", NewUsername: "bob", Months: 1, Price: 150,
	})
	if err != nil {
		t.Fatalf("create invite: %v", err)
	}

	panel, err := runOp[*WebAdminPanel](t, ctx, svc, adminTG, "panel.get", nil)
	if err != nil {
		t.Fatalf("panel: %v", err)
	}
	if len(panel.Tariffs) != 1 || panel.Tariffs[0].Months != 3 || panel.Tariffs[0].Price != 450 {
		t.Fatalf("tariffs: %+v", panel.Tariffs)
	}
	if panel.Requisites != "card 1234" {
		t.Fatalf("requisites: %q", panel.Requisites)
	}
	if len(panel.GiftBuyers) != 1 || panel.GiftBuyers[0].Buyer != "alice" ||
		panel.GiftBuyers[0].BuyerTelegramID != userTG || len(panel.GiftBuyers[0].Used) != 0 ||
		len(panel.GiftBuyers[0].NotUsed) != 1 || panel.GiftBuyers[0].NotUsed[0].ID != giftID ||
		panel.GiftBuyers[0].NotUsed[0].Code != "GIFT1" {
		t.Fatalf("gift buyers: %+v", panel.GiftBuyers)
	}
	if len(panel.Requests) != 1 || panel.Requests[0].ID != reqID || panel.Requests[0].Username != "alice" ||
		panel.Requests[0].Months != 3 || panel.Requests[0].ExpireAt != "01.07.2026" {
		t.Fatalf("requests: %+v", panel.Requests)
	}
	if len(panel.GiftRequests) != 1 || panel.GiftRequests[0].ID != pendingGiftID ||
		panel.GiftRequests[0].Code != "GIFT2" || panel.GiftRequests[0].Buyer != "alice" ||
		panel.GiftRequests[0].Months != 1 || panel.GiftRequests[0].PriceLabel == "" {
		t.Fatalf("gift requests: %+v", panel.GiftRequests)
	}
	if len(panel.InviteRequests) != 1 || panel.InviteRequests[0].ID != invID ||
		panel.InviteRequests[0].Inviter != "alice" || panel.InviteRequests[0].NewUsername != "bob" ||
		panel.InviteRequests[0].Months != 1 || panel.InviteRequests[0].PriceLabel == "" {
		t.Fatalf("invite requests: %+v", panel.InviteRequests)
	}
}

func TestAdminConfirmGiftRequest(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()

	giftID, _ := st.CreateGiftCode(ctx, store.GiftCode{
		Code: "GIFT1", BuyerTelegramID: userTG, BuyerUsername: "alice", Months: 3, Price: 450,
	})

	if err := runOpErr(ctx, svc, adminTG, "gift_request.confirm", &AdminIDInput{ID: giftID}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	g, _ := st.GetGiftCode(ctx, giftID)
	if g.Status != "issued" {
		t.Fatalf("status: %s", g.Status)
	}
	// Buyer gets the redemption code in chat.
	var notified bool
	for _, m := range bot.sent {
		if m.ChatID == userTG && strings.Contains(m.Text, "GIFT1") {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("buyer not notified: %+v", bot.sent)
	}
	if err := runOpErr(ctx, svc, adminTG, "gift_request.confirm", &AdminIDInput{ID: giftID}); !errors.Is(err, ErrRequestResolved) {
		t.Fatalf("second confirm: err = %v, want ErrRequestResolved", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "gift_request.confirm", &AdminIDInput{ID: 9999}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("missing: err = %v, want ErrRequestNotFound", err)
	}
}

func TestAdminRejectGiftRequest(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()

	giftID, _ := st.CreateGiftCode(ctx, store.GiftCode{
		Code: "GIFT1", BuyerTelegramID: userTG, BuyerUsername: "alice", Months: 3, Price: 450,
	})

	if err := runOpErr(ctx, svc, adminTG, "gift_request.reject", &AdminIDInput{ID: giftID}); err != nil {
		t.Fatalf("reject: %v", err)
	}
	g, _ := st.GetGiftCode(ctx, giftID)
	if g.Status != "rejected" {
		t.Fatalf("status: %s", g.Status)
	}
	var notified bool
	for _, m := range bot.sent {
		if m.ChatID == userTG && strings.Contains(m.Text, "отклонена") {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("buyer not notified: %+v", bot.sent)
	}
	if err := runOpErr(ctx, svc, adminTG, "gift_request.confirm", &AdminIDInput{ID: giftID}); !errors.Is(err, ErrRequestResolved) {
		t.Fatalf("confirm after reject: err = %v, want ErrRequestResolved", err)
	}
}

func TestAdminApproveInviteRequest(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()

	invID, _ := st.CreateInviteRequest(ctx, store.InviteRequest{
		InviterTelegramID: userTG, InviterUsername: "alice", NewUsername: "bob", Months: 1, Price: 150,
	})

	if err := runOpErr(ctx, svc, adminTG, "invite_request.approve", &AdminIDInput{ID: invID}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	req, _ := st.GetInviteRequest(ctx, invID)
	if req.Status != "approved" {
		t.Fatalf("status: %s", req.Status)
	}
	var notified bool
	for _, m := range bot.sent {
		if m.ChatID == userTG && strings.Contains(m.Text, "bob") && strings.Contains(m.Text, "одобрена") {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("inviter not notified: %+v", bot.sent)
	}
	if err := runOpErr(ctx, svc, adminTG, "invite_request.approve", &AdminIDInput{ID: invID}); !errors.Is(err, ErrRequestResolved) {
		t.Fatalf("second approve: err = %v, want ErrRequestResolved", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "invite_request.approve", &AdminIDInput{ID: 9999}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("missing: err = %v, want ErrRequestNotFound", err)
	}
}

func TestAdminRejectInviteRequest(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()

	invID, _ := st.CreateInviteRequest(ctx, store.InviteRequest{
		InviterTelegramID: userTG, InviterUsername: "alice", NewUsername: "bob", Months: 1, Price: 150,
	})

	if err := runOpErr(ctx, svc, adminTG, "invite_request.reject", &AdminIDInput{ID: invID}); err != nil {
		t.Fatalf("reject: %v", err)
	}
	req, _ := st.GetInviteRequest(ctx, invID)
	if req.Status != "rejected" {
		t.Fatalf("status: %s", req.Status)
	}
	var notified bool
	for _, m := range bot.sent {
		if m.ChatID == userTG && strings.Contains(m.Text, "отклонена") {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("inviter not notified: %+v", bot.sent)
	}
	if err := runOpErr(ctx, svc, adminTG, "invite_request.approve", &AdminIDInput{ID: invID}); !errors.Is(err, ErrRequestResolved) {
		t.Fatalf("approve after reject: err = %v, want ErrRequestResolved", err)
	}
}

func TestAdminSetTariffValidatesInput(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()
	for _, tc := range [][2]int{{0, 100}, {-1, 100}, {3, 0}, {3, -5}} {
		if err := runOpErr(ctx, svc, adminTG, "tariff.set", &AdminTariffInput{Plan: "", Months: tc[0], Price: tc[1]}); !errors.Is(err, ErrBadInput) {
			t.Errorf("months=%d price=%d: err = %v, want ErrBadInput", tc[0], tc[1], err)
		}
	}
}

func TestAdminDeleteTariff(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	if err := runOpErr(ctx, svc, adminTG, "tariff.set", &AdminTariffInput{Plan: "", Months: 3, Price: 450}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "tariff.delete", &AdminTariffDeleteInput{Plan: "", Months: 3}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "tariff.delete", &AdminTariffDeleteInput{Plan: "", Months: 3}); !errors.Is(err, ErrTariffUnknown) {
		t.Fatalf("delete missing: err = %v, want ErrTariffUnknown", err)
	}
}

func TestAdminSetRequisitesUpdatesStoreAndMemory(t *testing.T) {
	svc, _, _, st := newTestService(t)
	ctx := context.Background()

	if err := runOpErr(ctx, svc, adminTG, "requisites.set", &AdminTextInput{Text: "  card 9999  "}); err != nil {
		t.Fatalf("set: %v", err)
	}
	svc.mu.Lock()
	mem := svc.requisites
	svc.mu.Unlock()
	if mem != "card 9999" {
		t.Fatalf("memory: %q", mem)
	}
	value, found, err := st.GetSetting(ctx, requisitesKey)
	if err != nil || !found || value != "card 9999" {
		t.Fatalf("persisted: %q found=%v err=%v", value, found, err)
	}
	if err := runOpErr(ctx, svc, adminTG, "requisites.set", &AdminTextInput{Text: "   "}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("blank: err = %v, want ErrBadInput", err)
	}
}

func TestAdminRevokeGiftCode(t *testing.T) {
	svc, bot, _, st := newTestService(t)
	ctx := context.Background()

	giftID, _ := st.CreateGiftCode(ctx, store.GiftCode{
		Code: "GIFT1", BuyerTelegramID: userTG, BuyerUsername: "alice", Months: 3, Price: 450,
	})
	if ok, err := st.IssueGiftCode(ctx, giftID, svc.now()); err != nil || !ok {
		t.Fatalf("issue: %v %v", ok, err)
	}

	if err := runOpErr(ctx, svc, adminTG, "gift.revoke", &AdminIDInput{ID: giftID}); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	g, _ := st.GetGiftCode(ctx, giftID)
	if g.Status != "revoked" {
		t.Fatalf("status: %s", g.Status)
	}
	// Buyer is notified in chat.
	var notified bool
	for _, m := range bot.sent {
		if m.ChatID == userTG && strings.Contains(m.Text, "GIFT1") {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("buyer not notified: %+v", bot.sent)
	}
	// Second revoke fails: already resolved.
	if err := runOpErr(ctx, svc, adminTG, "gift.revoke", &AdminIDInput{ID: giftID}); !errors.Is(err, ErrRequestResolved) {
		t.Fatalf("second revoke: err = %v, want ErrRequestResolved", err)
	}
}

func TestAdminConfirmRequest(t *testing.T) {
	svc, bot, ext, st := newTestService(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	exp := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	reqID, _ := st.CreatePaymentRequest(ctx, store.PaymentRequest{
		RemnawaveID: 42, Username: "alice", TelegramID: userTG,
		Months: 3, Price: 450, ExpireAt: exp, Status: "pending",
	})

	if err := runOpErr(ctx, svc, adminTG, "request.confirm", &AdminIDInput{ID: reqID}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if ext.calls != 1 || ext.userID != 42 || !ext.expire.Equal(exp.AddDate(0, 3, 0)) {
		t.Fatalf("extend: calls=%d user_id=%d expire=%v", ext.calls, ext.userID, ext.expire)
	}
	req, _ := st.GetPaymentRequest(ctx, reqID)
	if req.Status != "confirmed" {
		t.Fatalf("status: %s", req.Status)
	}
	// The paying user gets a chat notification (the bot confirm path does too).
	var notified bool
	for _, m := range bot.sent {
		if m.ChatID == userTG && strings.Contains(m.Text, "продлена") {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("user not notified: %+v", bot.sent)
	}
	// Second confirm: already resolved.
	if err := runOpErr(ctx, svc, adminTG, "request.confirm", &AdminIDInput{ID: reqID}); !errors.Is(err, ErrRequestResolved) {
		t.Fatalf("second confirm: err = %v, want ErrRequestResolved", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "request.confirm", &AdminIDInput{ID: 9999}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("missing: err = %v, want ErrRequestNotFound", err)
	}
}

func TestAdminRejectRequest(t *testing.T) {
	svc, bot, ext, st := newTestService(t)
	ctx := context.Background()

	exp := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	reqID, _ := st.CreatePaymentRequest(ctx, store.PaymentRequest{
		RemnawaveID: 42, Username: "alice", TelegramID: userTG,
		Months: 3, Price: 450, ExpireAt: exp, Status: "pending",
	})

	if err := runOpErr(ctx, svc, adminTG, "request.reject", &AdminIDInput{ID: reqID}); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if ext.calls != 0 {
		t.Fatalf("reject must not extend: calls=%d", ext.calls)
	}
	req, _ := st.GetPaymentRequest(ctx, reqID)
	if req.Status != "rejected" {
		t.Fatalf("status: %s", req.Status)
	}
	var notified bool
	for _, m := range bot.sent {
		if m.ChatID == userTG && strings.Contains(m.Text, "отклонена") {
			notified = true
		}
	}
	if !notified {
		t.Fatalf("user not notified: %+v", bot.sent)
	}
	// Rejected request cannot be confirmed afterwards.
	if err := runOpErr(ctx, svc, adminTG, "request.confirm", &AdminIDInput{ID: reqID}); !errors.Is(err, ErrRequestResolved) {
		t.Fatalf("confirm after reject: err = %v, want ErrRequestResolved", err)
	}
}

func TestAdminDeletePaymentRequest(t *testing.T) {
	svc, _, _, st := newTestService(t)
	ctx := context.Background()

	exp := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	confirmedAt := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	reqID, _ := st.CreatePaymentRequest(ctx, store.PaymentRequest{
		RemnawaveID: 42, Username: "alice", TelegramID: userTG,
		Months: 3, Price: 450, ExpireAt: exp, Status: "pending",
	})
	// A confirmed record skews revenue stats, so deletion must work on it.
	if _, err := st.ConfirmPaymentRequest(ctx, reqID, confirmedAt); err != nil {
		t.Fatalf("confirm: %v", err)
	}

	if err := runOpErr(ctx, svc, adminTG, "request.delete", &AdminIDInput{ID: reqID}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got, _ := st.GetPaymentRequest(ctx, reqID); got != nil {
		t.Fatalf("record still present: %+v", got)
	}
	// Deleting again (or a never-existing id) reports not found.
	if err := runOpErr(ctx, svc, adminTG, "request.delete", &AdminIDInput{ID: reqID}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("second delete: err = %v, want ErrRequestNotFound", err)
	}
}

func TestAdminDeleteGiftCode(t *testing.T) {
	svc, _, _, st := newTestService(t)
	ctx := context.Background()

	giftID, err := st.CreateGiftCode(ctx, store.GiftCode{Code: "GIFT-DEL", BuyerTelegramID: userTG, Months: 1, Price: 100})
	if err != nil {
		t.Fatalf("create gift: %v", err)
	}
	// Even an issued (still-active) code is deletable from history.
	if _, err := st.IssueGiftCode(ctx, giftID, time.Now()); err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "gift.delete", &AdminIDInput{ID: giftID}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got, _ := st.GetGiftCode(ctx, giftID); got != nil {
		t.Fatalf("gift still present: %+v", got)
	}
	if err := runOpErr(ctx, svc, adminTG, "gift.delete", &AdminIDInput{ID: giftID}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("second delete: err = %v, want ErrRequestNotFound", err)
	}
}

func TestAdminDeleteInviteRequest(t *testing.T) {
	svc, _, _, st := newTestService(t)
	ctx := context.Background()

	reqID, err := st.CreateInviteRequest(ctx, store.InviteRequest{
		InviterTelegramID: userTG, InviterUsername: "inviter", NewUsername: "newbie",
		Months: 1, Price: 50, Status: "pending",
	})
	if err != nil {
		t.Fatalf("create invite: %v", err)
	}
	if _, err := st.ResolveInviteRequest(ctx, reqID, "approved", time.Now()); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if err := runOpErr(ctx, svc, adminTG, "invite.delete", &AdminIDInput{ID: reqID}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got, _ := st.GetInviteRequest(ctx, reqID); got != nil {
		t.Fatalf("invite still present: %+v", got)
	}
	if err := runOpErr(ctx, svc, adminTG, "invite.delete", &AdminIDInput{ID: reqID}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("second delete: err = %v, want ErrRequestNotFound", err)
	}
}

func TestAdminRecordManualPayment(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	curExp := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	finder := &fakeFinder{byName: map[string]*Subscriber{
		"nobot": {
			RemnawaveID: 55,
			Username:    "nobot",
			TelegramID:  0, // no bot access
			Status:      "ACTIVE",
			ExpireAt:    curExp,
		},
	}}
	updater := &fakeUpdater{}
	svc, _ := newUserCtlService(t, finder, updater)
	svc.now = func() time.Time { return now }
	ctx := context.Background()

	// Non-admin is rejected.
	if _, err := runOp[*WebManualPaymentResult](t, ctx, svc, userTG, "payment.manual", &AdminManualPaymentInput{
		Username: "nobot", Months: 1, Price: 300, ExtendSubscription: true,
	}); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("non-admin: err = %v, want ErrNotAdmin", err)
	}

	// Recording with ExtendSubscription=true updates panel expiry and logs confirmed manual payment.
	res, err := runOp[*WebManualPaymentResult](t, ctx, svc, adminTG, "payment.manual", &AdminManualPaymentInput{
		Username:           "nobot",
		Months:             2,
		Price:              550,
		ExtendSubscription: true,
	})
	if err != nil {
		t.Fatalf("record extended: %v", err)
	}
	if res.ID == 0 || !res.Extended || res.NewExpireAt != "01.09.2026" {
		t.Fatalf("result = %+v, want extended until 01.09.2026", res)
	}
	if len(updater.calls) != 1 || updater.calls[0].ExpireAt == nil || !updater.calls[0].ExpireAt.Equal(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("panel updates = %+v", updater.calls)
	}

	// Recording with ExtendSubscription=false and backdated date logs to stats only without touching panel.
	res2, err := runOp[*WebManualPaymentResult](t, ctx, svc, adminTG, "payment.manual", &AdminManualPaymentInput{
		Username:           "nobot",
		Months:             1,
		Price:              300,
		ExtendSubscription: false,
		PaidAt:             "2026-06-12",
	})
	if err != nil {
		t.Fatalf("record stats-only: %v", err)
	}
	if res2.ID == 0 || res2.Extended || res2.NewExpireAt != "" {
		t.Fatalf("stats-only result = %+v", res2)
	}
	if len(updater.calls) != 1 {
		t.Fatalf("panel should not be called for stats-only payment, got %d calls", len(updater.calls))
	}

	// Both payments appear in /stats, filtered payment report, and operator analytics.
	stats, err := runOp[*WebAdminStats](t, ctx, svc, adminTG, "stats.get", nil)
	if err != nil || stats.PaymentsConfirmed30d != 2 || stats.Revenue != 850 || stats.TotalRevenue != 850 {
		t.Fatalf("stats = %+v err=%v", stats, err)
	}
	report, err := runOp[*WebPaymentReport](t, ctx, svc, adminTG, "payments.report", &WebPaymentFilter{
		Days: 30, Status: "confirmed", Provider: ProviderManual, Kind: "payment", Page: 1,
	})
	if err != nil || report.Total != 2 || report.Analytics.Revenue != 850 {
		t.Fatalf("report = %+v err=%v", report, err)
	}

	// Input validation.
	for name, in := range map[string]AdminManualPaymentInput{
		"empty user":  {Username: "", Months: 1, Price: 100},
		"zero months": {Username: "nobot", Months: 0, Price: 100},
		"huge months": {Username: "nobot", Months: 61, Price: 100},
		"zero price":  {Username: "nobot", Months: 1, Price: 0},
		"bad date":    {Username: "nobot", Months: 1, Price: 100, PaidAt: "not-a-date"},
		"future date": {Username: "nobot", Months: 1, Price: 100, PaidAt: "2026-06-25"},
	} {
		inCopy := in
		if err := runOpErr(ctx, svc, adminTG, "payment.manual", &inCopy); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: err = %v, want ErrBadInput", name, err)
		}
	}
	if err := runOpErr(ctx, svc, adminTG, "payment.manual", &AdminManualPaymentInput{
		Username: "ghost", Months: 1, Price: 100,
	}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("unknown user: err = %v, want ErrRequestNotFound", err)
	}
}

func TestAdminExpiryDaysValidationPersistenceAndPanel(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	svc.InitExpiryDays([]int{14, 7, 1})
	panel, err := runOp[*WebAdminPanel](t, ctx, svc, adminTG, "panel.get", nil)
	if err != nil {
		t.Fatalf("panel.get: %v", err)
	}
	if len(panel.ExpiryDays) != 3 || panel.ExpiryDays[0] != 14 || panel.ExpiryDays[1] != 7 || panel.ExpiryDays[2] != 1 {
		t.Fatalf("initial panel.ExpiryDays = %v", panel.ExpiryDays)
	}

	// Admin updates days out of order and with a duplicate; server deduplicates and sorts descending.
	if err := runOpErr(ctx, svc, adminTG, "expiry_days.set", &AdminExpiryDaysInput{Days: []int{2, 10, 2, 5}}); err != nil {
		t.Fatalf("expiry_days.set: %v", err)
	}
	got := svc.ExpiryDays()
	if len(got) != 3 || got[0] != 10 || got[1] != 5 || got[2] != 2 {
		t.Fatalf("after set ExpiryDays = %v, want [10 5 2]", got)
	}

	// Persisted admin override beats env default on restart.
	svc.InitExpiryDays([]int{7, 3, 1})
	gotAfterInit := svc.ExpiryDays()
	if len(gotAfterInit) != 3 || gotAfterInit[0] != 10 || gotAfterInit[1] != 5 || gotAfterInit[2] != 2 {
		t.Fatalf("persisted ExpiryDays overwritten by default: %v", gotAfterInit)
	}

	// Invalid inputs rejected.
	for _, bad := range [][]int{{}, {0, 3}, {400}, {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}} {
		if err := runOpErr(ctx, svc, adminTG, "expiry_days.set", &AdminExpiryDaysInput{Days: bad}); !errors.Is(err, ErrBadInput) {
			t.Errorf("bad days %v: err=%v, want ErrBadInput", bad, err)
		}
	}
}
