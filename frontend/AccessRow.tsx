import type { ComponentType } from "react";
import { Button, FormTitle, Text, Tooltip } from "@wailscord/api";
import { EyeIcon, ModerationIcon, PencilIcon, WarningIcon, type IconProps } from "@wailscord/api/icons";
import { AccessToggle } from "./AccessToggle";
import { CLASS_LABELS, LEVEL_LABELS } from "./api";
import type { Access, Decision, Effective, Level, Mode, Rule } from "./api";

const NAMES: Record<Access, string> = { read: "Read", write: "Write", manage: "Manage" };
const ABOUT: Record<Access, string> = {
  read: "See the channel, server or messages",
  write: "Do what members do, such as sending messages",
  manage: "Do what moderators do, such as editing channels or banning members",
};

function source(level: Level, d: Decision) {
  return level === "class" && d.class ? CLASS_LABELS[d.class] : LEVEL_LABELS[level];
}

function readHint(d: Decision): string {
  if (d.historyDenied && (d.class === "dms" || d.class === "botDms")) return "DM details only. Accept the message request to share history.";
  if (d.historyDenied) return "Channel details only. Your account cannot read message history.";
  const access = `Read ${d.read ? "allowed" : "denied"} by ${source(d.readFrom, d)}`;
  return d.class === "settings" && d.read ? `${access}. Includes device preferences such as zoom and spellcheck.` : access;
}

const OUTCOMES: Record<Effective, string> = { ask: "asks for approval", allow: "allowed", deny: "denied" };

function writeHint(d: Decision): string {
  const access = `Write ${OUTCOMES[d.write]} by ${source(d.writeFrom, d)}`;
  return d.class === "settings" && d.write !== "deny" ? `${access}. Device preferences stay read-only.` : access;
}

const TONES: Record<Effective, string> = { ask: "mcpWarning", allow: "mcpPositive", deny: "mcpCritical" };

function Hint({ text, tone, icon: Icon }: { text: string; tone: string; icon: ComponentType<IconProps> }) {
  return <Tooltip text={text} position="top">
    <span role="img" aria-label={text} className={`mcpEffectiveIcon ${tone}`}>
      <Icon size="xs" color="currentColor" />
    </span>
  </Tooltip>;
}

function EffectiveAccess({ decision: d, columns, unavailable }: { decision?: Decision; columns: Access[]; unavailable?: boolean }) {
  return <div className="mcpEffective">
    {unavailable ? <Hint text="Wailscord can't preview access. Reopen a closed DM to use its override." tone="mcpWarning" icon={WarningIcon} /> : d && <>
      {columns.includes("read") && <Hint text={readHint(d)} tone={d.historyDenied ? "mcpWarning" : TONES[d.read ? "allow" : "deny"]} icon={EyeIcon} />}
      {columns.includes("write") && <Hint text={writeHint(d)} tone={TONES[d.write]} icon={PencilIcon} />}
      {columns.includes("manage") && <Hint text={`Manage ${OUTCOMES[d.manage]} by ${source(d.manageFrom, d)}`} tone={TONES[d.manage]} icon={ModerationIcon} />}
    </>}
  </div>;
}

interface CellsProps {
  label: string;
  rule: Rule;
  decision?: Decision;
  columns: Access[];
  onChange: (field: Access, mode: Mode) => void;
  official?: boolean;
  unavailable?: boolean;
  disabled?: boolean;
}

export function AccessCells({ label, rule, decision, columns, onChange, official, unavailable, disabled }: CellsProps) {
  return <>
    <EffectiveAccess decision={decision} columns={official ? ["read"] : columns} unavailable={unavailable} />
    {(["read", "write", "manage"] as const).map((field) => {
      if (official && field === "write") {
        return rule.write ? <Button key={field} variant="link" size="small" onClick={() => onChange("write", "")}>Clear write rule</Button>
          : <Text key={field} variant="body-sm/normal" color="text-muted" className="mcpToggleSpacer">Read only</Text>;
      }
      if (official || !columns.includes(field)) return <span key={field} className="mcpToggleSpacer" />;
      return <AccessToggle key={field} ask={field !== "read"} disabled={disabled} label={`${NAMES[field]} ${label}`} value={rule[field] ?? ""} onChange={(mode) => onChange(field, mode)} />;
    })}
  </>;
}

export function ColumnHeader({ title }: { title: string }) {
  return (
    <div className="mcpColumns">
      <FormTitle className="mcpColumnTitle">{title}</FormTitle>
      {(["read", "write", "manage"] as const).map((field) => (
        <Tooltip key={field} text={ABOUT[field]} position="top"><span className={`mcpColumnLabel mcpColumn-${field}`}>{NAMES[field]}</span></Tooltip>
      ))}
    </div>
  );
}
