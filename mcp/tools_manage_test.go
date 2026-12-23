package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Wailscord/app/sdk"
)

func TestManageExtensions(t *testing.T) {
	h := newHarness(t)
	m := notesManifest()
	m.Settings = []sdk.Setting{{Key: "size", Label: "Size", Type: sdk.SettingNumber, Default: 1.0}, {Key: "key", Label: "Key", Type: sdk.SettingSecret}}
	h.client.Start(m, func(context.Context, *sdk.Host) error { return nil })

	reader := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Deny}}}))
	if out, failed := callTool(t, reader, "list_extensions", noInput{}); failed || !strings.Contains(out, `"id":"`+m.ID+`"`) || strings.Contains(out, `"id":"mcp"`) {
		t.Fatalf("list: %s", out)
	}
	change := extensionIn{ID: m.ID, Settings: map[string]any{"size": 4}}
	if out, err := reader.CallTool(t.Context(), &mcp.CallToolParams{Name: "update_extension", Arguments: change}); err == nil && !out.IsError {
		t.Fatalf("changed without write access: %v", out)
	}

	writer := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Allow}}}))
	if out, failed := callTool(t, writer, "update_extension", extensionIn{ID: m.ID, Settings: map[string]any{"other": 4}}); !failed || !strings.Contains(out, "no setting") {
		t.Fatalf("unknown setting: %s", out)
	}
	if out, failed := callTool(t, writer, "update_extension", extensionIn{ID: m.ID, Settings: map[string]any{"key": "hunter2"}}); !failed || strings.Contains(out, "hunter2") {
		t.Fatalf("changed a secret: %s", out)
	}
	if out, failed := callTool(t, writer, "update_extension", extensionIn{ID: "mcp", Settings: map[string]any{"port": 1}}); !failed {
		t.Fatalf("changed the server itself: %s", out)
	}
	if out, failed := callTool(t, writer, "update_extension", change); failed {
		t.Fatal(out)
	}
	if out, _ := callTool(t, writer, "list_extensions", noInput{}); !strings.Contains(out, `"size":4`) {
		t.Fatalf("after the change: %s", out)
	}
	off := false
	if out, failed := callTool(t, writer, "update_extension", extensionIn{ID: m.ID, Enabled: &off}); failed {
		t.Fatal(out)
	}
}
