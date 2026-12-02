package payments

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Nakedjustice/remnaWake/internal/store"
	tg "github.com/Nakedjustice/remnaWake/internal/telegram"
)

// sqliteMagic is the first 15 bytes of every SQLite database file.
var sqliteMagic = []byte("SQLite format 3")

func newBackupTestService(t *testing.T, adminIDs []int64, dryRun bool) (*Service, *fakeBot, *store.Store) {
	t.Helper()
	st, err := store.New(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	bot := &fakeBot{}
	ext := &fakeExtender{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(st, bot, ext, &fakeCreator{}, &fakeUpdater{ext: ext}, &fakeFinder{}, &fakeRegistrar{}, newFakeSquadLister(), adminIDs, "₽", dryRun, logger)
	return svc, bot, st
}

func TestScheduledBackupSendsToAllAdmins(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000, 2000}, false)
	svc.InitBackupConfig(true, 1)
	ctx := context.Background()

	svc.RunScheduledBackup(ctx)

	if bot.documentUploads != 2 {
		t.Fatalf("documentUploads = %d, want 2", bot.documentUploads)
	}
	if len(bot.docUploadData) != 2 {
		t.Fatalf("captured uploads = %d, want 2", len(bot.docUploadData))
	}
	for i, data := range bot.docUploadData {
		entryName, entryData := backupZIPEntry(t, data)
		if filepath.Ext(entryName) != ".db" || !bytes.HasPrefix(entryData, sqliteMagic) {
			t.Fatalf("upload %d ZIP entry %q is not a SQLite database", i, entryName)
		}
	}
	for i, name := range bot.docUploadNames {
		if filepath.Ext(name) != ".zip" {
			t.Fatalf("upload %d filename = %q, want .zip extension", i, name)
		}
	}
	if _, found, err := st.GetSetting(ctx, "db_backup_last_at"); err != nil || !found {
		t.Fatalf("db_backup_last_at not written: found=%v err=%v", found, err)
	}
}

func backupZIPEntry(t *testing.T, data []byte) (string, []byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open backup ZIP: %v", err)
	}
	if len(zr.File) != 1 {
		t.Fatalf("ZIP entries = %d, want 1", len(zr.File))
	}
	f := zr.File[0]
	r, err := f.Open()
	if err != nil {
		t.Fatalf("open ZIP entry: %v", err)
	}
	defer r.Close()
	payload, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read ZIP entry: %v", err)
	}
	return f.Name, payload
}

func TestScheduledBackupDisabledByDefault(t *testing.T) {
	svc, bot, _ := newBackupTestService(t, []int64{1000}, false)
	svc.RunScheduledBackup(context.Background())
	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0 when disabled", bot.documentUploads)
	}
}

func TestInitBackupConfigUsesEnvironmentDefaults(t *testing.T) {
	svc, _, _ := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 7)
	enabled, interval := svc.backupConfig()
	if !enabled || interval != 7 {
		t.Fatalf("backup config = enabled:%v interval:%d, want true/7", enabled, interval)
	}
}

