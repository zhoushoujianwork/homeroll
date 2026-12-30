package server_test

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
	"github.com/zhoushoujianwork/rollmori/core/internal/mcp"
	hruntime "github.com/zhoushoujianwork/rollmori/core/internal/runtime"
	"github.com/zhoushoujianwork/rollmori/core/internal/server"
)

func TestYikePickerProgressMCP(t *testing.T) {
	db, err := ledger.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := hruntime.NewHub()
	handler := server.New(db, hub).Handler()
	router := mcp.NewRouter(db, hub)
	post := func(body string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", "/api/ui/yike-picker", strings.NewReader(body)))
		if w.Code != status || strings.Contains(w.Body.String(), "private") || (status == 200 && strings.TrimSpace(w.Body.String()) != `{"ok":true}`) {
			t.Fatalf("response %d %s", w.Code, w.Body.String())
		}
	}
	check := func(want string) {
		t.Helper()
		raw := router.HandleLine([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"homeroll_get_ui_state"}}`))
		var reply struct {
			Result struct{ Content []struct{ Text string } }
		}
		if err := json.Unmarshal(raw, &reply); err != nil || len(reply.Result.Content) != 1 {
			t.Fatalf("invalid MCP response: %v", err)
		}
		var state map[string]any
		if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &state); err != nil {
			t.Fatal(err)
		}
		var expected map[string]any
		if want != "" {
			if err := json.Unmarshal([]byte(want), &expected); err != nil {
				t.Fatal(err)
			}
		}
		got, found := state["yike_picker"]
		if found != (want != "") || (found && !reflect.DeepEqual(got, expected)) {
			t.Errorf("picker = %v, want %s", got, want)
		}
	}
	const active = `{"open":true,"saved":2,"pending":1,"failed":3}`
	const done = `{"open":false,"saved":3,"pending":0,"failed":3}`
	_, disconnect := hub.Subscribe()
	check("")
	post(active, 200)
	for _, bad := range []string{
		`{"open":true}`,
		`{"open":false,"saved":0,"pending":1,"failed":0}`,
		`{"open":true,"saved":-1,"pending":0,"failed":0}`,
		`{"open":true,"saved":1,"pending":0,"failed":0,"token":"private"}`,
		done + `{}`,
	} {
		post(bad, 400)
	}
	check(active)
	post(done, 200)
	check(done)
	disconnect()
	post(active, 200)
	_, reconnected := hub.Subscribe()
	defer reconnected()
	check("")
}
