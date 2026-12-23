import { expect, test, vi } from "vitest";
import type { ApprovalRequest, AuditEntry } from "./api";
import { appendAudit, applyApproval, observeSnapshot } from "./snapshot";

const pending: ApprovalRequest = {
  id: "one", name: "Reader", tool: "send_message", arguments: { content: "first" },
  status: "pending", created: "2026-01-01T10:00:00Z", expires: "2026-01-01T10:15:00Z",
};

test("a decision during the pending list fetch removes the prompt without dropping another request", async () => {
  const second = { ...pending, id: "two" };
  const off = vi.fn();
  const show = vi.fn();
  const receivers: ((event: ApprovalRequest) => void)[] = [];
  const receive = (event: ApprovalRequest) => { for (const fn of receivers) fn(event); };
  const stop = observeSnapshot<ApprovalRequest[], ApprovalRequest>(
    async () => [pending, second], (fn) => { receivers.push(fn); return off; }, [], applyApproval, show,
  );
  receive({ ...pending, status: "approved" });
  receive(second);
  await Promise.resolve();
  expect(show).toHaveBeenLastCalledWith([second]);
  receive({ ...second, status: "expired" });
  expect(show).toHaveBeenLastCalledWith([]);
  stop();
  expect(off).toHaveBeenCalledOnce();
});

test("a late token response cannot show up after the view is gone", async () => {
  const show = vi.fn();
  const off = vi.fn();
  const stop = observeSnapshot<string[], string[]>(async () => ["old token"], () => off, [], (_, next) => next, show);
  stop();
  await Promise.resolve();
  expect(show).not.toHaveBeenCalled();
  expect(off).toHaveBeenCalledOnce();
});

test("overlapping audit events keep different calls and trim the oldest entry", () => {
  const first: AuditEntry = { time: pending.created, kind: "tool", target: "read_messages", outcome: "ok" };
  const next = { ...first, target: "list_channels" };
  const rows = appendAudit([first, { ...first, time: "2025-12-24T00:00:00Z" }], next, 2);
  expect(appendAudit(rows, { ...next }, 2)).toEqual([next, first]);
});
