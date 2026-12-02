# Grafana ESLint Rules

This package contains custom eslint rules for use within the Grafana codebase only. They are specific to this codebase, are not published to npm, and are consumed through the pnpm workspace.

## Rules

### `no-aria-label-selectors`

Require aria-label JSX properties to not include selectors from the `@grafana/e2e-selectors` package.

Previously we hijacked the aria-label property to use as E2E selectors as an attempt to "improve accessibility" while making this easier for testing. However, this lead to many elements having poor, verbose, and unnecessary labels.

Now, we prefer using data-testid for E2E selectors.

### `serializable-e2e-selectors`

Require function selectors in `@grafana/e2e-selectors` to be serializable to `public/e2e-selectors.json` for runtime delivery to `@grafana/plugin-e2e`.

The selector tree is serialized to a data-only JSON file at build time by invoking each function selector and turning it into a template descriptor. This only works for functions that interpolate their parameters directly into a string, so anything with logic (method calls, operators, helper calls, multi-branch conditionals) would silently serialize to the wrong value.

This rule flags such functions at authoring time. Allowed shapes are a string literal, a template literal interpolating parameters directly, a parameter returned as-is, and the single present/absent conditional `(x) => (x ? \`...${x}...\` : '...')`.

### `no-border-radius-literal`

Check if border-radius theme tokens are used.

To improve the consistency across Grafana we encourage devs to use tokens instead of custom values. In this case, we want the `borderRadius` to use the appropriate token such as `theme.shape.radius.default`, `theme.shape.radius.pill` or `theme.shape.radius.circle`.

Instead of using `0` to remove a previously set border-radius, use `unset`.

### `no-invalid-css-properties`

Disallow invalid CSS property names in Emotion `css()` calls.

This rule catches typos and invalid CSS properties in Emotion's `css()` function calls, helping prevent bugs where styles are silently ignored by browsers. It uses the [`known-css-properties`](https://www.npmjs.com/package/known-css-properties) package (the same one used by Stylelint) to validate property names against all standard CSS properties.

The rule automatically converts camelCase property names to kebab-case for validation and allows:

- Valid CSS properties (e.g., `paddingLeft`, `backgroundColor`)
- CSS custom properties/variables (e.g., `--my-custom-property`)
- Nested selectors and pseudo-classes (e.g., `&:hover`, `& > div`)
- At-rules (e.g., `@media`, `@supports`)
- HTML tag selectors (e.g., `button`, `span`)

#### Examples

```tsx
// Bad ❌ - Typo in property name
const styles = css({
  addingLeft: 10, // Should be "paddingLeft"
  backgroudColor: 'red', // Should be "backgroundColor"
});

// Good ✅ - Valid CSS properties
const styles = css({
  paddingLeft: 10,
  backgroundColor: 'red',
});

// Good ✅ - CSS custom properties
const styles = css({
  '--my-custom-property': '10px',
});

// Good ✅ - Nested selectors and pseudo-classes
const styles = css({
  '&:hover': {
    backgroundColor: 'blue',
  },
  '& > span': {
    color: 'red',
  },
});

// Good ✅ - Media queries
const styles = css({
  '@media (max-width: 768px)': {
    display: 'none',
  },
});
```

### `no-unreduced-motion`

Avoid direct use of `animation*` or `transition*` properties.

