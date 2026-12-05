package webapp

import (
	"strings"
	"testing"
)

// TestAdaptiveThemeContract pins the adaptive Light/Dark/Auto theme engine:
// FOUC-safe color-scheme meta, Telegram themeChanged + OS prefers-color-scheme
// sync, Telegram header/background chrome updates, and the Settings theme picker.
func TestAdaptiveThemeContract(t *testing.T) {
	body, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatalf("read embedded frontend: %v", err)
	}
	src := strings.ReplaceAll(string(body), "\r\n", "\n")
	for _, want := range []string{
		`<meta name="color-scheme" content="light dark">`,
		`THEME_KEY = 'remnawake_theme'`,
		`data-theme="light"`,
		`data-theme="dark"`,
		`@media (prefers-color-scheme: dark)`,
		`tg.onEvent('themeChanged'`,
		`tg.setHeaderColor`,
		`tg.setBackgroundColor`,
		`function applyTheme(`,
		`function renderThemeSetting()`,
		`'Оформление': 'Appearance',`,
		`'Авто': 'Auto',`,
		`'Светлая': 'Light',`,
		`'Тёмная': 'Dark',`,
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("adaptive theme contract is missing %q", want)
		}
	}
}

// TestAdminTabNavigationContract pins the compact 4-tab admin navigation
// (Overview, People, Finance, System) mounted in the bottom dockbar, the
// 2x2 pending-request tile grid, and the segmented filter on Admin Settings.
func TestAdminTabNavigationContract(t *testing.T) {
	body, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatalf("read embedded frontend: %v", err)
	}
	src := strings.ReplaceAll(string(body), "\r\n", "\n")
	for _, want := range []string{
		`const ADMIN_TABS = [`,
		`id: 'overview'`,
		`id: 'people'`,
		`id: 'finance'`,
		`id: 'system'`,
		`function mountAdminDock(`,
		`function renderAdminTab(`,
		`admin-queue-grid`,
		`admin-settings-tabs`,
		`'Обзор': 'Overview',`,
		`'Люди': 'People',`,
		`'Финансы': 'Finance',`,
		`'Система': 'System',`,
		`'Кабинет': 'Account',`,
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("admin tab navigation contract is missing %q", want)
		}
	}
}

// TestWalletCabinetUIContract pins the Telegram Wallet-inspired cabinet hero
// quick actions, unified vector dock icons, and haptic feedback helper.
func TestWalletCabinetUIContract(t *testing.T) {
	body, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatalf("read embedded frontend: %v", err)
	}
	src := strings.ReplaceAll(string(body), "\r\n", "\n")
	for _, want := range []string{
		`wallet-actions`,
		`wallet-action`,
		`function haptic(`,
		`const CLIENT_ICONS = {`,
		`fonts/gost-type-a.woff2`,
		`field-block`,
		`squad-chips`,
		`stats-tabs`,
		`stats-hero`,
		`function hasNativeBack()`,
		`button.admin-list-row`,
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("wallet cabinet UI contract is missing %q", want)
		}
	}
}

// TestGostEditorialCabinetContract pins the ГОСТ Editorial / Neo-Swiss client
// design tokens, drafting grid, analog ruler gauge, primary signal CTA,
// hatched traffic bar, and quick connection strip.
func TestGostEditorialCabinetContract(t *testing.T) {
	body, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatalf("read embedded frontend: %v", err)
	}
	src := strings.ReplaceAll(string(body), "\r\n", "\n")
	for _, want := range []string{
		`--bg: #F3F0E8;`,
		`--bg: #111317;`,
		`--accent: #FF4D1A;`,
		`--grid-line:`,
		`--hatch-track:`,
		`THEME_BG = { light: '#F3F0E8', dark: '#111317' }`,
		`function buildGostRuler(`,
		`gost-ruler-ticks`,
		`gost-cta-renew`,
		`conn-strip`,
		`brand-slash`,
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("GOST editorial cabinet contract is missing %q", want)
		}
	}
}
