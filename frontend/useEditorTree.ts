import { useMemo, useState } from "react";
import { useData, type ExtensionContext } from "@wailscord/api";
import type { Policy } from "./api";
import { conversationSources, dmNodes, filterTree, flatten, guildChildren, guildNodes, guildSources, nodeKey, overrideNodes, overrideSources } from "./tree";

export function useEditorTree({ data }: ExtensionContext, query: string, streaming: boolean, overrides?: Policy) {
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());
  const searching = query.trim() !== "";
  const isOpen = (id: string) => searching || expanded.has(`guild:${id}`);
  const resources = useData((current) => overrides ? overrideSources(current, overrides) : guildSources(current, isOpen));
  const conversations = useData(conversationSources);
  const guilds = useMemo(() => {
    if (overrides) return overrideNodes(data, overrides, !streaming);
    return guildNodes(data).map((node) => isOpen(node.id) ? { ...node, children: guildChildren(data, node.id) } : node);
  }, [data, expanded, searching, streaming, overrides, resources]);
  const privateRows = useMemo(() => dmNodes(data, !streaming), [data, conversations, streaming]);
  return useMemo(() => {
    const shown = filterTree(guilds, query);
    const dms = overrides ? [] : filterTree(privateRows, query);
    const targets = flatten(shown, searching ? undefined : expanded);
    const open = searching ? new Set(targets.map(nodeKey)) : expanded;
    targets.push(...dms);
    const toggle = searching || overrides ? undefined : (id: string) =>
      setExpanded((previous) => {
        const next = new Set(previous);
        if (!next.delete(id)) next.add(id);
        return next;
      });
    return { shown, dms, open, targets, toggle };
  }, [guilds, privateRows, query, overrides, expanded, searching]);
}
