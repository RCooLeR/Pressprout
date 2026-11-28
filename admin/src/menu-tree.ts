interface MenuNode<T> {id: string; children: T[];}

// Move by stable ID so removing a sibling cannot invalidate the destination.
export function moveMenuEntry<T extends MenuNode<T>>(items: T[], sourceID: string, targetID: string, position: "before" | "after" | "inside", maxDepth = 4): T[] {
  const find = (nodes: T[], id: string): T | undefined => {
    for (const node of nodes) {
      if (node.id === id) return node;
      const child = find(node.children, id);
      if (child) return child;
    }
  };
  const source = find(items, sourceID);
  if (!source || sourceID === targetID || find(source.children, targetID) || !find(items, targetID)) return items;
  const remove = (nodes: T[]): T[] => nodes.filter(node => node.id !== sourceID)
    .map(node => ({...node, children: remove(node.children)}));
  const insert = (nodes: T[]): T[] => nodes.flatMap(node => {
    if (node.id !== targetID) return [{...node, children: insert(node.children)}];
    if (position === "inside") return [{...node, children: [...node.children, source]}];
    return position === "before" ? [source, node] : [node, source];
  });
  const depth = (nodes: T[]): number => nodes.length ? 1 + Math.max(...nodes.map(node => depth(node.children))) : 0;
  const result = insert(remove(items));
  return depth(result) <= maxDepth ? result : items;
}
