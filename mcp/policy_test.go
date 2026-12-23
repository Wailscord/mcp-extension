package mcp

import (
	"testing"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

type check struct {
	id        snowflake.ID
	read      bool
	readFrom  Level
	write     Mode
	writeFrom Level
}

func readOnly(id snowflake.ID, read bool, from Level) check {
	return check{id, read, from, Deny, LevelDefault}
}

var accessTests = []struct {
	name   string
	policy Policy
	checks []check
}{
	{"defaults", Policy{}, []check{
		readOnly(general, true, LevelDefault),
		readOnly(lobby, true, LevelDefault),
		readOnly(catA, true, LevelDefault),
		readOnly(staff, false, LevelDefault),
		readOnly(thPub, true, LevelDefault),
		readOnly(thPriv, false, LevelDefault),
		readOnly(dmHuman, false, LevelDefault),
		readOnly(groupDM, false, LevelDefault),
		readOnly(dmBot, true, LevelDefault),
	}},
	{"server deny hides its channels", Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}}, []check{
		readOnly(general, false, LevelServer),
		readOnly(thPub, false, LevelServer),
		readOnly(betaChat, true, LevelDefault),
	}},
	{"server allow covers private channels", Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow}}}, []check{
		readOnly(staff, true, LevelServer),
		readOnly(thPriv, true, LevelServer),
	}},
	{"channel allow beats server deny", Policy{
		Guilds:   map[snowflake.ID]Rule{gAlpha: {Read: Deny}},
		Channels: map[snowflake.ID]Rule{general: {Read: Allow}},
	}, []check{
		readOnly(general, true, LevelChannel),
		readOnly(thPub, true, LevelChannel),
		readOnly(thPriv, true, LevelChannel),
		readOnly(lobby, false, LevelServer),
		readOnly(staff, false, LevelServer),
	}},
	{"category allow reaches private children", Policy{Channels: map[snowflake.ID]Rule{catA: {Read: Allow}}}, []check{
		readOnly(staff, true, LevelCategory),
		readOnly(catA, true, LevelCategory),
		readOnly(lobby, true, LevelDefault),
	}},
	{"channel allow beats category deny", Policy{Channels: map[snowflake.ID]Rule{catA: {Read: Deny}, staff: {Read: Allow}}}, []check{
		readOnly(staff, true, LevelChannel),
		readOnly(general, false, LevelCategory),
		readOnly(thPub, false, LevelCategory),
	}},
	{"thread deny beats channel allow", Policy{Channels: map[snowflake.ID]Rule{general: {Read: Allow}, thPub: {Read: Deny}}}, []check{
		readOnly(thPub, false, LevelThread),
		readOnly(general, true, LevelChannel),
	}},
	{"thread allow beats channel deny", Policy{Channels: map[snowflake.ID]Rule{general: {Read: Deny}, thPriv: {Read: Allow}}}, []check{
		readOnly(thPriv, true, LevelThread),
		readOnly(thPub, false, LevelChannel),
	}},
	{"class toggles", Policy{Classes: map[Class]Rule{
		ClassDMs: {Read: Allow}, ClassBotDMs: {Read: Deny}, ClassPrivate: {Read: Allow}, ClassPublic: {Read: Deny},
	}}, []check{
		readOnly(dmHuman, true, LevelClass),
		readOnly(dmBot, false, LevelClass),
		readOnly(groupDM, false, LevelDefault),
		readOnly(staff, true, LevelClass),
		readOnly(thPriv, true, LevelClass),
		readOnly(general, false, LevelClass),
	}},
	{"server allow beats class deny", Policy{
		Classes: map[Class]Rule{ClassPublic: {Read: Deny}},
		Guilds:  map[snowflake.ID]Rule{gBeta: {Read: Allow}},
	}, []check{
		readOnly(betaChat, true, LevelServer),
		readOnly(general, false, LevelClass),
	}},
	{"channel deny beats class allow", Policy{
		Classes:  map[Class]Rule{ClassPrivate: {Read: Allow}},
		Channels: map[snowflake.ID]Rule{staff: {Read: Deny}},
	}, []check{
		readOnly(staff, false, LevelChannel),
	}},
	{"DM overrides", Policy{Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow, Write: Ask}, dmBot: {Write: Allow}}}, []check{
		{dmHuman, true, LevelChannel, Ask, LevelChannel},
		{dmBot, true, LevelDefault, Allow, LevelChannel},
		readOnly(groupDM, false, LevelDefault),
	}},
	{"write follows the same levels", Policy{
		Guilds:   map[snowflake.ID]Rule{gAlpha: {Write: Allow}},
		Channels: map[snowflake.ID]Rule{lobby: {Write: Deny}, thPub: {Write: Ask}},
	}, []check{
		{general, true, LevelDefault, Allow, LevelServer},
		{thPub, true, LevelDefault, Ask, LevelThread},
		{lobby, true, LevelDefault, Deny, LevelChannel},
		{betaChat, true, LevelDefault, Deny, LevelDefault},
	}},
	{"write needs read", Policy{Channels: map[snowflake.ID]Rule{staff: {Write: Allow}}}, []check{
		{staff, false, LevelDefault, Deny, LevelRead},
	}},
	{"settings class does not reach channels", Policy{Classes: map[Class]Rule{ClassSettings: {Write: Allow}}}, []check{
		readOnly(general, true, LevelDefault),
	}},
}

