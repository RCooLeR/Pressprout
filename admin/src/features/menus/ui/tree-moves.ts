// Moves in an ordered tree whose nodes carry a stable id and their children. Product-neutral:
// the menus screen uses it for drag and drop and for the keyboard move buttons. Every function
// returns a new tree and leaves its input alone; an impossible move returns the input itself.

export interface TreeNode<T> {
  id: string;
  children: T[];
}

/** One node in document order with its depth (0 at the top level). */
export interface FlatNode<T> {
  node: T;
  depth: number;
}

export type TreeMove = "up" | "down" | "under" | "out" | "top";

/** The nodes in document order with their depths. */
export function flattenTree<T extends TreeNode<T>>(nodes: readonly T[], depth = 0): FlatNode<T>[] {
  return nodes.flatMap(node => [{node, depth}, ...flattenTree(node.children, depth + 1)]);
}

/** Rebuilds a tree from document order and depths; each node takes the following deeper nodes as children. */
export function buildTree<T extends TreeNode<T>>(flat: readonly FlatNode<T>[]): T[] {
  const roots: T[] = [];
  const open: {depth: number; children: T[]}[] = [{depth: -1, children: roots}];
  for (const {node, depth} of flat) {
    while (open.length > 1 && open[open.length - 1].depth >= depth) open.pop();
    const copy = {...node, children: [] as T[]};
    open[open.length - 1].children.push(copy);
    open.push({depth, children: copy.children});
  }
  return roots;
}

/** Levels a node occupies with its descendants: 1 for a leaf. */
export function treeHeight<T extends TreeNode<T>>(node: T): number {
  return 1 + Math.max(0, ...node.children.map(child => treeHeight(child)));
}

/** All nodes, the given ones and their descendants. */
export function countNodes<T extends TreeNode<T>>(nodes: readonly T[]): number {
  return nodes.reduce((total, node) => total + 1 + countNodes(node.children), 0);
}

/** The sibling path to a node: indexes from the top level down. */
export function findPath<T extends TreeNode<T>>(nodes: readonly T[], id: string): number[] | undefined {
  for (const [index, node] of nodes.entries()) {
    if (node.id === id) return [index];
    const below = findPath(node.children, id);
    if (below) return [index, ...below];
  }
  return undefined;
}

export function nodeAt<T extends TreeNode<T>>(nodes: readonly T[], path: readonly number[]): T | undefined {
  let level: readonly T[] = nodes;
  let node: T | undefined;
  for (const index of path) {
    node = level[index];
    if (!node) return undefined;
    level = node.children;
  }
  return node;
}

/** Replaces one node by id, wherever it is. */
export function updateNode<T extends TreeNode<T>>(nodes: readonly T[], id: string, change: (node: T) => T): T[] {
  return nodes.map(node => node.id === id ? change(node) : {...node, children: updateNode(node.children, id, change)});
}

/** Removes one node with its descendants. */
export function removeNode<T extends TreeNode<T>>(nodes: readonly T[], id: string): T[] {
  return nodes.filter(node => node.id !== id).map(node => ({...node, children: removeNode(node.children, id)}));
}

function siblingsAt<T extends TreeNode<T>>(nodes: readonly T[], parent: readonly number[]): readonly T[] {
  return parent.length ? nodeAt(nodes, parent)?.children ?? [] : nodes;
}

function withSiblings<T extends TreeNode<T>>(nodes: readonly T[], parent: readonly number[], change: (siblings: readonly T[]) => T[]): T[] {
  if (!parent.length) return change(nodes);
  const [index, ...rest] = parent;
  return nodes.map((node, offset) => offset === index ? {...node, children: withSiblings(node.children, rest, change)} : node);
}

function insertAt<T extends TreeNode<T>>(nodes: readonly T[], path: readonly number[], node: T): T[] {
  const parent = path.slice(0, -1);
  const index = path[path.length - 1];
  return withSiblings(nodes, parent, siblings => [...siblings.slice(0, index), node, ...siblings.slice(index)]);
}

