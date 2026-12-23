package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

func TestBotDMComponentText(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	h.d.st.lookups[lookupKey(sdk.EntityMessage, dmBot, 7)] = json.RawMessage(`{
		"id":"7","channel_id":"301","author":{"id":"3","bot":true},"flags":"32768","content":"",
		"components":[
			{"type":10,"id":987654,"content":"**Status**"},
			{"type":17,"components":[
				{"type":9,"components":[{"type":10,"content":"one"},{"type":10,"content":"two"}],
				 "accessory":{"type":2,"custom_id":"hidden","label":"hidden","components":[{"type":10,"content":"hidden"}]}},
				{"type":17,"spoiler":true,"components":[{"type":10,"content":"hidden"}]},
				{"type":10,"spoiler":true,"content":"hidden"},
				{"type":1,"components":[{"type":10,"content":"hidden"}]},
				{"type":3,"components":[{"type":10,"content":"hidden"}]},
				{"type":99,"components":[{"type":10,"content":"hidden"}]},
				{"type":99,"content":{},"components":false},42,{"type":10,"content":[]},
				{"type":29,"components":[{"type":10,"content":"three"}]}
			]},
			{"type":24,"items":[
				{"components":[{"type":10,"content":"four"}]},
				{"spoiler":true,"components":[{"type":10,"content":"hidden"}]},
				{"components":42},
				{"components":[{"type":10,"content":"five"}]}
			]},
			{"type":10,"content":"last"}
		]}`)
	out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "301", MessageID: "7"})
	var got map[string]any
	if failed || json.Unmarshal([]byte(out), &got) != nil || got["content"] != "" || got["component_text"] != "**Status**\none\ntwo\nthree\nfour\nfive\nlast" {
		t.Fatalf("get_message = %s", out)
	}
	for _, leak := range []string{`"components"`, "custom_id", "987654", "hidden"} {
		if strings.Contains(out, leak) {
			t.Errorf("get_message exposed %q in %s", leak, out)
		}
	}
	for _, tc := range []struct {
		flags      int
		components string
	}{
		{0, `[{"type":10,"content":"hidden"}]`},
		{32768, `{"type":10,"content":"hidden"}`},
	} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, dmBot, 8)] = raw(map[string]any{
			"id": "8", "channel_id": "301", "flags": tc.flags, "components": json.RawMessage(tc.components), "content": "ordinary",
		})
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "301", MessageID: "8"})
		if failed || !strings.Contains(out, "ordinary") || strings.Contains(out, "component") || strings.Contains(out, "hidden") {
			t.Errorf("flags %d: get_message = %s", tc.flags, out)
		}
	}
}

func TestBotDMEmbedVisibility(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	key := lookupKey(sdk.EntityMessage, dmBot, 7)
	cards := json.RawMessage(`[
		{"type":"rich","title":"Status","url":"https://example.org/status","description":"All clear",
		"author":{"name":"Monitor","icon_url":"private","text":"private"},"provider":{"name":"Watch","url":"https://example.org"},
		"footer":{"text":"Last check","url":"private"},"timestamp":"2026-03-01T00:00:00Z","component_text":"private",
		"image":{"url":"https://example.org/up.png","description":"Graph","proxy_url":"private","flags":32,"name":"private"},
		"fields":[{"name":"Region","value":"North","inline":true,"id":"private"}]},
		{"type":"gift","url":"private"},{"type":"poll_result","fields":[{"name":"private","value":"private"}]},
		{"type":"auto_moderation_message","description":"private"},{"type":"auto_moderation_notification","title":"private"},
		{"type":"age_verification_system_notification","description":"private"},{"type":"safety_policy_notice","title":"private"},
		{"type":"safety_system_notification","title":"private"},{"type":"voice_channel","title":"private"},
		{"type":"post_preview","description":"private"},{"type":"application_news","description":"private"},
		{"type":"unknown","title":"private"},{"type":"rich","description":"private","fields":false},null,42,
		{"type":"image","url":"private","image":{"flags":"8"}},{"type":"video","video":{"flags":16},"url":"private"},
		{"type":"image","description":"private"},{"type":"gifv","description":"private"},{"type":"video","description":"private"},
		{"type":"link","url":"private","flags":"64"},{"type":"article","title":"private","flags":128},
		{"type":"article","title":"private","url":"https://discord.com/users/123"},
		{"type":"link","url":"https://conjure.town/private"},{"type":"article","url":"https://discord.gift/private"},
		{"type":"link","title":"Guide","url":"https://example.org/guide","fields":[{"name":"private","value":"private"}]},
		{"type":"components","title":"private","components":[{"type":10,"content":"Card text"},
		{"type":17,"spoiler":true,"components":[{"type":10,"content":"private"}]},{"type":2,"custom_id":"private"}]}
	]`)
	for _, flags := range []any{0, 4, "32768", "4294967300"} {
		h.d.st.lookups[key] = raw(map[string]any{
			"id": "7", "channel_id": "301", "flags": flags, "content": "caption", "embeds": cards,
			"message_reference":  map[string]string{"channel_id": "301", "message_id": "6"},
			"referenced_message": map[string]any{"channel_id": "301", "id": "6", "content": "quoted", "embeds": []any{map[string]string{"title": "private"}}},
		})
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "301", MessageID: "7"})
		var msg struct {
			Embeds []embed `json:"embeds"`
		}
		if failed || json.Unmarshal([]byte(out), &msg) != nil || !strings.Contains(out, "caption") || !strings.Contains(out, "quoted") || strings.Contains(out, "private") {
			t.Fatalf("flags %v: %s", flags, out)
		}
		if flags != 0 {
			if strings.Contains(out, `"embeds"`) {
				t.Fatalf("flags %v: %s", flags, out)
			}
			continue
		}
		if len(msg.Embeds) != 3 || msg.Embeds[1].Title != "Guide" || msg.Embeds[2].ComponentText != "Card text" {
			t.Fatal(out)
		}
		rich := msg.Embeds[0]
		if rich.Title != "Status" || rich.Author == nil || rich.Author.Name != "Monitor" || rich.Provider == nil || rich.Provider.Name != "Watch" ||
			rich.Footer == nil || rich.Footer.Text != "Last check" || rich.Timestamp != "2026-03-01T00:00:00Z" ||
			rich.Image == nil || rich.Image.Description != "Graph" || rich.Image.URL != "https://example.org/up.png" ||
			!slices.Equal(rich.Fields, []discord.EmbedField{{Name: "Region", Value: "North", Inline: true}}) {
			t.Fatal(out)
		}
	}
}

func TestGameInviteVisibility(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	const id snowflake.ID = 175928847299117063
	invite := map[string]any{
		"id": id, "channel_id": dmBot, "content": "", "timestamp": "2020-01-01T00:00:00Z",
		"application": json.RawMessage(`{"id":"42","name":"Arcade","bot":{"email":"private"},"secret":"private"}`),
		"activity":    json.RawMessage(`{"type":1,"party_id":"private","session_id":"private","metadata":{"button_urls":["private"]}}`),
		"game_invite": json.RawMessage(`{"kind":"private","name":"private"}`),
	}
	key := lookupKey(sdk.EntityMessage, dmBot, id)
	h.d.st.lookups[key] = raw(invite)
	check := func(debug bool) {
		t.Helper()
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: dmBot.String(), MessageID: id.String()})
		var got struct {
			Invite map[string]string `json:"game_invite"`
			Debug  map[string]string `json:"debug"`
		}
		if failed || json.Unmarshal([]byte(out), &got) != nil || strings.Contains(out, "private") ||
			!maps.Equal(got.Invite, map[string]string{"kind": "invite", "application_id": "42", "name": "Arcade"}) ||
			debug != (got.Debug != nil) || debug && got.Debug["game_invite_expires_at"] != "2016-04-30T13:18:25.797Z" {
			t.Fatalf("bot DM with debug=%t: %s", debug, out)
		}
	}
	check(false)
	h.startDebug()
	check(true)
	h.stopDebug()
	check(false)
	for _, tc := range []struct {
		field string
		value any
	}{
		{"flags", 4}, {"flags", "32768"}, {"activity_instance", map[string]any{}},
		{"application_id", "41"}, {"application", "private"}, {"activity", "private"},
		{"activity", json.RawMessage(`{"type":2}`)}, {"application", nil},
	} {
		row := maps.Clone(invite)
		row[tc.field], row["content"] = tc.value, "ordinary"
		h.d.st.lookups[key] = raw(row)
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: dmBot.String(), MessageID: id.String()})
		if failed || !strings.Contains(out, "ordinary") || strings.Contains(out, "game_invite") || strings.Contains(out, "private") || strings.Contains(out, "Arcade") {
			t.Errorf("unexpected projection with %s=%v: %s", tc.field, tc.value, out)
		}
	}
}

func TestGameInviteReference(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	for _, source := range []snowflake.ID{general, dmBot, dmHuman, thPriv} {
		ref := map[string]any{
			"channel_id": source, "id": "900", "application": json.RawMessage(`{"id":"42"}`),
			"activity": json.RawMessage(`{"type":5,"party_id":"private"}`),
		}
		h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 7)] = raw(map[string]any{
			"id": "7", "channel_id": general, "content": "reply",
			"message_reference":  map[string]any{"channel_id": source, "message_id": "900"},
			"referenced_message": ref,
			"message_snapshots":  []any{map[string]any{"message": ref}},
		})
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: general.String(), MessageID: "7"})
		want := 0
		if source == general || source == dmBot {
			want = 1
		}
		if failed || !strings.Contains(out, "reply") || strings.Count(out, "join_request") != want || strings.Contains(out, "private") ||
			strings.Count(out, `"application_id"`) != want {
			t.Errorf("source %s: %s", source, out)
		}
	}
}

func TestStickerOnlyForward(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	msg := json.RawMessage(`{"channel_id":"111","id":"7","content":"",
		"message_reference":{"type":1,"channel_id":"301","message_id":"10"},
		"message_snapshots":[{"message":{"content":"","sticker_items":[],"stickers":[
			{"id":"42","name":"Wave","format_type":2,"description":"private","user":{"username":"private"},"guild_id":"private"}
		]}}]}`)
	h.setDiscord(interactionDiscord{h.d, msg})
	cs := h.session(h.token(Policy{}))
	check := func(tool, out string, visible bool) {
		t.Helper()
		if !strings.Contains(out, `"id":"7"`) || strings.Contains(out, "private") || strings.Contains(out, `"stickers"`) {
			t.Fatalf("%s: %s", tool, out)
		}
		for _, field := range []string{`"sticker_items"`, `"id":"42"`, `"name":"Wave"`, `"format_type":2`, `"message_snapshots"`} {
			if strings.Contains(out, field) != visible {
				t.Errorf("%s: %s visible = %t, want %t in %s", tool, field, !visible, visible, out)
			}
		}
	}
	for _, denied := range []bool{false, true} {
		info := h.d.st.infos[dmBot]
		info.HistoryDenied = denied
		h.d.st.infos[dmBot] = info
		for tool, args := range map[string]any{
			"get_message":     messageIn{ChannelID: "111", MessageID: "7"},
			"read_messages":   readMessagesIn{ChannelID: "111"},
			"search_messages": searchIn{ChannelID: "111", Content: "wave"},
			"list_pins":       pinsIn{ChannelID: "111"},
		} {
			out, failed := callTool(t, cs, tool, args)
			if failed {
				t.Fatalf("%s: %s", tool, out)
			}
			check(tool, out, !denied)
		}
		res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"})
		if err != nil || len(res.Contents) != 1 {
			t.Fatalf("resource: %v, %v", res, err)
		}
		check("resource", res.Contents[0].Text, !denied)
	}
	h.setDiscord(h.d)
	h.d.historyErr = &sdk.NetworkError{Message: "lookup test.invalid"}
	h.d.st.history = map[snowflake.ID][]json.RawMessage{general: {msg}}
	out, failed := callTool(t, cs, "read_messages", readMessagesIn{ChannelID: "111"})
	if failed || !strings.Contains(out, `"source":"cache"`) {
		t.Fatalf("cached history: %s", out)
	}
	check("cache", out, false)
}

func TestStickerPrecedence(t *testing.T) {
	h := newHarness(t)
	h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 7)] = json.RawMessage(`{"id":"7","channel_id":"111",
		"stickers":[{"id":"99","name":"old"}],"sticker_items":[{"id":"11","name":"new","format_type":3}],
		"referenced_message":{"id":"8","channel_id":"111","stickers":[{"id":"42","name":"reply","user":{"id":"private"}}]},
		"message_reference":{"channel_id":"111","message_id":"8"},
		"message_snapshots":[{"message":{"sticker_items":[{"id":"12","name":"forward","format_type":1}]}}]}`)
	out, failed := callTool(t, h.session(h.token(Policy{})), "get_message", messageIn{ChannelID: "111", MessageID: "7"})
	if failed || strings.Count(out, `"sticker_items"`) != 3 || strings.Contains(out, "private") || strings.Contains(out, "old") ||
		!strings.Contains(out, `"name":"new"`) || !strings.Contains(out, `"name":"reply"`) || !strings.Contains(out, `"name":"forward"`) {
		t.Fatal(out)
	}
}

func TestSharedThemeVisibility(t *testing.T) {
	h := newHarness(t)
	theme := json.RawMessage(`{"colors":["000000","abcdef"],"base_theme":0,"base_mix":0,"gradient_angle":360,"owner_id":"private","metadata":{"url":"private"}}`)
	msg := raw(map[string]any{"id": "7", "channel_id": general.String(), "flags": 4, "shared_client_theme": theme, "content": "colors"})
	h.setDiscord(interactionDiscord{h.d, msg})
	cs := h.session(h.token(Policy{}))
	check := func(tool, out string) {
		t.Helper()
		for _, field := range []string{`"colors":["000000","abcdef"]`, `"base_theme":0`, `"base_mix":0`, `"gradient_angle":360`} {
			if !strings.Contains(out, field) || strings.Contains(out, "private") {
				t.Fatalf("%s: unexpected theme: %s", tool, out)
			}
		}
	}
	for tool, args := range map[string]any{
		"get_message":     messageIn{ChannelID: general.String(), MessageID: "7"},
		"read_messages":   readMessagesIn{ChannelID: general.String()},
		"list_pins":       pinsIn{ChannelID: general.String()},
		"search_messages": searchIn{ChannelID: general.String(), Content: "colors"},
	} {
		out, failed := callTool(t, cs, tool, args)
		if failed {
			t.Fatalf("%s: %s", tool, out)
		}
		check(tool, out)
	}
	resource, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"})
	if err != nil || len(resource.Contents) != 1 {
		t.Fatalf("message resource: %v, %v", resource, err)
	}
	check("resource", resource.Contents[0].Text)
	for _, id := range []snowflake.ID{dmBot, dmHuman} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 8)] = raw(map[string]any{
			"id": "8", "channel_id": general.String(), "content": "reply",
			"message_reference":  map[string]string{"channel_id": id.String(), "message_id": "9"},
			"referenced_message": map[string]any{"channel_id": id.String(), "id": "9", "shared_client_theme": theme},
		})
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: general.String(), MessageID: "8"})
		if failed || !strings.Contains(out, "reply") {
			t.Fatalf("reply: %s", out)
		}
		if id == dmBot {
			check("quoted bot message", out)
		} else if strings.Contains(out, "shared_client_theme") || strings.Contains(out, "abcdef") {
			t.Errorf("quoted theme in a denied DM: %s", out)
		}
	}
}

