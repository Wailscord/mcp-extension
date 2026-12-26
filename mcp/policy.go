package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

type Mode string

const (
	Inherit Mode = ""
	Allow   Mode = "allow"
	Deny    Mode = "deny"
	Ask     Mode = "ask"
)

func stricter(a, b Mode) Mode {
	switch {
	case a == Deny || b == Deny:
		return Deny
	case a == Ask || b == Ask:
		return Ask
	}
	return Allow
}

type Rule struct {
	Read   Mode `json:"read,omitempty"`
	Write  Mode `json:"write,omitempty"`
	Manage Mode `json:"manage,omitempty"`
}

type Class string

const (
	ClassPublic        Class = "publicChannels"
	ClassPrivate       Class = "privateChannels"
	ClassDMs           Class = "dms"
	ClassGroupDMs      Class = "groupDms"
	ClassBotDMs        Class = "botDms"
	ClassSystemDMs     Class = "systemDms"
	ClassSettings      Class = "settings"
	ClassRelationships Class = "relationships"
	ClassProfile       Class = "profile"
	ClassServers       Class = "servers"
	ClassAPI           Class = "api"
)

func (c Class) channels() bool {
	return slices.Contains([]Class{ClassPublic, ClassPrivate, ClassDMs, ClassGroupDMs, ClassBotDMs, ClassSystemDMs}, c)
}

func (c Class) writeOnly() bool { return c == ClassProfile || c == ClassServers }

var Classes = []Class{ClassPublic, ClassPrivate, ClassDMs, ClassGroupDMs, ClassBotDMs, ClassSystemDMs, ClassSettings, ClassRelationships,
	ClassProfile, ClassServers, ClassAPI}

var Defaults = map[Class]Rule{
	ClassPublic:        {Read: Allow, Write: Deny},
	ClassPrivate:       {Read: Deny, Write: Deny},
	ClassDMs:           {Read: Deny, Write: Deny},
	ClassGroupDMs:      {Read: Deny, Write: Deny},
	ClassBotDMs:        {Read: Allow, Write: Deny},
	ClassSystemDMs:     {Read: Deny, Write: Deny},
	ClassSettings:      {Read: Allow, Write: Deny},
	ClassRelationships: {Read: Deny, Write: Deny},
	ClassProfile:       {Read: Allow, Write: Deny},
	ClassServers:       {Read: Allow, Write: Deny},
	ClassAPI:           {Read: Deny, Write: Deny},
}

type Policy struct {
	DenyByDefault bool                  `json:"denyByDefault,omitempty"`
	Classes       map[Class]Rule        `json:"classes,omitempty"`
	Guilds        map[snowflake.ID]Rule `json:"guilds,omitempty"`
	Channels      map[snowflake.ID]Rule `json:"channels,omitempty"`
	Extensions    map[string]Rule       `json:"extensions,omitempty"`
	Actions       map[string]Mode       `json:"actions,omitempty"`
}

func (p Policy) Validate() error {
	check := func(where string, r Rule) error {
		if !slices.Contains([]Mode{Inherit, Allow, Deny}, r.Read) {
			return fmt.Errorf("%s: invalid read mode %q", where, r.Read)
		}
		if !slices.Contains([]Mode{Inherit, Allow, Deny, Ask}, r.Write) {
			return fmt.Errorf("%s: invalid write mode %q", where, r.Write)
		}
		if !slices.Contains([]Mode{Inherit, Allow, Deny, Ask}, r.Manage) {
			return fmt.Errorf("%s: invalid manage mode %q", where, r.Manage)
		}
		return nil
	}
	for c, r := range p.Classes {
		if !slices.Contains(Classes, c) {
			return fmt.Errorf("unknown class %q", c)
		}
		if err := check(string(c), r); err != nil {
			return err
		}
		if c == ClassSystemDMs && (r.Write.writable() || r.Manage.writable()) {
			return fmt.Errorf("%s: official Discord DMs are read-only", c)
		}
		if !c.channels() && r.Manage != Inherit {
			return fmt.Errorf("%s: only channels and servers can be managed", c)
		}
	}
	for id, r := range p.Guilds {
		if err := check("server "+id.String(), r); err != nil {
			return err
		}
	}
	for id, r := range p.Channels {
		if err := check("channel "+id.String(), r); err != nil {
			return err
		}
	}
	for id, r := range p.Extensions {
		if err := check("extension "+id, r); err != nil {
			return err
		}
		if r.Manage != Inherit {
			return fmt.Errorf("extension %s: only channels and servers can be managed", id)
		}
	}
	for key, m := range p.Actions {
		if !slices.Contains([]Mode{Allow, Deny, Ask}, m) {
			return fmt.Errorf("action %q: invalid mode %q", key, m)
		}
	}
	return nil
}