func TestInitBackupConfigPersistedValuesWin(t *testing.T) {
	svc, _, st := newBackupTestService(t, []int64{1000}, false)
	ctx := context.Background()
	if err := st.UpsertSettings(ctx, map[string]string{
		settingBackupEnabled:      "1",
		settingBackupIntervalDays: "30",
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	svc.InitBackupConfig(false, 3)
	enabled, interval := svc.backupConfig()
	if !enabled || interval != 30 {
		t.Fatalf("backup config = enabled:%v interval:%d, want true/30", enabled, interval)
	}
}

func TestInitBackupConfigInvalidPersistedValuesFallBack(t *testing.T) {
	svc, _, st := newBackupTestService(t, []int64{1000}, false)
	ctx := context.Background()
	if err := st.UpsertSettings(ctx, map[string]string{
		settingBackupEnabled:      "invalid",
		settingBackupIntervalDays: "0",
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	svc.InitBackupConfig(true, 7)
	enabled, interval := svc.backupConfig()
	if !enabled || interval != 7 {
		t.Fatalf("backup config = enabled:%v interval:%d, want true/7", enabled, interval)
	}
}

func TestScheduledBackupRespectsInterval(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 1)
	ctx := context.Background()

	recent := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	if err := st.UpsertSetting(ctx, "db_backup_last_at", recent); err != nil {
		t.Fatalf("seed stamp: %v", err)
	}
	svc.RunScheduledBackup(ctx)
	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0 before interval elapses", bot.documentUploads)
	}

	old := time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339)
	if err := st.UpsertSetting(ctx, "db_backup_last_at", old); err != nil {
		t.Fatalf("seed stamp: %v", err)
	}
	svc.RunScheduledBackup(ctx)
	if bot.documentUploads != 1 {
		t.Fatalf("documentUploads = %d, want 1 after interval elapsed", bot.documentUploads)
	}
	value, found, err := st.GetSetting(ctx, "db_backup_last_at")
	if err != nil || !found {
		t.Fatalf("stamp missing after send: found=%v err=%v", found, err)
	}
	if value == old {
		t.Fatal("stamp not refreshed after send")
	}
}

// The daily job fires at a fixed RUN_AT while the stamp is written minutes later,
// once the sweep, the reminders and every admin upload have finished. The elapsed
// time on the due day is therefore always a little short of a whole number of
// days, and a strict comparison would silently push a 1-day schedule out to every
// other day.
func TestScheduledBackupIsDueOnTheNextDailyRun(t *testing.T) {
	for _, tc := range []struct {
		name         string
		intervalDays int
		sinceLast    time.Duration
	}{
		{name: "daily", intervalDays: 1, sinceLast: 24*time.Hour - 5*time.Minute},
		{name: "weekly", intervalDays: 7, sinceLast: 7*24*time.Hour - 5*time.Minute},
		{name: "monthly", intervalDays: 30, sinceLast: 30*24*time.Hour - 5*time.Minute},
		// RUN_AT is a local time, so two consecutive firings are only 23 hours
		// apart in absolute time on a DST spring-forward day.
		{name: "daily across a DST spring forward", intervalDays: 1, sinceLast: 23*time.Hour - 5*time.Minute},
		{name: "weekly across a DST spring forward", intervalDays: 7, sinceLast: 7*24*time.Hour - time.Hour - 5*time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, bot, st := newBackupTestService(t, []int64{1000}, false)
			svc.InitBackupConfig(true, tc.intervalDays)
			ctx := context.Background()
			last := time.Now().Add(-tc.sinceLast).UTC().Format(time.RFC3339)
			if err := st.UpsertSetting(ctx, settingBackupLastAt, last); err != nil {
				t.Fatalf("seed stamp: %v", err)
			}

			svc.RunScheduledBackup(ctx)
			if bot.documentUploads != 1 {
				t.Fatalf("documentUploads = %d after %s of a %d-day interval, want 1",
					bot.documentUploads, tc.sinceLast, tc.intervalDays)
			}
		})
	}
}

// The slack that makes the runs above due must stay far below one day, so a
// second run on the same day is still suppressed.
func TestScheduledBackupSkipsASecondRunTheSameDay(t *testing.T) {
	for _, sinceLast := range []time.Duration{time.Minute, 3 * time.Hour, 12 * time.Hour, 21 * time.Hour} {
		t.Run(sinceLast.String(), func(t *testing.T) {
			svc, bot, st := newBackupTestService(t, []int64{1000}, false)
			svc.InitBackupConfig(true, 1)
			ctx := context.Background()
			last := time.Now().Add(-sinceLast).UTC().Format(time.RFC3339)
			if err := st.UpsertSetting(ctx, settingBackupLastAt, last); err != nil {
				t.Fatalf("seed stamp: %v", err)
			}

			svc.RunScheduledBackup(ctx)
			if bot.documentUploads != 0 {
				t.Fatalf("documentUploads = %d %s after the last backup, want 0", bot.documentUploads, sinceLast)
			}
		})
	}
}

func TestBackupIntervalIsClampedToTheSupportedRange(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  int
		want int
	}{
		{name: "max int is clamped to the ceiling", env: int(^uint(0) >> 1), want: maxBackupIntervalDays},
		{name: "above the ceiling is clamped", env: maxBackupIntervalDays + 1, want: maxBackupIntervalDays},
		{name: "zero becomes one", env: 0, want: 1},
		{name: "negative becomes one", env: -7, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := newBackupTestService(t, []int64{1000}, false)
			svc.InitBackupConfig(true, tc.env)
			if _, interval := svc.backupConfig(); interval != tc.want {
				t.Fatalf("interval = %d, want %d", interval, tc.want)
			}
		})
	}
}

