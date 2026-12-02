package payments

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/store"
)

// The tests in this package address admin operations through the same single
// door the transports use (RunAdminOp), so they verify the guard, the registry
// wiring and the op body in one go — no per-method wrapper tests needed.

// runOp runs an admin op that returns a result DTO and asserts its type.
// When the op errors, the (zero, err) pair is returned without type checks.
func runOp[Out any](t *testing.T, ctx context.Context, svc *Service, actorID int64, name string, in any) (Out, error) {
	t.Helper()
	raw, err := svc.RunAdminOp(ctx, actorID, name, in)
	var out Out
	if err != nil {
		return out, err
	}
	if raw == nil {
		t.Fatalf("admin op %q returned nil result", name)
	}
	typed, ok := raw.(Out)
	if !ok {
		t.Fatalf("admin op %q returned %T, want %T", name, raw, out)
	}
	return typed, nil
}

// runOpErr runs an acknowledge-only admin op and returns its error.
func runOpErr(ctx context.Context, svc *Service, actorID int64, name string, in any) error {
	_, err := svc.RunAdminOp(ctx, actorID, name, in)
	return err
}

// adminTrialIn converts the internal TrialConfig to the registry payload type.
func adminTrialIn(c TrialConfig) *AdminTrialInput {
	return &AdminTrialInput{
		Enabled: c.Enabled, Days: c.Days, TrafficLimitGB: c.TrafficLimitGB,
		HwidDeviceLimit: c.HwidDeviceLimit, SquadUUID: c.SquadUUID,
		RequireApproval: c.RequireApproval,
	}
}

// The door itself: non-admins never reach an op, unknown names are rejected,
// and the guard runs before the registry lookup either way.
func TestRunAdminOpDoor(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	ctx := context.Background()

	if _, err := svc.RunAdminOp(ctx, 9999, "panel.get", nil); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("non-admin: err = %v, want ErrNotAdmin", err)
	}
	if _, err := svc.RunAdminOp(ctx, 9999, "totally.bogus", nil); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("non-admin unknown op: err = %v, want ErrNotAdmin (guard first)", err)
	}
	if _, err := svc.RunAdminOp(ctx, adminTG, "totally.bogus", nil); !errors.Is(err, ErrBadInput) {
		t.Fatalf("admin unknown op: err = %v, want ErrBadInput", err)
	}
}

type blockingUpdater struct {
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (u *blockingUpdater) UpdateUser(_ context.Context, _ int64, _ UserPatch) error {
	u.calls.Add(1)
	u.once.Do(func() { close(u.entered) })
	<-u.release
	return nil
}

func (u *blockingUpdater) ResetUserTraffic(_ context.Context, _ int64) error { return nil }

func TestConfirmPaymentRequestSerializesConcurrentConfirmations(t *testing.T) {
	svc, _, _, st := newTestService(t)
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	bu := &blockingUpdater{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	svc.userUpdater = bu

	reqID, err := st.CreatePaymentRequest(ctx, store.PaymentRequest{
		RemnawaveID: 42, Username: "alice", TelegramID: userTG,
		Months: 1, Price: 100, ExpireAt: now.Add(5 * 24 * time.Hour), Provider: ProviderPlatega,
	})
	if err != nil {
		t.Fatalf("create request: %v", err)
	}

	errs := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		_, _, errs[0] = svc.confirmPaymentRequest(ctx, reqID)
	}()

	<-bu.entered
	go func() {
		defer wg.Done()
		_, _, errs[1] = svc.confirmPaymentRequest(ctx, reqID)
	}()

	// Give the second goroutine a moment to hit confirmPaymentRequest while the first is inside UpdateUser.
	time.Sleep(20 * time.Millisecond)
	close(bu.release)
	wg.Wait()

	if got := bu.calls.Load(); got != 1 {
		t.Fatalf("UpdateUser calls = %d, want 1", got)
	}
	var okCount, resolvedCount int
	for _, e := range errs {
		switch {
		case e == nil:
			okCount++
		case errors.Is(e, ErrRequestResolved):
			resolvedCount++
		default:
			t.Fatalf("unexpected error: %v", e)
		}
	}
	if okCount != 1 || resolvedCount != 1 {
		t.Fatalf("outcomes ok=%d resolved=%d (errs=%v), want 1/1", okCount, resolvedCount, errs)
	}
}

func TestConfirmPaymentRequestRefreshesLiveExpireAt(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	staleExp := now.Add(5 * 24 * time.Hour)
	liveExp := now.Add(25 * 24 * time.Hour)

	for _, tc := range []struct {
		name    string
		liveSub *Subscriber
		wantExp time.Time
	}{
		{
			name:    "uses live panel expiry when newer",
			liveSub: &Subscriber{RemnawaveID: 42, Username: "alice", ExpireAt: liveExp},
			wantExp: liveExp.AddDate(0, 1, 0),
		},
		{
			name:    "falls back to request snapshot when user missing",
			liveSub: nil,
			wantExp: staleExp.AddDate(0, 1, 0),
		},
		{
			name:    "ignores mismatched remnawave id",
			liveSub: &Subscriber{RemnawaveID: 999, Username: "alice", ExpireAt: liveExp},
			wantExp: staleExp.AddDate(0, 1, 0),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, ext, st := newTestService(t)
			ctx := context.Background()
			svc.now = func() time.Time { return now }
			if tc.liveSub != nil {
				svc.finder = &fakeFinder{byName: map[string]*Subscriber{"alice": tc.liveSub}}
			} else {
				svc.finder = &fakeFinder{}
			}
			reqID, err := st.CreatePaymentRequest(ctx, store.PaymentRequest{
				RemnawaveID: 42, Username: "alice", TelegramID: userTG,
				Months: 1, Price: 100, ExpireAt: staleExp, Provider: ProviderP2P,
			})
			if err != nil {
				t.Fatalf("create request: %v", err)
			}
			_, gotExp, err := svc.confirmPaymentRequest(ctx, reqID)
			if err != nil {
				t.Fatalf("confirmPaymentRequest: %v", err)
			}
			if !gotExp.Equal(tc.wantExp) {
				t.Fatalf("got expireAt = %v, want %v", gotExp, tc.wantExp)
			}
			if !ext.expire.Equal(tc.wantExp) {
				t.Fatalf("panel expireAt = %v, want %v", ext.expire, tc.wantExp)
			}
		})
	}
}
