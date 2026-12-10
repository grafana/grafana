import { type DataFrame, type GrafanaTheme2 } from '@grafana/data';

import { FlameGraphDataContainer, type Options } from '../FlameGraph/dataTransform';

import { ProgressiveDataContainer } from './ProgressiveDataContainer';
import { importSeed, mergeProjection, TreeNode } from './tree';
import {
  type FunctionsResponse,
  type FunctionTable,
  type FunctionTreeNode,
  type FunctionTreeRequest,
  type FunctionTreeResponse,
  type ProfileProjectionSource,
} from './types';

export const BATCH_DEPTH = 4;
export const MAX_TREE_REQUESTS = 4;
export const MAX_NOTIFY_DELAY = 100;

export type TreeKind = 'root' | 'callees' | 'callers';

export type NodeRef = {
  node: TreeNode;
  tree: TreeKind;
  chain?: FunctionChain;
};

export type DemandItem = NodeRef & {
  weight: number;
};

export class FunctionChain {
  readonly callees: TreeNode;
  readonly callers: TreeNode;
  status: 'loading' | 'ready' | 'failed' = 'loading';
  empty = false;

  constructor(readonly name: string) {
    this.callees = new TreeNode(name, undefined);
    this.callers = new TreeNode(name, undefined);
  }
}

type Task = {
  key: string;
  request: FunctionTreeRequest;
  depth: number;
  ref: NodeRef | undefined;
  chain: FunctionChain | undefined;
  explicit: boolean;
  priority: number;
  controller?: AbortController;
  waiters: Waiter[];
};

type Waiter = { settle: (ok: boolean) => void; signal?: AbortSignal };

export class ProgressiveModel {
  readonly isDiff: boolean;
  revision = 0;

  private listeners = new Set<() => void>();
  private notification: ReturnType<typeof setTimeout> | undefined;
  private notifyAt = 0;
  private active = false;
  private chains = new Map<string, FunctionChain>();
  private functions: { status: 'idle' | 'loading' | 'ready' | 'failed'; result?: FunctionsResponse } = {
    status: 'idle',
  };
  private functionsWanted = false;
  private functionsController: AbortController | undefined;

  private queue: Task[] = [];
  private running = new Set<Task>();
  private tasksByKey = new Map<string, Task>();
  private tasksByNode = new Map<TreeNode, Task>();
  private demand = new Map<string, DemandItem[]>();

  private container: ProgressiveDataContainer | undefined;

  static create(data: DataFrame, source: ProfileProjectionSource): ProgressiveModel | undefined {
    const seed = new FlameGraphDataContainer(data, { collapsing: false });
    const imported = importSeed(seed);
    if (!imported?.truncated) {
      return undefined;
    }
    return new ProgressiveModel(data, seed, imported.root, source);
  }

  private constructor(
    readonly data: DataFrame,
    readonly seed: FlameGraphDataContainer,
    readonly root: TreeNode,
    private source: ProfileProjectionSource
  ) {
    this.isDiff = seed.isDiffFlamegraph();
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    if (!this.active) {
      this.active = true;
      if (this.functionsWanted) {
        this.startFunctions();
      }
      this.refreshAutomaticTasks();
    }
    return () => {
      this.listeners.delete(listener);
      if (this.listeners.size === 0) {
        this.deactivate();
      }
    };
  };

  getContainer(options: Options, theme: GrafanaTheme2): ProgressiveDataContainer {
    const cached = this.container;
    if (
      cached &&
      cached.revision === this.revision &&
      cached.theme === theme &&
      cached.options.collapsing === options.collapsing
    ) {
      return cached;
    }
    this.container = ProgressiveDataContainer.build(this, options, theme);
    return this.container;
  }

  getChain(name: string): FunctionChain | undefined {
    return this.chains.get(name);
  }

  getChains(): FunctionChain[] {
    return [...this.chains.values()];
  }

  getFunctions(): FunctionsResponse | undefined {
    return this.functions.result;
  }

  functionsPending(): boolean {
    return this.functions.status === 'idle' || this.functions.status === 'loading';
  }