func TestChannelAccess(t *testing.T) {
	st := newFakeState()
	for _, tt := range accessTests {
		t.Run(tt.name, func(t *testing.T) {
			for _, c := range tt.checks {
				d, ok := tt.policy.ChannelAccess(live{st}, c.id)
				if !ok {
					t.Fatalf("ChannelAccess(%v) found no channel", c.id)
				}
				got := check{c.id, d.Read, d.ReadFrom, d.Write, d.WriteFrom}
				if got != c {
					t.Errorf("ChannelAccess(%v) = %+v; want %+v", c.id, got, c)
				}
			}
		})
	}
}

func TestLurkerWritesDenied(t *testing.T) {
	for _, tc := range []struct {
		name  string
		guild map[string]any
		lurks bool
	}{
		{"top-level null", map[string]any{"joined_at": nil}, true},
		{"properties null", map[string]any{"properties": map[string]any{"joined_at": nil}}, true},
		{"omitted membership", map[string]any{"properties": map[string]any{"name": "Alpha"}}, false},
		{"joined", map[string]any{"joined_at": "2026-01-01T00:00:00Z"}, false},
		{"top-level membership wins", map[string]any{"joined_at": "2026-01-01T00:00:00Z", "properties": map[string]any{"joined_at": nil}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFakeState()
			st.lookups[lookupKey(sdk.EntityGuild, gAlpha)] = raw(tc.guild)
			for _, mode := range []Mode{Allow, Ask} {
				policy := Policy{
					Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow, Write: mode}},
					Channels: map[snowflake.ID]Rule{
						general: {Read: Allow, Write: mode},
						thPriv:  {Read: Allow, Write: mode},
						dmHuman: {Read: Allow, Write: mode},
					},
				}
				for _, id := range []snowflake.ID{general, thPub, thPriv} {
					d, ok := policy.ChannelAccess(live{st}, id)
					if !ok || !d.Read || d.Writable() == tc.lurks {
						t.Errorf("ChannelAccess(%v) = %+v, %t; want readable and writable=%t", id, d, ok, !tc.lurks)
					}
					if tc.lurks && d.WriteFrom != LevelDiscord {
						t.Errorf("ChannelAccess(%v).WriteFrom = %q; want %q", id, d.WriteFrom, LevelDiscord)
					}
				}
				if d := policy.GuildAccess(live{st}, gAlpha); !d.Read || d.Writable() == tc.lurks {
					t.Errorf("GuildAccess = %+v; want readable and writable=%t", d, !tc.lurks)
				}
				if d, ok := policy.ChannelAccess(live{st}, dmHuman); !ok || !d.Writable() {
					t.Errorf("DM access = %+v, %t; want writable", d, ok)
				}
			}
		})
	}
}

