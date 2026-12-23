import type { ExtensionContext } from "@wailscord/api";
import { errorMessage, type ClientRequest, type McpApi } from "./api";

async function run({ voice, openChannel }: ExtensionContext, { action, channelId = "", guildId, messageId, mute, deafen }: ClientRequest) {
  if (action === "open") return openChannel({ guildId, channelId, messageId });
  if (action === "join") return voice.join(channelId);
  if (voice.getChannelId() !== channelId) throw new Error("The user's call is on another device or has ended.");
  if (action === "leave") return voice.leave();
  if (deafen && mute === false) throw new Error("A deafened user is always muted.");
  if (deafen !== undefined || mute === false) voice.setDeafened(deafen ?? false);
  if (mute !== undefined) voice.setMuted(mute);
}

export function handleClientActions(ctx: ExtensionContext, api: McpApi) {
  return api.onClient(async (request) => {
    const error = await run(ctx, request).then(() => undefined, errorMessage);
    await api.clientDone(request.id, error);
  });
}
