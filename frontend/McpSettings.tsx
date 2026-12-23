import { useEffect, useState } from "react";
import {
  Button,
  CopyButton,
  formatDate,
  formatElapsed,
  FormDivider,
  FormSection,
  FormText,
  FormTitle,
  Heading,
  Modal,
  TabBar,
  Text,
  Tooltip,
  useDeadline,
  useStreamerMode,
  type ExtensionContext,
} from "@wailscord/api";
import { KeyIcon, PencilIcon, TrashIcon } from "@wailscord/api/icons";
import { clientConfig, errorMessage } from "./api";
import type { AuditEntry, McpApi, ServerStatus, TokenInfo } from "./api";
import { ApprovalCard, usePendingApprovals } from "./Approvals";
import { duration } from "./format";
import { PolicyEditor } from "./PolicyEditor";
import { appendAudit, observeSnapshot } from "./snapshot";

const AUDIT_PAGE = 50;
const AUDIT_LIMIT = 500;

function useStatus(api: McpApi): ServerStatus | undefined {
  const [status, setStatus] = useState<ServerStatus>();
  useEffect(() => observeSnapshot(api.status, api.onStatus, undefined, (_, event) => event, setStatus), [api]);
  return status;
}

export function useTokens(api: McpApi): TokenInfo[] {
  const [tokens, setTokens] = useState<TokenInfo[]>([]);
  useEffect(() => observeSnapshot(api.tokens, api.onTokens, [], (_, event) => event ?? [], setTokens), [api]);
  return tokens;
}

function useAudit(api: McpApi, limit: number): AuditEntry[] {
  const [entries, setEntries] = useState<AuditEntry[]>([]);
  useEffect(() => observeSnapshot(
    () => api.audit(limit), api.onAudit, [], (list, event) => appendAudit(list, event, limit), setEntries,
  ), [api, limit]);
  return entries;
}

function CodeBlock({ code }: { code: string }) {
  return (
    <div className="mcpCode">
      <pre className="mcpCodeText">{code}</pre>
      <CopyButton text={code} />
    </div>
  );
}

function ClientConfig({ url, secret }: { url: string; secret: string }) {
  const [kind, setKind] = useState<"claude" | "json">("claude");
  const cfg = clientConfig(url, secret);
  return (
    <div className="mcpConfig">
      <TabBar
        type="top-pill"
        aria-label="Client configuration"
        items={[{ id: "claude", label: "Claude Code" }, { id: "json", label: "MCP JSON" }]}
        selected={kind}
        onSelect={(id) => setKind(id === "json" ? "json" : "claude")}
      />
      <CodeBlock key={kind} code={cfg[kind]} />
    </div>
  );
}

function StatusSection({ status }: { status?: ServerStatus }) {
  const running = status?.running ?? false;
  return (
    <FormSection title="Server">
      <div className="mcpStatus">
        <span className={`mcpDot ${running ? "mcpDotOnline" : "mcpDotOffline"}`} />
        <Text variant="body-md/medium">{running ? "Running" : "Stopped"}</Text>
        {status?.url && (
          <div className="mcpUrl">
            <code className="mcpInlineCode">{status.url}</code>
            <CopyButton text={status.url} />
          </div>
        )}
      </div>
      {status?.error && (
        <Text variant="body-sm/normal" color="text-feedback-critical">
          {status.error}
        </Text>
      )}
      {status?.url && <ClientConfig url={status.url} secret="<token>" />}
    </FormSection>
  );
}

interface ModalProps {
  api: McpApi;
  close: () => void;
}

