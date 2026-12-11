import variant from '@jitl/quickjs-singlefile-cjs-release-sync';
import { newQuickJSWASMModuleFromVariant, type QuickJSHandle } from 'quickjs-emscripten-core';

import { BeforeRenderError } from './beforeRenderError';
import { MAX_GUEST_OUTPUT_CHARS } from './limits';

const VM_MEMORY_BYTES = 32 * 1024 * 1024;
const VM_STACK_BYTES = 512 * 1024;
const VM_STARTUP_MS = 250;
const VM_RENDER_MS = 150;
const MAX_INPUT_CHARS = 1_000_000;

let modulePromise: ReturnType<typeof newQuickJSWASMModuleFromVariant> | undefined;

export async function createGuestFunction(source: string, program: string) {
  modulePromise ??= newQuickJSWASMModuleFromVariant(variant).catch(() => {
    modulePromise = undefined;
    throw new Error("QuickJS failed to load. Check that WebAssembly is enabled and CSP permits 'wasm-unsafe-eval'.");
  });
  const vm = (await modulePromise).newContext();
  vm.runtime.setMemoryLimit(VM_MEMORY_BYTES);
  vm.runtime.setMaxStackSize(VM_STACK_BYTES);
  let deadline = performance.now() + VM_STARTUP_MS;
  vm.runtime.setInterruptHandler(() => performance.now() > deadline);

  function checked(result: ReturnType<typeof vm.evalCode>, stage: string) {
    if (result.error) {
      result.error.dispose();
      if (stage === 'setup or render' && performance.now() > deadline) {
        throw new BeforeRenderError('Scripted render exceeded execution limits.');
      }
      throw new Error('QuickJS ' + stage + ' failed or exceeded execution limits');
    }
    return result.value;
  }

  let render: QuickJSHandle;
  try {
    checked(vm.evalCode(source, 'prelude.js', { type: 'global' }), 'load').dispose();
    render = checked(vm.evalCode(program), 'compile');
  } catch (error) {
    vm.dispose();
    throw error;
  }
  return {
    get alive() {
      return vm.alive;
    },
    begin() {
      deadline = performance.now() + VM_RENDER_MS;
    },
    render(input: unknown) {
      if (performance.now() > deadline) {
        throw new Error('QuickJS render exceeded execution limits');
      }
      let budget = MAX_INPUT_CHARS;
      const json = JSON.stringify(input, (key, value) => {
        budget -= key.length + 1 + (typeof value === 'string' ? value.length : 1);
        if (budget < 0) {
          throw new Error('QuickJS input exceeds one million characters');
        }
        return value;
      });
      if (json.length > MAX_INPUT_CHARS) {
        throw new Error('QuickJS input exceeds one million characters');
      }
      const arg = vm.newString(json);
      try {
        const result = checked(vm.callFunction(render, vm.undefined, arg), 'setup or render');
        try {
          if (vm.typeof(result) !== 'string') {
            throw new BeforeRenderError('The script threw during setup.');
          }
          const length = vm.getProp(result, 'length');
          try {
            if (vm.getNumber(length) > MAX_GUEST_OUTPUT_CHARS) {
              throw new Error('QuickJS output exceeds rendering limit');
            }
          } finally {
            length.dispose();
          }
          return vm.getString(result);
        } finally {
          result.dispose();
        }
      } finally {
        arg.dispose();
      }
    },
    dispose() {
      render.dispose();
      vm.dispose();
    },
  };
}