func TestMalformedAndForwardedThemesKeepCaption(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	for _, extra := range []string{
		`"shared_client_theme":false`, `"shared_client_theme":{"colors":["bad"],"base_theme":2,"base_mix":1}`,
		`"shared_client_theme":{"colors":["abcdef"],"base_mix":0}`,
		`"shared_client_theme":{"colors":["abcdef"],"base_theme":0,"base_mix":null}`,
		`"shared_client_theme":{"colors":["abcdef"],"base_theme":0,"base_mix":101}`,
		`"shared_client_theme":{"colors":["abcdef"],"base_theme":0,"base_mix":0,"gradient_angle":"180"}`,
		`"message_reference":{"type":1,"channel_id":"301"},"shared_client_theme":{"colors":["abcdef"],"base_theme":0,"base_mix":0}`,
	} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, dmBot, 7)] = json.RawMessage(`{"id":"7","channel_id":"301","content":"ordinary",` + extra + `}`)
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "301", MessageID: "7"})
		if failed || !strings.Contains(out, "ordinary") || strings.Contains(out, "shared_client_theme") {
			t.Errorf("%s: %s", extra, out)
		}
	}
}

func TestPollVisibility(t *testing.T) {
	h := newHarness(t)
	pollData := json.RawMessage(`{
		"question":{"text":"Which route?","emoji":{"id":null,"name":"sun","user":{"username":"hidden"}}},
		"answers":[
			{"answer_id":1,"poll_media":{"text":"Trail","emoji":{"id":"15","name":"hike","animated":true,"roles":["hidden"]}}},
			{"answer_id":2,"poll_media":{"text":"Road","unknown":"hidden"}}
		],
		"expiry":"2026-12-03T10:00:00Z","allow_multiselect":true,"layout_type":1,
		"results":{"is_finalized":false,"answer_counts":[
			{"id":1,"count":3,"me_voted":true,"voters":["hidden"]},{"id":2,"count":0,"me_voted":false}
		],"user_id":"hidden"},"future_field":"hidden"
	}`)
	msg := raw(map[string]any{"id": "7", "channel_id": general.String(), "poll": pollData})
	h.setDiscord(interactionDiscord{h.d, msg})
	cs := h.session(h.token(Policy{}))
	check := func(source, out string) {
		t.Helper()
		for _, field := range []string{"Which route?", "Trail", "Road", "hike", `"animated":true`, `"count":3`, `"count":0`, `"allow_multiselect":true`, "2026-12-03T10:00:00Z"} {
			if !strings.Contains(out, field) {
				t.Errorf("%s lost %s: %s", source, field, out)
			}
		}
		if strings.Contains(out, "hidden") || strings.Contains(out, "me_voted") || strings.Contains(out, "voters") {
			t.Errorf("%s exposed private poll data: %s", source, out)
		}
	}
	for tool, args := range map[string]any{
		"get_message":     messageIn{ChannelID: general.String(), MessageID: "7"},
		"read_messages":   readMessagesIn{ChannelID: general.String()},
		"list_pins":       pinsIn{ChannelID: general.String()},
		"search_messages": searchIn{ChannelID: general.String(), Content: "route"},
	} {
		out, failed := callTool(t, cs, tool, args)
		if failed {
			t.Fatalf("%s: %s", tool, out)
		}
		check(tool, out)
	}
	resource, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"})
	if err != nil || len(resource.Contents) != 1 {
		t.Fatalf("message resource: %v, %v", resource, err)
	}
	check("message resource", resource.Contents[0].Text)
	for _, id := range []snowflake.ID{dmBot, dmHuman} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 8)] = raw(map[string]any{
			"id": "8", "channel_id": general.String(), "content": "reply",
			"message_reference":  map[string]string{"channel_id": id.String(), "message_id": "9"},
			"referenced_message": map[string]any{"channel_id": id.String(), "id": "9", "poll": pollData},
		})
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: general.String(), MessageID: "8"})
		if failed || !strings.Contains(out, "reply") {
			t.Fatalf("reply: %s", out)
		}
		if id == dmBot {
			check("quoted poll", out)
		} else if strings.Contains(out, "poll") || strings.Contains(out, "Which route?") {
			t.Errorf("quoted poll in a denied DM: %s", out)
		}
	}
}

func TestMalformedPollKeepsMessage(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	for _, data := range []string{`null`, `{"answers":[]}`, `{"answers":[{"answer_id":1}],"results":{"answer_counts":"hidden"}}`} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 7)] = raw(map[string]any{
			"id": "7", "channel_id": general.String(), "content": "announcement", "poll": json.RawMessage(data),
		})
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: general.String(), MessageID: "7"})
		if failed || !strings.Contains(out, "announcement") || strings.Contains(out, `"poll"`) {
			t.Errorf("poll %s: %s", data, out)
		}
	}
}

func TestReferencedMessagesRespectChannelAccess(t *testing.T) {
	h := newHarness(t)
	msg := fakeMessage(general.String(), "1")
	key := lookupKey(sdk.EntityMessage, general, 1010000000000000000)
	args := map[string]any{"channel_id": general.String(), "message_id": msg["id"]}
	for _, tc := range []struct {
		name     string
		source   snowflake.ID
		readable bool
	}{
		{"reply in same channel", general, true},
		{"bot DM", dmBot, true},
		{"human DM", dmHuman, false},
		{"private thread", thPriv, false},
		{"unknown channel", 999, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg["message_reference"] = map[string]any{"channel_id": tc.source.String(), "message_id": "900"}
			msg["referenced_message"] = map[string]any{
				"channel_id": tc.source.String(), "id": "900", "content": "quoted text", "flags": 32768,
				"components": json.RawMessage(`[{"type":10,"content":"quoted block"}]`),
			}
			msg["message_snapshots"] = []any{map[string]any{"message": map[string]any{
				"content": "forwarded text", "flags": 32768,
				"components": json.RawMessage(`[{"type":10,"content":"forwarded block"}]`),
				"stickers":   json.RawMessage(`[{"id":"23","name":"forwarded sticker"}]`),
			}}}
			h.d.st.lookups[key] = raw(msg)
			out, failed := callTool(t, h.session(h.token(Policy{})), "get_message", args)
			if failed || !strings.Contains(out, "hello 1") {
				t.Fatalf("get_message = %s", out)
			}
			if strings.Contains(out, `"components"`) {
				t.Fatalf("raw components in %s", out)
			}
			for _, field := range []string{"quoted text", "forwarded text", "quoted block", "forwarded block", "forwarded sticker", "message_reference"} {
				if strings.Contains(out, field) != tc.readable {
					t.Errorf("%q visibility in %s, want %t", field, out, tc.readable)
				}
			}
		})
	}
}

type interactionDiscord struct {
	*fakeDiscord
	private json.RawMessage
}

func (d interactionDiscord) Request(_ context.Context, method, path string, _ url.Values, _ json.RawMessage) (json.RawMessage, error) {
	public := json.RawMessage(`{"id":"8","channel_id":"111","flags":"4295000064","content":"visible","components":[{"type":10,"content":"public block"}]}`)
	switch {
	case method == "POST":
		return d.private, nil
	case strings.HasSuffix(path, "/search"):
		return raw(map[string]any{"total_results": 2, "messages": [][]json.RawMessage{{d.private}, {public}}}), nil
	case strings.HasSuffix(path, "/pins"):
		return raw(map[string]any{"items": []any{map[string]any{"message": d.private}, map[string]any{"message": public}}}), nil
	}
	return raw([]json.RawMessage{d.private, public}), nil
}

func TestEphemeralMessagesStayPrivate(t *testing.T) {
	checkPrivateMessage(t, json.RawMessage(`{"channel_id":"111","id":"7","flags":"4295000128","content":"personal reply","components":[{"type":10,"content":"personal block"}],"attachments":[{"id":"9","filename":"personal.txt"}]}`))
}

func TestHiddenSuspendedMessagesStayPrivate(t *testing.T) {
	checkPrivateMessage(t, json.RawMessage(`{
		"channel_id":"111","id":"7","flags":131072,"author":{"id":"2","username":"personal"},
		"content":"personal reply","attachments":[{"id":"9","filename":"personal.txt"}]
	}`))
}

func checkPrivateMessage(t *testing.T, personal json.RawMessage) {
	t.Helper()
	h := newHarness(t)
	h.setDiscord(interactionDiscord{h.d, personal})
	h.startDebug()
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Read: Allow, Write: Allow}}}))
	for tool, args := range map[string]any{
		"read_messages":   readMessagesIn{ChannelID: "111"},
		"list_pins":       pinsIn{ChannelID: "111"},
		"search_messages": searchIn{ChannelID: "111", Content: "reply"},
	} {
		out, failed := callTool(t, cs, tool, args)
		if failed || !strings.Contains(out, "visible") || !strings.Contains(out, `"component_text"`) || !strings.Contains(out, "public block") || strings.Contains(out, "personal") || strings.Contains(out, "total_results") {
			t.Errorf("%s returned %s", tool, out)
		}
	}
	resource, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"})
	if err != nil || len(resource.Contents) != 1 || !strings.Contains(resource.Contents[0].Text, "visible") || !strings.Contains(resource.Contents[0].Text, "public block") || strings.Contains(resource.Contents[0].Text, "personal") {
		t.Fatalf("message resource: %v, %v", resource, err)
	}
	for _, source := range []string{"rest", "cache"} {
		if source == "cache" {
			h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 7)] = personal
		}
		for _, tc := range []struct {
			tool string
			args any
		}{
			{"get_message", messageIn{ChannelID: "111", MessageID: "7"}},
			{"debug_inspect_resource", inspectIn{Kind: "message", IDs: []string{"111", "7"}}},
			{"debug_inspect_resource", inspectIn{Kind: "attachment", IDs: []string{"111", "7", "9"}}},
		} {
			if out, failed := callTool(t, cs, tc.tool, tc.args); !failed || !strings.Contains(out, "not found") || strings.Contains(out, "personal") {
				t.Errorf("%s %s returned %s", source, tc.tool, out)
			}
		}
	}
	if out, failed := callTool(t, cs, "send_message", map[string]string{"channel_id": "111", "content": "hello"}); failed || strings.Contains(out, "personal") {
		t.Errorf("send_message returned %s", out)
	}
}

func TestEphemeralReferencesAreNotShared(t *testing.T) {
	checkPrivateReferences(t, 192|1<<15)
}

func TestHiddenSuspendedReferencesAreNotShared(t *testing.T) {
	checkPrivateReferences(t, 131072|1<<15)
}

func checkPrivateReferences(t *testing.T, flags int) {
	t.Helper()
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	private := map[string]any{
		"id": "7", "channel_id": "111", "flags": flags, "content": "personal reply",
		"components": json.RawMessage(`[{"type":10,"content":"personal block"}]`),
		"stickers":   json.RawMessage(`[{"id":"23","name":"personal sticker"}]`),
	}
	for field, value := range map[string]any{
		"referenced_message": private,
		"message_snapshots":  []any{map[string]any{"message": private}},
	} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 8)] = raw(map[string]any{
			"id": "8", "channel_id": "111", "content": "shared",
			"message_reference": map[string]string{"channel_id": "111", "message_id": "7"}, field: value,
		})
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "111", MessageID: "8"})
		if failed || !strings.Contains(out, "shared") || strings.Contains(out, "personal") || strings.Contains(out, "message_reference") {
			t.Errorf("%s: %s", field, out)
		}
	}
}

func TestChannelGrantDoesNotExposeDeniedParent(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{
		general: {Read: Deny}, thPub: {Read: Allow},
	}}))
	for tool, args := range map[string]map[string]string{
		"get_channel":   {"channel_id": thPub.String()},
		"list_channels": {"guild_id": gAlpha.String()},
	} {
		out, failed := callTool(t, cs, tool, args)
		if failed || !strings.Contains(out, "pub-thread") || strings.Contains(out, `"111"`) {
			t.Errorf("%s exposed the parent or hid the granted thread: %s", tool, out)
		}
	}
}

func TestForumTagsRespectBothChannelGrants(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	st := h.d.st
	parent := st.infos[general]
	parent.Type = discord.ChannelGuildForum
	st.infos[general] = parent
	st.lookups[lookupKey(sdk.EntityChannel, general)] = json.RawMessage(`{
		"id":"111","type":15,"name":"ideas","default_forum_layout":2,"default_sort_order":1,"default_tag_setting":"match_all",
		"available_tags":[{"id":"123456789012345678","name":"Investigating","moderated":true,"secret":"omit me"}]
	}`)
	st.lookups[lookupKey(sdk.EntityChannel, thPub)] = json.RawMessage(`{
		"id":"114","type":11,"name":"post","parent_id":"111","applied_tags":["123456789012345678"]
	}`)
	cs := h.session(h.token(Policy{}))
	out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: "111"})
	if failed || !strings.Contains(out, "Investigating") || !strings.Contains(out, "123456789012345678") || strings.Contains(out, "omit me") {
		t.Fatalf("forum tags: %s", out)
	}
	out, failed = callTool(t, cs, "debug_inspect_resource", inspectIn{Kind: "channel", IDs: []string{"111"}})
	if failed || !strings.Contains(out, "Gallery") || !strings.Contains(out, "Creation Time") || !strings.Contains(out, "Match All") ||
		strings.Contains(out, "Investigating") || strings.Contains(out, "123456789012345678") {
		t.Fatalf("scoped forum inspection: %s", out)
	}
	out, failed = callTool(t, cs, "list_threads", threadsIn{ChannelID: "111"})
	if failed || !strings.Contains(out, `"applied_tags"`) || !strings.Contains(out, "123456789012345678") {
		t.Fatalf("forum posts: %s", out)
	}
	postOnly := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Read: Deny}, thPub: {Read: Allow}}}))
	for _, reader := range []*mcp.ClientSession{cs, postOnly} {
		res, err := reader.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/114"})
		if err != nil || len(res.Contents) != 1 || strings.Contains(res.Contents[0].Text, "123456789012345678") != (reader == cs) {
			t.Fatalf("post resource: %+v, %v", res, err)
		}
	}
	out, failed = callTool(t, postOnly, "list_channels", guildIn{GuildID: "100"})
	if failed || !strings.Contains(out, `"post"`) || strings.Contains(out, "Investigating") || strings.Contains(out, "123456789012345678") {
		t.Fatalf("parent tags disclosed: %s", out)
	}
	st.lookups[lookupKey(sdk.EntityChannel, thPub)] = json.RawMessage(`{
		"id":"114","type":11,"name":"post","parent_id":"112","applied_tags":["712"]
	}`)
	out, failed = callTool(t, cs, "get_channel", channelIn{ChannelID: "114"})
	if failed || strings.Contains(out, "applied_tags") || strings.Contains(out, `"112"`) {
		t.Fatalf("mismatched parent: %s", out)
	}
	parent.Type = discord.ChannelGuildText
	st.infos[general] = parent
	out, failed = callTool(t, cs, "list_channels", guildIn{GuildID: "100"})
	if failed || strings.Contains(out, "Investigating") || strings.Contains(out, "123456789012345678") {
		t.Fatalf("stale forum metadata: %s", out)
	}
}