function TokenDetails({ secret, url }: { secret: string; url?: string }) {
  const streaming = useStreamerMode().enabled;
  if (streaming) {
    const config = url && clientConfig(url, secret);
    return (
      <div className="mcpCopyOnly">
        <FormText>Streamer Mode hides the token on screen. Copying a configuration includes the token.</FormText>
        <CopyButton text={secret} variant="secondary" label="Copy Token" />
        {config && <>
          <CopyButton text={config.claude} variant="secondary" label="Copy Claude Code Command" />
          <CopyButton text={config.json} variant="secondary" label="Copy MCP JSON" />
        </>}
      </div>
    );
  }
  return (
    <>
      <FormTitle>Token</FormTitle>
      <CodeBlock code={secret} />
      {url && (
        <>
          <FormTitle>Connect a client</FormTitle>
          <ClientConfig url={url} secret={secret} />
        </>
      )}
    </>
  );
}

export function TokenModal({ ctx, api, close, token }: ModalProps & { ctx: ExtensionContext; token?: TokenInfo }) {
  const status = useStatus(api);
  const [secret, setSecret] = useState("");
  if (!secret) {
    return <PolicyEditor api={api} ctx={ctx} token={token} status={status} onClose={close} onSave={async (name, policy) => {
      if (token) {
        await api.updateToken(token.id, { name, policy });
        close();
      } else {
        const created = await api.createToken(name, policy);
        setSecret(created.secret);
      }
    }} />;
  }
  return (
    <Modal
      title="Token Created"
      subtitle="Copy it now. Wailscord keeps only a hash and cannot show it again."
      size="medium"
      onClose={close}
      footer={<Button variant="brand" onClick={close}>Done</Button>}
    >
      <TokenDetails secret={secret} url={status?.url} />
    </Modal>
  );
}

function RevokeModal({ api, close, token }: ModalProps & { token: TokenInfo }) {
  const [error, setError] = useState("");
  const revoke = async () => {
    try {
      await api.revokeToken(token.id);
      close();
    } catch (e) {
      setError(errorMessage(e));
    }
  };
  return (
    <Modal
      title="Revoke Token"
      size="small"
      onClose={close}
      footer={
        <>
          <Button variant="danger" onClick={revoke}>
            Revoke
          </Button>
          <Button variant="transparent" onClick={close}>
            Cancel
          </Button>
        </>
      }
    >
      <Text variant="body-md/normal">
        Agents using <strong>{token.name}</strong> lose access immediately.
      </Text>
      {error && <Text variant="body-sm/normal" color="text-feedback-critical">{error}</Text>}
    </Modal>
  );
}

function useAutoApproval({ autoApprove }: TokenInfo) {
  const until = autoApprove ? Date.parse(autoApprove) : 0;
  const active = until > Date.now() ? until : undefined;
  useDeadline(active ?? Infinity);
  return active;
}

function AutoApproval({ api, token, until }: { api: McpApi; token: TokenInfo; until: number }) {
  const [error, setError] = useState("");
  return <div className="mcpAutoApproval">
    <Text variant="body-sm/normal" color="text-feedback-warning">Approves every request until {formatDate(until, "LT")}</Text>
    <Button variant="secondary" size="small" aria-label={`Stop approving requests of ${token.name}`}
      onClick={() => api.stopApproving(token.id).then(() => setError(""), (e: unknown) => setError(errorMessage(e)))}>Stop</Button>
    {error && <Text variant="body-sm/normal" color="text-feedback-critical" role="alert">{error}</Text>}
  </div>;
}

function TokenRow({ api, token, onEdit, onRevoke }: { api: McpApi; token: TokenInfo; onEdit: () => void; onRevoke: () => void }) {
  const streaming = useStreamerMode().enabled;
  const approving = useAutoApproval(token);
  return (
    <div className="mcpToken">
      <KeyIcon size="sm" color="currentColor" className="mcpTokenIcon" />
      <div className="mcpTokenInfo">
        <Text variant="body-md/semibold">{token.name}</Text>
        <Text variant="body-xs/normal" color="text-muted">
          {!streaming && <code className="mcpInlineCode">{token.prefix} </code>}
          Created {formatElapsed(token.created)}, last used{" "}
          {token.lastUsed ? formatElapsed(token.lastUsed) : "never"}
        </Text>
        {approving && <AutoApproval api={api} token={token} until={approving} />}
      </div>
      <Tooltip text="Edit access" position="top">
        <button type="button" className="mcpIconButton" aria-label={`Edit ${token.name}`} onClick={onEdit}>
          <PencilIcon size="xs" color="currentColor" />
        </button>
      </Tooltip>
      <Tooltip text="Revoke" position="top">
        <button type="button" className="mcpIconButton mcpIconDanger" aria-label={`Revoke ${token.name}`} onClick={onRevoke}>
          <TrashIcon size="xs" color="currentColor" />
        </button>
      </Tooltip>
    </div>
  );
}