  requestChain(name: string) {
    let chain = this.chains.get(name);
    if (chain && chain.status !== 'failed') {
      return;
    }
    if (!chain) {
      chain = new FunctionChain(name);
      this.chains.set(name, chain);
    }
    chain.status = 'loading';
    const request: FunctionTreeRequest = {
      selection: 'functionChain',
      path: [name],
      direction: 'both',
      depth: BATCH_DEPTH,
    };
    const task = this.getOrCreateTask(request, undefined, chain);
    task.explicit = true;
    this.enqueue(task);
    this.pump();
  }

  requestFunctions() {
    this.functionsWanted = true;
    if (this.active) {
      this.startFunctions();
    }
  }

  private startFunctions() {
    if (this.functions.status === 'loading' || this.functions.status === 'ready') {
      return;
    }
    const controller = new AbortController();
    this.functionsController = controller;
    this.functions = { status: 'loading' };
    this.source.getFunctions(controller.signal).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        this.functionsController = undefined;
        if (!isValidFunctions(result, this.isDiff)) {
          this.functions = { status: 'failed' };
          this.bump();
          return;
        }
        this.functions = { status: 'ready', result };
        this.bump();
      },
      () => {
        if (controller.signal.aborted) {
          return;
        }
        this.functionsController = undefined;
        this.functions = { status: 'failed' };
        this.bump();
      }
    );
  }

  setDemand(key: string, items: DemandItem[]) {
    if (items.length) {
      this.demand.set(key, items);
    } else if (!this.demand.delete(key)) {
      return;
    }
    this.refreshAutomaticTasks();
  }

  load(ref: NodeRef, signal?: AbortSignal): Promise<boolean> {
    if (!this.isAttached(ref) || signal?.aborted) {
      return Promise.resolve(false);
    }
    if (ref.node.covered) {
      return Promise.resolve(true);
    }
    ref.node.failed = false;

    return new Promise((resolve) => {
      const covering = this.findCoveringTask(ref);
      const task = covering ?? this.getOrCreateTask(requestFor(ref), ref, ref.chain);
      const settle = (ok: boolean) => {
        if (covering && ok && !ref.node.covered) {
          this.load(ref, signal).then(resolve);
        } else {
          resolve(ok && ref.node.covered);
        }
      };
      this.wait(task, { settle, signal });
      if (!covering) {
        this.enqueue(task);
      }
      this.pump();
    });
  }

  private wait(task: Task, waiter: Waiter) {
    task.explicit = true;
    task.waiters.push(waiter);
    waiter.signal?.addEventListener(
      'abort',
      () => {
        const index = task.waiters.indexOf(waiter);
        if (index < 0) {
          return;
        }
        task.waiters.splice(index, 1);
        waiter.settle(false);
        if (!task.waiters.length && task.ref && !this.running.has(task)) {
          task.explicit = false;
          this.refreshAutomaticTasks();
        }
      },
      { once: true }
    );
  }

  retry(ref: NodeRef) {
    for (let node: TreeNode | undefined = ref.node; node; node = node.parent) {
      node.failed = false;
    }
    const stack = [ref.node];
    while (stack.length) {
      const node = stack.pop()!;
      node.failed = false;
      stack.push(...node.children);
    }
    this.refreshAutomaticTasks();
  }

  treeRoot(ref: Pick<NodeRef, 'tree' | 'chain'>): TreeNode | undefined {
    switch (ref.tree) {
      case 'root':
        return this.root;
      case 'callees':
        return ref.chain?.callees;
      case 'callers':
        return ref.chain?.callers;
    }
  }

  private isAttached(ref: NodeRef) {
    const root = this.treeRoot(ref);
    return Boolean(root && ref.node.isAttachedTo(root));
  }

  private deactivate() {
    this.active = false;
    clearTimeout(this.notification);
    this.notification = undefined;
    for (const task of [...this.running, ...this.queue]) {
      task.controller?.abort();
      this.settle(task, false);
    }
    this.running.clear();
    this.queue = [];
    this.tasksByKey.clear();
    this.tasksByNode.clear();
    this.demand.clear();
    for (const chain of this.chains.values()) {
      if (chain.status === 'loading') {
        chain.status = 'failed';
      }
    }
    if (this.functionsController) {
      this.functionsController.abort();
      this.functionsController = undefined;
      this.functions = { status: 'idle' };
    }
  }

  private bump(delay = 0) {
    this.revision++;
    const at = Date.now() + delay;
    if (this.notification !== undefined && this.notifyAt <= at) {
      return;
    }
    clearTimeout(this.notification);
    this.notifyAt = at;
    this.notification = setTimeout(() => {
      this.notification = undefined;
      for (const listener of [...this.listeners]) {
        listener();
      }
    }, delay);
  }

  private refreshAutomaticTasks() {
    const wanted = new Map<string, Task>();
    for (const task of this.tasksByKey.values()) {
      if (!task.explicit) {
        task.priority = 0;
      }
    }

    for (const items of this.demand.values()) {
      for (const item of items) {
        if (!this.isWanted(item)) {
          continue;
        }
        const covering = this.findCoveringTask(item);
        if (covering) {
          if (!covering.explicit) {
            covering.priority += item.weight;
          }
          wanted.set(covering.key, covering);
          continue;
        }
        const target = this.promote(item);
        const task = this.getOrCreateTask(requestFor(target), target, target.chain);
        if (!task.explicit) {
          task.priority += item.weight;
        }
        wanted.set(task.key, task);
      }
    }

    const queue: Task[] = [];
    for (const task of this.queue) {
      if (task.explicit || wanted.has(task.key)) {
        queue.push(task);
      } else {
        this.forget(task);
        this.settle(task, false);
      }
    }
    this.queue = queue;
    for (const task of wanted.values()) {
      this.enqueue(task);
    }
    this.pump();
  }

  private isWanted(item: DemandItem) {
    if (item.node.covered || !this.isAttached(item)) {
      return false;
    }
    for (let node: TreeNode | undefined = item.node; node; node = node.parent) {
      if (node.failed) {
        return false;
      }
    }
    return true;
  }

  private promote(item: DemandItem): NodeRef {
    const { node } = item;
    let target = node;
    if (item.tree === 'root') {
      for (let excess = node.depth() % BATCH_DEPTH; excess > 0 && target.parent; excess--) {
        target = target.parent;
      }
      return { node: target, tree: item.tree, chain: item.chain };
    }
    let distance = 0;
    while (target.parent && !target.parent.covered && distance + 1 < BATCH_DEPTH) {
      target = target.parent;
      distance++;
    }
    return { node: target, tree: item.tree, chain: item.chain };
  }

  private findCoveringTask(ref: NodeRef): Task | undefined {
    let node: TreeNode | undefined = ref.node;
    for (let distance = 0; node && distance < BATCH_DEPTH; distance++, node = node.parent) {
      const task = this.tasksByNode.get(node);
      if (task && task.ref?.tree === ref.tree && task.chain === ref.chain) {
        return task;
      }
    }
    if (ref.chain && ref.chain.status === 'loading' && ref.node.depth() < BATCH_DEPTH) {
      return this.tasksByKey.get(chainKey(ref.chain));
    }
    return undefined;
  }

  private getOrCreateTask(request: FunctionTreeRequest, ref: NodeRef | undefined, chain: FunctionChain | undefined) {
    const key = ref ? taskKey(ref.tree, chain, request) : chainKey(chain!);
    let task = this.tasksByKey.get(key);
    if (!task) {
      task = { key, request, depth: ref?.node.depth() ?? 0, ref, chain, explicit: false, priority: 0, waiters: [] };
      this.tasksByKey.set(key, task);
      if (ref) {
        this.tasksByNode.set(ref.node, task);
      }
    }
    return task;
  }

  private enqueue(task: Task) {
    if (!this.running.has(task) && !this.queue.includes(task)) {
      this.queue.push(task);
    }
  }

  private forget(task: Task) {
    this.tasksByKey.delete(task.key);
    if (task.ref && this.tasksByNode.get(task.ref.node) === task) {
      this.tasksByNode.delete(task.ref.node);
    }
  }

  private settle(task: Task, ok: boolean) {
    const waiters = task.waiters;
    task.waiters = [];
    for (const waiter of waiters) {
      waiter.settle(ok);
    }
  }

  private isNeeded(task: Task) {
    if (!task.ref) {
      return task.chain?.status === 'loading';
    }
    return !task.ref.node.covered && this.isAttached(task.ref);
  }

  private pump() {
    if (!this.active) {
      return;
    }
    while (this.running.size < MAX_TREE_REQUESTS && this.queue.length) {
      let best = 0;
      for (let i = 1; i < this.queue.length; i++) {
        if (compareTasks(this.queue[i], this.queue[best]) < 0) {
          best = i;
        }
      }
      const [task] = this.queue.splice(best, 1);
      if (!this.isNeeded(task)) {
        this.forget(task);
        this.settle(task, Boolean(task.ref?.node.covered));
        continue;
      }
      this.run(task);
    }
  }

  private run(task: Task) {
    const controller = new AbortController();
    task.controller = controller;
    this.running.add(task);

    const finish = (ok: boolean) => {
      this.running.delete(task);
      this.forget(task);
      this.settle(task, ok);
      this.refreshAutomaticTasks();
    };

    this.source.getFunctionTree(task.request, controller.signal).then(
      (response) => {
        if (controller.signal.aborted || !this.active) {
          return;
        }
        this.running.delete(task);
        const ok = this.apply(task, response);
        if (ok) {
          this.bump(this.running.size > 0 ? MAX_NOTIFY_DELAY : 0);
        } else {
          this.markFailed(task);
        }
        finish(ok);
      },
      () => {
        if (controller.signal.aborted || !this.active) {
          return;
        }
        this.markFailed(task);
        finish(false);
      }
    );
  }

  private markFailed(task: Task) {
    if (task.ref) {
      task.ref.node.failed = true;
    } else if (task.chain) {
      task.chain.status = 'failed';
    }
  }

  private apply(task: Task, response: FunctionTreeResponse): boolean {
    const depth = task.request.depth;
    if (!task.ref) {
      const chain = task.chain!;
      if (!this.isDiff && !response.left) {
        return false;
      }
      const sides = [response.left, response.right];
      const callees = sides.map((side) => side?.callees);
      const callers = sides.map((side) => side?.callers);
      if (callees.every((n) => !n) && callers.every((n) => !n)) {
        chain.empty = true;
        chain.status = 'ready';
        return true;
      }
      const ok =
        mergeProjection(chain.callees, callees[0], callees[1], depth, this.isDiff, chain.name) &&
        mergeProjection(chain.callers, callers[0], callers[1], depth, this.isDiff, chain.name);
      if (!ok) {
        return false;
      }
      chain.status = 'ready';
      return true;
    }

    const { ref } = task;
    if (!this.isAttached(ref)) {
      return false;
    }
    const direction = ref.tree === 'callers' ? 'callers' : 'callees';
    const left = response.left?.[direction];
    const right = response.right?.[direction];
    const expectedName = ref.tree === 'root' && ref.node === this.root ? '' : ref.node.name;
    return mergeProjection(ref.node, left, right, depth, this.isDiff, expectedName);
  }
}