To account for users with motion sensitivities, these should always be wrapped in a [`prefers-reduced-motion`](https://developer.mozilla.org/en-US/docs/Web/CSS/@media/prefers-reduced-motion) media query.

There is a `handleMotion` utility function exposed on the theme that can help with this.

#### Examples

```tsx
// Bad ❌
const getStyles = (theme: GrafanaTheme2) => ({
  loading: css({
    animationName: rotate,
    animationDuration: '2s',
    animationIterationCount: 'infinite',
  }),
});

// Good ✅
const getStyles = (theme: GrafanaTheme2) => ({
  loading: css({
    [theme.transitions.handleMotion('no-preference')]: {
      animationName: rotate,
      animationDuration: '2s',
      animationIterationCount: 'infinite',
    },
    [theme.transitions.handleMotion('reduce')]: {
      animationName: pulse,
      animationDuration: '2s',
      animationIterationCount: 'infinite',
    },
  }),
});

// Good ✅
const getStyles = (theme: GrafanaTheme2) => ({
  loading: css({
    '@media (prefers-reduced-motion: no-preference)': {
      animationName: rotate,
      animationDuration: '2s',
      animationIterationCount: 'infinite',
    },
    '@media (prefers-reduced-motion: reduce)': {
      animationName: pulse,
      animationDuration: '2s',
      animationIterationCount: 'infinite',
    },
  }),
});
```

Note we've switched the potentially sensitive rotating animation to a less intense pulse animation when `prefers-reduced-motion` is set.

Animations that involve only non-moving properties, like opacity, color, and blurs, are unlikely to be problematic. In those cases, you still need to wrap the animation in a `prefers-reduced-motion` media query, but you can use the same animation for both cases:

```tsx
// Bad ❌
const getStyles = (theme: GrafanaTheme2) => ({
  card: css({
    transition: theme.transitions.create(['background-color'], {
      duration: theme.transitions.duration.short,
    }),
  }),
});

// Good ✅
const getStyles = (theme: GrafanaTheme2) => ({
  card: css({
    [theme.transitions.handleMotion('no-preference', 'reduce')]: {
      transition: theme.transitions.create(['background-color'], {
        duration: theme.transitions.duration.short,
      }),
    },
  }),
});

// Good ✅
const getStyles = (theme: GrafanaTheme2) => ({
  card: css({
    '@media (prefers-reduced-motion: no-preference), @media (prefers-reduced-motion: reduce)': {
      transition: theme.transitions.create(['background-color'], {
        duration: theme.transitions.duration.short,
      }),
    },
  }),
});
```

### `theme-token-usage`

Used to find all instances of `theme` tokens being used in the codebase and emit the counts as metrics. Should **not** be used as an actual lint rule!

### `consistent-story-titles`

Enforce consistent Storybook titles in `.story.tsx` files.

Storybook titles should not contain more than one `/` for sections (resulting in maximum 2 parts), unless one of the sections is 'Deprecated'. This helps maintain a clean and organized Storybook structure.

#### Examples

```tsx
// Bad ❌
export default { title: 'Components/Forms/Button' };

// Good ✅
export default { title: 'Components/Button' };

// Good ✅ - Deprecated allows any number of sections
export default { title: 'Components/Deprecated/Forms/Button/Extra' };

// Good ✅ - Variable assignment pattern
const storyConfig = { title: 'Components/Button' };
export default storyConfig;

// Bad ❌ - Variable assignment with too many sections
const storyConfig = { title: 'Components/Forms/Button' };
export default storyConfig;
```

### `no-plugin-external-import-paths`

Prevent plugins from importing anything outside their own directory.

This rule enforces strict plugin isolation by preventing plugins from importing anything that reaches outside their own plugin directory. This helps maintain clean plugin boundaries and prevents tight coupling between plugins and other parts of the codebase.

The rule automatically detects the current plugin directory from the file path and blocks any relative imports that would reach outside that directory.

The rule is applied to specific plugins by configuring the `files` pattern in the ESLint configuration, similar to `grafana/decoupled-plugins-overrides`.

#### Examples

```tsx
// Bad ❌ - Importing from sibling plugin
import { getDataLinks } from '../status-history/utils';
import { isTooltipScrollable } from '../timeseries/utils';

// Bad ❌ - Importing from Grafana core
import { something } from '../../../features/dashboard/state';

// Bad ❌ - Importing from outside plugin directory
import { other } from '../some-other-folder/utils';

// Good ✅ - Importing from same plugin
import { someUtil } from './utils';
import { Component } from './Component';
import { helper } from './subfolder/helper';

// Good ✅ - Importing from external packages
import React from 'react';
import { Button } from '@grafana/ui';
```

#### Error Message

When a violation is detected, the rule reports:

```
Import '../status-history/utils' reaches outside the 'histogram' plugin directory. Plugins should only import from external dependencies or relative paths within their own directory.
```

### `zod-import-namespace`

Require all zod imports to use a namespace named `z` from `zod/mini`.

This rule allows only:

```ts
import * as z from 'zod/mini';
import type * as z from 'zod/mini';
```

It disallows any other zod import style, including named/default imports and imports from the root `zod` package. This keeps first-party Zod usage on the smaller Mini API.

#### Examples

```ts
// Bad ❌
import { z } from 'zod';
import z from 'zod';
import * as zod from 'zod';
import type { ZodType } from 'zod';
import * as z from 'zod/v4';

// Good ✅
import * as z from 'zod/mini';
import type * as z from 'zod/mini';
```

### `define-feature-events`

Enforces best practices when using `defineFeatureEvents` from `@grafana/runtime/internal`.
Only activates in files that import `defineFeatureEvents`.

#### Rules enforced:

- **`literalArgsRequired`** — `repo` and `feature` args must be string literals so the analytics scanner script can statically extract event names.

```ts
// Bad ❌
const feature = 'dashboard_library';
defineFeatureEvents('grafana', feature);

// Good ✅
defineFeatureEvents('grafana', 'dashboard_library');
```

- **`missingOwnerTag`** — Exported events objects must have a JSDoc block with `@owner`.

```ts
// Bad ❌
export const MyInteractions = { loaded: createEvent('loaded') };

// Good ✅
/** @owner grafana-dashboards */
export const MyInteractions = { loaded: createEvent('loaded') };
```

- **`missingEventComment`** — Each event in the object must be documented.

```ts
// Bad ❌
export const MyInteractions = {
  loaded: createEvent('loaded'),
};

// Good ✅
export const MyInteractions = {
  /** Fires when the library finishes rendering. */
  loaded: createEvent('loaded'),
};
```

- **`interfaceMustExtend`** — Event property interfaces must extend `EventProperty`.

- **`missingPropertyComment`** — Each property in the interface must have a JSDoc comment, enabling the analytics report scanner to extract descriptions automatically.

```ts
// Bad ❌
interface LoadedProperties extends EventProperty {
  numberOfItems: number;
}

// Good ✅
interface LoadedProperties extends EventProperty {
  /** Total number of items visible in the library at load time. */
  numberOfItems: number;
}
```

- **`stackedJSDocComment`** — Each event and interface property must be documented with a single JSDoc block. TypeScript allows stacking several blocks on one declaration, and the analytics report concatenates them into one description, which is rarely what the author intended. Merge the text, and move tags such as `@owner` into the same block.

```ts
// Bad ❌
interface LoadedProperties extends EventProperty {
  /** Total number of items visible in the library. */
  /** Only counts the ones rendered at load time. */
  numberOfItems: number;
}

// Good ✅
interface LoadedProperties extends EventProperty {
  /** Total number of items visible in the library, counting only the ones rendered at load time. */
  numberOfItems: number;
}
```

### `no-direct-create-monitoring-logger`

Disallow direct named imports of `createMonitoringLogger` from `@grafana/runtime`. New loggers must be registered in `packages/grafana-runtime/src/services/logging/loggers.ts` and retrieved via `getLogger` from `@grafana/runtime/unstable`.

This keeps every valid logger source declared in one place so its defaults (context, console output) are discoverable and the registry can initialize it at app boot.

#### Examples

```ts
// Bad ❌
import { createMonitoringLogger } from '@grafana/runtime';
const logger = createMonitoringLogger('features.my-area');

// Good ✅ — register the source in loggers.ts, then:
import { getLogger } from '@grafana/runtime/unstable';
const logger = getLogger('features.my-area');
```

### `no-config-feature-toggles`

Disallow reads of the legacy `config.featureToggles` map. Feature flags should be read through OpenFeature instead — `useFlagXxx()` from `@grafana/runtime/internal` in React, or `getFeatureFlagClient().getBooleanValue(FlagKeys.Xxx, default)` outside it.

#### Examples

```ts
// Bad ❌
import { config } from '@grafana/runtime';
if (config.featureToggles.myFeatureFlag) {
}

// Good ✅ — in React
import { useFlagMyFeatureFlag } from '@grafana/runtime/internal';
const enabled = useFlagMyFeatureFlag();

// Good ✅ — outside React
import { FlagKeys, getFeatureFlagClient } from '@grafana/runtime/internal';
const enabled = getFeatureFlagClient().getBooleanValue(FlagKeys.MyFeatureFlag, false);
```

If the flag has no OpenFeature target yet, add `React: true` alongside its existing `LegacyFrontend` in `pkg/services/featuremgmt/registry.go` — do not rename it, since the name is the OFREP key — then run `make gen-feature-toggles`. New flags should use `Generate{React: true}` with a `component.flagName` name and no legacy target. See [the feature flags guide](../../contribute/feature-toggles.md).

### `no-monaco`

Disallow new first-party Monaco usage. Monaco is being phased out of Grafana, so new editors should use `CodeMirrorEditor` or `CodeMirrorDiffEditor` from `@grafana/ui/unstable` instead.

The rule reports:

- Monaco packages such as `monaco-editor`, `@monaco-editor/react`, `react-monaco-editor` and language packages like `@kusto/monaco-kusto`, whether they are imported normally, as types, with `import()` (interpolated paths included), with `require()`, as bundled workers through `new URL(..., import.meta.url)`, through `declare module` or re-exported
- the Monaco editor API exported by `@grafana/ui`: `CodeEditor`, `ReactMonacoEditor`, `ReactMonacoDiffEditor`, the Monaco types and the code editor suggestion helpers, plus `CodeEditorProps` from `@grafana/ui/internal`. Members read through a namespace import of `@grafana/ui` are reported too.
- first-party Monaco modules, meaning the `Monaco` folder in `@grafana/ui` and modules named `Monaco*` or `ReactMonaco*` such as the core `MonacoDiffEditor` wrapper

Existing consumers, the compatibility layer kept for external plugins and the runtime boundaries that set Monaco up for plugins are listed in the `grafana/monaco-allowlist` block in `eslint.config.js`. Test files and Enterprise extensions are not checked. Reads of the `window.monaco` global and whole-package re-exports like `export * from '@grafana/ui'` aren't reported either: the global is only read by the plugin sandbox and e2e helpers, and `no-barrel-files` already blocks such re-exports in `public/app`.

The allowlist should only shrink. Remove a file from it once the file stops using Monaco; `tests/no-monaco-allowlist.test.js` fails while a listed file no longer needs its exception, so stale entries don't linger. Adding a file goes through a Frontend Platform review, and Monaco usage can't be grandfathered through `eslint-suppressions.json`.

#### Examples

```tsx
// Bad ❌
import { CodeEditor } from '@grafana/ui';
<CodeEditor value={json} language="json" onBlur={setJson} />;

// Bad ❌
import * as monaco from 'monaco-editor';

// Good ✅
import { CodeMirrorEditor } from '@grafana/ui/unstable';
<CodeMirrorEditor value={json} language="json" onChange={setJson} />;
```