func TestBackupIntervalRejectsValuesOutsideTheRange(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 3)
	ctx := context.Background()

	for _, raw := range []string{"0", "-1", strconv.Itoa(maxBackupIntervalDays + 1), "30000", "abc"} {
		bot.sent = nil
		if svc.applyBackupInterval(ctx, 1000, raw) {
			t.Fatalf("interval %q was accepted", raw)
		}
		if len(bot.sent) != 1 || !strings.Contains(bot.sent[0].Text, strconv.Itoa(maxBackupIntervalDays)) {
			t.Fatalf("interval %q: expected a range hint, got %+v", raw, bot.sent)
		}
	}
	if _, found, err := st.GetSetting(ctx, settingBackupIntervalDays); err != nil || found {
		t.Fatalf("rejected input persisted an interval: found=%v err=%v", found, err)
	}
	if _, interval := svc.backupConfig(); interval != 3 {
		t.Fatalf("runtime interval = %d, want the untouched 3", interval)
	}
}

func TestBackupConfigChangeForcesNextScheduledRun(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 1)
	ctx := context.Background()
	if err := st.UpsertSetting(ctx, settingBackupLastAt, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("seed stamp: %v", err)
	}

	svc.applyBackupInterval(ctx, 1000, "30")
	if bot.documentUploads != 0 {
		t.Fatalf("changing interval uploaded %d documents, want none", bot.documentUploads)
	}
	if _, found, err := st.GetSetting(ctx, settingBackupLastAt); err != nil || found {
		t.Fatalf("last stamp after interval change: found=%v err=%v", found, err)
	}

	svc.RunScheduledBackup(ctx)
	if bot.documentUploads != 1 {
		t.Fatalf("documentUploads = %d, want 1 at next scheduled run", bot.documentUploads)
	}
}

func TestBackupTogglePersistsAndDoesNotSendImmediately(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(false, 7)
	ctx := context.Background()
	if err := st.UpsertSetting(ctx, settingBackupLastAt, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("seed stamp: %v", err)
	}

	svc.handleBackupToggle(ctx, 1000)
	if bot.documentUploads != 0 {
		t.Fatalf("enabling uploaded %d documents, want none", bot.documentUploads)
	}
	for key, want := range map[string]string{
		settingBackupEnabled:      "1",
		settingBackupIntervalDays: "7",
	} {
		got, found, err := st.GetSetting(ctx, key)
		if err != nil || !found || got != want {
			t.Fatalf("%s: got=%q found=%v err=%v", key, got, found, err)
		}
	}
	if _, found, err := st.GetSetting(ctx, settingBackupLastAt); err != nil || found {
		t.Fatalf("last stamp after enabling: found=%v err=%v", found, err)
	}

	// Reloading from the same store simulates a restart and must preserve the
	// admin override over different environment defaults.
	svc.InitBackupConfig(false, 1)
	enabled, interval := svc.backupConfig()
	if !enabled || interval != 7 {
		t.Fatalf("reloaded config = enabled:%v interval:%d, want true/7", enabled, interval)
	}
}

func TestBackupToggleOffSuppressesScheduledRun(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 1)
	ctx := context.Background()

	svc.handleBackupToggle(ctx, 1000)
	svc.RunScheduledBackup(ctx)
	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0 while disabled", bot.documentUploads)
	}
	got, found, err := st.GetSetting(ctx, settingBackupEnabled)
	if err != nil || !found || got != "0" {
		t.Fatalf("stored enabled = %q found=%v err=%v", got, found, err)
	}
}

func TestBackupSaveFailureDoesNotPublishRuntimeConfig(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(false, 3)
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	svc.handleBackupToggle(context.Background(), 1000)
	enabled, interval := svc.backupConfig()
	if enabled || interval != 3 {
		t.Fatalf("runtime config changed after save failure: enabled=%v interval=%d", enabled, interval)
	}
	if len(bot.sent) != 1 || bot.sent[0].Keyboard != nil || !strings.Contains(bot.sent[0].Text, "Ошибка") {
		t.Fatalf("expected save error without refreshed settings card: %+v", bot.sent)
	}
}

