import { type FlameGraphDataContainer } from '../FlameGraph/dataTransform';

import { type FunctionTreeNode } from './types';

export const TRUNCATED_LABEL = 'other';

export const MAX_RESPONSE_NODES = 100_000;

let nextNodeId = 1;

export class TreeNode {
  readonly id = nextNodeId++;
  total = 0;
  self = 0;
  totalRight = 0;
  selfRight = 0;
  children: TreeNode[] = [];
  covered = false;
  exact = false;
  failed = false;

  constructor(
    readonly name: string,
    public parent: TreeNode | undefined
  ) {}

  remainder(): [number, number] {
    let left = this.total - this.self;
    let right = this.totalRight - this.selfRight;
    for (const child of this.children) {
      left -= child.total;
      right -= child.totalRight;
    }
    return [Math.max(left, 0), Math.max(right, 0)];
  }

  path(): string[] {
    const path: string[] = [];
    for (let node: TreeNode | undefined = this; node?.parent; node = node.parent) {
      path.push(node.name);
    }
    return path.reverse();
  }

  pathFromRoot(): string[] {
    const path: string[] = [];
    for (let node: TreeNode | undefined = this; node; node = node.parent) {
      path.push(node.name);
    }
    return path.reverse();
  }

  depth(): number {
    let depth = 0;
    for (let node = this.parent; node; node = node.parent) {
      depth++;
    }
    return depth;
  }

  isAttachedTo(root: TreeNode): boolean {
    let node: TreeNode = this;
    while (node.parent) {
      node = node.parent;
    }
    return node === root;
  }

  hasUnresolvedChildren(): boolean {
    if (this.covered) {
      return false;
    }
    if (this.children.length > 0) {
      return true;
    }
    const [left, right] = this.remainder();
    return left > 0 || right > 0;
  }
}

export function importSeed(seed: FlameGraphDataContainer): { root: TreeNode; truncated: boolean } | undefined {
  const length = seed.data.length;
  if (!length || seed.getLevel(0) !== 0) {
    return undefined;
  }

  const isDiff = seed.isDiffFlamegraph();
  const root = new TreeNode(seed.getLabel(0), undefined);
  assignSeedValues(root, seed, 0, isDiff);

  let truncated = false;
  const stack: TreeNode[] = [root];
  let skipBelow = -1;

  for (let i = 1; i < length; i++) {
    const level = seed.getLevel(i);
    if (level === 0) {
      return undefined;
    }
    if (skipBelow >= 0) {
      if (level > skipBelow) {
        continue;
      }
      skipBelow = -1;
    }

    const parent = stack[level - 1];
    if (!parent) {
      return undefined;
    }

    const label = seed.getLabel(i);
    if (label === TRUNCATED_LABEL) {
      truncated = true;
      skipBelow = level;
      stack.length = level;
      continue;
    }

    let node = parent.children.find((child) => child.name === label);
    if (!node) {
      node = new TreeNode(label, parent);
      parent.children.push(node);
    }
    node.total += seed.getValue(i);
    node.self += seed.getSelf(i);
    if (isDiff) {
      node.totalRight += seed.getValueRight(i);
      node.selfRight += seed.getSelfRight(i);
    }

    stack.length = level;
    stack[level] = node;
  }

  return { root, truncated };
}

function assignSeedValues(node: TreeNode, seed: FlameGraphDataContainer, index: number, isDiff: boolean) {
  node.total = seed.getValue(index);
  node.self = seed.getSelf(index);
  if (isDiff) {
    node.totalRight = seed.getValueRight(index);
    node.selfRight = seed.getSelfRight(index);
  }
}

export function mergeProjection(
  target: TreeNode,
  left: FunctionTreeNode | null | undefined,
  right: FunctionTreeNode | null | undefined,
  depth: number,
  isDiff: boolean,
  expectedName: string
): boolean {
  if (!left && !right) {
    return false;
  }
  if (!isValidProjection(left, right, isDiff, expectedName)) {
    return false;
  }
  mergeNode(target, left ?? undefined, isDiff ? (right ?? undefined) : undefined, 0, depth, isDiff);
  return true;
}

function isValidProjection(
  left: FunctionTreeNode | null | undefined,
  right: FunctionTreeNode | null | undefined,
  isDiff: boolean,
  expectedName: string
): boolean {
  if (!isDiff && !left) {
    return false;
  }
  for (const side of isDiff ? [left, right] : [left]) {
    if (side && side.name !== expectedName) {
      return false;
    }
  }

  let count = 0;
  const stack: FunctionTreeNode[] = [];
  if (left) {
    stack.push(left);
  }
  if (isDiff && right) {
    stack.push(right);
  }
  while (stack.length) {
    const node = stack.pop()!;
    if (++count > MAX_RESPONSE_NODES) {
      return false;
    }
    if (!Number.isFinite(node.total) || !Number.isFinite(node.self) || node.total < 0 || node.self < 0) {
      return false;
    }
    const names = new Set<string>();
    for (const child of node.children) {
      if (names.has(child.name)) {
        return false;
      }
      names.add(child.name);
      stack.push(child);
    }
  }
  return true;
}

function mergeNode(
  node: TreeNode,
  left: FunctionTreeNode | undefined,
  right: FunctionTreeNode | undefined,
  level: number,
  depth: number,
  isDiff: boolean
) {
  node.total = left?.total ?? 0;
  node.self = left?.self ?? 0;
  if (isDiff) {
    node.totalRight = right?.total ?? 0;
    node.selfRight = right?.self ?? 0;
  }
  node.exact = true;
  node.failed = false;

  const listedIncompletely = [left, right].some((side) => side?.hasChildren && side.children.length === 0);
  if (level < depth) {
    const incoming = new Map<string, [FunctionTreeNode | undefined, FunctionTreeNode | undefined]>();
    for (const child of left?.children ?? []) {
      incoming.set(child.name, [child, undefined]);
    }
    for (const child of right?.children ?? []) {
      const entry = incoming.get(child.name);
      if (entry) {
        entry[1] = child;
      } else {
        incoming.set(child.name, [undefined, child]);
      }
    }

    const children: TreeNode[] = [];
    for (const child of node.children) {
      const entry = incoming.get(child.name);
      if (!entry) {
        if (listedIncompletely) {
          children.push(child);
        } else {
          child.parent = undefined;
        }
        continue;
      }
      incoming.delete(child.name);
      mergeNode(child, entry[0], entry[1], level + 1, depth, isDiff);
      children.push(child);
    }
    for (const [name, [childLeft, childRight]] of incoming) {
      const child = new TreeNode(name, node);
      mergeNode(child, childLeft, childRight, level + 1, depth, isDiff);
      children.push(child);
    }
    node.children = children;
    if (!listedIncompletely) {
      node.covered = true;
    } else if (!node.covered && !childrenFit(node)) {
      detachChildren(node);
    }
    return;
  }

  const hasMore = Boolean(left?.hasChildren) || Boolean(right?.hasChildren);
  if (!hasMore) {
    detachChildren(node);
    node.covered = true;
  } else if (!node.covered && !childrenFit(node)) {
    detachChildren(node);
  }
}

function childrenFit(node: TreeNode): boolean {
  let left = node.total - node.self;
  let right = node.totalRight - node.selfRight;
  for (const child of node.children) {
    left -= child.total;
    right -= child.totalRight;
  }
  return left >= 0 && right >= 0;
}

function detachChildren(node: TreeNode) {
  for (const child of node.children) {
    child.parent = undefined;
  }
  node.children = [];
}