func (p Policy) actionMode(t toolMeta) Mode {
	for _, key := range []string{t.Name, "@" + string(t.Area), "*"} {
		if m := p.Actions[key]; m != Inherit {
			return m
		}
	}
	return Allow
}

func (p Policy) grants(mode func(Rule) Mode) bool {
	for c, r := range p.Classes {
		if c.channels() && mode(r).writable() {
			return true
		}
	}
	for _, m := range []map[snowflake.ID]Rule{p.Guilds, p.Channels} {
		for _, r := range m {
			if mode(r).writable() {
				return true
			}
		}
	}
	return false
}

func (p Policy) blocks(tools []toolMeta, need needs) bool {
	return !slices.ContainsFunc(tools, func(t toolMeta) bool { return t.Needs == need && t.Class != "read" && p.actionMode(t) != Deny })
}

func writeOf(r Rule) Mode  { return r.Write }
func manageOf(r Rule) Mode { return r.Manage }

func (p Policy) Offers(t toolMeta) bool {
	if t.Class != "read" && p.actionMode(t) == Deny {
		return false
	}
	switch t.Needs {
	case needsWrite:
		return p.grants(writeOf)
	case needsManage:
		return p.grants(manageOf)
	case needsExtension:
		d := p.ExtensionAccess(t.Extension)
		return d.Read && (t.Class == "read" || d.Write.writable())
	case "":
		return true
	}
	d := p.ClassAccess(Class(t.Needs))
	return d.Read && (t.Class == "read" || d.Write.writable())
}

type Level string

const (
	LevelDiscord  Level = "discord"
	LevelThread   Level = "thread"
	LevelChannel  Level = "channel"
	LevelCategory Level = "category"
	LevelServer   Level = "server"
	LevelClass    Level = "class"
	LevelDefault  Level = "default"
	LevelRead     Level = "read"
	LevelActions  Level = "actions"
)

type Decision struct {
	Read          bool  `json:"read"`
	Write         Mode  `json:"write"`
	Manage        Mode  `json:"manage"`
	ReadFrom      Level `json:"readFrom"`
	WriteFrom     Level `json:"writeFrom"`
	ManageFrom    Level `json:"manageFrom"`
	Class         Class `json:"class,omitempty"`
	HistoryDenied bool  `json:"historyDenied,omitempty"`
}

func (m Mode) writable() bool { return m == Allow || m == Ask }

func (d Decision) mode(need needs) Mode {
	if need == needsManage {
		return d.Manage
	}
	return d.Write
}

func (d Decision) Writable() bool { return d.Read && d.Write.writable() }

func (d *Decision) noActions(from Level) {
	d.Write, d.WriteFrom, d.Manage, d.ManageFrom = Deny, from, Deny, from
}

type layer struct {
	level Level
	rule  Rule
}

func resolve(layers []layer, class Class) Decision {
	d := Decision{Class: class}
	read := Inherit
	for _, l := range layers {
		if read == Inherit && l.rule.Read != Inherit {
			read, d.ReadFrom = l.rule.Read, l.level
		}
		if d.Write == Inherit && l.rule.Write != Inherit {
			d.Write, d.WriteFrom = l.rule.Write, l.level
		}
		if d.Manage == Inherit && l.rule.Manage != Inherit {
			d.Manage, d.ManageFrom = l.rule.Manage, l.level
		}
	}
	d.Read = read == Allow || class.writeOnly()
	if d.Write == Inherit {
		d.Write, d.WriteFrom = Deny, LevelDefault
	}
	if d.Manage == Inherit {
		d.Manage, d.ManageFrom = Deny, LevelDefault
	}
	if class == ClassSystemDMs {
		d.noActions(LevelDiscord)
	}
	if !d.Read && d.Write != Deny {
		d.Write, d.WriteFrom = Deny, LevelRead
	}
	if !d.Read && d.Manage != Deny {
		d.Manage, d.ManageFrom = Deny, LevelRead
	}
	return d
}

func (p Policy) fallback(rule Rule) layer {
	if p.DenyByDefault {
		rule = Rule{Read: Deny, Write: Deny}
	}
	return layer{LevelDefault, rule}
}

func (p Policy) classLayers(c Class) []layer {
	return []layer{{LevelClass, p.Classes[c]}, p.fallback(Defaults[c])}
}

func (p Policy) ClassAccess(c Class) Decision { return resolve(p.classLayers(c), c) }

func (p Policy) ExtensionAccess(id string) Decision {
	return resolve([]layer{{LevelClass, p.Extensions[id]}, {LevelDefault, Rule{Read: Deny}}}, "")
}

func (p Policy) serverRule(id snowflake.ID) Decision {
	return resolve([]layer{{LevelServer, p.Guilds[id]}, p.fallback(Rule{Read: Allow, Write: Deny})}, "")
}

