import { useId, type ComponentType } from "react";
import { Tooltip } from "@wailscord/api";
import { CheckmarkLargeIcon, ClockIcon, SlashIcon, XSmallIcon, type IconProps } from "@wailscord/api/icons";
import type { Mode } from "./api";

interface Option {
  mode: Mode;
  label: string;
  icon: ComponentType<IconProps>;
  className: string;
}

const DENY: Option = { mode: "deny", label: "Deny", icon: XSmallIcon, className: "deny" };
const INHERIT: Option = { mode: "", label: "Inherit", icon: SlashIcon, className: "passthrough" };
const ASK: Option = { mode: "ask", label: "Ask every time", icon: ClockIcon, className: "ask" };
const ALLOW: Option = { mode: "allow", label: "Allow", icon: CheckmarkLargeIcon, className: "allow" };

interface Props {
  value: Mode;
  onChange: (mode: Mode) => void;
  ask?: boolean;
  disabled?: boolean;
  label: string;
}

export function AccessToggle({ value, onChange, ask = false, disabled = false, label }: Props) {
  const name = useId();
  const options = ask ? [DENY, INHERIT, ASK, ALLOW] : [DENY, INHERIT, ALLOW];
  return (
    <div
      className={`mcpToggleGroup${disabled ? " mcpToggleDisabled" : ""}${ask ? " mcpToggleWide" : ""}`}
      role="radiogroup"
      aria-label={label}
      aria-disabled={disabled}
    >
      {options.map((o) => {
        const selected = value === o.mode;
        const Icon = o.icon;
        return (
          <span key={o.mode} className={`mcpToggleItem mcpToggle-${o.className}${selected ? " mcpToggleSelected" : ""}`}>
            <Tooltip text={o.label} position="top">
              <input
                type="radio"
                name={name}
                value={o.mode}
                checked={selected}
                aria-label={`${label}: ${o.label}`}
                disabled={disabled}
                onChange={() => onChange(o.mode)}
              />
            </Tooltip>
            <Icon size="xs" color="currentColor" />
          </span>
        );
      })}
    </div>
  );
}