func TestChannelProjectionUsesCurrentRecipients(t *testing.T) {
	h := newHarness(t)
	h.d.st.lookups[lookupKey(sdk.EntityChannel, dmBot)] = json.RawMessage(`{
		"id":"301","type":1,"recipients":[{"id":"2","username":"old-recipient"}]
	}`)
	cs := h.session(h.token(Policy{}))
	for tool, args := range map[string]any{"get_channel": channelIn{ChannelID: "301"}, "list_dms": noInput{}} {
		out, failed := callTool(t, cs, tool, args)
		if failed || !strings.Contains(out, `"username":"bot"`) || strings.Contains(out, "old-recipient") {
			t.Errorf("%s returned stale recipients: %s", tool, out)
		}
	}
}

func TestClosedDMGrantDoesNotFetchHistory(t *testing.T) {
	h := newHarness(t)
	p := Policy{Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow, Write: Allow}}}
	cs := h.session(h.token(p))
	args := channelIn{ChannelID: dmHuman.String()}
	if out, failed := callTool(t, cs, "get_channel", args); failed || !strings.Contains(out, `"username":"human"`) {
		t.Fatalf("explicit DM grant: %s", out)
	}
	delete(h.d.st.infos, dmHuman)
	if out, failed := callTool(t, cs, "list_dms", noInput{}); failed || strings.Contains(out, dmHuman.String()) {
		t.Fatalf("closed DM in list: %s", out)
	}
	for tool, in := range map[string]any{
		"get_channel":   args,
		"read_messages": args,
		"list_pins":     args,
		"send_message":  sendIn{ChannelID: dmHuman.String(), Content: "hello"},
	} {
		if out, failed := callTool(t, cs, tool, in); !failed || out != "channel not found" {
			t.Errorf("%s on a closed DM: %s", tool, out)
		}
	}
	if len(h.d.sent("GET")) != 0 || len(h.d.sent("POST")) != 0 {
		t.Error("closed DM reached Discord")
	}
}

func TestChannelLookupRejectsMismatchedCache(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	h.d.st.lookups[lookupKey(sdk.EntityChannel, general)] = h.d.st.lookups[lookupKey(sdk.EntityChannel, staff)]
	cs := h.session(h.token(Policy{}))
	for tool, args := range map[string]any{
		"get_channel":            channelIn{ChannelID: "111"},
		"debug_inspect_resource": inspectIn{Kind: "channel", IDs: []string{"111"}},
	} {
		if out, failed := callTool(t, cs, tool, args); !failed || out != "channel not found" {
			t.Errorf("%s accepted a mismatched channel: %s", tool, out)
		}
	}
}

func TestCreatedThreadFollowsItsOwnGrant(t *testing.T) {
	h := newHarness(t)
	h.setDiscord(interactionDiscord{h.d, json.RawMessage(`{"id":"900","type":11,"parent_id":"111","name":"new topic","last_message_id":"123456789"}`)})
	for _, tc := range []struct {
		rule    Rule
		visible bool
	}{
		{Rule{Read: Deny}, false},
		{Rule{Read: Allow}, true},
	} {
		cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Allow}, 900: tc.rule}}))
		out, failed := callTool(t, cs, "create_thread", threadIn{ChannelID: "111", Name: "new topic"})
		if failed || strings.Contains(out, "123456789") != tc.visible || strings.Contains(out, "new topic") != tc.visible {
			t.Errorf("thread visible=%v: %s", tc.visible, out)
		}
	}
}

func TestMessageLookupRejectsWrongChannel(t *testing.T) {
	h := newHarness(t)
	msg := fakeMessage(dmHuman.String(), "1")
	msg["content"] = "private conversation"
	h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 1010000000000000000)] = raw(msg)
	out, failed := callTool(t, h.session(h.token(Policy{})), "get_message", map[string]any{
		"channel_id": general.String(), "message_id": msg["id"],
	})
	if !failed || out != "message not found" || len(h.d.sent("GET")) != 0 {
		t.Errorf("mismatched cache entry returned %q with requests %v", out, h.d.sent("GET"))
	}
}

type changingChannel struct {
	*fakeDiscord
	response json.RawMessage
}

func (d changingChannel) Request(context.Context, string, string, url.Values, json.RawMessage) (json.RawMessage, error) {
	info := d.st.infos[general]
	info.Public = false
	d.st.infos[general] = info
	return d.response, nil
}

type restrictedDMResponse struct{ *fakeDiscord }

func (d restrictedDMResponse) Request(context.Context, string, string, url.Values, json.RawMessage) (json.RawMessage, error) {
	info := d.st.infos[dmBot]
	info.PendingRequest, info.HistoryDenied = true, true
	d.st.infos[dmBot] = info
	return json.RawMessage(`[{"id":"7","channel_id":"301","content":"secret","attachments":[{"id":"8","filename":"secret"}]}]`), nil
}

func TestRestrictedDMHistoryAndDebug(t *testing.T) {
	for name, tc := range map[string]struct {
		tool string
		in   any
	}{
		"history":    {"read_messages", readMessagesIn{ChannelID: "301"}},
		"message":    {"get_message", messageIn{ChannelID: "301", MessageID: "7"}},
		"debug":      {"debug_inspect_resource", inspectIn{Kind: "message", IDs: []string{"301", "7"}}},
		"attachment": {"debug_inspect_resource", inspectIn{Kind: "attachment", IDs: []string{"301", "7", "8"}}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.startDebug()
			h.setDiscord(restrictedDMResponse{h.d})
			cs := h.session(h.token(Policy{}))
			if out, failed := callTool(t, cs, tc.tool, tc.in); !failed || out != "channel not found" {
				t.Fatalf("result after access changed: %s", out)
			}
			info := h.d.st.infos[dmBot]
			if !info.HistoryDenied {
				t.Fatal("the request never reached history")
			}
			if out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: "301"}); failed || !strings.Contains(out, `"historyDenied":true`) {
				t.Fatalf("missing details-only access: %s", out)
			}
			h.d.st.lookups[lookupKey(sdk.EntityMessage, dmBot, 7)] = json.RawMessage(`{"id":"7","channel_id":"301","content":"secret"}`)
			if _, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/301/messages"}); err == nil {
				t.Fatal("restricted messages available via the channel resource")
			}
			if out, failed := callTool(t, cs, tc.tool, tc.in); !failed || out != "channel not found" {
				t.Fatalf("cached result while denied: %s", out)
			}
		})
	}
}

func TestChannelBecomesPrivateDuringRead(t *testing.T) {
	for _, tc := range []struct {
		tool     string
		args     any
		response string
	}{
		{"read_messages", readMessagesIn{ChannelID: "111"}, `[{"id":"7","channel_id":"111","content":"secret"}]`},
		{"list_pins", pinsIn{ChannelID: "111"}, `{"items":[{"message":{"id":"7","channel_id":"111","content":"secret"}}]}`},
		{"list_threads", threadsIn{ChannelID: "111", Archived: true}, `{"threads":[],"has_more":true}`},
		{"debug_inspect_resource", inspectIn{Kind: "message", IDs: []string{"111", "7"}}, `[{"id":"7","channel_id":"111","flags":64}]`},
		{"debug_inspect_resource", inspectIn{Kind: "attachment", IDs: []string{"111", "7", "8"}}, `[{"id":"7","channel_id":"111","attachments":[{"id":"8","filename":"secret"}]}]`},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			h := newHarness(t)
			h.setDiscord(changingChannel{h.d, json.RawMessage(tc.response)})
			h.startDebug()
			out, failed := callTool(t, h.session(h.token(Policy{})), tc.tool, tc.args)
			if !failed || out != "channel not found" {
				t.Errorf("result after permission change: %s", out)
			}
		})
	}
}

func TestHistoryMetadataFollowsChannelAccess(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	h.d.st.lookups[lookupKey(sdk.EntityChannel, thPub)] = json.RawMessage(`{
		"id":"114","type":11,"name":"pub-thread","parent_id":"111","guild_id":"100",
		"last_message_id":"123456789","message_count":42,"last_pin_timestamp":"2026-03-01T04:05:06Z"
	}`)
	cs := h.session(h.token(Policy{}))
	for _, denied := range []bool{false, true} {
		parent := h.d.st.infos[general]
		parent.HistoryDenied = denied
		h.d.st.infos[general] = parent
		for tool, args := range map[string]any{
			"get_channel":            channelIn{ChannelID: "114"},
			"list_threads":           threadsIn{ChannelID: "111"},
			"list_channels":          guildIn{GuildID: "100"},
			"debug_inspect_resource": inspectIn{Kind: "channel", IDs: []string{"114"}},
		} {
			out, failed := callTool(t, cs, tool, args)
			if failed || !strings.Contains(out, "pub-thread") || strings.Contains(out, "123456789") == denied ||
				strings.Contains(out, "message_count") == denied || tool == "debug_inspect_resource" && strings.Contains(out, "last_pin_timestamp") == denied {
				t.Errorf("%s with historyDenied=%v: %s", tool, denied, out)
			}
		}
		res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/114"})
		if err != nil || len(res.Contents) != 1 || strings.Contains(res.Contents[0].Text, "123456789") == denied {
			t.Errorf("channel resource with historyDenied=%v: %v, %v", denied, res, err)
		}
	}
}

func TestMessageHistoryDeniedWithVisibleChannel(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	state := h.d.st
	state.lookups[lookupKey(sdk.EntityMessage, general, 7)] = json.RawMessage(`{"id":"7","channel_id":"111","content":"cached"}`)
	info := state.infos[general]
	info.HistoryDenied = true
	state.infos[general] = info
	cs := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow}}}))
	for _, id := range []string{"111", "114"} {
		out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: id})
		if failed || !strings.Contains(out, `"historyDenied"`) {
			t.Fatalf("channel %s should remain visible without history: %s", id, out)
		}
		for tool, args := range map[string]any{
			"get_message":            messageIn{ChannelID: id, MessageID: "7"},
			"read_messages":          readMessagesIn{ChannelID: id},
			"list_pins":              pinsIn{ChannelID: id},
			"search_messages":        searchIn{ChannelID: id, Content: "cached"},
			"debug_inspect_resource": inspectIn{Kind: "message", IDs: []string{id, "7"}},
		} {
			if result, failed := callTool(t, cs, tool, args); !failed || result != "channel not found" {
				t.Errorf("%s(%s) returned %s", tool, id, result)
			}
		}
		if _, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/" + id + "/messages"}); err == nil {
			t.Errorf("read message resource for %s", id)
		}
	}
	if len(h.d.sent("GET")) != 0 {
		t.Fatal("requested restricted history from Discord")
	}
	if _, failed := callTool(t, cs, "search_messages", searchIn{GuildID: "100", Content: "cached"}); failed {
		t.Fatal("other channels should remain searchable")
	}
	requests := h.d.sent("GET")
	if len(requests) != 1 || strings.Join(requests[0].Query["channel_id"], ",") != "112,113" {
		t.Fatalf("search included a restricted channel or thread: %v", requests)
	}
	info.HistoryDenied = false
	state.infos[general] = info
	if out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "111", MessageID: "7"}); failed || !strings.Contains(out, "cached") {
		t.Fatalf("history not restored: %s", out)
	}
}

func (s *fakeState) addExpressions() {
	s.sounds = map[snowflake.ID][]discord.ExpressionSummary{gAlpha: {
		{GuildID: gAlpha, ID: 16, Kind: "sound", Name: "Waves", Available: true},
		{GuildID: gBeta, ID: 9, Kind: "sound", Name: "Other wave"},
		{GuildID: gAlpha, ID: 8, Kind: "sound", Name: "Wave 1", Volume: new(0.0)},
		{GuildID: gAlpha, ID: 5, Kind: "sound", Name: "Beep"},
	}}
	s.expressions = map[snowflake.ID][]discord.ExpressionSummary{gAlpha: {
		{GuildID: gAlpha, ID: 18, Kind: "sticker", Name: "Good Wave", FormatType: 3},
		{GuildID: gBeta, ID: 5, Kind: "emoji", Name: "hidden"},
		{GuildID: gAlpha, ID: 7, Kind: "emoji", Name: "wave", Animated: true, Available: true},
		{GuildID: gAlpha, ID: 12, Kind: "emoji", Name: "ship", Available: true, RoleRestricted: true},
	}}
}