function requestFor(ref: NodeRef): FunctionTreeRequest {
  switch (ref.tree) {
    case 'root':
      return { selection: 'rootPath', path: ref.node.path(), direction: 'callees', depth: BATCH_DEPTH };
    case 'callees':
      return { selection: 'functionChain', path: ref.node.pathFromRoot(), direction: 'callees', depth: BATCH_DEPTH };
    case 'callers':
      return {
        selection: 'functionChain',
        path: ref.node.pathFromRoot().reverse(),
        direction: 'callers',
        depth: BATCH_DEPTH,
      };
  }
}

function taskKey(tree: TreeKind, chain: FunctionChain | undefined, request: FunctionTreeRequest) {
  return JSON.stringify([tree, chain?.name ?? null, request.selection, request.direction, request.depth, request.path]);
}

function chainKey(chain: FunctionChain) {
  return JSON.stringify(['chain', chain.name]);
}

function compareTasks(a: Task, b: Task) {
  if (a.explicit !== b.explicit) {
    return a.explicit ? -1 : 1;
  }
  return b.priority - a.priority || a.depth - b.depth;
}

function isValidFunctions(result: FunctionsResponse | undefined, isDiff: boolean): boolean {
  if (!result || !isValidTable(result.left)) {
    return false;
  }
  return !isDiff || isValidTable(result.right);
}

function isValidTable(table: FunctionTable | undefined): boolean {
  return Boolean(
    table &&
    Number.isFinite(table.total) &&
    table.functions.every((f) => Number.isFinite(f.self) && Number.isFinite(f.total))
  );
}

export type { FunctionTreeNode };
