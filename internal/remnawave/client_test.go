package remnawave

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGetUsersUsesBearerAPIToken(t *testing.T) {
	const token = "test-api-token"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/users" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got, want := r.Header.Get("Authorization"), "Bearer "+token; got != want {
			t.Fatalf("Authorization header = %q, want %q", got, want)
		}
		if got, want := r.Header.Get("Accept"), "application/json"; got != want {
			t.Fatalf("Accept header = %q, want %q", got, want)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"users":[],"total":0}}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, token, time.Second)
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	users, err := client.GetUsers(context.Background())
	if err != nil {
		t.Fatalf("GetUsers returned error: %v", err)
	}
	if len(users) != 0 {
		t.Fatalf("len(users) = %d, want 0", len(users))
	}
}

func TestExtendSubscriptionSendsIDInBody(t *testing.T) {
	const (
		token  = "test-api-token"
		userID = int64(42)
	)
	expireAt := time.Date(2026, 6, 6, 9, 0, 0, 0, time.UTC)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			t.Fatalf("method = %s, want PATCH", r.Method)
		}
		if r.URL.Path != "/api/users" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got, want := r.Header.Get("Authorization"), "Bearer "+token; got != want {
			t.Fatalf("Authorization header = %q, want %q", got, want)
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode body: %v (body=%s)", err, body)
		}
		// JSON numbers decode to float64.
		if got, want := payload["id"], float64(userID); got != want {
			t.Fatalf("body id = %v, want %v", got, want)
		}
		// v3 removed uuid entirely; sending it would be rejected as an unknown key.
		if _, present := payload["uuid"]; present {
			t.Fatalf("body must not carry uuid: %v", payload)
		}
		if got, want := payload["expireAt"], expireAt.Format(time.RFC3339); got != want {
			t.Fatalf("body expireAt = %v, want %v", got, want)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"id":42}}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, token, time.Second)
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	if err := client.ExtendSubscription(context.Background(), userID, expireAt); err != nil {
		t.Fatalf("ExtendSubscription returned error: %v", err)
	}
}

func TestSetTelegramIDSendsIDAndTelegramID(t *testing.T) {
	const (
		token  = "test-api-token"
		userID = int64(42)
	)
	var telegramID int64 = 424242

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			t.Fatalf("method = %s, want PATCH", r.Method)
		}
		if r.URL.Path != "/api/users" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got, want := r.Header.Get("Authorization"), "Bearer "+token; got != want {
			t.Fatalf("Authorization header = %q, want %q", got, want)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode body: %v (body=%s)", err, body)
		}
		if got, want := payload["id"], float64(userID); got != want {
			t.Fatalf("body id = %v, want %v", got, want)
		}
		if _, present := payload["uuid"]; present {
			t.Fatalf("body must not carry uuid: %v", payload)
		}
		if got, want := payload["telegramId"], float64(telegramID); got != want {
			t.Fatalf("body telegramId = %v, want %v", got, want)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"id":42}}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, token, time.Second)
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	if err := client.SetTelegramID(context.Background(), userID, telegramID); err != nil {
		t.Fatalf("SetTelegramID returned error: %v", err)
	}
}

