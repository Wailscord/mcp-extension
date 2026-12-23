import { ChannelType, type Channel } from "@wailscord/api";
import { expect, test } from "vitest";
import { actionLimit, withAction, withRule, type Area } from "./api";
import { discordData, guild, user } from "./testing/data";
import { dmIdentity, dmNodes, filterTree, flatten, guildChildren, guildNodes, guildSources, nodeKey, overrideNodes, overrideSources } from "./tree";

const me = user("100", "me", "Me");
const nova = user("101", "nova", "Nova");
const pingu = user("102", "pingu", "Pingu", { bot: true });
const juno = user("103", "junebug", "Juno");
const official = user("104", "discord", "Discord", { system: true });
const users = [nova, pingu, juno, official];
const dm: Channel = { id: "201", type: ChannelType.DM, recipient_ids: [nova.id] };
const bot: Channel = { id: "202", type: ChannelType.DM, recipient_ids: [me.id, pingu.id] };
const group: Channel = { id: "203", type: ChannelType.GROUP_DM, name: "Weekend plans", recipient_ids: [nova.id, juno.id] };
const unnamed: Channel = { id: "204", type: ChannelType.GROUP_DM, recipient_ids: [juno.id, pingu.id] };
const channels = [dm, bot, group, unnamed];
const data = discordData({ me, users, channels });

test("only a DM with a single bot counts as a bot DM, except for interviews", () => {
  const kind = (channel: Channel) => dmIdentity(channel, me.id, data.getUser).kind;
  expect(kind(bot)).toBe("botDm");
  expect(kind({ ...bot, recipient_ids: [pingu.id, nova.id] })).toBe("dm");
  expect(kind({ ...bot, type: ChannelType.GROUP_DM })).toBe("groupDm");
  expect(kind({ ...bot, flags: 1 << 16 })).toBe("dm");
  expect(kind({ ...bot, recipient_ids: [official.id] })).toBe("systemDm");
  expect(kind({ ...bot, recipient_ids: ["999"] })).toBe("dm");
});

test("groups are found by name, handle, display name and ID of the people in them, but not by the user's own", () => {
  const policy = withRule({}, "channels", group.id, "read", "allow");
  const world = discordData({ me, users, channels: [{ ...group, recipient_ids: [me.id, juno.id] }, dm] });
  for (const nodes of [dmNodes(world), overrideNodes(world, policy)]) {
    for (const query of ["Weekend plans", "@JUNEBUG", "Juno", juno.id]) expect(filterTree(nodes, query).map((node) => node.id)).toEqual([group.id]);
    expect(filterTree(nodes, me.id)).toEqual([]);
  }
});

test("streaming removes DM and group identities from display and search, not their rules", () => {
  const policy = { channels: Object.fromEntries(channels.map(({ id }) => [id, { read: "allow" as const }])) };
  for (const nodes of [dmNodes(data, false), overrideNodes(data, policy, false)]) {
    expect(JSON.stringify(nodes)).not.toMatch(/nova|pingu|june|juno|weekend/i);
    for (const { id } of users) expect(filterTree(nodes, id)).toEqual([]);
    for (const { id } of channels) expect(filterTree(nodes, id).map(nodeKey)).toEqual([`channel:${id}`]);
    expect(filterTree(nodes, bot.id)[0].kind).toBe("botDm");
  }
  expect(filterTree(overrideNodes(data, policy), juno.username).map((node) => node.id).sort()).toEqual([group.id, unnamed.id]);
});

const garden = guild("10", "Garden");
const text = (id: string, name: string): Channel => ({ id, name, type: ChannelType.GUILD_TEXT, guild_id: garden.id });
const thread = (id: string, parent_id: string): Channel => ({ id, parent_id, name: "release", type: ChannelType.PUBLIC_THREAD, guild_id: garden.id });
const server = discordData({ me, guilds: [garden], channels: [text("10", "general"), text("11", "projects"), thread("20", "10"), thread("21", "11")] });

test("a server and its channel with the same ID expand independently and thread overrides name their parents", () => {
  const trees = guildNodes(server).map((node) => ({ ...node, children: guildChildren(server, node.id) }));
  const expanded = new Set([nodeKey(trees[0])]);
  expect(flatten(trees, expanded).map(nodeKey)).toEqual(["guild:10", "channel:10", "channel:11"]);
  expanded.add(nodeKey(trees[0].children[0]));
  expect(flatten(trees, expanded).map(nodeKey)).toEqual(["guild:10", "channel:10", "channel:20", "channel:11"]);
  const overrides = overrideNodes(server, { channels: { "20": { read: "deny" }, "21": { read: "allow" } } });
  expect(filterTree(overrides, "projects")).toMatchObject([{ id: "21", name: "release", context: "Garden / projects" }]);
  expect(filterTree(overrides, "release").map((node) => node.context)).toEqual(["Garden / general", "Garden / projects"]);
});

test("a closed conversation remains searchable by ID until both overrides are removed", () => {
  const id = "925000000000000001";
  const original = { channels: { [id]: { read: "allow", write: "ask" } } } as const;
  const askOnly = withRule(original, "channels", id, "read", "");
  expect(filterTree(overrideNodes(data, askOnly), id)).toMatchObject([{ id, scope: "channels", name: `Channel ${id}` }]);
  expect(overrideNodes(data, withRule(askOnly, "channels", id, "write", ""))).toEqual([]);
  expect(original.channels[id].read).toBe("allow");
});

test("the most specific action limit counts", () => {
  const policy = withAction(withAction(withAction({}, "*", "deny"), "@moderation", "ask"), "ban_member", "allow");
  const limit = (name: string, area: Area) => actionLimit(policy, { name, area });
  expect([limit("ban_member", "moderation"), limit("kick_member", "moderation"), limit("create_role", "roles")]).toEqual(["allow", "ask", "deny"]);
  expect(actionLimit({}, { name: "ban_member", area: "moderation" })).toBe("allow");
});

test("unchanged data gives the same sources, so the editor does not render in a loop", () => {
  const world = { ...server, getMember: () => ({ roles: garden.features, joined_at: null }) };
  const policy = { guilds: { "10": {}, "404": {} }, channels: { "20": {}, "404": {} } };
  for (const read of [() => guildSources(world, () => true), () => overrideSources(world, policy)]) {
    const [first, second] = [read(), read()];
    expect(first.length).toBeGreaterThan(3);
    expect(second.every((value, index) => Object.is(value, first[index]))).toBe(true);
  }
});
