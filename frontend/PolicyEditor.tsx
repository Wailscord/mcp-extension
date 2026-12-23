import { useEffect, useLayoutEffect, useState, type ComponentType } from "react";
import { Button, Checkbox, Modal, Scroller, TabBar, Text, TextInput, Tooltip, useStreamerMode, type ExtensionContext } from "@wailscord/api";
import {
  ChevronSmallDownIcon, ChevronSmallRightIcon, CircleInformationIcon, GroupIcon, RobotIcon, ServerIcon, TextIcon, ThreadIcon, UserIcon, type IconProps,
} from "@wailscord/api/icons";
import { AccessCells, ColumnHeader } from "./AccessRow";
import { ActionLimits } from "./ActionLimits";
import { CLASSES, CLASS_LABELS, CLASS_NOTES, errorMessage, ruleOf, withRule } from "./api";
import type { Access, ClassName, McpApi, Policy, Preview, ServerStatus, TokenInfo, ToolProvider } from "./api";
import { escapeDirectionControls } from "./format";
import { nodeKey } from "./tree";
import type { NodeKind, TreeNode } from "./tree";
import { useEditorTree } from "./useEditorTree";

function nodeColumns(node: TreeNode): Access[] {
  return node.kind === "dm" || node.kind === "botDm" || node.kind === "groupDm" ? ["read", "write"] : ["read", "write", "manage"];
}

const KIND_ICONS: Partial<Record<NodeKind, ComponentType<IconProps>>> = {
  guild: ServerIcon,
  channel: TextIcon,
  thread: ThreadIcon,
  dm: UserIcon,
  botDm: RobotIcon,
  systemDm: CircleInformationIcon,
  groupDm: GroupIcon,
};

interface RowProps {
  policy: Policy;
  onChange: (p: Policy) => void;
  preview: Preview;
}

const CHANNEL_CLASSES: ClassName[] = ["publicChannels", "privateChannels"];
const WRITE_ONLY: ClassName[] = ["profile", "servers"];

function classColumns(c: ClassName): Access[] {
  if (CHANNEL_CLASSES.includes(c)) return ["read", "write", "manage"];
  return WRITE_ONLY.includes(c) ? ["write"] : ["read", "write"];
}

function ClassRows({ policy, onChange, preview, query, overridesOnly }: RowProps & { query: string; overridesOnly: boolean }) {
  const match = query.trim().toLowerCase();
  const classes = CLASSES.filter((c) => (!overridesOnly || policy.classes?.[c]) && CLASS_LABELS[c].toLowerCase().includes(match));
  if (!classes.length) return null;
  return (
    <div className="mcpRows">
      <ColumnHeader title="Classes" />
      {classes.map((c) => (
        <div key={c} className="mcpRow">
          <span className="mcpRowIdentity">
            <Text variant="body-md/medium">{CLASS_LABELS[c]}</Text>
            {CLASS_NOTES[c] && <Text variant="body-xs/normal" color="text-muted">{CLASS_NOTES[c]}</Text>}
          </span>
          <AccessCells label={CLASS_LABELS[c]} rule={ruleOf(policy, "classes", c)} decision={preview[`class:${c}`]} columns={classColumns(c)}
            official={c === "systemDms"} onChange={(field, mode) => onChange(withRule(policy, "classes", c, field, mode))} />
        </div>
      ))}
    </div>
  );
}

function ExtensionRows({ policy, onChange, preview, query, overridesOnly, extensions }: RowProps & { query: string; overridesOnly: boolean; extensions: ToolProvider[] }) {
  const match = query.trim().toLowerCase();
  const shown = extensions.filter((e) => (!overridesOnly || policy.extensions?.[e.id]) && `${e.name} ${e.id}`.toLowerCase().includes(match));
  if (!shown.length) return null;
  return <div className="mcpRows">
    <ColumnHeader title="Extensions" />
    {shown.map((e) => (
      <div key={e.id} className="mcpRow">
        <span className="mcpRowIdentity">
          <Text variant="body-md/medium">{e.name}</Text>
          <Text variant="body-xs/normal" color="text-muted">{e.tools.map((tool) => tool.title).join(", ")}. Only for resources the agent can already use.</Text>
        </span>
        <AccessCells label={e.name} rule={ruleOf(policy, "extensions", e.id)} decision={preview[`extension:${e.id}`]}
          columns={e.tools.some((tool) => tool.class !== "read") ? ["read", "write"] : ["read"]}
          onChange={(field, mode) => onChange(withRule(policy, "extensions", e.id, field, mode))} />
      </div>
    ))}
  </div>;
}

interface TreeProps extends RowProps {
  node: TreeNode;
  depth: number;
  expanded: ReadonlySet<string>;
  toggle?: (id: string) => void;
}

