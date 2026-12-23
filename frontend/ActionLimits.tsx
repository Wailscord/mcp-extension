import { useMemo, useState } from "react";
import { FormTitle, Scroller, Text, TextInput } from "@wailscord/api";
import { ChevronSmallDownIcon, ChevronSmallRightIcon } from "@wailscord/api/icons";
import { AccessToggle } from "./AccessToggle";
import { AREA_LABELS, CLASS_LABELS, actionLimit, withAction } from "./api";
import type { Area, ClassName, Effective, Policy, ToolInfo } from "./api";

const LIMITS: Record<Effective, string> = { allow: "Follows its access", ask: "Always asks", deny: "Blocked" };

function needs(tool: ToolInfo) {
  if (tool.needs === "write") return "Write";
  if (tool.needs === "manage") return "Manage";
  if (tool.needs === "extension") return "the extension's Write";
  return tool.needs && `Write for ${CLASS_LABELS[tool.needs as ClassName]}`;
}

interface RowProps {
  policy: Policy;
  onChange: (p: Policy) => void;
}

function ActionRow({ tool, policy, onChange }: RowProps & { tool: ToolInfo }) {
  const limit = actionLimit(policy, tool);
  const required = needs(tool);
  return <div className="mcpRow mcpActionRow">
    <span className="mcpRowIdentity" title={tool.description}>
      <span className="mcpRowLabel">{tool.title}</span>
      <span className="mcpRowDetail"><code className="mcpInlineCode">{tool.name}</code>{required && ` needs ${required}`}</span>
    </span>
    <Text variant="body-sm/normal" color="text-muted" className={`mcpLimit mcpLimit-${limit}`}>{LIMITS[limit]}</Text>
    <AccessToggle ask label={tool.title} value={policy.actions?.[tool.name] ?? ""} onChange={(mode) => onChange(withAction(policy, tool.name, mode))} />
  </div>;
}

function AreaRows({ area, tools, open, toggle, policy, onChange }: RowProps & { area: Area; tools: ToolInfo[]; open: boolean; toggle?: () => void }) {
  const key = `@${area}`;
  const limited = tools.filter((t) => policy.actions?.[t.name]).length;
  return <section aria-label={AREA_LABELS[area]}>
    <div className="mcpRow mcpAreaRow">
      <button type="button" className="mcpAreaButton" aria-expanded={open} disabled={!toggle} onClick={toggle}>
        {open ? <ChevronSmallDownIcon size="xs" color="currentColor" /> : <ChevronSmallRightIcon size="xs" color="currentColor" />}
        <Text tag="span" variant="body-md/semibold">{AREA_LABELS[area]}</Text>
        <Text tag="span" variant="body-sm/normal" color="text-muted">{limited ? `${tools.length}, ${limited} with own limit` : tools.length}</Text>
      </button>
      <AccessToggle ask label={AREA_LABELS[area]} value={policy.actions?.[key] ?? ""} onChange={(mode) => onChange(withAction(policy, key, mode))} />
    </div>
    {open && tools.map((tool) => <ActionRow key={tool.name} tool={tool} policy={policy} onChange={onChange} />)}
  </section>;
}

export function ActionLimits({ tools, policy, onChange }: RowProps & { tools: ToolInfo[] }) {
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState<ReadonlySet<Area>>(new Set());
  const q = query.trim().toLowerCase();
  const areas = useMemo(() => {
    const out = new Map<Area, ToolInfo[]>();
    for (const tool of tools) {
      if (tool.class === "read" || !`${tool.title} ${tool.name} ${AREA_LABELS[tool.area]}`.toLowerCase().includes(q)) continue;
      out.set(tool.area, [...out.get(tool.area) ?? [], tool]);
    }
    return (Object.keys(AREA_LABELS) as Area[]).flatMap((area) => {
      const list = out.get(area);
      return list ? [{ area, list }] : [];
    });
  }, [tools, q]);
  const toggle = (area: Area) => setExpanded((prev) => {
    const next = new Set(prev);
    if (!next.delete(area)) next.add(area);
    return next;
  });
  return <>
    <div className="mcpEditorSearch"><TextInput value={query} onChange={setQuery} aria-label="Search actions" placeholder="Search actions" /></div>
    <Scroller type="thin" fade>
      <div className="mcpActions">
        <Text variant="body-sm/normal" color="text-subtle">Limits only narrow what Resources allows. Blocked actions disappear for the agent. Actions set to ask wait for you even where Write or Manage is allowed.</Text>
        <div>
          <div className="mcpRow mcpAreaRow">
            <FormTitle className="mcpAreaTitle">Every action</FormTitle>
            <AccessToggle ask label="Every action" value={policy.actions?.["*"] ?? ""} onChange={(mode) => onChange(withAction(policy, "*", mode))} />
          </div>
          {areas.map(({ area, list }) => <AreaRows key={area} area={area} tools={list} open={!!q || expanded.has(area)} toggle={q ? undefined : () => toggle(area)} policy={policy} onChange={onChange} />)}
        </div>
        {!areas.length && <Text variant="body-sm/normal" color="text-muted">No matching actions</Text>}
      </div>
    </Scroller>
  </>;
}
