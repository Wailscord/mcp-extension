import type { ExtensionContext, Unsubscribe } from "@wailscord/api";

export type Mode = "" | "allow" | "deny" | "ask";
export type Effective = "allow" | "deny" | "ask";
export type Level = "discord" | "thread" | "channel" | "category" | "server" | "class" | "default" | "read" | "actions";

export type ClassName =
  | "publicChannels"
  | "privateChannels"
  | "dms"
  | "groupDms"
  | "botDms"
  | "systemDms"
  | "settings"
  | "relationships"
  | "profile"
  | "servers"
  | "api";

export interface Rule {
  read?: Mode;
  write?: Mode;
  manage?: Mode;
}

export type Access = keyof Rule;
export type Scope = "classes" | "guilds" | "channels" | "extensions";

export interface Policy {
  denyByDefault?: boolean;
  classes?: Partial<Record<ClassName, Rule>>;
  guilds?: Record<string, Rule>;
  channels?: Record<string, Rule>;
  extensions?: Record<string, Rule>;
  actions?: Record<string, Effective>;
}

export interface Decision {
  read: boolean;
  write: Effective;
  manage: Effective;
  readFrom: Level;
  writeFrom: Level;
  manageFrom: Level;
  class?: ClassName;
  historyDenied?: boolean;
}

export interface TokenInfo {
  id: string;
  name: string;
  prefix: string;
  created: string;
  lastUsed?: string;
  policy: Policy;
  autoApprove?: string;
}

export type Area = keyof typeof AREA_LABELS;

export interface ToolInfo {
  name: string;
  title: string;
  description: string;
  class: "read" | "write" | "destructive" | "external" | "navigate";
  area: Area;
  needs?: string;
  extension?: string;
}

export interface ToolProvider {
  id: string;
  name: string;
  tools: { name: string; title: string; class: ToolInfo["class"] }[];
}

export interface ServerStatus {
  running: boolean;
  url?: string;
  address?: string;
  error?: string;
  tokens: number;
  classes: ClassName[];
  defaults: Record<ClassName, Rule>;
  tools: ToolInfo[];
  extensions: ToolProvider[] | null;
}

export interface ClientRequest {
  id: string;
  action: "open" | "join" | "leave" | "voice";
  channelId?: string;
  guildId?: string;
  messageId?: string;
  mute?: boolean;
  deafen?: boolean;
}

export interface AuditEntry {
  time: string;
  kind: "tool" | "resource" | "auth" | "approval";
  name?: string;
  token?: string;
  remote?: string;
  target?: string;
  arguments?: unknown;
  outcome: "ok" | "error" | "refused" | "held" | "approved" | "denied" | "expired";
  error?: string;
  result?: string;
  duration?: number;
  approval?: string;
  by?: string;
}

export interface ApprovalRequest {
  id: string;
  name: string;
  token?: string;
  tool: string;
  arguments: unknown;
  created: string;
  expires: string;
  status: "pending" | "approved" | "denied" | "expired" | "used";
  by?: string;
}

export interface PreviewTarget {
  kind: "guild" | "channel";
  id: string;
}

export type Preview = Record<string, Decision>;

export interface McpApi {
  status(): Promise<ServerStatus>;
  tokens(): Promise<TokenInfo[]>;
  createToken(name: string, policy: Policy): Promise<{ token: TokenInfo; secret: string }>;
  revokeToken(id: string): Promise<boolean>;
  updateToken(id: string, change: { name?: string; policy?: Policy }): Promise<TokenInfo>;
  preview(policy: Policy, targets: PreviewTarget[]): Promise<Preview>;
  audit(limit: number, token?: string): Promise<AuditEntry[] | null>;
  approvals(): Promise<ApprovalRequest[] | null>;
  decide(id: string, approve: boolean): Promise<ApprovalRequest>;
  approveAll(id: string, minutes: number): Promise<TokenInfo>;
  stopApproving(token: string): Promise<TokenInfo>;
  onStatus(fn: (s: ServerStatus) => void): Unsubscribe;
  onTokens(fn: (t: TokenInfo[] | null) => void): Unsubscribe;
  onAudit(fn: (e: AuditEntry) => void): Unsubscribe;
  onApproval(fn: (r: ApprovalRequest) => void): Unsubscribe;
  onClient(fn: (r: ClientRequest) => void): Unsubscribe;
  clientDone(id: string, error?: string): Promise<void>;
}

