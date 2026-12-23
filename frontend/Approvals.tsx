import { useEffect, useState } from "react";
import { Button, ContextMenu, formatDate, Modal, Popout, Text, useStreamerMode, type DiscordData } from "@wailscord/api";
import { ChevronSmallDownIcon, ChevronSmallUpIcon } from "@wailscord/api/icons";
import { errorMessage, type ApprovalRequest, type McpApi } from "./api";
import { approvalFields, describeArg, escapeDirectionControls } from "./format";
import { applyApproval, observeSnapshot } from "./snapshot";

export function usePendingApprovals(api: McpApi): ApprovalRequest[] {
  const [pending, setPending] = useState<ApprovalRequest[]>([]);
  useEffect(() => observeSnapshot(api.approvals, api.onApproval, [], applyApproval, setPending), [api]);
  return pending;
}

const DURATIONS = [[5, "5 minutes"], [30, "30 minutes"], [60, "1 hour"], [240, "4 hours"], [720, "12 hours"]] as const;

function ApproveAllButton({ name, submitting, disabled, onChoose }: { name: string; submitting: boolean; disabled: boolean; onChoose: (minutes: number) => void }) {
  const [open, setOpen] = useState(false);
  return <Popout position="top" align="right" shouldShow={open} onRequestOpen={() => setOpen(true)} onRequestClose={() => setOpen(false)}
    renderPopout={({ closePopout }) => <ContextMenu inline aria-label="Approve all for" onClose={closePopout} items={[{
      type: "group", label: `All requests of ${escapeDirectionControls(name)}`,
      items: DURATIONS.map(([minutes, label]) => ({ type: "item", id: String(minutes), label, action: () => onChoose(minutes) })),
    }]} />}>
    <Button variant="secondary" size="small" submitting={submitting} disabled={disabled} icon={open ? ChevronSmallUpIcon : ChevronSmallDownIcon} iconPosition="end">
      Approve All for…
    </Button>
  </Popout>;
}

interface CardProps {
  request: ApprovalRequest;
  api: McpApi;
  data: DiscordData;
}

export function ApprovalCard({ request, api, data, onClose }: CardProps & { onClose?: () => void }) {
  const fields = approvalFields(request.arguments);
  const [busy, setBusy] = useState<"" | "approve" | "all" | "deny">("");
  const [error, setError] = useState("");
  const act = async (kind: typeof busy, send: () => Promise<unknown>) => {
    setBusy(kind);
    setError("");
    try {
      await send();
      onClose?.();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  };
  const details = (
    <>
      <div className="mcpApprovalHead">
        <Text variant="body-md/semibold"><bdi>{request.name}</bdi></Text>
        {request.token && <code className="mcpInlineCode">{request.token}</code>}
      </div>
      <div className="mcpApprovalHead">
        <code className="mcpInlineCode">{request.tool}</code>
        <Text variant="body-xs/normal" color="text-subtle">Expires {formatDate(request.expires, "L LTS")}</Text>
      </div>
      {fields.length > 0 ? (
        <dl className="mcpArgs">
          {fields.map(([key, value]) => (
            <div key={key} className="mcpArg">
              <dt className="mcpArgKey">{key}</dt>
              <dd className="mcpArgValue">{describeArg(data, key, value)}</dd>
            </div>
          ))}
        </dl>
      ) : <Text variant="body-sm/normal" color="text-feedback-critical">Request details unavailable</Text>}
      {error && <Text variant="body-sm/normal" color="text-feedback-critical" role="alert">{error}</Text>}
    </>
  );
  const actions = (
    <>
      <Button variant="secondary" size="small" submitting={busy === "deny"} disabled={busy !== ""} onClick={() => act("deny", () => api.decide(request.id, false))}>
        Deny
      </Button>
      <ApproveAllButton name={request.name} submitting={busy === "all"} disabled={!fields.length || busy !== ""}
        onChoose={(minutes) => void act("all", () => api.approveAll(request.id, minutes))} />
      <Button variant="success" size="small" submitting={busy === "approve"} disabled={!fields.length || busy !== ""} onClick={() => act("approve", () => api.decide(request.id, true))}>
        Approve Once
      </Button>
    </>
  );
  if (onClose) {
    return (
      <Modal title="Approve Agent Action" size="medium" onClose={onClose} footer={actions}>
        <div className="mcpReview">{details}</div>
      </Modal>
    );
  }
  return (
    <div className="mcpApproval">
      {details}
      <div className="mcpApprovalActions">{actions}</div>
    </div>
  );
}

export function ApprovalOverlay({ api, data }: { api: McpApi; data: DiscordData }) {
  const pending = usePendingApprovals(api);
  const [dismissed, setDismissed] = useState<Set<string>>(new Set());
  const streaming = useStreamerMode().enabled;
  if (streaming) return null;
  const current = pending.find((r) => !dismissed.has(r.id));
  if (!current) return null;
  return (
    <ApprovalCard
      key={current.id}
      request={current}
      api={api}
      data={data}
      onClose={() => setDismissed((prev) => new Set(prev).add(current.id))}
    />
  );
}
