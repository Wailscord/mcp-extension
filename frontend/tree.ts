import { ChannelType, isInterviewChannel, isPrivateChannel, isThread, userTag, type Channel, type DiscordData, type User } from "@wailscord/api";
import type { Policy } from "./api";

export type NodeKind = "guild" | "category" | "channel" | "thread" | "dm" | "botDm" | "systemDm" | "groupDm";

export interface TreeNode {
  kind: NodeKind;
  id: string;
  name: string;
  scope: "guilds" | "channels";
  type?: number;
  context?: string;
  masked?: boolean;
  recipients?: { id: string; handle?: string; display?: string | null }[];
  children: TreeNode[];
}

export function nodeKey(node: TreeNode) {
  return `${node.scope === "guilds" ? "guild" : "channel"}:${node.id}`;
}

function byPosition(a: Channel, b: Channel): number {
  return (a.position ?? 0) - (b.position ?? 0) || a.id.localeCompare(b.id);
}

function channelNode(c: Channel, threads: Channel[]): TreeNode {
  return {
    kind: "channel",
    id: c.id,
    name: c.name ?? c.id,
    scope: "channels",
    type: c.type,
    children: threads.map((t) => ({ kind: "thread", id: t.id, name: t.name ?? t.id, scope: "channels", type: t.type, children: [] })),
  };
}

export function guildChildren(data: DiscordData, guildId: string): TreeNode[] {
  const all = data.getGuildChannels(guildId);
  const categories = new Map<string, TreeNode>();
  for (const cat of all.filter((c) => c.type === ChannelType.GUILD_CATEGORY).sort(byPosition)) {
    categories.set(cat.id, {
      kind: "category", id: cat.id, name: cat.name ?? cat.id, scope: "channels", type: cat.type, children: [],
    });
  }
  const top: TreeNode[] = [];
  for (const c of all.filter((c) => c.type !== ChannelType.GUILD_CATEGORY).sort(byPosition)) {
    const parent = c.parent_id ? categories.get(c.parent_id) : undefined;
    (parent?.children ?? top).push(channelNode(c, data.getActiveThreads(guildId, c.id)));
  }
  return top.concat(...categories.values());
}

export function guildNodes(data: DiscordData): TreeNode[] {
  return data
    .getGuilds()
    .map((g) => ({ kind: "guild" as const, id: g.id, name: g.name, scope: "guilds" as const, children: [] }));
}

function handle(user: User) {
  return user.discriminator === "0" ? `@${user.username}` : userTag(user);
}

export function dmIdentity(c: Channel, me: string | undefined, getUser: (id: string) => User | undefined, detail: "name" | "recipients" | "hidden" = "name") {
  const ids = (c.recipient_ids ?? c.recipients?.map((u) => u.id) ?? []).filter((id) => id !== me);
  const user = (id: string) => getUser(id) ?? c.recipients?.find((u) => u.id === id);
  const peer = c.type === ChannelType.DM && ids.length === 1 ? user(ids[0]) : undefined;
  const kind: NodeKind = c.type === ChannelType.GROUP_DM ? "groupDm" : peer?.system ? "systemDm"
    : peer?.bot && !isInterviewChannel(c) ? "botDm" : "dm";
  if (detail === "hidden") {
    const label = kind === "groupDm" ? "Group DM" : kind === "botDm" ? "Bot DM" : kind === "systemDm" ? "Official DM" : "DM";
    return { kind, name: label, masked: true };
  }
  const recipients = detail === "recipients" ? ids.map((id) => {
    const u = peer ?? user(id);
    return { id, handle: u && handle(u), display: u?.global_name };
  }) : undefined;
  if (peer) {
    const tag = handle(peer);
    return { kind, name: peer.global_name ? `${peer.global_name} (${tag})` : tag, recipients };
  }
  const name = c.name || ids.map((id) => {
    const u = user(id);
    return u?.global_name ?? u?.username ?? id;
  }).join(", ") || c.id;
  return { kind, name, recipients };
}

