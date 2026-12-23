import { ChannelType, defineExtension, type ExtensionContext } from "@wailscord/api";
import { mcpApi, type McpApi } from "./api";
import { ApprovalOverlay } from "./Approvals";
import { handleClientActions } from "./clientActions";
import { publishDeviceSettings } from "./device";
import { McpSettings } from "./McpSettings";
import { QuickAccess, type AccessTarget } from "./QuickAccess";
import { observeSnapshot } from "./snapshot";
import "./mcp.css";

function addAccessMenus(ctx: ExtensionContext, api: McpApi, hasAgents: () => boolean) {
  const open = (target: AccessTarget) => { ctx.ui.openModal((close) => <QuickAccess ctx={ctx} api={api} target={target} close={close} />); };
  const conversation = (id: string | undefined, userId: string) => {
    const channel = id ? ctx.data.getChannel(id) : undefined;
    return channel?.type === ChannelType.DM && channel.recipient_ids?.includes(userId) ? channel : undefined;
  };
  const item = { id: "mcp-access", label: "MCP Access" };
  ctx.ui.addContextMenuItem("guild", { ...item, visible: hasAgents, onSelect: ({ guild }) => open({ guild }) });
  ctx.ui.addContextMenuItem("channel", { ...item, visible: hasAgents, onSelect: ({ channel }) => open({ channel }) });
  ctx.ui.addContextMenuItem("user", {
    ...item,
    visible: ({ user, channelId }) => hasAgents() && conversation(channelId, user.id) !== undefined,
    onSelect: ({ user, channelId }) => {
      const channel = conversation(channelId, user.id);
      if (channel) open({ channel });
    },
  });
}

export default defineExtension((ctx) => {
  const api = mcpApi(ctx);
  ctx.ui.addSettingsSection({ id: "mcp", label: "MCP Server", component: () => <McpSettings ctx={ctx} api={api} /> });
  ctx.ui.addSlot("app.overlays", () => <ApprovalOverlay api={api} data={ctx.data} />);

  let agents = false;
  addAccessMenus(ctx, api, () => agents);
  const cleanups = [
    observeSnapshot(api.tokens, api.onTokens, [], (_, event) => event ?? [], (tokens) => { agents = tokens.length > 0; }),
    handleClientActions(ctx, api),
    publishDeviceSettings(ctx),
  ];
  return () => { for (const stop of cleanups) stop(); };
});
