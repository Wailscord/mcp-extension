package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

const clientTimeout = 15 * time.Second

type clientRequests struct {
	mu      sync.Mutex
	waiting map[string]chan clientResult
}

type clientRequest struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	ChannelID string `json:"channelId,omitempty"`
	GuildID   string `json:"guildId,omitempty"`
	MessageID string `json:"messageId,omitempty"`
	Mute      *bool  `json:"mute,omitempty"`
	Deafen    *bool  `json:"deafen,omitempty"`
}

type clientResult struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

func (c *clientRequests) finish(r clientResult) {
	c.mu.Lock()
	done := c.waiting[r.ID]
	delete(c.waiting, r.ID)
	c.mu.Unlock()
	if done != nil {
		done <- r
	}
}

func (s *session) inWindow(ctx context.Context, r clientRequest) (any, error) {
	r.ID = rand.Text()
	done := make(chan clientResult, 1)
	c := &s.e.client
	c.mu.Lock()
	if c.waiting == nil {
		c.waiting = map[string]chan clientResult{}
	}
	c.waiting[r.ID] = done
	c.mu.Unlock()
	defer c.finish(clientResult{ID: r.ID})
	s.e.h.Emit("client", r)
	ctx, cancel := context.WithTimeout(ctx, clientTimeout)
	defer cancel()
	select {
	case result := <-done:
		if result.Error != "" {
			return nil, errors.New(result.Error)
		}
		return map[string]bool{"ok": true}, nil
	case <-ctx.Done():
		return nil, errors.New("the Wailscord window did not answer")
	}
}

type openIn struct {
	ChannelID string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	MessageID string `json:"message_id,omitempty" jsonschema:"message to jump to"`
}

type voiceIn struct {
	Mute   *bool `json:"mute,omitempty" jsonschema:"true mutes the user's microphone"`
	Deafen *bool `json:"deafen,omitempty" jsonschema:"true also turns off what the user hears"`
}

func clientTools(srv toolServer) {
	tool := func(name, title, desc string, class mcpframework.Class) mcpframework.Tool {
		return mcpframework.Tool{Name: name, Title: title, Description: desc, Class: class}
	}
	srv.Tool(tool("list_voice", "List voice participants", "Lists who is in the voice channels of a server, or in DM calls.", mcpframework.Read), AreaVoice, "", listVoice)
	srv.Tool(tool("open_in_client", "Open in Wailscord", "Shows a channel or message in the user's Wailscord window.", mcpframework.Navigate), AreaMessages, needsWrite,
		func(ctx context.Context, s *session, in openIn) (any, error) {
			info, held, err := s.writeChannel(ctx, in.ChannelID, "open_in_client", in)
			if held != nil || err != nil {
				return held, err
			}
			r := clientRequest{Action: "open", ChannelID: info.ID.String()}
			if !info.GuildID.IsZero() {
				r.GuildID = info.GuildID.String()
			}
			if in.MessageID != "" {
				id, err := parseID("message_id", in.MessageID)
				if err != nil {
					return nil, err
				}
				r.MessageID = id.String()
			}
			return s.inWindow(ctx, r)
		})
	srv.Tool(tool("join_voice", "Join voice", "Connects the user to a voice channel, Stage or DM call. The user's microphone is live unless they are muted.", mcpframework.Write), AreaVoice, needsWrite,
		func(ctx context.Context, s *session, in channelIn) (any, error) {
			info, held, err := s.writeChannel(ctx, in.ChannelID, "join_voice", in)
			if held != nil || err != nil {
				return held, err
			}
			if !voiceChannel(info) {
				return nil, errors.New("channel has no voice")
			}
			return s.inWindow(ctx, clientRequest{Action: "join", ChannelID: info.ID.String()})
		})
	srv.Tool(tool("leave_voice", "Leave voice", "Disconnects the user from their call.", mcpframework.Write), AreaVoice, needsWrite,
		func(ctx context.Context, s *session, in noInput) (any, error) {
			return s.ownVoice(ctx, "leave_voice", in, clientRequest{Action: "leave"})
		})
	srv.Tool(tool("set_voice", "Mute or deafen", "Mutes or deafens the user, or turns that off.", mcpframework.Write), AreaVoice, needsWrite,
		func(ctx context.Context, s *session, in voiceIn) (any, error) {
			if in.Mute == nil && in.Deafen == nil {
				return nil, errors.New("set mute or deafen")
			}
			return s.ownVoice(ctx, "set_voice", in, clientRequest{Action: "voice", Mute: in.Mute, Deafen: in.Deafen})
		})
}

