# QuickJS Text v2 experiment

Enable `grafana.newTextPanel`, then open **Text panel features → Account details** in gdev. Its before-render helper formats the name on each account button. HTML and Markdown use QuickJS on this branch. Code mode shows the literal source. When query data has rows, choose **Once** or **Per row** under **Panel options → Data**. **Per row** also shows **Page size**. Leave it empty for automatic sizing. In Split or Write view for HTML or Markdown, use **File** to switch between **Template**, **Before render TS/JS**, **After render TS/JS** and **CSS**. Script syntax diagnostics appear in CodeMirror. If before-render compilation or setup fails, the panel reports a warning and renders the current template and data again in a clean VM without the script. Templates that require a skipped helper can still fail. TypeScript annotations are stripped before execution. CSS applies only inside the protected panel frame.

Panel CSS resolves dashboard variables and Grafana macros once per panel render. The features dashboard uses `${__theme.spacing.gridSize}px` to space the account cards. The CSS editor keeps the original expression. Per-row field values have no scope in a shared panel stylesheet.

**Account search** uses two labeled inputs to exchange text values with the after-render script. The script filters the selected rows and writes the page number and matching names back to the frame. The GrafanaCON keynote demo binds a text target in **After render TS/JS**. Its script computes the time remaining, updates `textContent` on each `context.onTick` callback, and unsubscribes at the deadline. See [After-render bindings](AFTER_RENDER.md).

## Script inputs

The compiler and setup run inside a separate QuickJS runtime for each mounted panel. Editing the template, before-render script, or after-render script disposes the instance. Data refresh keeps the compiled function and runs setup again with a fresh helper registry. Setup runs once per output block, so closures see that block's inputs. Authors can still store globals in their own VM across refreshes.

| Input                                     | Shape                                                                                                                                                                      |
| ----------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `context.handlebars`                      | Guest Handlebars environment. Register synchronous helpers here.                                                                                                           |
| `context.data`                            | Once receives the selected frame's rows. Per row receives one row keyed by field display name. Rows include `fmt` using Text's display strings.                            |
| `context.dataFrame`                       | When a frame is selected, a plain object with `name`, `refId`, `length` and `data`. Per row, `data` is a one-row array. Without a frame, `context.dataFrame` is undefined. |
| `context.panelData`                       | `timeZone` (dashboard setting), `browserTimeZone` (resolved browser zone), and `timeRange` with ISO `from` and `to` strings.                                               |
| `context.grafana.getLocale()`             | Grafana locale supplied by the panel.                                                                                                                                      |
| `context.grafana.replaceVariables(token)` | Exact single variable reference, either `$name` or `${name}`. All dashboard variables are available automatically, resolved in panel scope. Unknown tokens stay literal.   |

After render also receives the row-local `context.element.querySelector(selector)` and `context.onTick(callback)`. Input events, property writes, and subscriptions are documented in the [after-render API](AFTER_RENDER.md).

**Guest helpers.** Alongside native Handlebars, the guest registers `and`, `or`, `not`, `eq`, `unlessEq`, `match`, `json`, `display`, `variable`, and `variableValue`. For example, `{{display "temperature" "text"}}` reads the formatted field text, and `{{#each (variable "hosts")}}{{this}}{{/each}}` iterates a dashboard variable. The interpreter's numeric comparisons, `toFixed`, `date`, and several string helpers are missing from the guest. A before-render script can register additional helpers on its local registry. See [guest renderer](guestRenderer.js).

**Interpolation.** Grafana variable references written in the template resolve on the host with Text’s row or Once scope and output format. This includes dashboard variables, field paths and reducer macros. The host resolves only token spellings present in the template source. An identical token in rendered row text can therefore resolve too. A function in a host row cannot cross the JSON boundary.

## Business Text examples

