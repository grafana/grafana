import { type PluginMeta } from '@grafana/data';

import { getPluginSettings } from './getPluginSettings';
import { usePluginSettings } from './hooks';

// Plugin settings interfaces must satisfy the `T` constraint.
interface Json {
  url?: string;
}

describe('typed jsonData', () => {
  it('types jsonData from the generic argument and defaults to untyped', () => {
    // Never called: only the compiler checks it.
    const compileOnly = async () => {
      const typed = await getPluginSettings<Json>('acme-app');
      const url: string | undefined = typed.jsonData?.url;
      // @ts-expect-error not a jsonData key of this plugin
      void typed.jsonData?.nope.length;
      const untyped: PluginMeta = await getPluginSettings('acme-app');
      void [url, untyped, usePluginSettings<Json>];
    };
    expect(compileOnly).toEqual(expect.any(Function));
  });
});