export function mcpApi({ backend }: ExtensionContext): McpApi {
  return {
    status: () => backend.call<ServerStatus>("status"),
    tokens: () => backend.call<TokenInfo[]>("tokens.list"),
    createToken: (name: string, policy: Policy) =>
      backend.call<{ token: TokenInfo; secret: string }>("tokens.create", { name, policy }),
    revokeToken: (id: string) => backend.call<boolean>("tokens.revoke", { id }),
    updateToken: (id: string, change: { name?: string; policy?: Policy }) =>
      backend.call<TokenInfo>("tokens.update", { id, ...change }),
    preview: (policy: Policy, targets: PreviewTarget[]) => backend.call<Preview>("policy.preview", { policy, targets }),
    audit: (limit: number, token?: string) => backend.call<AuditEntry[] | null>("audit.recent", { limit, token }),
    approvals: () => backend.call<ApprovalRequest[] | null>("approvals.list"),
    decide: (id: string, approve: boolean) => backend.call<ApprovalRequest>("approvals.decide", { id, approve }),
    approveAll: (id: string, minutes: number) => backend.call<TokenInfo>("approvals.allow", { id, minutes }),
    stopApproving: (id: string) => backend.call<TokenInfo>("approvals.stop", { id }),
    onStatus: (fn: (s: ServerStatus) => void) => backend.on<ServerStatus>("server", fn),
    onTokens: (fn: (t: TokenInfo[] | null) => void) => backend.on<TokenInfo[] | null>("tokens", fn),
    onAudit: (fn: (e: AuditEntry) => void) => backend.on<AuditEntry>("audit", fn),
    onApproval: (fn: (r: ApprovalRequest) => void) => backend.on<ApprovalRequest>("approval", fn),
    onClient: (fn: (r: ClientRequest) => void) => backend.on<ClientRequest>("client", fn),
    clientDone: (id: string, error?: string) => backend.call<void>("client.done", { id, error }),
  };
}

export const CLASS_LABELS: Record<ClassName, string> = {
  publicChannels: "Public channels",
  privateChannels: "Private channels",
  dms: "Direct messages",
  groupDms: "Group DMs",
  botDms: "DMs with bots",
  systemDms: "Official Discord DMs",
  settings: "Settings",
  relationships: "Friends and blocked users",
  profile: "Your profile and status",
  servers: "Joining and leaving servers",
  api: "Direct API requests",
};

export const CLASS_NOTES: Partial<Record<ClassName, string>> = {
  profile: "Name, picture, bio, status and connections. Reading needs no grant.",
  servers: "Join, create, leave and mute servers. The list of servers follows the server rules. Finding and previewing public servers doesn't need this.",
  api: "Any other Discord request, with unfiltered answers. Channels and servers it names follow their own rules. Sign-in and payments are always blocked.",
};

export const AREA_LABELS = {
  messages: "Messages",
  threads: "Threads",
  voice: "Voice",
  channels: "Channels",
  server: "Server Settings",
  roles: "Roles",
  moderation: "Moderation",
  expressions: "Emoji, Stickers and Sounds",
  events: "Events",
  invites: "Invites",
  integrations: "Webhooks and Integrations",
  friends: "Friends and DMs",
  profile: "Profile",
  membership: "Joining and Leaving Servers",
  settings: "Settings",
  api: "Direct API Requests",
  extensions: "Extensions",
};

export const CLASSES = Object.keys(CLASS_LABELS) as ClassName[];

export const LEVEL_LABELS: Record<Level, string> = {
  discord: "Discord account permissions",
  thread: "thread override",
  channel: "channel override",
  category: "category override",
  server: "server override",
  class: "class setting",
  default: "default",
  read: "no read access",
  actions: "the action limits",
};

export function clientConfig(url: string, secret: string) {
  const header = `Authorization: Bearer ${secret}`;
  return {
    claude: `claude mcp add --transport http wailscord ${url} --header "${header}"`,
    json: JSON.stringify(
      { mcpServers: { wailscord: { type: "http", url, headers: { Authorization: `Bearer ${secret}` } } } },
      null,
      2,
    ),
  };
}

export function withRule(
  policy: Policy,
  scope: Scope,
  id: string,
  field: Access,
  mode: Mode,
): Policy {
  const map: Record<string, Rule> = { ...policy[scope] };
  const rule: Rule = { ...map[id], [field]: mode || undefined };
  if (!rule.read && !rule.write && !rule.manage) delete map[id];
  else map[id] = rule;
  return { ...policy, [scope]: map };
}

export function withAction(policy: Policy, key: string, mode: Mode): Policy {
  const actions = { ...policy.actions };
  if (mode) actions[key] = mode;
  else delete actions[key];
  return { ...policy, actions };
}

export function actionLimit(policy: Policy, tool: Pick<ToolInfo, "name" | "area">): Effective {
  const { actions = {} } = policy;
  return actions[tool.name] ?? actions[`@${tool.area}`] ?? actions["*"] ?? "allow";
}

export function ruleOf(policy: Policy, scope: Scope, id: string): Rule {
  const map = policy[scope] as Record<string, Rule> | undefined;
  return map?.[id] ?? {};
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