The fixtures in `quickjsRecipes.fixture.json` come from the [JavaScript guide at b84d61e](https://github.com/grafana/business-text/blob/b84d61e/docs/sources/javascript-code/_index.md). Compare the [context definition](https://github.com/grafana/business-text/blob/b84d61e/src/utils/code-parameters.ts).

| Recipe                   | Result                                                                                                                                                             |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| replace                  | Unchanged. The recipe test changes “red sky” to “blue sky”.                                                                                                        |
| Dictionary               | Works with a named adaptation. Change bare `getLocale()` to `context.grafana.getLocale()`. French selects Salut. An absent German entry selects Hello.             |
| Unique values            | Unchanged in Once. Repeated hostname.keyword values yield one entry each. Per row lacks the collection this recipe expects.                                        |
| JSON parsing             | Unchanged on a row with a JSON field. The documented `json (parse JSON)` expression pretty-prints the nested object. In Once, iterate data to establish row scope. |
| Time zone and range      | Dashboard names work unchanged. Replace the browser Intl lookup with `context.panelData.browserTimeZone`. Each new range rebuilds the closure.                     |
| Variables                | Unchanged. The panel supplies current dashboard variable values on each refresh. `variable` returns an iterable array and `variableValue` the interpolated string. |
| After-render interaction | Works with a named adaptation for disclosures. Use a row-scoped button listener and target. The inline onclick/alert example remains unsupported.                  |

DOM-based Business Text scripts require adaptation to the supported controls. Inline event handlers, arbitrary selectors, and native form submission are unsupported. See [After-render bindings](AFTER_RENDER.md) and the [gdev dashboard fixture](../../../../../../devenv/dev-dashboards/panel-text/text-panel.json).

## Output and cost

Every guest HTML/Markdown result takes the protected frame path, including panels without queries. External assets may therefore prompt for consent on static panels too. The existing frame policy, sanitizer, approval storage and row pagination apply. Template errors appear in the panel. Recoverable script failures use panel notices. A WASM load failure asks the viewer to check WASM and CSP.

Each guest has a 32 MiB heap limit, a 512 KiB stack limit, a 250 ms startup deadline and a 150 ms execution budget for the render pass. The panel caps field values at 50,000, serialized input at one million characters per call, and template plus setup at 100,000 characters. Text retains its 1,000-row and 100,000-character output ceilings. VM calls run synchronously on the UI thread. An interrupted loop can occupy that thread until its deadline.

Run the benchmark with `TEXT_QUICKJS_BENCH=1 pnpm exec jest --no-watch --runInBand quickjsGuest.test.ts -t 'measures template'`. Both engines render the same 100 integer IDs. Once traverses one array. Per row invokes the compiled function 100 times. The table shows one local run in milliseconds, including construction on first use and the median of ten warm refreshes. The Per row first pass reuses the loaded WASM module. These earlier engine measurements exclude host row and display preparation, networking, React, sanitization, and painting.

| Engine      | Once first | Once warm | Per row first | Per row warm |
| ----------- | ---------: | --------: | ------------: | -----------: |
| Interpreter |       5.86 |      0.15 |          0.35 |         0.14 |
| QuickJS     |      43.92 |      0.80 |         16.78 |         5.92 |

The original development build measured a guest chunk of about 995 kB uncompressed or 310 kB gzipped, excluding source maps. Two additional QuickJS library chunks total about 6.4 kB uncompressed. Production splitting and compression may differ.

**Recommendation:** retain the interpreter for ordinary templates and use QuickJS only for explicit script opt-in. Compiled helper closures work under the stricter CSP, but cold setup and repeated VM calls cost more, and the guest lacks full Text helper parity. A second consumer could reuse internal `quickjsRuntime.ts`, which accepts a trusted prelude and guest program and exchanges bounded JSON and text. Handlebars, Text row mapping, React and Grafana services live outside it.

Run `pnpm exec jest --no-watch --runInBand public/app/plugins/panel/text/v2/` for recipe, interpreter parity, lifecycle and rendering checks. Build the frontend before running `pnpm exec playwright test text-quickjs.spec.ts --project=panels`. The browser test applies a document CSP with JavaScript unsafe-eval absent, exercises a runtime edit, and repeats with wasm-unsafe-eval removed.