func TestGuestWritesRespectTokenACL(t *testing.T) {
	st := newFakeState()
	st.lookups[lookupKey(sdk.EntityGuild, gAlpha)] = raw(map[string]any{"joined_at": nil})
	st.lookups[lookupKey(sdk.EntityMember, gAlpha, me)] = raw(map[string]any{"flags": 16})
	policy := Policy{Channels: map[snowflake.ID]Rule{general: {Read: Allow, Write: Allow}}}
	if d, ok := policy.ChannelAccess(live{st}, general); !ok || !d.Read || !d.Writable() {
		t.Fatalf("granted guest channel = %+v, %t; want readable and writable", d, ok)
	}
	for _, id := range []snowflake.ID{lobby, staff, betaChat} {
		if d, ok := policy.ChannelAccess(live{st}, id); !ok || d.Writable() {
			t.Errorf("ungranted guest channel %v = %+v, %t; want no writes", id, d, ok)
		}
	}
	st.lookups[lookupKey(sdk.EntityMember, gAlpha, me)] = raw(map[string]any{"flags": 0})
	if d, ok := policy.ChannelAccess(live{st}, general); !ok || !d.Read || d.Writable() {
		t.Fatalf("same grant while lurking = %+v, %t; want read-only", d, ok)
	}
}

func TestChannelClass(t *testing.T) {
	st := newFakeState()
	for id, want := range map[snowflake.ID]Class{
		general: ClassPublic, staff: ClassPrivate, thPub: ClassPublic, thPriv: ClassPrivate,
		dmHuman: ClassDMs, dmBot: ClassBotDMs, groupDM: ClassGroupDMs,
	} {
		if d, _ := (Policy{}).ChannelAccess(live{st}, id); d.Class != want {
			t.Errorf("ChannelAccess(%v).Class = %q; want %q", id, d.Class, want)
		}
	}
	if _, ok := (Policy{}).ChannelAccess(live{st}, 999); ok {
		t.Error("ChannelAccess of an unknown channel reported it")
	}
}

func TestClassAndGuildAccess(t *testing.T) {
	st := newFakeState()
	def := Policy{}
	if d := def.ClassAccess(ClassSettings); !d.Read || d.Write != Deny {
		t.Errorf("default settings = %+v; want read only", d)
	}
	if d := def.ClassAccess(ClassRelationships); d.Read {
		t.Errorf("default relationships = %+v; want denied", d)
	}
	if d := def.GuildAccess(live{st}, gAlpha); !d.Read || d.Write != Deny {
		t.Errorf("default server = %+v; want read only", d)
	}
	p := Policy{Classes: map[Class]Rule{ClassSettings: {Write: Ask}, ClassRelationships: {Read: Allow}}}
	if d := p.ClassAccess(ClassSettings); d.Write != Ask || d.WriteFrom != LevelClass {
		t.Errorf("settings with write ask = %+v", d)
	}
	if d := p.ClassAccess(ClassRelationships); !d.Read {
		t.Errorf("relationships allowed = %+v", d)
	}
	if d := (Policy{Classes: map[Class]Rule{ClassSettings: {Read: Deny, Write: Allow}}}).ClassAccess(ClassSettings); d.Read || d.Write != Deny {
		t.Errorf("settings write without read = %+v", d)
	}
	if d := (Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}}).GuildAccess(live{st}, gAlpha); d.Read {
		t.Errorf("denied server = %+v", d)
	}
}

func TestPolicyValidate(t *testing.T) {
	bad := []Policy{
		{Classes: map[Class]Rule{"nope": {}}},
		{Classes: map[Class]Rule{ClassSystemDMs: {Read: Allow, Write: Allow}}},
		{Classes: map[Class]Rule{ClassSystemDMs: {Write: Ask}}},
		{Channels: map[snowflake.ID]Rule{general: {Read: Ask}}},
		{Guilds: map[snowflake.ID]Rule{gAlpha: {Write: "maybe"}}},
	}
	for _, p := range bad {
		if p.Validate() == nil {
			t.Errorf("Validate(%+v) = nil; want an error", p)
		}
	}
	if err := (Policy{Classes: map[Class]Rule{ClassDMs: {Read: Allow, Write: Ask}}}).Validate(); err != nil {
		t.Errorf("Validate(valid) = %v", err)
	}
}

func TestGrants(t *testing.T) {
	if (Policy{}).grants(writeOf) {
		t.Error("empty policy writes")
	}
	if !(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Ask}}}).grants(writeOf) {
		t.Error("ask policy does not write")
	}
	if (Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Write: Deny}}}).grants(writeOf) {
		t.Error("deny policy writes")
	}
}