func TestListExpressions(t *testing.T) {
	h := newHarness(t)
	h.d.st.addExpressions()
	defaults := h.session(h.token(Policy{}))
	args := expressionsIn{GuildID: "100", Limit: 2}
	check := func(cs *mcp.ClientSession, next string, debug bool, ids ...string) {
		t.Helper()
		out, failed := callTool(t, cs, "list_expressions", args)
		var page struct {
			Expressions []map[string]any `json:"expressions"`
			NextAfter   string           `json:"next_after"`
		}
		if failed || json.Unmarshal([]byte(out), &page) != nil || page.NextAfter != next || page.Expressions == nil || len(page.Expressions) != len(ids) {
			t.Fatalf("list %+v, want %v and cursor %q: %s", args, ids, next, out)
		}
		for i, row := range page.Expressions {
			if row["id"] != ids[i] || (row["debug"] != nil) != debug || row["guild_id"] != "100" {
				t.Fatalf("item %d: %s", i, out)
			}
			if ids[i] == "8" && (row["kind"] != "sound" || row["volume"] != float64(0) || row["available"] != false) {
				t.Fatalf("muted unavailable sound: %s", out)
			}
			if ids[i] == "18" && (row["format_type"] != float64(3) || row["available"] != false || row["kind"] != "sticker") {
				t.Fatalf("unavailable sticker: %s", out)
			}
		}
	}
	check(defaults, "12", false, "7", "12")
	args.After = "12"
	check(defaults, "", false, "18")
	args.After = "18"
	check(defaults, "", false)
	args.After = "bad"
	if out, failed := callTool(t, defaults, "list_expressions", args); !failed || !strings.Contains(out, "after") {
		t.Fatalf("invalid cursor: %s", out)
	}
	args = expressionsIn{GuildID: "100", Query: "WAV"}
	check(defaults, "", false, "7", "18")
	args.Kind = "emoji"
	check(defaults, "", false, "7")
	args.Kind, args.Limit = "sound", 1
	check(defaults, "8", false, "8")
	args.After = "8"
	check(defaults, "", false, "16")
	args.After = ""
	args.Kind = "sticker"
	grant := h.session(h.token(Policy{DenyByDefault: true, Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow}}}))
	h.startDebug()
	check(grant, "", true, "18")
	args.Kind = "sound"
	check(grant, "8", true, "8")
	denied := func(cs *mcp.ClientSession) {
		t.Helper()
		if out, failed := callTool(t, cs, "list_expressions", args); !failed || out != "server not found" {
			t.Fatalf("expression access outside server grant: %s", out)
		}
	}
	channel := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}, Channels: map[snowflake.ID]Rule{general: {Read: Allow}}}))
	denied(channel)
	args.Kind = "sticker"
	denied(channel)
	h.d.st.unavailable = gAlpha
	denied(grant)
	args.Kind = "sound"
	denied(grant)
	if sent := h.d.sent("GET"); len(sent) != 0 {
		t.Fatalf("expression listing left the cache: %v", sent)
	}
}

func TestServerRoleScopes(t *testing.T) {
	h := newHarness(t)
	const id snowflake.ID = 175928847299117063
	const source = `{"id":"175928847299117063","guild_id":"100","name":"Artists","position":3,"flags":1,"permissions":"8",
		"color":1,"colors":{"primary_color":1,"secondary_color":654321,"tertiary_color":null,"extra":"private-stop"},
		"icon":"private-icon","tags":{"bot_id":"123456789012345678"},"owner_id":"123456789012345678",
		"username":"private-user","debug":{"created":"1990-01-01T00:00:00Z"}}`
	h.d.st.lookups[lookupKey(sdk.EntityRole, gAlpha, id)] = json.RawMessage(source)
	h.d.st.lookups[lookupKey(sdk.EntityGuild, gAlpha)] = json.RawMessage(`{"id":"100","name":"Alpha","roles":[
		{"id":"300000000000000001","name":"Other","position":3},
		{"id":"20","guild_id":"200","name":"private-mismatched"},
		{"id":"40","guild_id":"0","name":"private-malformed"},
		{"id":"bad","name":"private-invalid"},` + source + `]}`)
	server := h.session(h.token(Policy{}))
	channel := h.session(h.token(Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{general: {Read: Allow}}}))
	denied := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}}))
	args := guildIn{GuildID: gAlpha.String()}
	check := func(cs *mcp.ClientSession, full, debug bool) {
		t.Helper()
		out, failed := callTool(t, cs, "get_server", args)
		resource, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://guild/100"})
		if failed || err != nil || len(resource.Contents) != 1 {
			t.Fatalf("server: %s (%v)", out, err)
		}
		for _, result := range []string{out, resource.Contents[0].Text} {
			var got struct {
				Partial bool
				Roles   []struct {
					Name   string
					Colors *roleColors
					Debug  map[string]string
				}
			}
			if json.Unmarshal([]byte(result), &got) != nil || got.Partial == full || strings.Contains(result, "private-") ||
				strings.Contains(result, "123456789012345678") || strings.Contains(result, "1990-") {
				t.Fatalf("unexpected role projection: %s", result)
			}
			if !full {
				if len(got.Roles) != 0 || strings.Contains(result, "Artists") {
					t.Fatalf("partial server exposed roles: %s", result)
				}
				continue
			}
			if len(got.Roles) != 2 || got.Roles[0].Name != "Artists" || got.Roles[0].Colors == nil || got.Roles[0].Colors.Secondary != 654321 {
				t.Fatalf("role order or colors: %s", result)
			}
			if facts := got.Roles[0].Debug; debug && facts["created"] != "2016-04-30T11:18:25.796Z" || !debug && facts != nil {
				t.Fatalf("role creation time with Debug=%t: %s", debug, result)
			}
		}
	}
	check(server, true, false)
	h.startDebug()
	check(server, true, true)
	check(channel, false, false)
	inspect := inspectIn{Kind: "role", IDs: []string{gAlpha.String(), id.String()}}
	out, failed := callTool(t, server, "debug_inspect_resource", inspect)
	if failed || !strings.Contains(out, "IN_PROMPT") || !strings.Contains(out, "ADMINISTRATOR") || strings.Contains(out, "private-") ||
		strings.Contains(out, "123456789012345678") || strings.Contains(out, "654321") || strings.Contains(out, "role_style") {
		t.Fatalf("role report: %s", out)
	}
	for _, restricted := range []*mcp.ClientSession{channel, denied} {
		if result, failed := callTool(t, restricted, "debug_inspect_resource", inspect); !failed || result != "server not found" {
			t.Fatalf("restricted role report: %s", result)
		}
	}
	h.stopDebug()
	check(server, true, false)
}

func TestDebugServerAssetsRequireServerAccess(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	for _, kind := range []sdk.Entity{sdk.EntityEmoji, sdk.EntitySticker} {
		asset := json.RawMessage(`{"id":"123456789012345678","name":"restricted-asset","user_id":"222222222222222222","user":{"username":"private-uploader"},"owner_id":"333333333333333333","format_type":3,"animated":true}`)
		key := lookupKey(kind, 123456789012345678, gAlpha)
		h.d.st.lookups[key] = asset
		args := inspectIn{Kind: string(kind), IDs: []string{"123456789012345678"}}
		for _, tc := range []struct {
			policy Policy
			allow  bool
		}{
			{Policy{}, true},
			{Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}}, false},
			{Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{general: {Read: Allow}}}, false},
			{Policy{DenyByDefault: true, Guilds: map[snowflake.ID]Rule{gBeta: {Read: Allow}}}, false},
			{Policy{DenyByDefault: true, Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow}}}, true},
		} {
			cs := h.session(h.token(tc.policy))
			check := func(allow bool) {
				t.Helper()
				result, failed := callTool(t, cs, "debug_inspect_resource", args)
				if failed == allow || strings.Contains(result, "restricted-asset") != allow {
					t.Errorf("inspect %s with policy %+v, want allowed %t: %s", kind, tc.policy, allow, result)
				}
				if strings.Contains(result, "222222222222222222") || strings.Contains(result, "333333333333333333") || strings.Contains(result, "private-uploader") {
					t.Errorf("exposed linked accounts for %s: %s", kind, result)
				}
				if allow && (kind == sdk.EntitySticker && !strings.Contains(result, "/stickers/123456789012345678.json") ||
					kind == sdk.EntityEmoji && !strings.Contains(result, "/emojis/123456789012345678.gif")) {
					t.Errorf("missing format-specific asset for %s: %s", kind, result)
				}
			}
			check(tc.allow)
			h.d.st.unavailable = gAlpha
			check(false)
			h.d.st.unavailable = 0
			check(tc.allow)
		}
		cs := h.session(h.token(Policy{}))
		for _, invalid := range []string{
			`{"id":"123456789012345678","guild_id":"200","name":"wrong owner"}`,
			`{"id":"7","guild_id":"100","name":"wrong asset"}`,
		} {
			h.d.st.lookups[key] = json.RawMessage(invalid)
			if out, failed := callTool(t, cs, "debug_inspect_resource", args); !failed || out != string(kind)+" not found" {
				t.Fatalf("inconsistent %s: %s", kind, out)
			}
		}
	}
	if sent := h.d.sent("GET"); len(sent) != 0 {
		t.Fatalf("fetched server assets: %v", sent)
	}
}

func TestDebugSoundGrants(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	guild := h.session(h.token(Policy{DenyByDefault: true, Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow}}}))
	channel := h.session(h.token(Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{general: {Read: Allow}}}))
	denied := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}}))
	args := inspectIn{Kind: "sound", IDs: []string{"100", "7"}}
	checkDenied := func(cs *mcp.ClientSession) {
		t.Helper()
		if out, failed := callTool(t, cs, "debug_inspect_resource", args); !failed || out != "sound not found" {
			t.Fatalf("denied sound = %s", out)
		}
	}
	checkDenied(guild)
	key := lookupKey(sdk.EntitySound, gAlpha, 7)
	sound := map[string]any{"guild_id": "100", "sound_id": "7", "name": "Chime", "volume": 0.25, "available": false,
		"user_id": "123456789012345678", "user": map[string]string{"username": "private uploader"},
		"emoji_id": "987654321098765432", "emoji_name": "private emoji", "url": "https://private.example/audio"}
	h.d.st.lookups[key] = raw(sound)
	checkDenied(channel)
	checkDenied(denied)
	out, failed := callTool(t, guild, "debug_inspect_resource", args)
	var report struct {
		Raw map[string]any `json:"raw"`
	}
	want := map[string]any{"guild_id": "100", "sound_id": "7", "name": "Chime", "volume": 0.25, "available": false}
	if failed || json.Unmarshal([]byte(out), &report) != nil || !maps.Equal(report.Raw, want) ||
		!strings.Contains(out, `"primary"`) || strings.Contains(out, "private") || strings.Contains(out, "https:") ||
		strings.Contains(out, "123456789012345678") || strings.Contains(out, "987654321098765432") {
		t.Fatalf("projected sound = %s", out)
	}
	sound["guild_id"] = "200"
	h.d.st.lookups[key] = raw(sound)
	checkDenied(guild)
	sound["guild_id"], sound["sound_id"] = "100", "8"
	h.d.st.lookups[key] = raw(sound)
	checkDenied(guild)
	if sent := h.d.sent("GET"); len(sent) != 0 {
		t.Fatalf("sound inspection fetched data: %v", sent)
	}
}

type expiringSound struct{ *fakeState }

func (st expiringSound) Lookup(kind sdk.Entity, ids ...snowflake.ID) (json.RawMessage, bool) {
	raw, ok := st.fakeState.Lookup(kind, ids...)
	if kind == sdk.EntitySound {
		delete(st.lookups, lookupKey(kind, ids...))
	}
	return raw, ok
}

func TestDebugSoundExpiresDuringInspection(t *testing.T) {
	h := newHarness(t)
	key := lookupKey(sdk.EntitySound, gAlpha, 7)
	h.d.st.lookups[key] = json.RawMessage(`{"guild_id":"100","sound_id":"7","name":"Secret"}`)
	caller := &session{e: h.ext, d: h.d, tok: Token{Policy: withDebug(Policy{})}}
	h.setDiscord(otherState{h.d, expiringSound{h.d.st}})
	h.startDebug()
	out, err := inspectResource(t.Context(), caller, inspectIn{Kind: "sound", IDs: []string{"100", "7"}})
	if h.d.st.lookups[key] != nil || out != nil || err == nil || err.Error() != "sound not found" {
		t.Fatalf("expired sound = %v, %v", out, err)
	}
}

func TestDebugApplicationScope(t *testing.T) {
	t.Run("app", func(t *testing.T) { checkApplicationScope(t, discord.ChannelGuildApp, discord.ChannelGuildVoice) })
	t.Run("voice", func(t *testing.T) { checkApplicationScope(t, discord.ChannelGuildVoice, discord.ChannelGuildApp) })
}

func checkApplicationScope(t *testing.T, kind, otherKind int) {
	t.Helper()
	h := newHarness(t)
	room := sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Type: kind, ApplicationID: 175928847299117063}
	st := h.d.st
	st.infos[lobby] = room
	st.lookups[lookupKey(sdk.EntityChannel, lobby)] = raw(map[string]any{
		"id": lobby, "guild_id": gAlpha, "type": room.Type, "application_id": room.ApplicationID,
	})
	profile := &profileDiscord{fakeDiscord: h.d, response: json.RawMessage(`{
		"id":"175928847299117063","name":"Puzzles","flags_new":"512","is_discoverable":true,
		"max_participants":6,"is_monetized":true,"storefront_available":true,"bot":{"id":"1"},"custom_install_url":"private"}`)}
	h.setDiscord(profile)
	h.startDebug()
	defaults := h.session(h.token(Policy{}))
	private := h.session(h.token(Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{lobby: {Read: Allow}}}))
	args := inspectIn{Kind: "application", IDs: []string{lobby.String(), room.ApplicationID.String()}}
	if out, failed := callTool(t, defaults, "debug_inspect_resource", args); !failed || out != "application not found" {
		t.Fatalf("private room: %q", out)
	}
	for _, ids := range [][]string{{args.IDs[1]}, {args.IDs[0], "1"}, {"111", args.IDs[1]}, {dmBot.String(), args.IDs[1]}} {
		if out, failed := callTool(t, private, "debug_inspect_resource", inspectIn{Kind: "application", IDs: ids}); !failed {
			t.Errorf("unexpected access with %v: %s", ids, out)
		}
	}
	if sent := h.d.sent("GET"); len(sent) != 0 {
		t.Fatalf("denied inspections made requests: %v", sent)
	}
	out, failed := callTool(t, private, "debug_inspect_resource", args)
	if failed || !strings.Contains(out, "CONTEXTLESS_ACTIVITY") || !strings.Contains(out, `"name":"Puzzles"`) ||
		!strings.Contains(out, `"max_participants":6`) || !strings.Contains(out, "2016-04-30") {
		t.Fatalf("scoped app: %s", out)
	}
	for _, field := range []string{"private", "is_monetized", "storefront_available", `"bot"`} {
		if strings.Contains(out, field) {
			t.Errorf("leaked %q in %s", field, out)
		}
	}
	if sent := h.d.sent("GET"); len(sent) != 1 || sent[0].Path != "/applications/175928847299117063/public" {
		t.Fatalf("requests = %v", sent)
	}
	room.Public = true
	client := &fakeDiscord{st: newFakeState()}
	caller := &session{e: h.ext, d: client, tok: Token{AccountID: me, Policy: withDebug(Policy{})}}
	for _, change := range []string{"private", "new app", "other server", "not an app room", "new surface"} {
		client.st.infos[lobby] = room
		called := false
		profile.onRead = func() {
			called = true
			next := room
			switch change {
			case "private":
				next.Public = false
			case "new app":
				next.ApplicationID++
			case "other server":
				next.GuildID = gBeta
			case "not an app room":
				next.Type = discord.ChannelGuildText
			case "new surface":
				next.Type = otherKind
			}
			client.st.infos[lobby] = next
		}
		result, err := inspectResource(sdk.WithLogin(t.Context(), h.d.CurrentLogin()), caller, args)
		if !called || result != nil || err == nil || err.Error() != "application not found" {
			t.Fatalf("%s: request=%v, result=%v, err=%v", change, called, result, err)
		}
	}
}

