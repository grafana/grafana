export interface ProfileProjectionSource {
  getFunctionTree(request: FunctionTreeRequest, signal: AbortSignal): Promise<FunctionTreeResponse>;
  getFunctions(signal: AbortSignal): Promise<FunctionsResponse>;
}

export type FunctionTreeRequest = {
  selection: 'rootPath' | 'functionChain';
  path: string[];
  direction: 'callees' | 'callers' | 'both';
  depth: number;
};

export type FunctionTreeNode = {
  name: string;
  total: number;
  self: number;
  children: FunctionTreeNode[];
  hasChildren: boolean;
};

export type FunctionTrees = {
  callees?: FunctionTreeNode | null;
  callers?: FunctionTreeNode | null;
};

export type FunctionTreeResponse = {
  left: FunctionTrees;
  right?: FunctionTrees;
};

export type FunctionStats = {
  name: string;
  self: number;
  total: number;
};

export type FunctionTable = {
  total: number;
  functions: FunctionStats[];
};

export type FunctionsResponse = {
  left: FunctionTable;
  right?: FunctionTable;
};