func (p Policy) GuildAccess(st view, id snowflake.ID) Decision {
	if !st.CanViewGuild(id) {
		d := Decision{ReadFrom: LevelDiscord}
		d.noActions(LevelDiscord)
		return d
	}
	d := p.serverRule(id)
	if (d.Write != Deny || d.Manage != Deny) && st.lurking(id) {
		d.noActions(LevelDiscord)
	}
	return d
}

func (p Policy) ChannelAccess(st view, id snowflake.ID) (Decision, bool) {
	_, d, ok := p.lookupChannel(st, id)
	return d, ok
}

func (p Policy) lookupChannel(st view, id snowflake.ID) (sdk.ChannelInfo, Decision, bool) {
	info, ok := st.ChannelInfo(id)
	if !ok {
		return sdk.ChannelInfo{}, Decision{}, false
	}
	if info.DM || info.GroupDM {
		info.GuildID, info.ParentID = 0, 0
	}
	var layers []layer
	ch, public := info, info.Public
	if info.Thread {
		parent, ok := st.ChannelInfo(info.ParentID)
		if !ok || parent.GuildID.IsZero() || parent.DM || parent.GroupDM || parent.Thread || parent.Type == discord.ChannelGuildCategory ||
			!info.GuildID.IsZero() && info.GuildID != parent.GuildID {
			return sdk.ChannelInfo{}, Decision{}, false
		}
		info.GuildID = parent.GuildID
		info.DownloadsHidden = info.DownloadsHidden || parent.DownloadsHidden
		info.ParticipationDenied = info.ParticipationDenied || parent.ParticipationDenied
		layers = append(layers, layer{LevelThread, p.Channels[info.ID]})
		ch, public = parent, parent.Public && info.Type != discord.ChannelPrivateThread
	}
	if info.ViewDenied || ch.ViewDenied {
		d := Decision{ReadFrom: LevelDiscord, Class: classOf(info, public)}
		d.noActions(LevelDiscord)
		return info, d, true
	}
	if !ch.ID.IsZero() {
		level := LevelChannel
		if ch.Type == discord.ChannelGuildCategory {
			level = LevelCategory
		}
		layers = append(layers, layer{level, p.Channels[ch.ID]})
	}
	if !ch.GuildID.IsZero() && !ch.ParentID.IsZero() && ch.Type != discord.ChannelGuildCategory {
		layers = append(layers, layer{LevelCategory, p.Channels[ch.ParentID]})
	}
	if !info.GuildID.IsZero() {
		layers = append(layers, layer{LevelServer, p.Guilds[info.GuildID]})
	}
	class := classOf(info, public)
	d := resolve(append(layers, p.classLayers(class)...), class)
	d.HistoryDenied = d.Read && (info.HistoryDenied || ch.HistoryDenied)
	if info.PendingRequest || !info.GuildID.IsZero() && (d.Write != Deny || d.Manage != Deny) && (info.ParticipationDenied || st.lurking(info.GuildID)) {
		d.noActions(LevelDiscord)
	}
	return info, d, true
}

func guildIsLurking(st sdk.State, id snowflake.ID) bool {
	raw, ok := st.Lookup(sdk.EntityGuild, id)
	return ok && isLurking(st, id, raw)
}

func isLurking(st sdk.State, id snowflake.ID, raw json.RawMessage) bool {
	var guild struct {
		JoinedAt   json.RawMessage `json:"joined_at"`
		Properties struct {
			JoinedAt json.RawMessage `json:"joined_at"`
		} `json:"properties"`
	}
	if json.Unmarshal(raw, &guild) != nil {
		return false
	}
	joinedAt := guild.JoinedAt
	if len(joinedAt) == 0 {
		joinedAt = guild.Properties.JoinedAt
	}
	if !bytes.Equal(bytes.TrimSpace(joinedAt), []byte("null")) {
		return false
	}
	me, ok := st.Me()
	if !ok {
		return true
	}
	var user struct {
		ID snowflake.ID `json:"id"`
	}
	if json.Unmarshal(me, &user) != nil {
		return true
	}
	raw, ok = st.Lookup(sdk.EntityMember, id, user.ID)
	if !ok {
		return true
	}
	var member struct {
		Flags int `json:"flags"`
	}
	return json.Unmarshal(raw, &member) != nil || member.Flags&discord.MemberFlagIsGuest == 0
}

func classOf(info sdk.ChannelInfo, public bool) Class {
	switch {
	case info.SystemDM:
		return ClassSystemDMs
	case info.BotDM:
		return ClassBotDMs
	case info.GroupDM:
		return ClassGroupDMs
	case info.DM:
		return ClassDMs
	case public:
		return ClassPublic
	}
	return ClassPrivate
}
