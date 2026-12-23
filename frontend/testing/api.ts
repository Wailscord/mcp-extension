import type { Channel, User } from "@wailscord/api";

export const ChannelType = { GUILD_TEXT: 0, DM: 1, GUILD_VOICE: 2, GROUP_DM: 3, GUILD_CATEGORY: 4, PUBLIC_THREAD: 11, PRIVATE_THREAD: 12, GUILD_APP: 21 } as const;

type Typed = Pick<Channel, "type">;

export const isPrivateChannel = ({ type }: Typed) => type === ChannelType.DM || type === ChannelType.GROUP_DM;
export const isThread = ({ type }: Typed) => type === ChannelType.PUBLIC_THREAD || type === ChannelType.PRIVATE_THREAD;
export const isInterviewChannel = (channel: Channel) => ((channel.flags ?? 0) & (1 << 16)) !== 0;
export const supportsChannelApp = (type: unknown) => type === ChannelType.GUILD_VOICE || type === ChannelType.GUILD_APP;
export const userTag = ({ username, discriminator }: User) => discriminator === "0" ? username : `${username}#${discriminator}`;
