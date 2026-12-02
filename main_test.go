package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Nakedjustice/remnaWake/internal/store"
)

func TestUserBotCommandsIncludeTrial(t *testing.T) {
	cmds := userBotCommands()
	for _, cmd := range cmds {
		if cmd.Command == "trial" {
			return
		}
	}
	t.Fatal("user bot commands must include /trial")
}

// Device self-management must be reachable without the Mini App, so it needs a
// chat command of its own alongside the cabinet button.
func TestUserBotCommandsIncludeDevices(t *testing.T) {
	for _, cmd := range userBotCommands() {
		if cmd.Command == "devices" {
			return
		}
	}
	t.Fatal("user bot commands must include /devices")
}

func TestHealthcheckURL(t *testing.T) {
	for _, tc := range []struct {
		listen string
		want   string
	}{
		{":8080", "http://127.0.0.1:8080/healthz"},
		{"0.0.0.0:9090", "http://127.0.0.1:9090/healthz"},
		{"[::]:8081", "http://127.0.0.1:8081/healthz"},
		{"127.0.0.1:8888", "http://127.0.0.1:8888/healthz"},
	} {
		if got := healthcheckURL(tc.listen); got != tc.want {
			t.Errorf("healthcheckURL(%q) = %q, want %q", tc.listen, got, tc.want)
		}
	}
}

func TestRunHealthcheckHTTPAndSQLite(t *testing.T) {
	t.Run("http healthy and unhealthy", func(t *testing.T) {
		status := http.StatusOK
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				t.Fatalf("path = %q", r.URL.Path)
			}
			w.WriteHeader(status)
		}))
		defer srv.Close()

		listen := srv.Listener.Addr().String()
		env := func(k string) string {
			switch k {
			case "WEBAPP_URL":
				return "https://app.example.com"
			case "WEBAPP_LISTEN":
				return listen
			}
			return ""
		}
		if err := runHealthcheck(context.Background(), env, srv.Client()); err != nil {
			t.Fatalf("healthy check failed: %v", err)
		}
		status = http.StatusServiceUnavailable
		if err := runHealthcheck(context.Background(), env, srv.Client()); err == nil {
			t.Fatal("expected error for 503 healthcheck")
		}
	})

	t.Run("sqlite fallback", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "bot.db")
		st, err := store.New(dbPath)
		if err != nil {
			t.Fatalf("store.New: %v", err)
		}
		_ = st.Close()

		env := func(k string) string {
			if k == "DB_PATH" {
				return dbPath
			}
			return ""
		}
		if err := runHealthcheck(context.Background(), env, &http.Client{}); err != nil {
			t.Fatalf("sqlite healthcheck failed: %v", err)
		}

		missingEnv := func(k string) string {
			if k == "DB_PATH" {
				return filepath.Join(t.TempDir(), "missing.db")
			}
			return ""
		}
		if err := runHealthcheck(context.Background(), missingEnv, &http.Client{}); err == nil {
			t.Fatal("expected error when sqlite DB is missing")
		}
	})
}
