import { createDataFrame, type DataFrame } from '@grafana/data';

import {
  type FunctionsResponse,
  type FunctionTreeNode,
  type FunctionTreeRequest,
  type FunctionTreeResponse,
  type ProfileProjectionSource,
} from './types';

export type SeedNode = {
  name: string;
  value: number;
  self: number;
  valueRight?: number;
  selfRight?: number;
  children?: SeedNode[];
};

export function seedFrame(root: SeedNode, diff = false): DataFrame {
  const label: string[] = [];
  const level: number[] = [];
  const value: number[] = [];
  const self: number[] = [];
  const valueRight: number[] = [];
  const selfRight: number[] = [];
  const stack: Array<[SeedNode, number]> = [[root, 0]];
  while (stack.length) {
    const [node, depth] = stack.pop()!;
    label.push(node.name);
    level.push(depth);
    value.push(node.value);
    self.push(node.self);
    valueRight.push(node.valueRight ?? 0);
    selfRight.push(node.selfRight ?? 0);
    for (const child of [...(node.children ?? [])].reverse()) {
      stack.push([child, depth + 1]);
    }
  }
  const fields = [
    { name: 'label', values: label },
    { name: 'level', values: level },
    { name: 'value', values: value, config: { unit: 'short' } },
    { name: 'self', values: self, config: { unit: 'short' } },
  ];
  if (diff) {
    fields.push(
      { name: 'valueRight', values: valueRight, config: { unit: 'short' } },
      { name: 'selfRight', values: selfRight, config: { unit: 'short' } }
    );
  }
  return createDataFrame({ fields });
}

export function fnode(
  name: string,
  total: number,
  self: number,
  children: FunctionTreeNode[] = [],
  hasChildren = children.length > 0
): FunctionTreeNode {
  return { name, total, self, children, hasChildren };
}

type Pending = {
  request: FunctionTreeRequest;
  signal: AbortSignal;
  resolve: (response: FunctionTreeResponse) => void;
  reject: (error: unknown) => void;
};

export class FakeSource implements ProfileProjectionSource {
  pending: Pending[] = [];
  requests: FunctionTreeRequest[] = [];
  functionRequests = 0;
  functionsResult: FunctionsResponse | undefined;
  private functionResolvers: Array<{ resolve: (result: FunctionsResponse) => void; reject: (err: Error) => void }> = [];

  getFunctionTree(request: FunctionTreeRequest, signal: AbortSignal): Promise<FunctionTreeResponse> {
    this.requests.push(request);
    return new Promise((resolve, reject) => {
      this.pending.push({ request, signal, resolve, reject });
    });
  }

  getFunctions(): Promise<FunctionsResponse> {
    this.functionRequests++;
    if (this.functionsResult) {
      return Promise.resolve(this.functionsResult);
    }
    return new Promise((resolve, reject) => this.functionResolvers.push({ resolve, reject }));
  }

  resolveFunctions(result: FunctionsResponse) {
    for (const { resolve } of this.functionResolvers.splice(0)) {
      resolve(result);
    }
  }

  failFunctions() {
    for (const { reject } of this.functionResolvers.splice(0)) {
      reject(new Error('functions failed'));
    }
  }

  find(path: string[], direction?: FunctionTreeRequest['direction']): Pending | undefined {
    return this.pending.find(
      (p) =>
        JSON.stringify(p.request.path) === JSON.stringify(path) && (!direction || p.request.direction === direction)
    );
  }

  async respond(path: string[], response: FunctionTreeResponse, direction?: FunctionTreeRequest['direction']) {
    const pending = this.find(path, direction);
    if (!pending) {
      throw new Error(`no pending request for ${JSON.stringify(path)}`);
    }
    this.pending.splice(this.pending.indexOf(pending), 1);
    pending.resolve(response);
    await flush();
  }

  async fail(path: string[]) {
    const pending = this.find(path);
    if (!pending) {
      throw new Error(`no pending request for ${JSON.stringify(path)}`);
    }
    this.pending.splice(this.pending.indexOf(pending), 1);
    pending.reject(new Error('failed'));
    await flush();
  }
}

let advanceTimers: ((ms: number) => Promise<unknown>) | undefined;

export function flushTimersWith(advance: typeof advanceTimers) {
  advanceTimers = advance;
}

export async function flush() {
  for (let i = 0; i < 5; i++) {
    await Promise.resolve();
  }
  await advanceTimers?.(0);
}
