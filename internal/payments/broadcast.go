package payments

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/i18n"
)

// broadcastSendDelay paces broadcast sends to stay under Telegram's ~30
// messages-per-second bot limit.
const broadcastSendDelay = 50 * time.Millisecond

const (
	BroadcastSegmentAll      = "all"
	BroadcastSegmentActive   = "active"
	BroadcastSegmentExpiring = "expiring"
	BroadcastSegmentExpired  = "expired"
)

// ErrBroadcastInProgress reports that a broadcast is already running. Both
// transports return immediately now, so a second tap is one click away — and it
// would deliver the message to every user twice.
var ErrBroadcastInProgress = errors.New("broadcast already in progress")

// WebBroadcastCounts holds deduplicated recipient counts per audience segment.
type WebBroadcastCounts struct {
	All      int `json:"all"`
	Active   int `json:"active"`
	Expiring int `json:"expiring"`
	Expired  int `json:"expired"`
}

// WebBroadcastStatus describes an ongoing (or idle) broadcast and live audience
// sizes for each segment.
type WebBroadcastStatus struct {
	Running bool               `json:"running"`
	Segment string             `json:"segment,omitempty"`
	Sent    int                `json:"sent"`
	Failed  int                `json:"failed"`
	Total   int                `json:"total"`
	Counts  WebBroadcastCounts `json:"counts"`
}

func normalizeBroadcastSegment(seg string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(seg)) {
	case "", BroadcastSegmentAll:
		return BroadcastSegmentAll, true
	case BroadcastSegmentActive:
		return BroadcastSegmentActive, true
	case BroadcastSegmentExpiring:
		return BroadcastSegmentExpiring, true
	case BroadcastSegmentExpired:
		return BroadcastSegmentExpired, true
	default:
		return "", false
	}
}

func broadcastSegmentLabel(seg string) string {
	switch seg {
	case BroadcastSegmentActive:
		return i18n.T("Активные")
	case BroadcastSegmentExpiring:
		return i18n.T("Истекают ≤ 7 дн.")
	case BroadcastSegmentExpired:
		return i18n.T("Истёкшие")
	default:
		return i18n.T("Все")
	}
}

type tgBroadcastFlags struct {
	active   bool
	expiring bool
	expired  bool
}

func summarizeBroadcastAudience(subs []Subscriber, now time.Time) ([]int64, map[int64]tgBroadcastFlags) {
	order := make([]int64, 0, len(subs))
	flags := make(map[int64]tgBroadcastFlags, len(subs))
	for i := range subs {
		id := subs[i].TelegramID
		if id == 0 {
			continue
		}
		f, seen := flags[id]
		if !seen {
			order = append(order, id)
		}
		c := classifyUser(&subs[i], now)
		if c.active {
			f.active = true
		}
		if c.expiringSoon {
			f.expiring = true
		}
		if c.expired {
			f.expired = true
		}
		flags[id] = f
	}
	return order, flags
}

func broadcastMatchesSegment(f tgBroadcastFlags, segment string) bool {
	switch segment {
	case BroadcastSegmentActive:
		return f.active
	case BroadcastSegmentExpiring:
		return f.expiring
	case BroadcastSegmentExpired:
		return f.expired && !f.active
	default:
		return true
	}
}

func selectBroadcastRecipients(subs []Subscriber, segment string, now time.Time) []int64 {
	order, flags := summarizeBroadcastAudience(subs, now)
	out := make([]int64, 0, len(order))
	for _, id := range order {
		if broadcastMatchesSegment(flags[id], segment) {
			out = append(out, id)
		}
	}
	return out
}

func broadcastAudienceCounts(subs []Subscriber, now time.Time) WebBroadcastCounts {
	order, flags := summarizeBroadcastAudience(subs, now)
	var counts WebBroadcastCounts
	for _, id := range order {
		f := flags[id]
		counts.All++
		if f.active {
			counts.Active++
		}
		if f.expiring {
			counts.Expiring++
		}
		if f.expired && !f.active {
			counts.Expired++
		}
	}
	return counts
}