/**
 * The keyboard moves WordPress offers in a menu item: up or down one place among its siblings,
 * under the previous sibling (as its last child), out from under its parent (right after it),
 * and to the top of the menu. maxDepth counts levels, so 4 allows depths 0 to 3.
 */
export function availableMoves<T extends TreeNode<T>>(nodes: readonly T[], id: string, maxDepth: number): Set<TreeMove> {
  const moves = new Set<TreeMove>();
  const path = findPath(nodes, id);
  if (!path) return moves;
  const node = nodeAt(nodes, path)!;
  const index = path[path.length - 1];
  const siblings = siblingsAt(nodes, path.slice(0, -1));
  if (index > 0) {
    moves.add("up");
    if (path.length + treeHeight(node) <= maxDepth) moves.add("under");
  }
  if (index < siblings.length - 1) moves.add("down");
  if (path.length > 1) moves.add("out");
  if (path.length > 1 || index > 0) moves.add("top");
  return moves;
}

export function moveNode<T extends TreeNode<T>>(nodes: T[], id: string, move: TreeMove, maxDepth: number): T[] {
  if (!availableMoves(nodes, id, maxDepth).has(move)) return nodes;
  const path = findPath(nodes, id)!;
  const node = nodeAt(nodes, path)!;
  const parent = path.slice(0, -1);
  const index = path[path.length - 1];
  const without = removeNode(nodes, id);
  switch (move) {
    case "up": return insertAt(without, [...parent, index - 1], node);
    case "down": return insertAt(without, [...parent, index + 1], node);
    case "under": {
      const previous = siblingsAt(nodes, parent)[index - 1];
      return insertAt(without, [...parent, index - 1, previous.children.length], node);
    }
    case "out": return insertAt(without, [...parent.slice(0, -1), parent[parent.length - 1] + 1], node);
    case "top": return insertAt(without, [0], node);
  }
}

/** Where a dragged node may land: the nodes left without it and the depth range at each gap. */
export interface DropPlan<T> {
  /** Document order without the dragged node and its descendants. */
  rest: FlatNode<T>[];
  /** The dragged node and its descendants, depths as they are now. */
  block: FlatNode<T>[];
  /** Levels the block occupies. */
  height: number;
}

export function planDrop<T extends TreeNode<T>>(nodes: readonly T[], id: string): DropPlan<T> | undefined {
  const flat = flattenTree(nodes);
  const start = flat.findIndex(item => item.node.id === id);
  if (start < 0) return undefined;
  let end = start + 1;
  while (end < flat.length && flat[end].depth > flat[start].depth) end++;
  const block = flat.slice(start, end);
  const height = 1 + Math.max(...block.map(item => item.depth)) - flat[start].depth;
  return {rest: [...flat.slice(0, start), ...flat.slice(end)], block, height};
}

/**
 * The depths the block may take in the gap before rest[gap]: no deeper than one below the node
 * before the gap, no shallower than the node after it (which would otherwise change parents),
 * and within maxDepth levels. Undefined when the gap admits none.
 */
export function dropDepths<T>(plan: DropPlan<T>, gap: number, maxDepth: number): {min: number; max: number} | undefined {
  const before = plan.rest[gap - 1];
  const after = plan.rest[gap];
  const min = after ? after.depth : 0;
  const max = Math.min(before ? before.depth + 1 : 0, maxDepth - plan.height);
  return min <= max ? {min, max} : undefined;
}

/** The tree after dropping the block into a gap at a depth that dropDepths allows. */
export function applyDrop<T extends TreeNode<T>>(plan: DropPlan<T>, gap: number, depth: number): T[] {
  const shift = depth - plan.block[0].depth;
  return buildTree([
    ...plan.rest.slice(0, gap),
    ...plan.block.map(item => ({node: item.node, depth: item.depth + shift})),
    ...plan.rest.slice(gap),
  ]);
}