func TestBackupAdminCardAndPreset(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(false, 3)
	ctx := context.Background()

	if !svc.HandleCallback(ctx, &tg.CallbackQuery{ID: "cb", From: tg.User{ID: 1000}, Data: "adm:backup_settings"}) {
		t.Fatal("adm:backup_settings should be handled")
	}
	if len(bot.sent) != 1 || bot.sent[0].Keyboard == nil {
		t.Fatalf("expected backup settings card: %+v", bot.sent)
	}
	if !strings.Contains(bot.sent[0].Text, "Интервал: каждые 3 дня") {
		t.Fatalf("unexpected card text: %q", bot.sent[0].Text)
	}
	rows := bot.sent[0].Keyboard.InlineKeyboard
	if len(rows) != 5 || rows[4][0].CallbackData != "adm:menu" {
		t.Fatalf("unexpected backup keyboard: %+v", rows)
	}

	bot.sent = nil
	svc.HandleCallback(ctx, &tg.CallbackQuery{ID: "cb2", From: tg.User{ID: 1000}, Data: "adm:backup:days:7"})
	got, found, err := st.GetSetting(ctx, settingBackupIntervalDays)
	if err != nil || !found || got != "7" {
		t.Fatalf("stored interval = %q found=%v err=%v", got, found, err)
	}
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0].Text, "7 дней") {
		t.Fatalf("expected refreshed settings card: %+v", bot.sent)
	}
}

func TestBackupCustomIntervalInput(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 1)
	ctx := context.Background()

	svc.HandleCallback(ctx, &tg.CallbackQuery{ID: "cb", From: tg.User{ID: 1000}, Data: "adm:backup:custom"})
	svc.mu.Lock()
	step := svc.adminInput[1000].step
	svc.mu.Unlock()
	if step != adminInputBackupInterval {
		t.Fatalf("step = %v, want adminInputBackupInterval", step)
	}

	bot.sent = nil
	if !svc.HandleAdminCommand(ctx, msg(1000, "zero")) {
		t.Fatal("invalid custom interval should be consumed")
	}
	svc.mu.Lock()
	step = svc.adminInput[1000].step
	svc.mu.Unlock()
	if step != adminInputBackupInterval {
		t.Fatalf("invalid input cleared step: %v", step)
	}

	bot.sent = nil
	if !svc.HandleAdminCommand(ctx, msg(1000, "14")) {
		t.Fatal("valid custom interval should be consumed")
	}
	got, found, err := st.GetSetting(ctx, settingBackupIntervalDays)
	if err != nil || !found || got != "14" {
		t.Fatalf("stored interval = %q found=%v err=%v", got, found, err)
	}
	svc.mu.Lock()
	step = svc.adminInput[1000].step
	svc.mu.Unlock()
	if step != adminInputNone {
		t.Fatalf("valid input did not clear step: %v", step)
	}
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0].Text, "14 дней") {
		t.Fatalf("expected refreshed card: %+v", bot.sent)
	}
}

func TestScheduledBackupDryRunSendsNothingAndWritesNoStamp(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, true /*dryRun*/)
	svc.InitBackupConfig(true, 1)
	ctx := context.Background()

	svc.RunScheduledBackup(ctx)

	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0 in dry run", bot.documentUploads)
	}
	if _, found, _ := st.GetSetting(ctx, "db_backup_last_at"); found {
		t.Fatal("dry run must not write db_backup_last_at")
	}
}

func TestScheduledBackupSendFailureKeepsStampClear(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 1)
	bot.sendErrs = map[int64]error{1000: io.ErrClosedPipe}
	ctx := context.Background()

	svc.RunScheduledBackup(ctx)

	if _, found, _ := st.GetSetting(ctx, "db_backup_last_at"); found {
		t.Fatal("stamp must not be written when every send failed")
	}
}

func TestBackupCommandSendsToRequestingAdminOnly(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000, 2000}, false)
	ctx := context.Background()

	if !svc.HandleAdminCommand(ctx, msg(1000, "/backup")) {
		t.Fatal("expected /backup to be handled for an admin")
	}
	if bot.documentUploads != 1 {
		t.Fatalf("documentUploads = %d, want 1", bot.documentUploads)
	}
	if len(bot.docs) != 1 || bot.docs[0].ChatID != 1000 {
		t.Fatalf("document went to %+v, want chat 1000", bot.docs)
	}
	if filepath.Ext(bot.docUploadNames[0]) != ".zip" {
		t.Fatalf("/backup filename = %q, want .zip", bot.docUploadNames[0])
	}
	entryName, entryData := backupZIPEntry(t, bot.docUploadData[0])
	if filepath.Ext(entryName) != ".db" || !bytes.HasPrefix(entryData, sqliteMagic) {
		t.Fatalf("/backup ZIP entry %q is not a SQLite database", entryName)
	}
	if _, found, _ := st.GetSetting(ctx, "db_backup_last_at"); found {
		t.Fatal("/backup must not touch the scheduled-backup stamp")
	}
}