// startBroadcast runs a broadcast detached from its caller and hands the result
// to report. Shared by the bot callback and the mini app admin API: at ~20
// messages a second a real panel takes minutes, which neither the sequential
// update loop nor an HTTP request can be held open for.
//
// The run context is detached from the caller's: an HTTP request context is
// cancelled the moment its response is written, which would kill the send loop
// on its first message.
func (s *Service) startBroadcast(ctx context.Context, segment, text string, report func(ctx context.Context, sent, failed int, stopped bool, err error)) error {
	seg, ok := normalizeBroadcastSegment(segment)
	if !ok {
		return ErrBadInput
	}

	bgCtx := s.backgroundContext()

	s.mu.Lock()
	if s.broadcasting {
		s.mu.Unlock()
		return ErrBroadcastInProgress
	}
	runCtx, cancel := context.WithCancel(bgCtx)
	s.broadcasting = true
	s.broadcastCancel = cancel
	s.broadcastSegment = seg
	s.broadcastSent = 0
	s.broadcastFailed = 0
	s.broadcastTotal = 0
	s.broadcastStopped = false
	s.mu.Unlock()

	s.background.Add(1)
	go func() {
		defer s.background.Done()
		defer cancel()

		sent, failed, stopped, err := s.broadcastMessageSegment(runCtx, seg, text)

		s.mu.Lock()
		if !stopped && s.broadcastStopped {
			stopped = true
		}
		s.broadcasting = false
		s.broadcastCancel = nil
		s.broadcastStopped = false
		s.mu.Unlock()

		reportCtx := runCtx
		if reportCtx.Err() != nil {
			reportCtx = context.WithoutCancel(ctx)
		}
		report(reportCtx, sent, failed, stopped, err)
	}()
	return nil
}

func (s *Service) cancelBroadcast() bool {
	s.mu.Lock()
	if !s.broadcasting || s.broadcastCancel == nil {
		s.mu.Unlock()
		return false
	}
	s.broadcastStopped = true
	cancel := s.broadcastCancel
	s.mu.Unlock()
	cancel()
	return true
}

func (s *Service) broadcastSnapshot() WebBroadcastStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return WebBroadcastStatus{
		Running: s.broadcasting,
		Segment: s.broadcastSegment,
		Sent:    s.broadcastSent,
		Failed:  s.broadcastFailed,
		Total:   s.broadcastTotal,
	}
}

func (s *Service) adminBroadcastStatus(ctx context.Context) (*WebBroadcastStatus, error) {
	status := s.broadcastSnapshot()
	if s.finder != nil {
		subs, err := s.finder.ListAll(ctx)
		if err != nil {
			if !status.Running {
				return nil, fmt.Errorf("%w: list users: %v", ErrPanelUnavailable, err)
			}
		} else {
			status.Counts = broadcastAudienceCounts(subs, s.now())
		}
	}
	return &status, nil
}

func (s *Service) adminBroadcastCancel() (*WebBroadcastStatus, error) {
	_ = s.cancelBroadcast()
	status := s.broadcastSnapshot()
	return &status, nil
}

func (s *Service) broadcastMessage(ctx context.Context, text string) (sent, failed int, err error) {
	sent, failed, _, err = s.broadcastMessageSegment(ctx, BroadcastSegmentAll, text)
	return sent, failed, err
}

// broadcastMessageSegment sends text to panel users in the chosen segment with
// a linked Telegram ID, deduplicated by chat ID (several panel profiles may
// share one Telegram account). Send failures are logged and counted but do not
// stop the loop; err is non-nil only when the user list itself cannot be
// fetched.
func (s *Service) broadcastMessageSegment(ctx context.Context, segment, text string) (sent, failed int, stopped bool, err error) {
	seg, ok := normalizeBroadcastSegment(segment)
	if !ok {
		return 0, 0, false, ErrBadInput
	}
	subs, err := s.finder.ListAll(ctx)
	if err != nil {
		return 0, 0, false, err
	}
	chatIDs := selectBroadcastRecipients(subs, seg, s.now())

	s.mu.Lock()
	s.broadcastTotal = len(chatIDs)
	s.mu.Unlock()

	for i, chatID := range chatIDs {
		if ctx.Err() != nil {
			s.logger.Info("broadcast interrupted by context cancellation", "segment", seg, "sent", sent, "failed", failed)
			return sent, failed, true, nil
		}
		if s.dryRun {
			s.logger.Info("dry-run: would broadcast", "segment", seg, "telegram_id", chatID)
			sent++
			s.mu.Lock()
			s.broadcastSent = sent
			s.mu.Unlock()
			continue
		}
		if i > 0 {
			t := time.NewTimer(broadcastSendDelay)
			select {
			case <-ctx.Done():
				t.Stop()
				s.logger.Info("broadcast interrupted by context cancellation", "segment", seg, "sent", sent, "failed", failed)
				return sent, failed, true, nil
			case <-t.C:
			}
		}
		if err := s.bot.SendPlain(ctx, chatID, text); err != nil {
			s.logger.Warn("broadcast send failed", "segment", seg, "telegram_id", chatID, "err", err.Error())
			failed++
			s.mu.Lock()
			s.broadcastFailed = failed
			s.mu.Unlock()
			continue
		}
		sent++
		s.mu.Lock()
		s.broadcastSent = sent
		s.mu.Unlock()
	}
	s.logger.Info("broadcast finished", "segment", seg, "sent", sent, "failed", failed)
	return sent, failed, false, nil
}