function ResourceName({ node, name, context }: { node: TreeNode; name: string; context?: string }) {
  const Icon = KIND_ICONS[node.kind];
  const recipients = node.recipients;
  const group = node.kind === "groupDm" && !!recipients?.length;
  const title = `${context ? `${context} / ` : ""}${name} (${node.id})`;
  const label = <span className="mcpRowName" title={recipients?.length ? undefined : title}>
    {Icon && <Icon size="xs" color="currentColor" className="mcpRowIcon" />}
    <span className="mcpRowIdentity">
      <bdi className="mcpRowLabel">{name}</bdi>
      {node.masked && <bdi className="mcpConversationId">{node.id}</bdi>}
      {context && <bdi className="mcpRowDetail">{context}</bdi>}
      {group && <bdi className="mcpRowDetail">{escapeDirectionControls(recipients.map((p) => p.handle ?? p.id).join(", "))}</bdi>}
    </span>
  </span>;
  if (!recipients?.length) return label;
  const members = recipients.map((p) => group && p.handle ? `${escapeDirectionControls(p.handle)} (${p.id})` : `User: ${p.id}`);
  const audience = [title, ...members].join("\n");
  return <Tooltip text={<span className="mcpAudience">{audience}</span>} position="top">
    <span tabIndex={0} aria-label={audience} className="mcpRecipientDetails">{label}</span>
  </Tooltip>;
}

function TreeRow({ node, depth, expanded, toggle, policy, onChange, preview }: TreeProps) {
  const key = nodeKey(node);
  const open = expanded.has(key);
  const children = node.children;
  const expandable = toggle != null && (node.kind === "guild" || children.length > 0);
  const rule = ruleOf(policy, node.scope, node.id);
  const official = node.kind === "systemDm" || preview[key]?.class === "systemDms";
  const name = escapeDirectionControls(node.name);
  const resource = node.kind === "channel" || node.kind === "thread" ? `#${name}` : name;
  const context = node.context && escapeDirectionControls(node.context);
  const label = node.masked ? `${resource} (${node.id})` : context ? `${resource} in ${context}` : resource;
  return (
    <>
      <div className={`mcpRow mcpRow-${node.kind}`} style={{ paddingInlineStart: `calc(8px + ${depth} * var(--mcp-indent, 20px))` }}>
        <button
          type="button"
          className="mcpChevron"
          aria-label={expandable ? `${open ? "Collapse" : "Expand"} ${name}` : undefined}
          aria-hidden={!expandable}
          aria-expanded={expandable ? open : undefined}
          disabled={!expandable}
          onClick={() => toggle?.(key)}
        >
          {expandable && (open ? <ChevronSmallDownIcon size="xs" /> : <ChevronSmallRightIcon size="xs" />)}
        </button>
        <ResourceName node={node} name={name} context={context} />
        <AccessCells label={label} rule={rule} decision={preview[key]} columns={nodeColumns(node)} official={official}
          unavailable={!!preview["class:settings"] && !preview[key]} onChange={(field, mode) => onChange(withRule(policy, node.scope, node.id, field, mode))} />
      </div>
      {open &&
        children.map((c) => (
          <TreeRow
            key={nodeKey(c)}
            node={c}
            depth={depth + 1}
            {...{ expanded, toggle, policy, onChange, preview }}
          />
        ))}
    </>
  );
}

const PREVIEW_DELAY_MS = 120;
const PREVIEW_REFRESH_MS = 30_000;

function usePreview(api: McpApi, policy: Policy, nodes: TreeNode[], onError: (e: string) => void): Preview {
  const [result, setResult] = useState<{ policy: Policy; nodes: TreeNode[]; preview: Preview }>();
  useEffect(() => {
    let live = true;
    const load = () => {
      const targets = nodes.map((n) => ({ kind: n.kind === "guild" ? ("guild" as const) : ("channel" as const), id: n.id }));
      api.preview(policy, targets).then(
        (preview) => live && setResult({ policy, nodes, preview }),
        (e: unknown) => live && onError(errorMessage(e)),
      );
    };
    const timer = setTimeout(load, PREVIEW_DELAY_MS);
    const refresh = setInterval(load, PREVIEW_REFRESH_MS);
    return () => {
      live = false;
      clearTimeout(timer);
      clearInterval(refresh);
    };
  }, [api, policy, nodes, onError]);
  return result?.policy === policy && result.nodes === nodes ? result.preview : {};
}

interface ResourceListProps extends RowProps {
  query: string;
  overridesOnly: boolean;
  tree: ReturnType<typeof useEditorTree>;
  extensions: ToolProvider[];
}