func voiceChannel(info sdk.ChannelInfo) bool {
	return info.DM || info.GroupDM || info.Type == discord.ChannelGuildVoice || info.Type == discord.ChannelGuildStageVoice
}

func (s *session) ownCall() snowflake.ID {
	me := s.tok.AccountID
	find := func(guild snowflake.ID) snowflake.ID {
		for _, v := range s.st().VoiceStates(guild) {
			if v.UserID == me && v.ChannelID != nil {
				return *v.ChannelID
			}
		}
		return 0
	}
	if id := find(0); id != 0 {
		return id
	}
	for _, raw := range s.st().Guilds() {
		if g, ok := decodeGuild(raw); ok {
			if id := find(g.ID); id != 0 {
				return id
			}
		}
	}
	return 0
}

func (s *session) ownVoice(ctx context.Context, tool string, args any, r clientRequest) (any, error) {
	id := s.ownCall()
	if _, d, ok := s.policy().lookupChannel(s.st(), id); id.IsZero() || !ok || !d.Read {
		return nil, errors.New("the user is in no call that this token can see")
	}
	_, held, err := s.writeChannel(ctx, id.String(), tool, args)
	if held != nil || err != nil {
		return held, err
	}
	r.ChannelID = id.String()
	return s.inWindow(ctx, r)
}

type voiceStateOut struct {
	ChannelID      snowflake.ID `json:"channel_id"`
	UserID         snowflake.ID `json:"user_id"`
	Muted          bool         `json:"muted,omitempty"`
	Deafened       bool         `json:"deafened,omitempty"`
	ServerMuted    bool         `json:"server_muted,omitempty"`
	ServerDeafened bool         `json:"server_deafened,omitempty"`
	Streaming      bool         `json:"streaming,omitempty"`
	Video          bool         `json:"video,omitempty"`
}

func listVoice(_ context.Context, s *session, in optionalGuildIn) (any, error) {
	var guild snowflake.ID
	if in.GuildID != "" {
		id, err := s.readGuild(in.GuildID)
		if err != nil {
			return nil, err
		}
		guild = id
	}
	out := []voiceStateOut{}
	voices := s.st().VoiceStates(guild)
	s = s.cached()
	for _, v := range voices {
		if v.ChannelID == nil || v.Discoverable != nil && !*v.Discoverable && v.UserID != s.tok.AccountID {
			continue
		}
		if _, d, ok := s.policy().lookupChannel(s.st(), *v.ChannelID); ok && d.Read {
			out = append(out, voiceStateOut{*v.ChannelID, v.UserID, v.SelfMute, v.SelfDeaf, v.Mute, v.Deaf, v.SelfStream, v.SelfVideo})
		}
	}
	return map[string]any{"participants": out}, nil
}

type optionalGuildIn struct {
	GuildID string `json:"guild_id,omitempty" jsonschema:"server ID, omit for DM calls"`
}

type apiIn struct {
	Path  string            `json:"path" jsonschema:"path below /api/v9, for example /channels/123/webhooks"`
	Query map[string]string `json:"query,omitempty" jsonschema:"query parameters"`
}

type apiWriteIn struct {
	Method string `json:"method" jsonschema:"HTTP method"`
	apiIn
	Body   any    `json:"body,omitempty" jsonschema:"JSON body"`
	Reason string `json:"reason,omitempty" jsonschema:"reason shown in the server's audit log"`
}

func apiTools(srv toolServer) {
	const about = "Paths that name a channel or server also need access to it. Sign-in, account security and payments are not available."
	srv.Tool(mcpframework.Tool{Name: "read_api", Title: "Read from Discord's API", Class: mcpframework.Read, Exposes: exposes,
		Description: "Sends a GET request to Discord's API for data that no other tool offers. " + about}, AreaAPI, needs(ClassAPI), readAPI)
	srv.Tool(mcpframework.Tool{Name: "call_api", Title: "Change through Discord's API", Class: mcpframework.Destructive, Exposes: exposes,
		Description: "Sends any other request to Discord's API for an action that no other tool offers. " + about,
		Properties:  map[string]func(*jsonschema.Schema){"method": mcpframework.Enum("POST", "PUT", "PATCH", "DELETE")}}, AreaAPI, needs(ClassAPI), callAPI)
}