func TestDebugAppChannelAssignment(t *testing.T) {
	t.Run("app", func(t *testing.T) { checkChannelAssignment(t, discord.ChannelGuildApp, "GUILD_APP (21)") })
	t.Run("voice", func(t *testing.T) { checkChannelAssignment(t, discord.ChannelGuildVoice, "GUILD_VOICE (2)") })
}

func checkChannelAssignment(t *testing.T, kind int, label string) {
	t.Helper()
	h := newHarness(t)
	h.startDebug()
	room := sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Type: kind, ApplicationID: 175928847299117063}
	st := h.d.st
	st.infos[lobby] = room
	key := lookupKey(sdk.EntityChannel, lobby)
	st.lookups[key] = raw(map[string]any{
		"id": lobby, "guild_id": gAlpha, "type": room.Type, "application_id": room.ApplicationID,
		"application": map[string]any{"name": "unapproved metadata"}, "topic": "private topic",
	})
	args := inspectIn{Kind: "channel", IDs: []string{lobby.String()}}
	cs := h.session(h.token(Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{lobby: {Read: Allow}}}))
	out, failed := callTool(t, cs, "debug_inspect_resource", args)
	if failed || !strings.Contains(out, label) || !strings.Contains(out, "2016-04-30T11:18:25.796Z") ||
		strings.Contains(out, "unapproved metadata") || strings.Contains(out, "private topic") {
		t.Fatalf("app projection: %s", out)
	}
	deny := func() {
		t.Helper()
		if out, failed := callTool(t, cs, "debug_inspect_resource", args); !failed || out != "channel not found" {
			t.Fatalf("unexpected app report: %s", out)
		}
	}
	room.ApplicationID++
	st.infos[lobby] = room
	deny()
	delete(st.lookups, key)
	deny()
	if len(h.d.sent("GET")) != 0 {
		t.Fatal("a missing assignment triggered a REST lookup")
	}
}

func TestDebugStageChannelMetadata(t *testing.T) {
	h := newHarness(t)
	st := h.d.st
	room := sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Type: discord.ChannelGuildStageVoice, StageID: 7}
	st.infos[lobby] = room
	st.lookups[lookupKey(sdk.EntityChannel, lobby)] = raw(map[string]any{
		"id": lobby, "guild_id": gAlpha, "type": room.Type, "stage_instance_id": "999",
	})
	policy := Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{lobby: {Read: Allow}}}
	cs := h.session(h.token(policy))
	check := func(want string) {
		t.Helper()
		list, listFailed := callTool(t, cs, "list_channels", guildIn{GuildID: "100"})
		get, getFailed := callTool(t, cs, "get_channel", channelIn{ChannelID: "113"})
		res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/113"})
		if listFailed || getFailed || err != nil || len(res.Contents) != 1 {
			t.Fatalf("stage channel: list=%s get=%s resource error=%v", list, get, err)
		}
		var page struct {
			Channels []json.RawMessage `json:"channels"`
		}
		if json.Unmarshal([]byte(list), &page) != nil || len(page.Channels) != 1 {
			t.Fatalf("expected only the granted Stage channel: %s", list)
		}
		for _, out := range []string{string(page.Channels[0]), get, res.Contents[0].Text} {
			var ch map[string]any
			if json.Unmarshal([]byte(out), &ch) != nil || ch["id"] != "113" {
				t.Fatalf("wrong channel: %s", out)
			}
			if got, ok := ch["stage_instance_id"]; ok != (want != "") || ok && got != want {
				t.Fatalf("want stage_instance_id %q: %s", want, out)
			}
		}
	}
	check("")
	h.startDebug()
	check("7")
	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	policy.Extensions = noDebug
	h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
	check("")
	policy.Extensions = withDebug(Policy{}).Extensions
	h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
	room.StageID = 8
	st.infos[lobby] = room
	check("8")
	room.StageID = 0
	st.infos[lobby] = room
	check("")
}

func TestDebugStageGrants(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	st := h.d.st
	room := sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Type: discord.ChannelGuildStageVoice, StageID: 7, HistoryDenied: true}
	st.infos[lobby] = room
	key := lookupKey(sdk.EntityStage, lobby, 7)
	channel := h.session(h.token(Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{lobby: {Read: Allow}}}))
	defaults := h.session(h.token(Policy{}))
	denied := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow}}, Channels: map[snowflake.ID]Rule{lobby: {Read: Deny}}}))
	args := inspectIn{Kind: "stage", IDs: []string{"113", "7"}}
	checkDenied := func(cs *mcp.ClientSession, in inspectIn) {
		t.Helper()
		if out, failed := callTool(t, cs, "debug_inspect_resource", in); !failed || out != "stage not found" {
			t.Fatalf("denied stage %v = %s", in.IDs, out)
		}
	}
	checkDenied(channel, args)
	stage := map[string]any{
		"id": "7", "guild_id": "100", "channel_id": "113", "privacy_level": 2, "discoverable_disabled": false,
		"topic": "private topic", "participants": []string{"private participant"}, "guild_scheduled_event_id": "123456789012345678",
		"audio": "private audio", "name": "private name",
	}
	st.lookups[key] = raw(stage)
	checkDenied(defaults, args)
	checkDenied(denied, args)
	for _, ids := range [][]string{{"113", "8"}, {"111", "7"}, {"999", "7"}, {"7", "113"}} {
		checkDenied(channel, inspectIn{Kind: "stage", IDs: ids})
	}
	out, failed := callTool(t, channel, "debug_inspect_resource", args)
	var report struct {
		Raw map[string]any `json:"raw"`
	}
	want := map[string]any{"id": "7", "guild_id": "100", "channel_id": "113", "privacy_level": float64(2), "discoverable_disabled": false}
	if failed || json.Unmarshal([]byte(out), &report) != nil || !maps.Equal(report.Raw, want) ||
		!strings.Contains(out, `"primary"`) || strings.Contains(out, "private") || strings.Contains(out, "123456789012345678") {
		t.Fatalf("projected stage = %s", out)
	}
	st.unavailable = gAlpha
	checkDenied(channel, args)
	st.unavailable = 0
	room.ViewDenied = true
	st.infos[lobby] = room
	checkDenied(channel, args)
	room.ViewDenied, room.StageID = false, 8
	st.infos[lobby] = room
	checkDenied(channel, args)
	room.StageID = 7
	st.infos[lobby] = room
	stage["channel_id"] = "111"
	st.lookups[key] = raw(stage)
	checkDenied(channel, args)
	if sent := h.d.sent("GET"); len(sent) != 0 {
		t.Fatalf("stage inspection fetched data: %v", sent)
	}
}

type changingStage struct {
	*fakeState
	change func()
}

func (st *changingStage) Lookup(kind sdk.Entity, ids ...snowflake.ID) (json.RawMessage, bool) {
	if kind == sdk.EntityStage {
		st.change()
	}
	return st.fakeState.Lookup(kind, ids...)
}

func TestDebugStageChangesDuringInspection(t *testing.T) {
	h := newHarness(t)
	room := sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Public: true, Type: discord.ChannelGuildStageVoice, StageID: 7}
	h.d.st.infos[lobby] = room
	h.d.st.lookups[lookupKey(sdk.EntityStage, lobby, 7)] = json.RawMessage(`{"id":"7","guild_id":"100","channel_id":"113"}`)
	service := &changingStage{fakeState: h.d.st}
	h.setDiscord(otherState{h.d, service})
	h.startDebug()
	client := &fakeDiscord{st: newFakeState()}
	caller := &session{e: h.ext, d: client, tok: Token{AccountID: me, Policy: withDebug(Policy{})}}
	for _, change := range []string{"ended", "replaced", "private"} {
		client.st.infos[lobby] = room
		service.change = func() {
			next := room
			switch change {
			case "ended":
				next.StageID = 0
			case "replaced":
				next.StageID++
			case "private":
				next.Public = false
			}
			client.st.infos[lobby] = next
		}
		out, err := inspectResource(sdk.WithLogin(t.Context(), h.d.CurrentLogin()), caller, inspectIn{Kind: "stage", IDs: []string{"113", "7"}})
		if client.st.infos[lobby].StageID == room.StageID && client.st.infos[lobby].Public {
			t.Fatalf("inspection never reached the %s transition", change)
		}
		if out != nil || err == nil || err.Error() != "stage not found" {
			t.Fatalf("%s stage = %v, %v", change, out, err)
		}
	}
	cs := h.session(h.token(Policy{}))
	service.change = func() { h.setDiscord(alternateAccount()) }
	out, failed := callTool(t, cs, "debug_inspect_resource", inspectIn{Kind: "stage", IDs: []string{"113", "7"}})
	if !failed || strings.Contains(out, `"raw"`) {
		t.Fatalf("stage report survived an account switch: %s", out)
	}
}

func TestListEvents(t *testing.T) {
	h := newHarness(t)
	st := h.d.st
	st.infos[lobby] = sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Public: true, Type: discord.ChannelGuildStageVoice}
	st.infos[staff] = sdk.ChannelInfo{ID: staff, GuildID: gAlpha, Type: discord.ChannelGuildVoice}
	add := func(id snowflake.ID, fields string) {
		st.lookups[lookupKey(sdk.EntityEvent, gAlpha, id)] = json.RawMessage(`{"id":"` + id.String() + `","guild_id":"100","description":"secret","creator":{"email":"secret"},"entity_metadata":{"location":"secret"},"user_ids":["secret"],"user_count":71,` + fields + `}`)
	}
	add(7, `"name":"Concert","channel_id":"113","entity_type":1,"status":2,"scheduled_start_time":"2032-02-01T04:00:00Z"`)
	add(8, `"name":"Team","channel_id":"112","entity_type":2,"status":1,"scheduled_start_time":"2032-02-01T00:00:00Z"`)
	add(9, `"name":"Meet","channel_id":null,"entity_type":3,"status":1,"scheduled_start_time":"2032-02-01T03:00:00+02:00","scheduled_end_time":"2032-02-01T02:00:00Z","recurrence_rule":{"frequency":2},"guild_scheduled_event_exceptions":[{"note":"secret"}]`)
	add(10, `"name":"Game","entity_type":3,"status":1,"scheduled_start_time":"2032-02-01T01:30:00Z"`)
	add(11, `"name":"secret","channel_id":"111","entity_type":1,"status":1,"scheduled_start_time":"2032-02-01T00:00:00Z"`)
	add(12, `"name":"secret","channel_id":"211","entity_type":2,"status":1,"scheduled_start_time":"2032-02-01T00:00:00Z"`)
	st.infos[betaChat] = sdk.ChannelInfo{ID: betaChat, GuildID: gBeta, Public: true, Type: discord.ChannelGuildVoice}
	defaults := h.session(h.token(Policy{}))
	if !slices.Contains(toolNames(t, defaults), "list_events") {
		t.Fatal("event discovery requires Debug")
	}
	args := guildIn{GuildID: "100"}
	check := func(cs *mcp.ClientSession, debug bool, ids ...string) {
		t.Helper()
		out, failed := callTool(t, cs, "list_events", args)
		var response struct {
			Events []map[string]any `json:"events"`
		}
		if failed || json.Unmarshal([]byte(out), &response) != nil || response.Events == nil || len(response.Events) != len(ids) || strings.Contains(out, "secret") || strings.Contains(out, "user_count") {
			t.Fatalf("event list for %v: %s", ids, out)
		}
		for i, row := range response.Events {
			if row["id"] != ids[i] || (row["debug"] != nil) != debug {
				t.Fatalf("event order or Debug projection: %s", out)
			}
			if ids[i] == "9" && (row["recurring"] != true || row["channel_id"] != nil || row["scheduled_end_time"] != "2032-02-01T02:00:00Z") {
				t.Fatalf("external series metadata: %s", out)
			}
		}
	}
	check(defaults, false, "7", "9", "10")
	private := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{staff: {Read: Allow}, lobby: {Read: Deny}}}))
	check(private, false, "8", "9", "10")
	noGuild := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}, Channels: map[snowflake.ID]Rule{lobby: {Read: Allow}}}))
	if out, failed := callTool(t, noGuild, "list_events", args); !failed || out != "server not found" {
		t.Fatalf("room-only grant exposed a server schedule: %s", out)
	}
	room := st.infos[staff]
	room.ViewDenied = true
	st.infos[staff] = room
	check(private, false, "9", "10")
	h.startDebug()
	check(defaults, true, "7", "9", "10")
	delete(st.lookups, lookupKey(sdk.EntityEvent, gAlpha, 7))
	check(defaults, true, "9", "10")
	st.unavailable = gAlpha
	if out, failed := callTool(t, defaults, "list_events", args); !failed || out != "server not found" {
		t.Fatalf("unavailable server leaked its schedule: %s", out)
	}
	if sent := h.d.sent("GET"); len(sent) != 0 {
		t.Fatalf("event discovery left the cache: %v", sent)
	}
}

func TestDebugScheduledEventGrants(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	st := h.d.st
	st.infos[lobby] = sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Public: true, Type: discord.ChannelGuildStageVoice}
	st.infos[staff] = sdk.ChannelInfo{ID: staff, GuildID: gAlpha, Type: discord.ChannelGuildVoice}
	defaults := h.session(h.token(Policy{}))
	private := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{staff: {Read: Allow}}}))
	noGuild := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}, Channels: map[snowflake.ID]Rule{lobby: {Read: Allow}}}))
	key := lookupKey(sdk.EntityEvent, gAlpha, 7)
	args := inspectIn{Kind: "event", IDs: []string{"100", "7"}}
	check := func(cs *mcp.ClientSession, allow bool) {
		t.Helper()
		out, failed := callTool(t, cs, "debug_inspect_resource", args)
		if !allow {
			if !failed || out != "event not found" {
				t.Fatalf("denied event = %s", out)
			}
			return
		}
		if failed || !strings.Contains(out, "Book club") || !strings.Contains(out, `"primary"`) ||
			!strings.Contains(out, "scheduled_start_time") || strings.Contains(out, "private") {
			t.Fatalf("projected event = %s", out)
		}
	}
	check(defaults, false)
	event := map[string]any{"id": "7", "guild_id": "100", "status": 1, "entity_type": 1, "channel_id": "113",
		"name": "Book club", "scheduled_start_time": "2032-01-02T03:04:05Z", "description": "private topic",
		"creator": map[string]string{"email": "private@example.org"}, "entity_metadata": map[string]string{"location": "private address"}}
	st.lookups[key] = raw(event)
	check(defaults, true)
	check(noGuild, false)
	event["entity_type"], event["channel_id"] = 2, "112"
	st.lookups[key] = raw(event)
	check(defaults, false)
	check(private, true)
	room := st.infos[staff]
	room.ViewDenied = true
	st.infos[staff] = room
	check(private, false)
	event["channel_id"] = nil
	st.lookups[key] = raw(event)
	check(defaults, false)
	event["entity_type"] = 3
	st.lookups[key] = raw(event)
	check(defaults, true)
	check(noGuild, false)
	event["guild_id"] = "200"
	st.lookups[key] = raw(event)
	check(defaults, false)
	if sent := h.d.sent("GET"); len(sent) != 0 {
		t.Fatalf("event inspection fetched other events: %v", sent)
	}
}