export function dmNodes(data: DiscordData, includeRecipients = true): TreeNode[] {
  const me = data.getCurrentUser()?.id;
  return data
    .getPrivateChannels()
    .filter(isPrivateChannel)
    .sort((a, b) => (b.last_message_id ?? "0").localeCompare(a.last_message_id ?? "0", undefined, { numeric: true }))
    .map((c) => ({ ...dmIdentity(c, me, data.getUser, includeRecipients ? "recipients" : "hidden"), id: c.id, scope: "channels", type: c.type, children: [] }));
}

export function filterTree(nodes: TreeNode[], query: string): TreeNode[] {
  const q = query.trim().toLowerCase();
  if (!q) return nodes;
  const out: TreeNode[] = [];
  for (const n of nodes) {
    if (n.name.toLowerCase().includes(q) || n.context?.toLowerCase().includes(q) || n.id.includes(q) || n.recipients?.some((recipient) =>
      recipient.id.includes(q) || recipient.handle?.toLowerCase().includes(q) || recipient.display?.toLowerCase().includes(q))) {
      out.push(n);
      continue;
    }
    const children = filterTree(n.children, q);
    if (children.length) out.push({ ...n, children });
  }
  return out;
}

export function flatten(nodes: TreeNode[], expanded?: ReadonlySet<string>): TreeNode[] {
  const out: TreeNode[] = [];
  function visit(list: TreeNode[]) {
    for (const n of list) {
      out.push(n);
      if (n.children.length && (!expanded || expanded.has(nodeKey(n)))) visit(n.children);
    }
  }
  visit(nodes);
  return out;
}

export function overrideNodes(data: DiscordData, policy: Policy, includeRecipients = true): TreeNode[] {
  const rows: TreeNode[] = [];
  for (const id of Object.keys(policy.guilds ?? {})) {
    const name = data.getGuild(id)?.name ?? `Server ${id}`;
    rows.push({ id, name, kind: "guild", scope: "guilds", children: [] });
  }
  for (const id of Object.keys(policy.channels ?? {})) {
    const c = data.getChannel(id);
    if (c && isPrivateChannel(c)) {
      rows.push({ id, ...dmIdentity(c, data.getCurrentUser()?.id, data.getUser, includeRecipients ? "recipients" : "hidden"), scope: "channels", children: [] });
      continue;
    }
    const kind = c?.type === ChannelType.GUILD_CATEGORY ? "category" : c && isThread(c) ? "thread" : "channel";
    const parent = c?.parent_id && kind !== "category" ? data.getChannel(c.parent_id) : undefined;
    const container = parent?.guild_id && parent.guild_id === c?.guild_id && !isPrivateChannel(parent) ? parent.name ?? undefined : undefined;
    const server = c?.guild_id && data.getGuild(c.guild_id)?.name;
    const context = server && container ? `${server} / ${container}` : server || container;
    rows.push({ id, name: c?.name || `Channel ${id}`, context, kind, scope: "channels", children: [] });
  }
  return rows;
}

const conversation = (data: DiscordData, channel: Channel): unknown[] => [channel, ...(channel.recipient_ids ?? []).map((id) => data.getUser(id))];

export function conversationSources(data: DiscordData): unknown[] {
  return [data.getCurrentUser(), ...data.getPrivateChannels().flatMap((channel) => conversation(data, channel))];
}

export function guildSources(data: DiscordData, isOpen: (guildId: string) => boolean): unknown[] {
  const me = data.getCurrentUser()?.id ?? "";
  return data.getGuilds().flatMap((guild) => {
    const member = data.getMember(guild.id, me);
    const channels = isOpen(guild.id) ? data.getGuildChannels(guild.id) : [];
    return [guild, member?.roles, member?.pending, ...channels.flatMap((channel) => [channel, ...data.getActiveThreads(guild.id, channel.id)])];
  });
}

export function overrideSources(data: DiscordData, policy: Policy): unknown[] {
  const guilds = Object.keys(policy.guilds ?? {}).map((id) => data.getGuild(id));
  return [data.getCurrentUser(), ...guilds, ...Object.keys(policy.channels ?? {}).flatMap((id) => {
    const channel = data.getChannel(id);
    if (!channel) return [undefined];
    return [data.getChannel(channel.parent_id ?? ""), data.getGuild(channel.guild_id ?? ""), ...conversation(data, channel)];
  })];
}
