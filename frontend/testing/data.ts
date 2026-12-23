import { isPrivateChannel, isThread, type Channel, type DiscordData, type Guild, type Role, type User } from "@wailscord/api";

export const user = (id: string, username: string, global_name: string | null, extra: Partial<User> = {}): User =>
  ({ id, username, discriminator: "0", global_name, avatar: null, ...extra });

export const role = (id: string, name: string): Role =>
  ({ id, name, color: 0, hoist: false, position: 1, permissions: "0", managed: false, mentionable: false });

export const guild = (id: string, name: string, roles: Role[] = []): Guild =>
  ({ id, name, icon: null, owner_id: "1", features: [], roles, emojis: [] });

interface World {
  me?: User;
  users?: User[];
  guilds?: Guild[];
  channels?: Channel[];
}

export function discordData({ me, users = [], guilds = [], channels = [] }: World): DiscordData {
  const known = me ? [me, ...users] : users;
  const data: Partial<DiscordData> = {
    getCurrentUser: () => me,
    getUser: (id) => known.find((entry) => entry.id === id),
    getGuilds: () => guilds,
    getGuild: (id) => guilds.find((entry) => entry.id === id),
    getRole: (guildId, id) => guilds.find((entry) => entry.id === guildId)?.roles.find((entry) => entry.id === id),
    getChannel: (id) => channels.find((entry) => entry.id === id),
    getGuildChannels: (id) => channels.filter((entry) => entry.guild_id === id && !isThread(entry)),
    getActiveThreads: (id, parent) => channels.filter((entry) => entry.guild_id === id && entry.parent_id === parent && isThread(entry)),
    getPrivateChannels: () => channels.filter(isPrivateChannel),
  };
  return data as DiscordData;
}
