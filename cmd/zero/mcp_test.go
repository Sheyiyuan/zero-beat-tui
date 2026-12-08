package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPContentAndRadioTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type invocation struct {
		method string
		params json.RawMessage
	}
	calls := make(chan invocation, 5)
	server := newMCPServer(func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		calls <- invocation{method, params}
		if method == "content.comments" {
			return nil, errors.New("音源不可用")
		}
		return json.RawMessage(`{"fixture":true}`), nil
	})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "zero-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	list, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := make(map[string]*mcp.Tool, len(list.Tools))
	for _, tool := range list.Tools {
		tools[tool.Name] = tool
	}
	for _, name := range []string{
		"zero_player_state", "zero_events_read", "zero_content_comments", "zero_content_related",
		"zero_browse_roots", "zero_browse_page", "zero_browse_parse", "zero_browse_profiles",
	} {
		tool := tools[name]
		if tool == nil || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("missing read-only MCP tool %q: %+v", name, tool)
		}
	}
	play := tools["zero_player_play"]
	if play == nil || play.Annotations == nil || play.Annotations.ReadOnlyHint {
		t.Fatalf("missing playback command: %+v", play)
	}

	radioTrack := map[string]any{"source": "netease", "external_id": "program:2066770638"}
	for _, tc := range []struct {
		tool, method string
		args         map[string]any
		wantError    bool
	}{
		{"zero_content_comments", "content.comments", nil, true},
		{"zero_content_related", "content.related", map[string]any{"track_ref": radioTrack, "size": 6}, false},
		{"zero_browse_roots", "browse.roots", map[string]any{"source": "netease"}, false},
		{"zero_browse_page", "browse.page", map[string]any{"browse_ref": map[string]any{"source": "netease", "kind": "radios"}, "page": 2}, false},
		{"zero_player_play", "player.play", map[string]any{"track_ref": radioTrack}, false},
	} {
		request := &mcp.CallToolParams{Name: tc.tool}
		if tc.args != nil {
			request.Arguments = tc.args
		}
		reply, err := clientSession.CallTool(ctx, request)
		if err != nil || reply.IsError != tc.wantError {
			t.Fatalf("call %s: %+v, %v", tc.tool, reply, err)
		}
		select {
		case actual := <-calls:
			if actual.method != tc.method {
				t.Fatalf("%s routed to %s", tc.tool, actual.method)
			}
			var args map[string]any
			if err := json.Unmarshal(actual.params, &args); err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(tc.args)
			got, _ := json.Marshal(args)
			if tc.args == nil {
				want = []byte("{}")
			}
			if string(got) != string(want) {
				t.Fatalf("%s sent %s, want %s", tc.tool, got, want)
			}
		case <-ctx.Done():
			t.Fatalf("call %s did not reach Zero", tc.tool)
		}
		if !tc.wantError {
			payload, _ := json.Marshal(reply.StructuredContent)
			if string(payload) != `{"fixture":true}` || len(reply.Content) != 1 {
				t.Fatalf("%s returned unexpected contents: %+v", tc.tool, reply)
			}
		}
	}
}