function DefaultOption({ policy, onChange }: Pick<RowProps, "policy" | "onChange">) {
  return <Checkbox
    checked={policy.denyByDefault ?? false}
    onChange={(denyByDefault) => onChange({ ...policy, denyByDefault })}
    description={policy.denyByDefault
      ? "Only explicit grants apply. Allowing a server includes its private channels."
      : "Defaults allow reading server details, public channels, bot DMs and settings. Allowing a server includes its private channels."}
  >
    Deny by default
  </Checkbox>;
}

function ResourceList({ tree, query, overridesOnly, extensions, ...props }: ResourceListProps) {
  const { shown, dms, open, targets, toggle } = tree;
  const rowProps = { ...props, expanded: open, toggle };
  return (
    <Scroller type="thin" fade>
      <DefaultOption policy={props.policy} onChange={props.onChange} />
      <ClassRows {...props} query={query} overridesOnly={overridesOnly} />
      <ExtensionRows {...props} query={query} overridesOnly={overridesOnly} extensions={extensions} />
      {shown.length > 0 && <ColumnHeader title={overridesOnly ? "Resource overrides" : "Servers"} />}
      <div className="mcpRows">
        {shown.map((g) => <TreeRow key={nodeKey(g)} node={g} depth={0} {...rowProps} />)}
      </div>
      {!targets.length && <Text variant="body-sm/normal" color="text-muted">{overridesOnly ? "No matching resource overrides" : "No matching servers or conversations"}</Text>}
      {dms.length > 0 && <ColumnHeader title="Direct Messages" />}
      <div className="mcpRows">
        {dms.map((d) => <TreeRow key={nodeKey(d)} node={d} depth={0} {...rowProps} />)}
      </div>
    </Scroller>
  );
}

interface EditorProps {
  api: McpApi;
  status?: ServerStatus;
  ctx: ExtensionContext;
  token?: TokenInfo;
  onSave: (name: string, policy: Policy) => Promise<void>;
  onClose: () => void;
}

export function PolicyEditor({ api, ctx, status, token, onSave, onClose }: EditorProps) {
  const [tab, setTab] = useState("resources");
  const streaming = useStreamerMode().enabled;
  const [name, setName] = useState(token?.name ?? "");
  const [policy, setPolicy] = useState<Policy>(token?.policy ?? {});
  const [query, setQuery] = useState("");
  useLayoutEffect(() => { if (streaming) setQuery(""); }, [streaming]);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [overridesOnly, setOverridesOnly] = useState(false);
  const tree = useEditorTree(ctx, query, streaming, overridesOnly ? policy : undefined);
  const preview = usePreview(api, policy, tree.targets, setError);
  const limits = Object.keys(policy.actions ?? {}).length;
  const save = async () => {
    setSaving(true);
    try {
      await onSave(name.trim(), policy);
    } catch (e) {
      setError(errorMessage(e));
      setSaving(false);
    }
  };
  return (
    <Modal
      title={token ? "Edit Token Access" : "Create Token"}
      subtitle={streaming ? undefined : token?.prefix}
      size="dynamic"
      onClose={onClose}
      dismissable={!saving}
      footer={
        <>
          <Button variant="brand" submitting={saving} disabled={!name.trim()} onClick={save}>
            {token ? "Save Changes" : "Create"}
          </Button>
          <Button variant="transparent" disabled={saving} onClick={onClose}>
            Cancel
          </Button>
        </>
      }
    >
      <div className="mcpEditor" inert={saving}>
        <div className="mcpEditorTop">
          <TextInput value={name} onChange={setName} aria-label="Token name" placeholder="Token name" maxLength={64} autoFocus={!token} />
          <TabBar type="top-pill" selected={tab} onSelect={setTab} aria-label="Token access" items={[
            { id: "resources", label: "Resources" },
            { id: "actions", label: limits ? `Action Limits (${limits})` : "Action Limits" },
          ]} />
        </div>
        {error && <Text variant="body-sm/normal" color="text-feedback-critical">{error}</Text>}
        {tab === "actions" ? (
          status ? <ActionLimits tools={status.tools} policy={policy} onChange={setPolicy} /> :
            <Text variant="body-sm/normal" color="text-feedback-critical">Could not load the actions. Reopen this editor to try again.</Text>
        ) : <>
          <div className="mcpEditorSearch">
            <TextInput value={query} onChange={setQuery} aria-label="Search by name or ID" placeholder="Search by name or ID" />
            <Checkbox checked={overridesOnly} onChange={setOverridesOnly}>Overrides only</Checkbox>
          </div>
          {streaming && <Text variant="body-sm/normal" color="text-muted">Streamer Mode hides DM names. Search by conversation ID instead.</Text>}
          <ResourceList policy={policy} onChange={setPolicy} preview={preview} tree={tree} query={query} overridesOnly={overridesOnly} extensions={status?.extensions ?? []} />
        </>}
      </div>
    </Modal>
  );
}
