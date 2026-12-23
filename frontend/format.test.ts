import { ChannelType, type Channel } from "@wailscord/api";
import { expect, test } from "vitest";
import { approvalFields, describeArg } from "./format";
import { discordData, guild, role, user } from "./testing/data";

const nova = user("101", "nova", "Nova\u202e");
const robot = user("102", "robot\u202e", "Robot", { bot: true });
const dm: Channel = { id: "201", type: ChannelType.DM, recipient_ids: [nova.id] };
const withChannel = (channel: Channel) => discordData({ users: [nova, robot], channels: [channel] });

test("approval details keep the destination ID and expose direction overrides in names and nested values", () => {
  const data = withChannel(dm);
  const label = describeArg(data, "channel_id", dm.id);
  expect(label).toContain("DM with Nova\\u202e");
  expect(label.endsWith(`(${dm.id})`)).toBe(true);
  expect(describeArg(data, "content", "line 1\nline 2\u2069")).toBe("line 1\nline 2\\u2069");
  expect(describeArg(data, "user_settings", { status: { text: "abc\u202e" } })).toContain("abc\\u202e");
});

test("approvals name roles and parents and sum up files", () => {
  const data = discordData({
    guilds: [guild("10", "Garden", [role("12", "Helpers")])],
    channels: [{ id: "11", type: ChannelType.GUILD_TEXT, guild_id: "10", name: "general" }],
  });
  const content = "A".repeat(4096);
  expect(describeArg(data, "role_id", "12")).toBe("@Helpers (12)");
  expect(describeArg(data, "parent_id", "11")).toBe("Garden / #general (11)");
  expect(describeArg(data, "image", `data:image/png;base64,${content}`)).toBe("image/png, 3 KB");
  expect(describeArg(data, "files", [{ name: "a.zip", base64: content }])).toBe('[\n  {\n    "name": "a.zip",\n    "base64": "File, 3 KB"\n  }\n]');
  expect(describeArg(data, "content", "data: base64")).toBe("data: base64");
});

test("the approval card names the reviewed recipients, never the channel's new occupants", () => {
  const action = { channel_id: dm.id, content: "for the group" };
  const destination = { type: ChannelType.GROUP_DM, id: dm.id, recipient_ids: [robot.id, "999"] };
  const fields = Object.fromEntries(approvalFields({ action, destination }));
  expect(describeArg(withChannel(dm), "channel_id", fields.channel_id)).toBe(`Group DM (${dm.id})\n@robot\\u202e (${robot.id})\n999`);
  expect(fields.content).toBe(action.content);
  expect(approvalFields({ action, destination: { ...destination, id: "202" } })).toEqual([]);
});

test("a voice approval cannot borrow its label from a new app or a different channel type", () => {
  const destination = { type: ChannelType.GUILD_VOICE, id: "22", application_id: "77", guild_id: "33" };
  const current: Channel = { ...destination, name: "Lounge" };
  const describe = (channel: Channel) => describeArg(withChannel(channel), "channel_id", destination);
  expect(describe(current)).toBe("#Lounge (22)\nApplication: 77\nServer: 33");
  for (const change of [{ application_id: "88" }, { application_id: undefined }, { type: ChannelType.GUILD_APP }]) {
    expect(describe({ ...current, ...change })).toBe("Voice Channel (22)\nApplication: 77\nServer: 33");
  }
  const before = { id: "22", type: ChannelType.GUILD_VOICE, guild_id: "33" };
  expect(describeArg(withChannel(current), "channel_id", before)).not.toContain("Lounge");
});

test("approval labels retain the reviewed parent when a thread moves", () => {
  const destination = { type: ChannelType.PUBLIC_THREAD, id: "20", guild_id: "10", parent_id: "11" };
  const label = describeArg(withChannel({ ...destination, name: "new thread", parent_id: "12" }), "channel_id", destination);
  expect(label).toBe("Channel (20)\nServer: 10\nParent: 11");
});