type movingEvent struct {
	*fakeState
	public json.RawMessage
}

func (st *movingEvent) ChannelInfo(id snowflake.ID) (sdk.ChannelInfo, bool) {
	key := lookupKey(sdk.EntityEvent, gAlpha, 7)
	switch id {
	case lobby:
		st.lookups[key] = json.RawMessage(`{"id":"7","guild_id":"100","entity_type":2,"status":1,"channel_id":"112","name":"Secret"}`)
	case staff:
		st.lookups[key] = st.public
	}
	return st.fakeState.ChannelInfo(id)
}

func TestDebugEventMovesDuringInspection(t *testing.T) {
	h := newHarness(t)
	st := &movingEvent{fakeState: h.d.st}
	st.infos[lobby] = sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Public: true, Type: discord.ChannelGuildVoice}
	st.infos[staff] = sdk.ChannelInfo{ID: staff, GuildID: gAlpha, Type: discord.ChannelGuildVoice}
	st.public = json.RawMessage(`{"id":"7","guild_id":"100","entity_type":2,"status":1,"channel_id":"113","name":"Public","scheduled_start_time":"2032-02-01T01:30:00Z"}`)
	st.lookups[lookupKey(sdk.EntityEvent, gAlpha, 7)] = st.public
	h.setDiscord(otherState{h.d, st})
	h.startDebug()
	cs := h.session(h.token(Policy{}))
	out, failed := callTool(t, cs, "debug_inspect_resource", inspectIn{Kind: "event", IDs: []string{"100", "7"}})
	if !failed || out != "event not found" {
		t.Fatalf("inspection followed a temporary move into a private channel: %s", out)
	}
	st.lookups[lookupKey(sdk.EntityEvent, gAlpha, 7)] = st.public
	out, failed = callTool(t, cs, "list_events", guildIn{GuildID: "100"})
	var response struct {
		Events []json.RawMessage `json:"events"`
	}
	if failed || json.Unmarshal([]byte(out), &response) != nil || response.Events == nil || len(response.Events) != 0 {
		t.Fatalf("listed event after a move during its room check: %s", out)
	}
}

func TestDebugMessageRequiresExactSource(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	h.d.st.lookups[lookupKey(sdk.EntityMessage, general, 7)] = json.RawMessage(`{"id":"7","channel_id":"300","flags":64}`)
	out, failed := callTool(t, h.session(h.token(Policy{})), "debug_inspect_resource", inspectIn{Kind: "message", IDs: []string{"111", "7"}})
	if !failed || strings.Contains(out, "300") {
		t.Fatalf("cross-channel inspection: %s", out)
	}
}

func TestAttachmentMetadata(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	h.d.st.lookups[lookupKey(sdk.EntityMessage, dmBot, 7)] = json.RawMessage(`{
		"id":"7","channel_id":"301","content":"caption","attachments":[
			{"id":"175928847299117063","filename":"demo.mp4","size":"4294967296","width":1920,"height":1080,
			 "content_type":"video/mp4","duration_secs":1.25,"description":"demo","url":"original",
			 "waveform":"private","clip_participants":[{"id":"private"}],"proxy_url":"private","placeholder":"private",
			 "debug":{"created":"private"}},
			{"id":"9","filename":"private","size":"bad"},
			{"id":"invalid","filename":"private"},
			{"id":"10","filename":"private","duration_secs":-2},
			{"id":11,"filename":"voice.ogg","size":91,"duration_secs":0.75,"width":null,"height":null}
		],"message_reference":{"channel_id":"301","message_id":"6"},
		"referenced_message":{"id":"6","channel_id":"301","content":"quoted","attachments":[{"id":"5","filename":"private","size":"4294967297"}]}
	}`)
	check := func(debug bool) {
		t.Helper()
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "301", MessageID: "7"})
		var msg struct {
			Attachments []map[string]any `json:"attachments"`
		}
		if failed || json.Unmarshal([]byte(out), &msg) != nil || len(msg.Attachments) != 2 || !strings.Contains(out, "caption") ||
			!strings.Contains(out, "quoted") || strings.Contains(out, "private") {
			t.Fatal(out)
		}
		video, audio := msg.Attachments[0], msg.Attachments[1]
		if video["size"] != float64(4294967296) || video["width"] != float64(1920) || video["height"] != float64(1080) ||
			video["duration_secs"] != 1.25 || video["url"] != "original" || audio["id"] != "11" || audio["duration_secs"] != 0.75 || audio["height"] != nil {
			t.Fatalf("media metadata: %s", out)
		}
		stamp, dated := video["debug"].(map[string]any)
		if dated != debug || dated && stamp["created"] != "2016-04-30T11:18:25.796Z" || !debug && strings.Contains(out, `"debug"`) {
			t.Fatalf("attachment Debug enabled=%t: %s", debug, out)
		}
	}
	check(false)
	h.startDebug()
	check(true)
	h.stopDebug()
	check(false)
}

func TestBotDMComponentAttachments(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	key := lookupKey(sdk.EntityMessage, dmBot, 7)
	const files = `[
		{"id":"21","filename":"chart.png","url":"https://cdn.discordapp.com/chart.png"},
		{"id":"22","filename":"guide.pdf","url":"guide-link"},
		{"id":"23","filename":"icon.png","url":"icon-link"},
		{"id":"24","filename":"badge.png","url":"badge-link"},
		{"id":"25","filename":"photo.png","url":"photo-link"},
		{"id":"26","filename":"private-container"},
		{"id":"27","filename":"private-photo"},
		{"id":"28","filename":"private-panel"},
		{"id":"29","filename":"private-icon"},
		{"id":"30","filename":"private-unreferenced"},
		{"id":"31","filename":"private-marked","flags":16},
		{"id":"32","filename":"private-media"}
	]`
	const components = `[
		{"type":10,"content":"Release"},
		{"type":17,"components":[{"type":12,"items":[
			{"media":{"url":"https://cdn.discordapp.com/chart.png"}},
			{"media":{"url":"attachment://27"},"spoiler":true},
			{"media":{"url":"attachment://32","flags":"128"}},42
		]}]},
		{"type":17,"spoiler":true,"components":[{"type":13,"file":{"url":"attachment://26"}}]},
		{"type":24,"items":[
			{"components":[{"type":13,"file":{"url":"attachment://guide.pdf"}}]},
			{"spoiler":true,"components":[{"type":13,"file":{"url":"attachment://28"}}]}
		]},
		{"type":9,"accessory":{"type":11,"media":{"url":"attachment://23"}}},
		{"type":29,"leading_accessory":{"type":11,"media":{"url":"attachment://24"}},
		 "trailing_accessory":{"type":11,"spoiler":true,"media":{"url":"attachment://29"}}},
		{"type":11,"media":{"url":"attachment://25"}},
		{"type":13,"file":{"url":"attachment://31"}},
		{"type":1,"components":[{"type":13,"file":{"url":"attachment://30"}}]}
	]`
	for _, forward := range []bool{false, true} {
		body := `"flags":"32768","components":` + components + `,"attachments":` + files
		if forward {
			body = `"message_reference":{"type":1,"channel_id":"301"},"message_snapshots":[{"message":{` + body + `}}]`
		}
		h.d.st.lookups[key] = json.RawMessage(`{"channel_id":"301","id":"7",` + body + `}`)
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "301", MessageID: "7"})
		if failed || strings.Contains(out, "private") || strings.Contains(out, "attachment://") || strings.Count(out, `"filename"`) != 5 {
			t.Fatalf("forward=%t: %s", forward, out)
		}
		for _, name := range []string{"Release", "chart.png", "guide.pdf", "icon.png", "badge.png", "photo.png"} {
			if !strings.Contains(out, name) {
				t.Errorf("forward=%t: missing %s: %s", forward, name, out)
			}
		}
	}
}

func TestAttachmentWarnings(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	cs := h.session(h.token(Policy{}))
	for _, data := range []string{
		`"flags":2`, `"flags":8`, `"flags":"4294967312"`, `"flags":64`, `"flags":128`,
		`"ephemeral":true`, `"is_spoiler":true`, `"flags":"bad"`,
	} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, dmBot, 7)] = json.RawMessage(`{
			"id":"7","channel_id":"301","content":"ordinary","attachments":[
				{"id":"175928847299117063","filename":"private.png","description":"private","url":"private",` + data + `},
				{"id":"33","filename":"SPOILER_private.png","url":"private"},
				{"id":"34","filename":"allowed.gif","flags":37,"url":"public"}]}`)
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "301", MessageID: "7"})
		if failed || strings.Contains(out, "private") || strings.Contains(out, "2016-04-30") || strings.Contains(out, "175928847299117063") ||
			!strings.Contains(out, "ordinary") || !strings.Contains(out, "allowed.gif") || !strings.Contains(out, "public") {
			t.Fatalf("%s: %s", data, out)
		}
	}
}

func TestAttachmentDownloadPolicy(t *testing.T) {
	h := newHarness(t)
	msg := json.RawMessage(`{"channel_id":"111","id":"7","content":"caption",
		"attachments":[{"id":"44","filename":"own.png","size":"27","url":"own-link"},
			{"id":"45","filename":"private","url":"private","flags":8}],
		"embeds":[{"type":"rich","title":"Current card","url":"https://example.org/direct","image":{"url":"https://example.org/direct"},
			"provider":{"name":"Site","url":"https://example.org/direct"},"author":{"name":"Writer","url":"https://example.org/direct"}}],
		"message_reference":{"type":1,"channel_id":"301","message_id":"10"},
		"message_snapshots":[{"message":{"attachments":[
			{"id":"175928847299117063","filename":"forward.png","size":"32","url":"source-link","proxy_url":"private"},
			{"id":"46","filename":"private","description":"private","flags":"64"}
		],"embeds":[{"type":"rich","title":"Forwarded card","image":{"url":"https://example.org/original"}},{"type":"gift","url":"private"}]}},
		{"message":{"flags":4,"embeds":[{"type":"rich","title":"private"}]}}]}`)
	h.setDiscord(interactionDiscord{h.d, msg})
	h.startDebug()
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Allow}}}))
	for _, tc := range []struct{ destination, source, denied bool }{
		{}, {source: true}, {destination: true}, {denied: true},
	} {
		dest, src := h.d.st.infos[general], h.d.st.infos[dmBot]
		dest.DownloadsHidden, src.DownloadsHidden, src.HistoryDenied = tc.destination, tc.source, tc.denied
		h.d.st.infos[general], h.d.st.infos[dmBot] = dest, src
		check := func(name, text string) {
			t.Helper()
			if !strings.Contains(text, "caption") || !strings.Contains(text, "own.png") || strings.Contains(text, "private") ||
				strings.Contains(text, "own-link") == tc.destination || strings.Contains(text, "forward.png") == tc.denied ||
				strings.Contains(text, "source-link") == (tc.destination || tc.source || tc.denied) ||
				!strings.Contains(text, "Current card") || strings.Contains(text, "example.org/direct") == tc.destination ||
				strings.Contains(text, "Forwarded card") == tc.denied || strings.Contains(text, "example.org/original") == (tc.destination || tc.source || tc.denied) ||
				strings.Contains(text, "2016-04-30T11:18:25.796Z") == tc.denied {
				t.Fatalf("%s %+v: %s", name, tc, text)
			}
		}
		for tool, args := range map[string]any{
			"get_message":     messageIn{ChannelID: "111", MessageID: "7"},
			"read_messages":   readMessagesIn{ChannelID: "111"},
			"search_messages": searchIn{ChannelID: "111", Content: "caption"},
			"list_pins":       pinsIn{ChannelID: "111"},
			"send_message":    sendIn{ChannelID: "111", Content: "caption"},
		} {
			out, failed := callTool(t, cs, tool, args)
			if failed {
				t.Fatalf("%s: %s", tool, out)
			}
			check(tool, out)
		}
		res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"})
		if err != nil || len(res.Contents) != 1 {
			t.Fatalf("resource: %v, %v", res, err)
		}
		check("resource", res.Contents[0].Text)
	}
}

func TestDebugAttachmentGrants(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	defaults := h.session(h.token(Policy{}))
	custom := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow}, general: {Read: Deny}}}))
	for _, id := range []snowflake.ID{general, staff, dmHuman, dmBot, groupDM} {
		h.d.st.lookups[lookupKey(sdk.EntityMessage, id, 7)] = raw(map[string]any{
			"id": "7", "channel_id": id, "content": "private text",
			"attachments": []any{
				map[string]string{"id": "9", "filename": "private sibling"},
				map[string]any{"id": "8", "filename": "x.png", "size": 20, "flags": 8, "url": "private signature",
					"proxy_url": "private proxy", "waveform": "private audio", "description": "private alt", "clip_participants": []string{"private participant"}},
			},
		})
	}
	check := func(cs *mcp.ClientSession, id snowflake.ID, allow bool) {
		t.Helper()
		out, failed := callTool(t, cs, "debug_inspect_resource", inspectIn{Kind: "attachment", IDs: []string{id.String(), "7", "8"}})
		if !allow {
			if !failed || out != "channel not found" {
				t.Fatalf("denied channel %s: %s", id, out)
			}
			return
		}
		if failed || !strings.Contains(out, "x.png") || !strings.Contains(out, "IS_SPOILER") ||
			!strings.Contains(out, `"primary"`) || strings.Contains(out, "private") {
			t.Fatalf("attachment in %s: %s", id, out)
		}
	}
	check(defaults, general, true)
	check(defaults, dmBot, true)
	check(defaults, staff, false)
	check(defaults, dmHuman, false)
	check(defaults, groupDM, false)
	check(custom, dmHuman, true)
	check(custom, general, false)
	info := h.d.st.infos[general]
	info.HistoryDenied = true
	h.d.st.infos[general] = info
	check(defaults, general, false)
}

