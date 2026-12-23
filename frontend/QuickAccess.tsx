import { useEffect, useState } from "react";
import { ChannelType, FormText, isPrivateChannel, isThread, Modal, Text, Tooltip, useStreamerMode, type Channel, type DiscordData, type ExtensionContext, type Guild } from "@wailscord/api";
import { PencilIcon } from "@wailscord/api/icons";
import { AccessCells, ColumnHeader } from "./AccessRow";
import { errorMessage, ruleOf, withRule } from "./api";
import type { Access, Decision, McpApi, Mode, TokenInfo } from "./api";
import { escapeDirectionControls } from "./format";
import { TokenModal, useTokens } from "./McpSettings";
import { dmIdentity } from "./tree";

export type AccessTarget = { guild: Guild } | { channel: Channel };

function describe(data: DiscordData, target: AccessTarget, hidden: boolean) {
  if ("guild" in target) return { name: target.guild.name, columns: ["read", "write", "manage"] satisfies Access[], official: false, inherits: "Channels follow the server unless they have their own rule." };
  const { channel } = target;
  if (isPrivateChannel(channel)) {
    const { name, kind } = dmIdentity(channel, data.getCurrentUser()?.id, data.getUser, hidden ? "hidden" : "name");
    return { name, columns: ["read", "write"] satisfies Access[], official: kind === "systemDm", inherits: "Without a rule here, the agent's rule for this kind of conversation applies." };
  }
  const category = channel.type === ChannelType.GUILD_CATEGORY;
  const name = channel.name ?? channel.id;
  return { name: category ? name : `#${name}`, columns: ["read", "write", "manage"] satisfies Access[], official: false,
    inherits: isThread(channel) ? "Without a rule here, the channel's rule applies." : category ? "Channels in this category follow it unless they have their own rule."
      : "Without a rule here, the category's or server's rule applies." };
}

interface RowProps {
  api: McpApi;
  token: TokenInfo;
  target: AccessTarget;
  info: ReturnType<typeof describe>;
  onEdit: () => void;
}

function TokenAccess({ api, token, target, info, onEdit }: RowProps) {
  const scope = "guild" in target ? "guilds" : "channels";
  const { id } = "guild" in target ? target.guild : target.channel;
  const [decision, setDecision] = useState<Decision>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const { policy } = token;
  useEffect(() => {
    let live = true;
    const kind = scope === "guilds" ? "guild" : "channel";
    api.preview(policy, [{ kind, id }]).then((result) => live && setDecision(result[`${kind}:${id}`]), (e: unknown) => live && setError(errorMessage(e)));
    return () => { live = false; };
  }, [api, policy, scope, id]);
  const change = async (field: Access, mode: Mode) => {
    setSaving(true);
    setError("");
    try {
      await api.updateToken(token.id, { policy: withRule(policy, scope, id, field, mode) });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setSaving(false);
    }
  };
  return <>
    <div className="mcpRow">
      <span className="mcpRowName">
        <bdi className="mcpRowLabel">{token.name}</bdi>
        <Tooltip text="Edit all access" position="top">
          <button type="button" className="mcpIconButton mcpQuickEdit" aria-label={`Edit all access of ${token.name}`} onClick={onEdit}>
            <PencilIcon size="xs" color="currentColor" />
          </button>
        </Tooltip>
      </span>
      <AccessCells label={`${info.name} for ${token.name}`} rule={ruleOf(policy, scope, id)} decision={decision} columns={info.columns}
        official={info.official} disabled={saving} onChange={(field, mode) => void change(field, mode)} />
    </div>
    {error && <Text variant="body-sm/normal" color="text-feedback-critical" role="alert">{error}</Text>}
  </>;
}

export function QuickAccess({ ctx, api, target, close }: { ctx: ExtensionContext; api: McpApi; target: AccessTarget; close: () => void }) {
  const tokens = useTokens(api);
  const streaming = useStreamerMode().enabled;
  const info = describe(ctx.data, target, streaming);
  return <Modal title="MCP Access" subtitle={escapeDirectionControls(info.name)} size="dynamic" onClose={close}>
    <div className="mcpEditor mcpQuick">
      <FormText>{info.inherits} Changes apply at once.</FormText>
      <div className="mcpRows">
        <ColumnHeader title="Agents" />
        {tokens.map((token) => <TokenAccess key={token.id} api={api} token={token} target={target} info={info}
          onEdit={() => ctx.ui.openModal((done) => <TokenModal ctx={ctx} api={api} close={done} token={token} />)} />)}
      </div>
    </div>
  </Modal>;
}
