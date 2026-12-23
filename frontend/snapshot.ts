import type { Unsubscribe } from "@wailscord/api";
import type { ApprovalRequest, AuditEntry } from "./api";

export function observeSnapshot<T, E>(
  load: () => Promise<T | null>,
  subscribe: (receive: (event: E) => void) => Unsubscribe,
  initial: T,
  reduce: (previous: T, event: E) => T,
  show: (value: T) => void,
): Unsubscribe {
  let value = initial;
  let loading = true;
  let live = true;
  const queued: E[] = [];
  const off = subscribe((event) => {
    if (loading) {
      queued.push(event);
      return;
    }
    value = reduce(value, event);
    show(value);
  });
  const finish = (snapshot: T | null) => {
    if (!live) return;
    value = queued.reduce(reduce, snapshot ?? initial);
    queued.length = 0;
    loading = false;
    show(value);
  };
  load().then(finish, (error: unknown) => {
    console.error("mcp: loading initial state", error);
    finish(null);
  });
  return () => {
    live = false;
    off();
  };
}

export function applyApproval(list: ApprovalRequest[], event: ApprovalRequest): ApprovalRequest[] {
  if (event.status !== "pending") return list.filter((r) => r.id !== event.id);
  if (list.some((r) => r.id === event.id)) return list;
  return [...list, event];
}

export function appendAudit(list: AuditEntry[], entry: AuditEntry, limit: number): AuditEntry[] {
  if (list.some((e) => e.time === entry.time && e.kind === entry.kind && e.token === entry.token &&
    e.target === entry.target && e.outcome === entry.outcome && e.approval === entry.approval)) return list;
  return [entry, ...list.slice(0, limit - 1)];
}