func TestApplicationAnswersStayOutOfServerTools(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	h.d.st.lookups[lookupKey(sdk.EntityGuild, gAlpha)] = json.RawMessage(`{
		"id":"100","name":"Alpha","guild_join_requests":[{"form_responses":[{"response":"secret answer"}]}],
		"rejection_reason":"secret reason","form_fields":[{"response":"secret response"}]}`)
	cs := h.session(h.token(Policy{}))
	for name, args := range map[string]any{
		"get_server":             guildIn{GuildID: gAlpha.String()},
		"debug_inspect_resource": inspectIn{Kind: "guild", IDs: []string{gAlpha.String()}},
	} {
		out, failed := callTool(t, cs, name, args)
		if failed || !strings.Contains(out, "Alpha") || strings.Contains(out, "secret") {
			t.Errorf("%s = %s", name, out)
		}
	}
}

func TestDebugAccessDoesNotExposeLinkedObjects(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	h.d.st.lookups[lookupKey(sdk.EntityUser, me)] = raw(map[string]any{
		"id": me.String(), "username": "me", "email": "private@example.org", "phone": "private-phone", "public_flags": 64,
		"restricted_schedule": map[string]any{"rules": []any{map[string]any{"rule_id": "private-downtime", "label": "private bedtime"}}},
		"entitlements":        []any{map[string]any{"id": "456", "payment_id": "private-payment"}},
		"draft_skus":          []any{map[string]string{"name": "unpublished-item"}},
	})
	h.d.st.lookups[lookupKey(sdk.EntityGuild, gAlpha)] = raw(map[string]any{
		"id": gAlpha.String(), "name": "Alpha", "channels": []any{map[string]string{"id": staff.String(), "name": "staff-only"}},
	})
	cs := h.session(h.token(Policy{}))
	for kind, id := range map[string]snowflake.ID{"user": me, "guild": gAlpha} {
		out, failed := callTool(t, cs, "debug_inspect_resource", map[string]any{"kind": kind, "ids": []string{id.String()}})
		if failed || !strings.Contains(out, `"primary"`) || kind == "user" && !strings.Contains(out, "public_flags") {
			t.Fatalf("inspect_resource(%s) = %s", kind, out)
		}
		for _, denied := range []string{"private@example.org", "private-phone", "private-downtime", "private bedtime", "restricted_schedule", "staff-only", "channels[0]", `"computed"`, "private-payment", "entitlements", "unpublished-item", "draft_skus"} {
			if strings.Contains(out, denied) {
				t.Errorf("inspect_resource(%s) exposed %q", kind, denied)
			}
		}
	}
}

func TestApprovalCannotOutliveTokenGrant(t *testing.T) {
	for _, action := range []string{"revoke", "narrow", "actions", "reauthenticate"} {
		t.Run(action, func(t *testing.T) {
			h := newHarness(t)
			secret := h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Ask}}})
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.url(), nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Authorization", "Bearer "+secret)
			_, caller, err := h.ext.authenticate(r)
			if err != nil || caller == nil {
				t.Fatalf("authenticate: %v", err)
			}
			in := sendIn{ChannelID: general.String(), Content: "pending"}
			if _, err := sendMessage(t.Context(), caller, in); err != nil {
				t.Fatal(err)
			}
			pending := h.ext.broker.Pending("")
			if len(pending) != 1 {
				t.Fatalf("pending approvals = %d, want one", len(pending))
			}
			switch action {
			case "revoke":
				h.call("tokens.revoke", map[string]string{"id": caller.tok.ID})
			case "narrow":
				h.call("tokens.update", map[string]any{"id": caller.tok.ID, "policy": Policy{}})
			case "actions":
				p := caller.tok.Policy
				p.Actions = only("add_reaction")
				h.call("tokens.update", updateArgs{ID: caller.tok.ID, Policy: &p})
			case "reauthenticate":
				h.d.rotateLogin()
				h.publish("discord.dispatch.AUTH_SESSION_CHANGE")
				if caller.tok.grant.ctx.Err() == nil {
					t.Fatal("pending approval survived a new login session")
				}
			}
			h.call("approvals.decide", map[string]any{"id": pending[0].ID, "approve": true})
			if _, err := sendMessage(t.Context(), caller, in); err == nil || len(h.d.sent("POST")) != 0 {
				t.Fatalf("write under stale grant: %v", err)
			}
		})
	}
}

func TestScopedSettingsViaToolAndResource(t *testing.T) {
	h := newHarness(t)
	h.d.st.settings = []byte(`{
		"guildFolders":{"folders":[{"guildIds":["100","200"]}],"guildPositions":["100","200"]},
		"privacy":{
			"restrictedGuildIds":["200"],"messageRequestRestrictedGuildIds":["100","200"],
			"activityRestrictedGuildIds":["200"],"activityJoiningRestrictedGuildIds":["200"]
		},
		"guilds":{"guilds":{"100":{"channels":{"111":{},"112":{}},"joinSound":{"guildId":"200"}},"200":{}}},
		"favorites":{"favoriteChannels":{
			"300":{"nickname":"human conversation"},"301":{"nickname":"helper bot","parentId":"910"},
			"302":{"nickname":"private group"},"910":{"type":"CATEGORY","nickname":"my folder"},
			"111":{"nickname":"public favorite","parentId":"112"},"112":{"nickname":"staff room"}
		}},
		"textAndImages":{"emojiPickerCollapsedSections":["recent","100","200"]},
		"audioContextSettings":{"user":{"3":{"volume":0.5},"4":{"volume":0.8}}},
		"broadcast":{"allowedGuildIds":["200"],"allowedUserIds":["3","4"]}
	}`)
	cs := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gBeta: {Read: Deny}}}))
	out, failed := callTool(t, cs, "get_settings", map[string]any{})
	if failed {
		t.Fatal(out)
	}
	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://settings"})
	if err != nil || len(res.Contents) != 1 {
		t.Fatalf("read settings resource: %v, %v", res, err)
	}
	for _, text := range []string{out, res.Contents[0].Text} {
		for _, denied := range []string{`"200"`, `"112"`, `"300"`, `"302"`, `"4"`, "human conversation", "staff room", "private group"} {
			if strings.Contains(text, denied) {
				t.Errorf("settings exposed %s: %s", denied, text)
			}
		}
		for _, allowed := range []string{`"100"`, `"111"`, `"3"`, "public favorite", "recent", "helper bot", "my folder"} {
			if !strings.Contains(text, allowed) {
				t.Errorf("settings missing %s: %s", allowed, text)
			}
		}
	}
}

func TestAudioSettingsFollowUserAccess(t *testing.T) {
	h := newHarness(t)
	delete(h.d.st.lookups, lookupKey(sdk.EntityMember, gAlpha, human))
	h.d.st.settings = json.RawMessage(`{"audioContextSettings":{
		"user":{"2":{"soundboardMuted":true,"modifiedAt":"1710000000000"},"3":{"volume":40}},
		"stream":{"2":{"muted":true},"4":{"volume":50}}
	}}`)
	cs := h.session(h.token(Policy{}))
	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	read := func(humanVisible bool) {
		t.Helper()
		out, failed := callTool(t, cs, "get_settings", noInput{})
		if failed {
			t.Fatal(out)
		}
		res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://settings"})
		if err != nil || len(res.Contents) != 1 {
			t.Fatalf("read settings: %v, %v", res, err)
		}
		for _, text := range []string{out, res.Contents[0].Text} {
			var reply struct {
				User struct {
					Audio struct {
						User, Stream map[string]struct {
							SoundboardMuted, Muted bool
							ModifiedAt             string
							Volume                 float64
						}
					} `json:"audioContextSettings"`
				} `json:"user_settings"`
			}
			if err := json.Unmarshal([]byte(text), &reply); err != nil {
				t.Fatal(err)
			}
			audio := reply.User.Audio
			caller, ok := audio.User["2"]
			stream, shared := audio.Stream["2"]
			if ok != humanVisible || shared != humanVisible || audio.User["3"].Volume != 40 ||
				humanVisible && (!caller.SoundboardMuted || caller.ModifiedAt != "1710000000000" || !stream.Muted) {
				t.Errorf("caller visible=%v: %s", humanVisible, text)
			}
			if _, leaked := audio.Stream["4"]; leaked {
				t.Errorf("exposed group call settings: %s", text)
			}
		}
	}
	read(false)
	h.call("tokens.update", map[string]any{"id": id, "policy": Policy{Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow}}}})
	read(true)
	h.call("tokens.update", map[string]any{"id": id, "policy": Policy{}})
	read(false)
}

func TestAudioSettingsApprovalScope(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Ask}}}))
	in := settingsIn{UserSettings: map[string]any{"audio_context_settings": map[string]any{"user": map[string]any{}}}}
	h.d.st.settings = json.RawMessage(`{"audioContextSettings":{"user":{"4":{"soundboardMuted":true}}}}`)
	for _, edit := range []settingsIn{
		in,
		{UserSettings: map[string]any{"versions": map[string]any{"dataVersion": 99}}},
	} {
		if out, failed := callTool(t, cs, "update_settings", edit); !failed || len(h.ext.broker.Pending("")) != 0 {
			t.Fatalf("offered an unauthorized settings edit for approval: %s", out)
		}
	}
	h.d.st.settings = json.RawMessage(`{"audioContextSettings":{"user":{"3":{"soundboardMuted":true}}}}`)
	out, failed := callTool(t, cs, "update_settings", in)
	pending := h.ext.broker.Pending("")
	if !failed || len(pending) != 1 {
		t.Fatalf("expected approval for bot volume reset: %s", out)
	}
	h.call("approvals.decide", map[string]any{"id": pending[0].ID, "approve": true})
	info := h.d.st.infos[dmBot]
	info.BotDM = false
	h.d.st.infos[dmBot] = info
	if out, failed := callTool(t, cs, "update_settings", in); !failed || len(h.d.sent("PATCH")) != 0 {
		t.Fatalf("approval outlived bot DM access: %s", out)
	}
}

type queuedSettings struct {
	*fakeDiscord
	beforeSave func()
}

func (d queuedSettings) UpdateUserSettings(ctx context.Context, patch json.RawMessage) error {
	d.beforeSave()
	return d.fakeDiscord.UpdateUserSettings(ctx, patch)
}

func TestQueuedSettingsRecheckAccess(t *testing.T) {
	h := newHarness(t)
	h.setDiscord(queuedSettings{h.d, func() {
		h.d.st.settings = json.RawMessage(`{"audioContextSettings":{"stream":{"4":{"muted":true}}}}`)
	}})
	in := settingsIn{UserSettings: map[string]any{"audioContextSettings": map[string]any{"stream": nil}}}
	policy := Policy{Classes: map[Class]Rule{ClassSettings: {Write: Allow}}}
	cs := h.session(h.token(policy))
	if out, failed := callTool(t, cs, "update_settings", in); !failed || len(h.d.sent("PATCH")) != 0 {
		t.Fatalf("erased a new private stream preference: %s", out)
	}
	policy.Channels = map[snowflake.ID]Rule{groupDM: {Read: Allow}}
	cs = h.session(h.token(policy))
	if out, failed := callTool(t, cs, "update_settings", in); failed || len(h.d.sent("PATCH")) != 1 {
		t.Fatalf("could not reset an authorized stream preference: %s", out)
	}
}

func TestPartialServerNotificationOverrides(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{
		DenyByDefault: true,
		Channels:      map[snowflake.ID]Rule{general: {Read: Allow}},
		Classes:       map[Class]Rule{ClassSettings: {Read: Allow, Write: Allow}},
	}))
	out, failed := callTool(t, cs, "get_settings", noInput{})
	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://settings"})
	if failed || err != nil || len(res.Contents) != 1 {
		t.Fatalf("read settings: %s, %v", out, err)
	}
	for _, text := range []string{out, res.Contents[0].Text} {
		if !strings.Contains(text, `"111"`) || !strings.Contains(text, `"100"`) ||
			strings.Contains(text, `"112"`) || strings.Contains(text, `"200"`) || strings.Contains(text, `"muted"`) {
			t.Errorf("notification settings exposed the wrong scope: %s", text)
		}
	}
	override := map[string]any{"111": map[string]bool{"muted": true}}
	for _, fields := range []map[string]any{
		{"muted": true},
		{"channel_overrides": override, "muted": true},
		{"channel_overrides": map[string]any{"112": map[string]bool{"muted": true}}},
		{"channel_overrides": map[string]any{}},
	} {
		if out, failed := callTool(t, cs, "update_settings", settingsIn{GuildID: "100", GuildSettings: fields}); !failed {
			t.Errorf("accepted edits beyond a channel grant: %s", out)
		}
	}
	input := settingsIn{GuildID: "100", GuildSettings: map[string]any{"channel_overrides": override}}
	out, failed = callTool(t, cs, "update_settings", input)
	if got := h.d.sent("PATCH"); failed || len(got) != 1 || !strings.Contains(string(got[0].Body), `"111"`) {
		t.Fatalf("expected just the channel update: %v, %s", got, out)
	}
}

func TestSettingsPinVisibility(t *testing.T) {
	h := newHarness(t)
	h.d.st.guildSettings = []json.RawMessage{
		json.RawMessage(`{"guild_id":null,"channel_overrides":[
			{"channel_id":"300","flags":2048},{"channel_id":"301","flags":2048},
			{"channel_id":"302","flags":2048},{"channel_id":"999","flags":2048},
			{"channel_id":"111","flags":6144}
		]}`),
		json.RawMessage(`{"guild_id":"100","channel_overrides":[
			{"channel_id":"111","flags":6144},{"channel_id":"112","flags":6144},
			{"channel_id":"211","flags":6144},{"channel_id":"301","flags":2048},
			{"channel_id":"300","flags":2048},{"channel_id":"302","flags":2048}
		]}`),
		json.RawMessage(`{"guild_id":"200","channel_overrides":[{"channel_id":"211","flags":6144}]}`),
	}
	type pin struct{ guild, channel snowflake.ID }
	for _, tc := range []struct {
		name   string
		policy Policy
		want   map[pin]int
	}{
		{"defaults", Policy{}, map[pin]int{{0, dmBot}: 2048, {gAlpha, general}: 6144, {gBeta, betaChat}: 6144}},
		{"settings only", Policy{
			DenyByDefault: true,
			Classes:       map[Class]Rule{ClassSettings: {Read: Allow}},
		}, nil},
		{"human only", Policy{
			DenyByDefault: true,
			Classes:       map[Class]Rule{ClassSettings: {Read: Allow}},
			Channels:      map[snowflake.ID]Rule{dmHuman: {Read: Allow}},
		}, map[pin]int{{0, dmHuman}: 2048}},
		{"group and staff", Policy{
			Classes:  map[Class]Rule{ClassGroupDMs: {Read: Allow}, ClassBotDMs: {Read: Deny}},
			Guilds:   map[snowflake.ID]Rule{gBeta: {Read: Deny}},
			Channels: map[snowflake.ID]Rule{staff: {Read: Allow}},
		}, map[pin]int{{0, groupDM}: 2048, {gAlpha, general}: 6144, {gAlpha, staff}: 6144}},
		{"bot only", Policy{
			DenyByDefault: true,
			Classes:       map[Class]Rule{ClassSettings: {Read: Allow}, ClassBotDMs: {Read: Allow}},
		}, map[pin]int{{0, dmBot}: 2048}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := h.session(h.token(tc.policy))
			out, failed := callTool(t, cs, "get_settings", noInput{})
			if failed {
				t.Fatal(out)
			}
			res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://settings"})
			if err != nil || len(res.Contents) != 1 {
				t.Fatalf("read settings resource: %v, %v", res, err)
			}
			for source, text := range map[string]string{"tool": out, "resource": res.Contents[0].Text} {
				var result struct {
					GuildSettings []discord.GuildSettings `json:"guild_settings"`
				}
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("%s: %v", source, err)
				}
				got := map[pin]int{}
				for _, gs := range result.GuildSettings {
					var guild snowflake.ID
					if gs.GuildID != nil {
						guild = *gs.GuildID
					}
					for _, override := range gs.ChannelOverrides {
						got[pin{guild, override.ChannelID}] = override.Flags
					}
				}
				if !maps.Equal(got, tc.want) {
					t.Errorf("%s pins = %v, want %v", source, got, tc.want)
				}
			}
		})
	}
}