func TestBackupAdminMenuCallbackSendsZIPToRequestingAdmin(t *testing.T) {
	svc, bot, st := newBackupTestService(t, []int64{1000, 2000}, false)
	ctx := context.Background()

	if !svc.HandleCallback(ctx, cbq(1000, "adm:backup")) {
		t.Fatal("expected adm:backup to be handled for an admin")
	}
	if bot.documentUploads != 1 || len(bot.docs) != 1 || bot.docs[0].ChatID != 1000 {
		t.Fatalf("document went to %+v, want only chat 1000", bot.docs)
	}
	entryName, entryData := backupZIPEntry(t, bot.docUploadData[0])
	if filepath.Ext(entryName) != ".db" || !bytes.HasPrefix(entryData, sqliteMagic) {
		t.Fatalf("callback ZIP entry %q is not a SQLite database", entryName)
	}
	if _, found, _ := st.GetSetting(ctx, settingBackupLastAt); found {
		t.Fatal("manual callback must not touch the scheduled-backup stamp")
	}
}

func TestBackupAdminMenuCallbackRejectedForNonAdmin(t *testing.T) {
	svc, bot, _ := newBackupTestService(t, []int64{1000}, false)
	if !svc.HandleCallback(context.Background(), cbq(2222, "adm:backup")) {
		t.Fatal("non-admin callback should be handled as rejected")
	}
	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0", bot.documentUploads)
	}
}

func TestBackupCommandIgnoredForNonAdmin(t *testing.T) {
	svc, bot, _ := newBackupTestService(t, []int64{1000}, false)
	if svc.HandleAdminCommand(context.Background(), msg(2222, "/backup")) {
		t.Fatal("non-admin /backup must not be handled")
	}
	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0", bot.documentUploads)
	}
}

func TestBackupCommandDryRun(t *testing.T) {
	svc, bot, _ := newBackupTestService(t, []int64{1000}, true /*dryRun*/)
	if !svc.HandleAdminCommand(context.Background(), msg(1000, "/backup")) {
		t.Fatal("expected /backup to be handled in dry run")
	}
	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0 in dry run", bot.documentUploads)
	}
	if len(bot.sent) == 0 {
		t.Fatal("expected a text notice instead of a document in dry run")
	}
}

func TestBackupOversizeSendsWarningInsteadOfDocument(t *testing.T) {
	svc, bot, _ := newBackupTestService(t, []int64{1000}, false)
	svc.InitBackupConfig(true, 1)
	old := maxBackupUploadBytes
	maxBackupUploadBytes = 16
	t.Cleanup(func() { maxBackupUploadBytes = old })

	svc.RunScheduledBackup(context.Background())

	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0 for oversize backup", bot.documentUploads)
	}
	if len(bot.sent) == 0 {
		t.Fatal("expected a warning message for oversize backup")
	}
}

func TestManualBackupOversizeSendsWarningInsteadOfDocument(t *testing.T) {
	svc, bot, _ := newBackupTestService(t, []int64{1000}, false)
	old := maxBackupUploadBytes
	maxBackupUploadBytes = 16
	t.Cleanup(func() { maxBackupUploadBytes = old })

	if !svc.HandleAdminCommand(context.Background(), msg(1000, "/backup")) {
		t.Fatal("expected /backup to be handled")
	}
	if bot.documentUploads != 0 {
		t.Fatalf("documentUploads = %d, want 0 for oversize ZIP", bot.documentUploads)
	}
	if len(bot.sent) == 0 {
		t.Fatal("expected a warning message for oversize ZIP")
	}
}

func TestAdminSendBackupReportsDeliveryFailure(t *testing.T) {
	svc, bot, _ := newBackupTestService(t, []int64{1000}, false)
	bot.sendErrs = map[int64]error{1000: io.ErrClosedPipe}

	err := runOpErr(context.Background(), svc, 1000, "backup.send", nil)
	if !errors.Is(err, ErrBackupDelivery) {
		t.Fatalf("AdminSendBackup error = %v, want ErrBackupDelivery", err)
	}
}