function TokensSection({ ctx, api }: { ctx: ExtensionContext; api: McpApi }) {
  const tokens = useTokens(api);
  const edit = (token?: TokenInfo) =>
    ctx.ui.openModal((close) => <TokenModal ctx={ctx} api={api} close={close} token={token} />);
  return (
    <FormSection title="Tokens">
      <div className="mcpSectionHead">
        <FormText>Each agent connects with its own token and sees only what its token allows.</FormText>
        <Button variant="brand" size="small" onClick={() => edit()}>
          Create Token
        </Button>
      </div>
      <div className="mcpTokens">
        {tokens.map((t) => (
          <TokenRow
            key={t.id}
            token={t}
            api={api}
            onEdit={() => edit(t)}
            onRevoke={() => ctx.ui.openModal((close) => <RevokeModal api={api} close={close} token={t} />)}
          />
        ))}
      </div>
    </FormSection>
  );
}

function ActivitySection({ api }: { api: McpApi }) {
  const [limit, setLimit] = useState(AUDIT_PAGE);
  const entries = useAudit(api, limit);
  if (entries.length === 0) return null;
  return (
    <FormSection title="Activity">
      <table className="mcpAudit">
        <thead>
          <tr>
            <th>Time</th>
            <th>Token</th>
            <th>Call</th>
            <th>Result</th>
            <th className="mcpAuditNum">Duration</th>
          </tr>
        </thead>
        <tbody>
          {entries.map((e, i) => (
            <tr key={`${e.time}-${i}`}>
              <td title={formatDate(e.time, "L LTS")}>{formatElapsed(e.time)}</td>
              <td>{e.name ?? e.token ?? e.remote}</td>
              <td>
                <code className="mcpInlineCode">{e.target ?? e.kind}</code>
              </td>
              <td className={`mcpOutcome mcpOutcome-${e.outcome}`} title={e.error}>
                {e.outcome}
              </td>
              <td className="mcpAuditNum">{duration(e.duration)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {entries.length >= limit && limit < AUDIT_LIMIT && (
        <Button variant="link" onClick={() => setLimit(limit + AUDIT_PAGE)}>
          Show More
        </Button>
      )}
    </FormSection>
  );
}

function ApprovalsSection({ ctx, api }: { ctx: ExtensionContext; api: McpApi }) {
  const pending = usePendingApprovals(api);
  const streaming = useStreamerMode().enabled;
  if (pending.length === 0) return null;
  return (
    <FormSection title="Waiting for Approval">
      {streaming ? (
        <FormText>Turn off Streamer Mode to review pending requests.</FormText>
      ) : pending.map((r) => (
        <ApprovalCard key={r.id} request={r} api={api} data={ctx.data} />
      ))}
    </FormSection>
  );
}

export function McpSettings({ ctx, api }: { ctx: ExtensionContext; api: McpApi }) {
  const status = useStatus(api);
  const streaming = useStreamerMode().enabled;
  return (
    <section className="mcpSettings">
      <Heading level={1} variant="heading-lg/semibold">MCP Server</Heading>
      <div className="mcpPage">
        <ApprovalsSection ctx={ctx} api={api} />
        <StatusSection status={status} />
        <FormDivider />
        <TokensSection ctx={ctx} api={api} />
        {!streaming && <ActivitySection api={api} />}
      </div>
    </section>
  );
}
