import { ChannelType, isPrivateChannel, supportsChannelApp, type DiscordData } from "@wailscord/api";
import { dmIdentity } from "./tree";

function destinationLabel(data: DiscordData, value: object): string | undefined {
  if (!("id" in value) || typeof value.id !== "string" || !("type" in value)) return;
  if (supportsChannelApp(value.type) && "application_id" in value && "guild_id" in value) {
    const channel = data.getChannel(value.id);
    const name = channel && channel.type === value.type && channel.guild_id === value.guild_id &&
      channel.application_id === value.application_id && channel.name;
    const kind = value.type === ChannelType.GUILD_VOICE ? "Voice Channel" : "App Channel";
    return `${name ? `#${name}` : kind} (${value.id})\nApplication: ${value.application_id}\nServer: ${value.guild_id}`;
  }
  if ("guild_id" in value && typeof value.guild_id === "string") {
    const channel = data.getChannel(value.id);
    const matches = channel && !isPrivateChannel(channel) && channel.type === value.type && channel.guild_id === value.guild_id &&
      (!supportsChannelApp(channel.type) || !channel.application_id) && (!("parent_id" in value) || value.parent_id === channel.parent_id);
    const label = matches ? describeString(data, "channel_id", value.id) : `Channel (${value.id})`;
    return `${label}\nServer: ${value.guild_id}${"parent_id" in value ? `\nParent: ${value.parent_id}` : ""}`;
  }
  if (!("recipient_ids" in value) || !Array.isArray(value.recipient_ids)) return;
  const kind = value.type === ChannelType.GROUP_DM ? "Group DM" : "bot_dm" in value && value.bot_dm ? "Bot DM" : "DM";
  const names = value.recipient_ids.map((id: string) => {
    const user = data.getUser(id);
    return user?.id === id ? `@${user.username} (${id})` : id;
  });
  return `${kind} (${value.id})\n${names.join("\n")}`;
}

export function approvalFields(args: unknown): [string, unknown][] {
  if (!args || typeof args !== "object" || Array.isArray(args)) return [];
  if (!("destination" in args) || !("action" in args)) return Object.entries(args);
  const { action, destination } = args;
  if (!action || typeof action !== "object" || !("channel_id" in action) || typeof action.channel_id !== "string" ||
    !destination || typeof destination !== "object" || !("id" in destination) || destination.id !== action.channel_id.trim()) return [];
  return Object.entries(action).map(([key, value]) => [key, key === "channel_id" ? destination : value]);
}

export function describeArg(data: DiscordData, key: string, value: unknown): string {
  const target = key === "channel_id" && value && typeof value === "object" ? destinationLabel(data, value) : undefined;
  const text = target ?? (typeof value === "string" ? shortenFile(key, describeString(data, key, value)) :
    JSON.stringify(value, (name, item: unknown) => typeof item === "string" ? shortenFile(name, item) : item, 2));
  return escapeDirectionControls(text);
}

function shortenFile(key: string, value: string): string {
  const [, type, content] = /^data:([^;,]*);base64,(.*)$/s.exec(value) ?? (key === "base64" ? ["", "", value] : []);
  if (content === undefined) return value;
  return `${type || "File"}, ${Math.max(1, Math.round(content.length * 0.75 / 1024))} KB`;
}

export function escapeDirectionControls(text: string) {
  return text.replaceAll(/\p{Bidi_Control}/gu, (char) => `\\u${char.charCodeAt(0).toString(16).padStart(4, "0")}`);
}

function describeString(data: DiscordData, key: string, value: string): string {
  if (key === "role_id") {
    const role = data.getGuilds().map((g) => data.getRole(g.id, value)).find((r) => r != null);
    if (role) return `@${role.name} (${value})`;
  }
  if (key === "parent_id" || key.endsWith("channel_id")) {
    const c = data.getChannel(value);
    if (c && isPrivateChannel(c)) {
      const { name, kind } = dmIdentity(c, data.getCurrentUser()?.id, data.getUser);
      return `${kind === "groupDm" ? "Group DM" : "DM with"} ${name} (${value})`;
    }
    if (c?.name) {
      const server = c.guild_id && data.getGuild(c.guild_id)?.name;
      return `${server ? `${server} / ` : ""}#${c.name} (${value})`;
    }
  }
  if (key === "guild_id") {
    const guild = data.getGuild(value);
    if (guild) return `${guild.name} (${value})`;
  }
  if (key === "user_id") {
    const u = data.getUser(value);
    if (u) return `${u.global_name ?? u.username} (${value})`;
  }
  return value;
}

export function duration(ns: number | undefined): string {
  if (!ns) return "";
  const ms = ns / 1e6;
  return ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(1)} s`;
}
