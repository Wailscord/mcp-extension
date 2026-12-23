package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/Wailscord/app/sdk/discord"
)

type threadMemberIn struct {
	ChannelID string `json:"channel_id" jsonschema:"guild thread ID"`
	UserID    string `json:"user_id" jsonschema:"guild member ID"`
}

func joinThread(ctx context.Context, s *session, in channelIn) (any, error) {
	return s.threadMembership(ctx, in.ChannelID, nil, "join_thread", http.MethodPost, in)
}

func leaveThread(ctx context.Context, s *session, in channelIn) (any, error) {
	return s.threadMembership(ctx, in.ChannelID, nil, "leave_thread", http.MethodDelete, in)
}

func addThreadMember(ctx context.Context, s *session, in threadMemberIn) (any, error) {
	return s.threadMembership(ctx, in.ChannelID, &in.UserID, "add_thread_member", http.MethodPost, in)
}

func removeThreadMember(ctx context.Context, s *session, in threadMemberIn) (any, error) {
	return s.threadMembership(ctx, in.ChannelID, &in.UserID, "remove_thread_member", http.MethodDelete, in)
}

func (s *session) threadMembership(ctx context.Context, channelID string, target *string, tool, method string, args any) (any, error) {
	userID := "@me"
	if target != nil {
		id, err := parseID("user_id", *target)
		if err != nil {
			return nil, err
		}
		userID = id.String()
	}
	info, held, err := s.writeChannel(ctx, channelID, tool, args)
	if held != nil || err != nil {
		return held, err
	}
	if !info.Thread || info.GuildID.IsZero() || info.Type == discord.ChannelMediaThread {
		return nil, errors.New("channel is not a guild thread")
	}
	return s.send(ctx, method, "/channels/"+info.ID.String()+"/thread-members/"+userID, url.Values{"location": {"MCP"}}, nil)
}