func TestSettingsPinWriteScope(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Ask}}}))
	for _, id := range []snowflake.ID{dmHuman, groupDM, dmBot, staff, betaChat, 999} {
		in := settingsIn{GuildID: gAlpha.String(), GuildSettings: map[string]any{
			"channel_overrides": map[string]any{
				general.String(): map[string]int{"flags": 6144},
				id.String():      map[string]int{"flags": 0},
			},
		}}
		if out, failed := callTool(t, cs, "update_settings", in); !failed || out != "channel not found" {
			t.Errorf("override for %s: %q, want channel not found", id, out)
		}
	}
	if len(h.ext.broker.Pending("")) != 0 || len(h.d.sent("PATCH")) != 0 {
		t.Fatal("queued an approval or sent a PATCH for an out-of-scope override")
	}
}

type hideChannelOnSettingsPatch struct{ *fakeDiscord }

func (d hideChannelOnSettingsPatch) UpdateUserSettings(ctx context.Context, patch json.RawMessage) error {
	err := d.fakeDiscord.UpdateUserSettings(ctx, patch)
	info := d.st.infos[general]
	info.ViewDenied = true
	d.st.infos[general] = info
	return err
}

func TestSettingsPinApprovalRechecksAccess(t *testing.T) {
	for _, tc := range []struct {
		name            string
		hideBeforeRetry bool
		wantUserPatches int
	}{
		{"before replay", true, 0},
		{"during user settings patch", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.setDiscord(hideChannelOnSettingsPatch{h.d})
			cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Ask}}}))
			in := settingsIn{
				UserSettings: map[string]any{"appearance": map[string]any{"theme": "DARK"}},
				GuildID:      gAlpha.String(),
				GuildSettings: map[string]any{"channel_overrides": map[string]any{
					general.String(): map[string]int{"flags": 6144},
				}},
			}
			if out, failed := callTool(t, cs, "update_settings", in); !failed || !strings.Contains(out, "approval") {
				t.Fatalf("expected approval request, got %q", out)
			}
			pending := h.ext.broker.Pending("")
			if len(pending) != 1 {
				t.Fatalf("pending approvals = %d, want one", len(pending))
			}
			h.call("approvals.decide", map[string]any{"id": pending[0].ID, "approve": true})
			if tc.hideBeforeRetry {
				info := h.d.st.infos[general]
				info.Public = false
				h.d.st.infos[general] = info
			}
			if out, failed := callTool(t, cs, "update_settings", in); !failed || out != "channel not found" {
				t.Fatalf("approved override after access changed: %q", out)
			}
			got := h.d.sent("PATCH")
			if len(got) != tc.wantUserPatches || len(got) > 0 && got[0].Path != "/users/@me/settings-proto/1" {
				t.Fatalf("unexpected writes: %v", got)
			}
		})
	}
}

func TestSettingsPatchProtectsHiddenEntries(t *testing.T) {
	h := newHarness(t)
	h.d.st.settings = []byte(`{"favorites":{"favoriteChannels":{"300":{"nickname":"private"}}}}`)
	cs := h.session(h.token(Policy{
		Classes: map[Class]Rule{ClassSettings: {Write: Allow}},
		Guilds:  map[snowflake.ID]Rule{gBeta: {Read: Deny}},
	}))
	for _, args := range []map[string]any{
		{"user_settings": map[string]any{"favorites": map[string]any{}}},
		{"user_settings": map[string]any{"favorites": nil, "appearance": map[string]any{"theme": "DARK"}}},
		{"user_settings": map[string]any{"guild_folders": map[string]any{}}},
		{"user_settings": map[string]any{"privacy": map[string]any{"restricted_guild_ids": []string{"200"}}}},
		{"user_settings": map[string]any{"privacy": map[string]any{"messageRequestRestrictedGuildIds": []string{"200"}}}},
		{"user_settings": map[string]any{"privacy": map[string]any{"activityRestrictedGuildIds": []string{"200"}}}},
		{"user_settings": map[string]any{"privacy": map[string]any{"activityJoiningRestrictedGuildIds": []string{"200"}}}},
		{"guild_id": "100", "guild_settings": map[string]any{"channel_overrides": map[string]any{"112": map[string]any{"muted": true}}}},
		{"guild_id": "100", "guild_settings": map[string]any{"channel_overrides": map[string]any{"301": map[string]any{"muted": true}}}},
		{"guild_id": "100", "guild_settings": map[string]any{"channel_overrides": map[string]any{"111": map[string]any{"channel_id": "112", "muted": true}}}},
		{"guild_id": "100", "guild_settings": map[string]any{"channel_overrides": map[string]any{"111": "112"}}},
	} {
		if out, failed := callTool(t, cs, "update_settings", args); !failed {
			t.Errorf("accepted out-of-scope settings %v: %s", args, out)
		}
	}
	if got := h.d.sent("PATCH"); len(got) != 0 {
		t.Fatalf("sent restricted patches: %v", got)
	}
	out, failed := callTool(t, cs, "update_settings", map[string]any{
		"user_settings":  map[string]any{"appearance": map[string]any{"theme": "DARK"}},
		"guild_id":       "100",
		"guild_settings": map[string]any{"channel_overrides": map[string]any{"111": map[string]any{"muted": true}}},
	})
	if failed || !strings.Contains(out, "saved") || len(h.d.sent("PATCH")) != 2 {
		t.Fatalf("unrelated allowed settings: %s", out)
	}
}

func TestSettingsChannelMustBelongToServer(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Allow}}}))
	for _, channel := range []snowflake.ID{betaChat, dmBot} {
		entries := map[string]any{"guilds": map[string]any{"guilds": map[string]any{
			"100": map[string]any{"channels": map[string]any{channel.String(): map[string]bool{"collapsedInInbox": true}}},
		}}}
		h.d.st.settings = raw(entries)
		out, failed := callTool(t, cs, "get_settings", noInput{})
		if failed || strings.Contains(out, "collapsedInInbox") {
			t.Fatalf("settings for channel %s in wrong server: %s", channel, out)
		}
		h.d.st.settings = nil
		if out, failed := callTool(t, cs, "update_settings", settingsIn{UserSettings: entries}); !failed {
			t.Errorf("accepted channel %s in wrong server: %s", channel, out)
		}
	}
	for _, gid := range []string{"", "100"} {
		in := settingsIn{
			UserSettings:  map[string]any{"appearance": map[string]any{"theme": "DARK"}},
			GuildID:       gid,
			GuildSettings: map[string]any{"guild_id": "200", "muted": true},
		}
		if out, failed := callTool(t, cs, "update_settings", in); !failed {
			t.Errorf("accepted missing or conflicting guild_id %q: %s", gid, out)
		}
	}
	if got := h.d.sent("PATCH"); len(got) != 0 {
		t.Errorf("invalid settings caused partial writes: %v", got)
	}
}

func TestArchivedThreadInheritsServerScope(t *testing.T) {
	st := newFakeState()
	s := session{d: &fakeDiscord{st: st}, tok: Token{Policy: Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}}}}
	for _, guild := range []string{"", "200"} {
		thread := map[string]any{"id": "900", "type": 11, "parent_id": general.String(), "name": "archived"}
		if guild != "" {
			thread["guild_id"] = guild
		}
		rows := []json.RawMessage{raw(thread)}
		if got := s.readableChannels(s.overlay(rows), gAlpha, rows); len(got) != 0 {
			t.Errorf("thread with guild_id %q escaped its parent's server: %+v", guild, got)
		}
	}
}

func TestArchivedThreadCannotOutliveParentAccess(t *testing.T) {
	st := newFakeState()
	s := session{d: &fakeDiscord{st: st}, tok: Token{Policy: Policy{
		Channels: map[snowflake.ID]Rule{900: {Read: Allow, Write: Allow}},
	}}}
	rows := []json.RawMessage{json.RawMessage(`{"id":"900","type":11,"parent_id":"111"}`)}
	overlay := s.overlay(rows)
	if d, ok := s.policy().ChannelAccess(overlay, 900); !ok || !d.Writable() {
		t.Fatalf("initial grant unavailable: %+v", d)
	}
	parent := st.infos[general]
	parent.ViewDenied = true
	st.infos[general] = parent
	if d, ok := s.policy().ChannelAccess(overlay, 900); !ok || d.Read || d.Writable() || d.ReadFrom != LevelDiscord {
		t.Fatalf("archived thread after parent access revoked: %+v", d)
	}
}

func TestArchivedThreadRequiresCurrentEligibility(t *testing.T) {
	st := newFakeState()
	s := session{e: bareInstance(), d: &fakeDiscord{st: st}}
	rows := []json.RawMessage{
		json.RawMessage(`{"id":"900","type":11,"parent_id":"111","nsfw":true}`),
		json.RawMessage(`{"id":"901","type":11,"parent_id":"111","flags":512}`),
	}
	view := s.overlay(rows)
	if got := s.readableChannels(view, gAlpha, rows); len(got) != 0 {
		t.Fatalf("unknown age eligibility revealed threads: %+v", got)
	}
	key := lookupKey(sdk.EntityUser, me)
	st.lookups[key] = json.RawMessage(`{"nsfw_allowed":true}`)
	if got := s.readableChannels(view, gAlpha, rows); len(got) != 1 || got[0].ID != 900 {
		t.Fatalf("expected only the eligible thread: %+v", got)
	}
	st.lookups[key] = json.RawMessage(`{"nsfw_allowed":false}`)
	if got := s.readableChannels(view, gAlpha, rows); len(got) != 0 {
		t.Fatalf("revoked age eligibility revealed threads: %+v", got)
	}
}

func TestArchivedThreadScopeRequiresKnownType(t *testing.T) {
	s := session{e: bareInstance(), d: &fakeDiscord{st: newFakeState()}}
	rows := []json.RawMessage{
		json.RawMessage(`{"id":"900","type":19,"parent_id":"111"}`),
		json.RawMessage(`{"id":"901","type":12,"parent_id":"111"}`),
		json.RawMessage(`{"id":"902","parent_id":"111"}`),
		json.RawMessage(`{"id":"903","type":42,"parent_id":"111"}`),
	}
	if got := s.readableChannels(s.overlay(rows), gAlpha, rows); len(got) != 1 || got[0].ID != 900 {
		t.Fatalf("expected only the public media thread, got %+v", got)
	}
	s.tok.Policy.Channels = map[snowflake.ID]Rule{catA: {Read: Deny}}
	if got := s.readableChannels(s.overlay(rows), gAlpha, rows); len(got) != 0 {
		t.Errorf("category rule skipped for media thread: %+v", got)
	}
}

func TestSearchReturnsOnlyMatchingMessages(t *testing.T) {
	h := newHarness(t)
	d := h.archive()
	d.page = json.RawMessage(`{"total_results":5,"messages":[
		[{"id":"7","channel_id":"111","content":"context before","hit":false},{"id":"8","channel_id":"111","content":"match","hit":true}],
		[{"id":"9","channel_id":"111","content":"context only","hit":false}],
		[{"id":"13","channel_id":"111","content":"unmarked context"},{"id":"14","channel_id":"111","hit":false}],
		[{"id":"10","channel_id":"111","content":"legacy"}],
		[{"id":"11","channel_id":"111","content":"context"},{"id":"12","channel_id":"112","content":"restricted","hit":true}]
	]}`)
	out, failed := callTool(t, h.session(h.token(Policy{})), "search_messages", searchIn{GuildID: "100", Content: "query"})
	if failed || !strings.Contains(out, "match") || !strings.Contains(out, "legacy") ||
		strings.Contains(out, "context") || strings.Contains(out, "restricted") || strings.Contains(out, "total_results") {
		t.Errorf("unexpected matches: %s", out)
	}
}

func TestSearchKeepsOtherPagesPrivate(t *testing.T) {
	h := newHarness(t)
	d := h.archive()
	cs := h.session(h.token(Policy{}))
	for _, in := range []searchIn{{GuildID: "100"}, {ChannelID: "111"}} {
		in.Content = "project"
		d.page = json.RawMessage(`{"total_results":26,"messages":[[{"id":"8","channel_id":"111","content":"project brief","hit":true}]]}`)
		out, failed := callTool(t, cs, "search_messages", in)
		if failed || !strings.Contains(out, "project brief") || strings.Contains(out, "total_results") {
			t.Fatalf("first page exposed a count beyond the checked matches: %s", out)
		}
		in.Offset = 25
		d.page = json.RawMessage(`{"total_results":26,"messages":[[{"id":"9","channel_id":"115","content":"private thread","hit":true}]]}`)
		hidden, failed := callTool(t, cs, "search_messages", in)
		if failed || strings.Contains(hidden, "private thread") {
			t.Fatalf("filtered page: %s", hidden)
		}
		requests := d.sent("GET")
		if q := requests[len(requests)-1].Query; q.Get("offset") != "25" || !slices.Contains(q["channel_id"], "111") {
			t.Fatalf("second page lost its scope: %v", q)
		}
		d.page = json.RawMessage(`{"total_results":25,"messages":[]}`)
		if empty, failed := callTool(t, cs, "search_messages", in); failed || empty != hidden {
			t.Fatalf("filtered page %s differs from empty page %s", hidden, empty)
		}
	}
}

func TestServerSearchNeedsReadableChannels(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassPublic: {Read: Deny}}}))
	out, failed := callTool(t, cs, "search_messages", map[string]string{"guild_id": gAlpha.String(), "content": "anything"})
	if !failed || out != "channel not found" || len(h.d.sent("GET")) != 0 {
		t.Fatalf("empty scope made an unrestricted search: %s", out)
	}
}