func TestGetUserByUsername(t *testing.T) {
	const token = "tok"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		if r.URL.EscapedPath() != "/api/users/by-username/alice%20b" {
			t.Fatalf("path = %s", r.URL.EscapedPath())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Fatalf("auth = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"id":7,"username":"alice b","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z","telegramId":555,"hwidDeviceLimit":4,"trafficLimitBytes":1073741824,"trafficLimitStrategy":"WEEK","activeInternalSquads":[{"uuid":"sq-1","name":"Default-Squad"}],"userTraffic":{"usedTrafficBytes":536870912,"lifetimeUsedTrafficBytes":2147483648}}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, token, time.Second)
	u, err := c.GetUserByUsername(context.Background(), "alice b")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if u == nil || u.ID != 7 || u.TelegramID == nil || *u.TelegramID != 555 {
		t.Fatalf("user wrong: %+v", u)
	}
	if u.HwidDeviceLimit == nil || *u.HwidDeviceLimit != 4 {
		t.Fatalf("hwidDeviceLimit = %v, want 4", u.HwidDeviceLimit)
	}
	if u.TrafficLimitBytes != 1073741824 || u.TrafficLimitStrategy != "WEEK" {
		t.Fatalf("traffic limit = %d / %q", u.TrafficLimitBytes, u.TrafficLimitStrategy)
	}
	// Used traffic lives under the nested "userTraffic" object, not at the top level.
	if u.UserTraffic.UsedTrafficBytes != 536870912 || u.UserTraffic.LifetimeUsedTrafficBytes != 2147483648 {
		t.Fatalf("user traffic = %d / %d", u.UserTraffic.UsedTrafficBytes, u.UserTraffic.LifetimeUsedTrafficBytes)
	}
	// Squads keep their UUID identity in v3 — only users moved to numeric ids.
	if len(u.ActiveInternalSquads) != 1 || u.ActiveInternalSquads[0].UUID != "sq-1" {
		t.Fatalf("activeInternalSquads = %+v", u.ActiveInternalSquads)
	}
}

func TestGetUserByUsernameNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	u, err := c.GetUserByUsername(context.Background(), "ghost")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if u != nil {
		t.Fatalf("want nil, got %+v", u)
	}
}

func TestGetUserByShortUUID(t *testing.T) {
	const token = "tok"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		if r.URL.EscapedPath() != "/api/users/by-short-uuid/abc123XY" {
			t.Fatalf("path = %s", r.URL.EscapedPath())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Fatalf("auth = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"id":7,"shortUuid":"abc123XY","username":"alice","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z"}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, token, time.Second)
	u, err := c.GetUserByShortUUID(context.Background(), "abc123XY")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if u == nil || u.ID != 7 || u.ShortUUID != "abc123XY" || u.Username != "alice" {
		t.Fatalf("user wrong: %+v", u)
	}
}

func TestGetUserByShortUUIDNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	u, err := c.GetUserByShortUUID(context.Background(), "ghost123")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if u != nil {
		t.Fatalf("want nil, got %+v", u)
	}
}

// v3 deleted GET /api/users/by-telegram-id/{id}; the lookup now runs through the
// cursor-paginated stream with a telegramId filter.
func TestGetUserByTelegramIDUsesStream(t *testing.T) {
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/users/stream" {
			t.Fatalf("path = %s, want /api/users/stream", r.URL.Path)
		}
		gotQuery = r.URL.RawQuery
		if got := r.URL.Query().Get("telegramId"); got != "123" {
			t.Fatalf("telegramId filter = %q, want 123", got)
		}
		if _, present := r.URL.Query()["cursor"]; present {
			t.Fatalf("first page must not send a cursor: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"users":[` +
			`{"id":1,"username":"a","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z","telegramId":123},` +
			`{"id":2,"username":"b","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z","telegramId":123}` +
			`],"nextCursor":null,"hasMore":false}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	us, err := c.GetUserByTelegramID(context.Background(), 123)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(us) != 2 || us[0].Username != "a" || us[1].Username != "b" {
		t.Fatalf("users wrong: %+v", us)
	}
	if us[0].ID != 1 || us[1].ID != 2 {
		t.Fatalf("ids wrong: %+v", us)
	}
	if gotQuery == "" {
		t.Fatal("no query recorded")
	}
}

// The panel's contract is asymmetric: the request cursor is a number but
// nextCursor comes back as a string, so it must be echoed verbatim.
func TestGetUserByTelegramIDStreamFollowsCursor(t *testing.T) {
	var cursors []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cursors = append(cursors, r.URL.Query().Get("cursor"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("cursor") {
		case "":
			_, _ = w.Write([]byte(`{"response":{"users":[{"id":1,"username":"a","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z"}],"nextCursor":"17","hasMore":true}}`))
		case "17":
			_, _ = w.Write([]byte(`{"response":{"users":[{"id":2,"username":"b","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z"}],"nextCursor":"31","hasMore":true}}`))
		case "31":
			_, _ = w.Write([]byte(`{"response":{"users":[{"id":3,"username":"c","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z"}],"nextCursor":null,"hasMore":false}}`))
		default:
			t.Fatalf("unexpected cursor %q", r.URL.Query().Get("cursor"))
		}
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	us, err := c.GetUserByTelegramID(context.Background(), 123)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(us) != 3 || us[0].Username != "a" || us[2].Username != "c" {
		t.Fatalf("users wrong: %+v", us)
	}
	if len(cursors) != 3 || cursors[0] != "" || cursors[1] != "17" || cursors[2] != "31" {
		t.Fatalf("cursors = %v", cursors)
	}
}

// hasMore must not be trusted on its own: a page that reports more results but
// hands back no cursor would otherwise loop forever.
func TestGetUserByTelegramIDStreamStopsWithoutCursor(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls > 5 {
			t.Fatal("stream did not terminate")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"users":[{"id":1,"username":"a","status":"ACTIVE","expireAt":"2026-07-01T00:00:00Z"}],"nextCursor":null,"hasMore":true}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	us, err := c.GetUserByTelegramID(context.Background(), 123)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if len(us) != 1 {
		t.Fatalf("users = %+v", us)
	}
}

func TestGetUserByTelegramIDNoMatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"users":[],"nextCursor":null,"hasMore":false}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	us, err := c.GetUserByTelegramID(context.Background(), 999)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(us) != 0 {
		t.Fatalf("want empty, got %+v", us)
	}
}

func TestGetUserByTelegramIDNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	us, err := c.GetUserByTelegramID(context.Background(), 999)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(us) != 0 {
		t.Fatalf("want empty, got %+v", us)
	}
}

func TestGetInternalSquads(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/api/internal-squads" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Fatalf("auth = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"total":2,"internalSquads":[{"uuid":"sq-1","name":"Default-Squad"},{"uuid":"sq-2","name":"Premium"}]}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	squads, err := c.GetInternalSquads(context.Background())
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(squads) != 2 || squads[0].UUID != "sq-1" || squads[0].Name != "Default-Squad" || squads[1].Name != "Premium" {
		t.Fatalf("squads wrong: %+v", squads)
	}
}

func TestCreateUserSendsActiveInternalSquads(t *testing.T) {
	expireAt := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var gotBody map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/users" {
			t.Fatalf("got %s %s, want POST /api/users", r.Method, r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Fatalf("decode body: %v (body=%s)", err, body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"id":99,"username":"alice","subscriptionUrl":"https://sub.example/abc"}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	created, err := c.CreateUser(context.Background(), CreateUserSpec{
		Username: "alice", ExpireAt: expireAt, SquadUUIDs: []string{"sq-1"},
		TrafficLimitBytes: 10 * 1024 * 1024 * 1024, TrafficLimitStrategy: "WEEK", HwidDeviceLimit: 1,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	// The created user's numeric id is the handle every later call needs.
	if created == nil || created.ID != 99 || created.SubscriptionURL != "https://sub.example/abc" {
		t.Fatalf("created user wrong: %+v", created)
	}
	if _, present := gotBody["uuid"]; present {
		t.Fatalf("v3 rejects a caller-supplied uuid: %v", gotBody)
	}
	if gotBody["trafficLimitBytes"] != float64(10*1024*1024*1024) || gotBody["hwidDeviceLimit"] != float64(1) {
		t.Fatalf("creation limits missing from body: %v", gotBody)
	}
	squads, ok := gotBody["activeInternalSquads"].([]interface{})
	if !ok || len(squads) != 1 || squads[0] != "sq-1" {
		t.Fatalf("body activeInternalSquads = %v, want [sq-1]", gotBody["activeInternalSquads"])
	}
	if got := gotBody["trafficLimitStrategy"]; got != "WEEK" {
		t.Fatalf("body trafficLimitStrategy = %v, want WEEK", got)
	}

	// Without squads the field must be absent entirely, not an empty array.
	// An empty strategy falls back to NO_RESET.
	gotBody = nil
	if _, err := c.CreateUser(context.Background(), CreateUserSpec{Username: "alice", ExpireAt: expireAt}); err != nil {
		t.Fatalf("err: %v", err)
	}
	if _, present := gotBody["activeInternalSquads"]; present {
		t.Fatalf("activeInternalSquads should be omitted when empty, body=%v", gotBody)
	}
	if got := gotBody["trafficLimitStrategy"]; got != "NO_RESET" {
		t.Fatalf("body trafficLimitStrategy = %v, want NO_RESET", got)
	}
	if _, present := gotBody["tag"]; present {
		t.Fatalf("tag should be omitted when empty, body=%v", gotBody)
	}

	// With a tag it must appear in the body.
	gotBody = nil
	if _, err := c.CreateUser(context.Background(), CreateUserSpec{Username: "alice", ExpireAt: expireAt, Tag: "MESSENGER"}); err != nil {
		t.Fatalf("err: %v", err)
	}
	if got := gotBody["tag"]; got != "MESSENGER" {
		t.Fatalf("body tag = %v, want MESSENGER", got)
	}
}

func TestUpdateUserSendsOnlySetFields(t *testing.T) {
	const userID = int64(42)
	var gotBody map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/users" {
			t.Fatalf("got %s %s, want PATCH /api/users", r.Method, r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Fatalf("decode body: %v (body=%s)", err, body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fmt.Sprintf(`{"response":{"id":%d}}`, userID)))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)

	// Set traffic (zero = unlimited, must still be sent), strategy and status.
	var bytesLimit int64 = 0
	status := "DISABLED"
	strategy := "MONTH"
	if err := c.UpdateUser(context.Background(), userID, UserPatch{
		TrafficLimitBytes:    &bytesLimit,
		TrafficLimitStrategy: &strategy,
		Status:               &status,
	}); err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotBody["id"] != float64(userID) {
		t.Fatalf("id = %v, want %v", gotBody["id"], userID)
	}
	if _, present := gotBody["uuid"]; present {
		t.Fatalf("body must not carry uuid: %v", gotBody)
	}
	if v, ok := gotBody["trafficLimitBytes"]; !ok || v.(float64) != 0 {
		t.Fatalf("trafficLimitBytes = %v (present=%v), want 0", v, ok)
	}
	if gotBody["trafficLimitStrategy"] != "MONTH" {
		t.Fatalf("trafficLimitStrategy = %v, want MONTH", gotBody["trafficLimitStrategy"])
	}
	if gotBody["status"] != "DISABLED" {
		t.Fatalf("status = %v, want DISABLED", gotBody["status"])
	}
	// Omitted fields must be absent from the body.
	for _, k := range []string{"expireAt", "hwidDeviceLimit", "activeInternalSquads"} {
		if _, present := gotBody[k]; present {
			t.Fatalf("field %q should be omitted, body=%v", k, gotBody)
		}
	}

	// Squads + HWID + expiry path.
	gotBody = nil
	hwid := 3
	expire := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	squads := []string{"sq-1", "sq-2"}
	if err := c.UpdateUser(context.Background(), userID, UserPatch{
		ExpireAt:             &expire,
		HwidDeviceLimit:      &hwid,
		ActiveInternalSquads: &squads,
	}); err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotBody["expireAt"] != expire.UTC().Format(time.RFC3339) {
		t.Fatalf("expireAt = %v", gotBody["expireAt"])
	}
	if v := gotBody["hwidDeviceLimit"]; v == nil || v.(float64) != 3 {
		t.Fatalf("hwidDeviceLimit = %v, want 3", v)
	}
	sq, ok := gotBody["activeInternalSquads"].([]interface{})
	if !ok || len(sq) != 2 || sq[0] != "sq-1" {
		t.Fatalf("activeInternalSquads = %v", gotBody["activeInternalSquads"])
	}
	if _, present := gotBody["tag"]; present {
		t.Fatalf("tag should be omitted when nil, body=%v", gotBody)
	}

	// Tag set: sent verbatim.
	gotBody = nil
	tag := "MESSENGER"
	if err := c.UpdateUser(context.Background(), userID, UserPatch{Tag: &tag}); err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotBody["tag"] != "MESSENGER" {
		t.Fatalf("tag = %v, want MESSENGER", gotBody["tag"])
	}

	// Tag pointer to empty string: cleared via JSON null (the panel rejects "").
	gotBody = nil
	empty := ""
	if err := c.UpdateUser(context.Background(), userID, UserPatch{Tag: &empty}); err != nil {
		t.Fatalf("err: %v", err)
	}
	if v, present := gotBody["tag"]; !present || v != nil {
		t.Fatalf("tag = %v (present=%v), want explicit null", v, present)
	}
}

func TestResetUserTraffic(t *testing.T) {
	const token = "tok"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/api/users/42/actions/reset-traffic" {
			t.Fatalf("got %s %s, want POST /api/users/42/actions/reset-traffic", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Fatalf("Authorization = %q", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, token, time.Second)
	if err := c.ResetUserTraffic(context.Background(), 42); err != nil {
		t.Fatalf("ResetUserTraffic: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestResetUserTrafficHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "panel unavailable", http.StatusInternalServerError)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	if err := c.ResetUserTraffic(context.Background(), 42); err == nil {
		t.Fatal("ResetUserTraffic error = nil, want HTTP 500 error")
	}
}

func TestGetHwidDevices(t *testing.T) {
	const (
		token  = "tok"
		userID = int64(7)
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		if r.URL.EscapedPath() != "/api/hwid/devices/7" {
			t.Fatalf("path = %s", r.URL.EscapedPath())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Fatalf("auth = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"total":2,"devices":[` +
			`{"hwid":"hw-1","userId":7,"platform":"iOS","osVersion":"17.4","deviceModel":"iPhone 15","userAgent":"Streisand","requestIp":"1.2.3.4","createdAt":"2026-06-01T10:00:00Z","updatedAt":"2026-06-02T10:00:00Z"},` +
			`{"hwid":"hw-2","userId":7,"platform":"Android","osVersion":"14","deviceModel":"Pixel 8","userAgent":"v2rayNG","requestIp":"5.6.7.8","createdAt":"2026-06-03T10:00:00Z","updatedAt":"2026-06-04T10:00:00Z"}]}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, token, time.Second)
	devices, err := c.GetHwidDevices(context.Background(), userID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(devices) != 2 {
		t.Fatalf("devices = %+v", devices)
	}
	if devices[0].HWID != "hw-1" || devices[0].Platform != "iOS" || devices[0].DeviceModel != "iPhone 15" || devices[0].OSVersion != "17.4" {
		t.Fatalf("first device wrong: %+v", devices[0])
	}
	if devices[0].UserID != 7 || devices[0].UserAgent != "Streisand" || devices[0].RequestIP != "1.2.3.4" {
		t.Fatalf("first device metadata wrong: %+v", devices[0])
	}
	if !devices[0].CreatedAt.Equal(time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("createdAt = %s", devices[0].CreatedAt)
	}
	if devices[1].HWID != "hw-2" || devices[1].Platform != "Android" {
		t.Fatalf("second device wrong: %+v", devices[1])
	}
}

// A 404 from the listing means the panel has no such user; it is reported as an
// empty list (mirroring getUser's nil), because "no devices" is the only useful
// answer for a profile the caller already resolved.
func TestGetHwidDevicesNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	devices, err := c.GetHwidDevices(context.Background(), 999)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(devices) != 0 {
		t.Fatalf("want empty, got %+v", devices)
	}
}

func TestDeleteHwidDeviceSendsIDAndHwid(t *testing.T) {
	const (
		token  = "tok"
		userID = int64(7)
		hwid   = "8f14e45f-ceea-167a-5a36-dedd4bea2543"
	)
	var gotBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/hwid/devices/delete" {
			t.Fatalf("got %s %s, want POST /api/hwid/devices/delete", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Fatalf("auth = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Fatalf("decode body: %v (body=%s)", err, body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"total":1,"devices":[{"hwid":"hw-2","userId":7,"platform":"Android"}]}}`))
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, token, time.Second)
	left, err := c.DeleteHwidDevice(context.Background(), userID, hwid)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	// v3 keys the delete body by the numeric user id; JSON numbers decode to float64.
	if gotBody["userId"] != float64(userID) || gotBody["hwid"] != hwid {
		t.Fatalf("body = %v", gotBody)
	}
	if len(left) != 1 || left[0].HWID != "hw-2" {
		t.Fatalf("remaining devices = %+v", left)
	}
}

func TestDeleteHwidDeviceNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	if _, err := c.DeleteHwidDevice(context.Background(), 1, "gone"); !errors.Is(err, ErrHwidDeviceNotFound) {
		t.Fatalf("err = %v, want ErrHwidDeviceNotFound", err)
	}
}

// TestPanelClientKeepsConnectionsWarm guards against falling back to
// http.DefaultTransport, whose MaxIdleConnsPerHost of 2 forces a fresh TCP+TLS
// handshake per concurrent panel call once the bot handles updates in parallel.
func TestPanelClientKeepsConnectionsWarm(t *testing.T) {
	c, err := NewClient("https://panel.example", "token", time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want a configured *http.Transport", c.http.Transport)
	}
	if tr.MaxIdleConnsPerHost <= http.DefaultMaxIdleConnsPerHost {
		t.Fatalf("MaxIdleConnsPerHost = %d, want more than the default %d",
			tr.MaxIdleConnsPerHost, http.DefaultMaxIdleConnsPerHost)
	}
}

func TestGetRetriesTransientErrorsAndSucceeds(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch calls {
		case 1:
			w.WriteHeader(http.StatusBadGateway)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"response":{"users":[],"total":0}}`))
		}
	}))
	defer server.Close()

	c, err := NewClient(server.URL, "tok", time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	c.retryDelay = func(int) time.Duration { return time.Millisecond }

	users, err := c.GetUsers(context.Background())
	if err != nil {
		t.Fatalf("GetUsers: %v", err)
	}
	if len(users) != 0 || calls != 3 {
		t.Fatalf("users=%d calls=%d, want 0 users after 3 attempts", len(users), calls)
	}
}

func TestGetDoesNotRetryUnauthorizedOrNotFound(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound} {
		var calls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(status)
		}))
		c, _ := NewClient(server.URL, "tok", time.Second)
		c.retryDelay = func(int) time.Duration { return time.Millisecond }

		u, err := c.GetUserByUsername(context.Background(), "alice")
		server.Close()
		if status == http.StatusNotFound {
			if u != nil || err != nil {
				t.Fatalf("status 404 got u=%+v err=%v, want nil, nil", u, err)
			}
		} else if err == nil {
			t.Fatalf("status %d expected error", status)
		}
		if calls != 1 {
			t.Fatalf("status %d calls=%d, want 1", status, calls)
		}
	}
}

func TestPatchDoesNotRetryOn503(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	c.retryDelay = func(int) time.Duration { return time.Millisecond }

	err := c.ExtendSubscription(context.Background(), 42, time.Now().Add(time.Hour))
	if err == nil {
		t.Fatal("expected 503 error on PATCH")
	}
	if calls != 1 {
		t.Fatalf("PATCH calls=%d, want 1", calls)
	}
}

func TestGetRetryStopsOnContextCancel(t *testing.T) {
	var calls int
	ctx, cancel := context.WithCancel(context.Background())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		cancel()
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	c, _ := NewClient(server.URL, "tok", time.Second)
	c.retryDelay = func(int) time.Duration { return 50 * time.Millisecond }

	_, err := c.GetUsers(ctx)
	if !errors.Is(err, context.Canceled) && err == nil {
		t.Fatalf("expected cancellation error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls=%d, want 1 when ctx cancelled", calls)
	}
}
