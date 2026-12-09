# After-render bindings in Text v2

Open **Text panel features → Account details** with Text v2 enabled. In Split view, **File → Before render TS/JS** formats the account name. **File → After render TS/JS** runs after the iframe mounts the sanitized HTML. Tab to an account button and press Enter or Space. Its details become visible and focus stays on the button. Other accounts keep their own state.

## Authoring a disclosure

Use one native button with visible label text and one target per rendered row. The button's `aria-controls` names the target's `data-ref`. Names start with an ASCII letter and allow up to 64 letters, digits, underscores, or hyphens. The frame assigns the target a unique DOM ID and updates the button's ID reference. This allows repeated rows to reuse the same template.

```html
<button class="btn btn-secondary" type="button" data-action="details" aria-controls="details">
  Details for {{fullName}}
</button>
<div id="details" data-ref="details" hidden>{{email}}</div>
```

In the after-render file:

```ts
const button = context.element.querySelector('button[data-action="details"]');
const details = context.element.querySelector('[data-ref="details"]');
if (button && details) {
  button.addEventListener('click', () => {
    details.hidden = !details.hidden;
  });
}
```

The same selector and listener syntax works on a Business Text row element. Text v2 owns the native button's `aria-expanded`, target visibility, and keyboard activation. If collapsing the target would hide the focused element, the frame moves focus back to the button.

## API surface

| API                                       | Behavior                                                                                                                                                                                                                                                                            |
| ----------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `context.element.querySelector(selector)` | Synchronous lookup in the mounted row's snapshot. Supports `button[data-action="name"]`, `[data-ref="name"]`, `#name` for a logical target, and `input[data-input="name"]` for a text input. Other selectors or missing nodes return `null`. Attribute selectors use double quotes. |
| `button.addEventListener('click', fn)`    | Registers a synchronous guest callback. Repeat registration of the same function is idempotent. The event has `type`, `target`, and `currentTarget`. Both targets and the callback's `this` refer to the button proxy.                                                              |
| `button.removeEventListener('click', fn)` | Removes that function from this button.                                                                                                                                                                                                                                             |
| `details.hidden`                          | Reads or sets visibility in the guest immediately. The frame applies the final boolean after the callback returns.                                                                                                                                                                  |

The after-render context includes the template's guest-local data, helper registry, and plain Grafana inputs. Once mode gets one root for the output. Per row gets a distinct root and closure per visible row. The bridge does not expose live browser nodes, event cancellation, arbitrary selectors, HTML setters, or Grafana services. Syntax highlighting is available for JavaScript and TypeScript. The POC editor does not provide DOM type completion. The implemented interfaces are in [guestDisclosure.ts](guestDisclosure.ts).

## Timed text updates

Use one leaf `div` or `section` with a named `data-ref` in a row without a disclosure button. Its proxy has a writable `textContent` (up to 512 characters). The iframe applies it as plain text. A disclosure target can contain markup and supports visibility changes only.

```js
const clock = context.element.querySelector('[data-ref="clock"]');
if (clock) {
  const update = () => {
    clock.textContent = new Date().toISOString();
  };
  update();
  const stop = context.onTick(update);
  // Call stop() to unsubscribe early.
}
```

One callback per row can subscribe. The protected frame requests one batched tick per wall-clock second for subscribed rows. The callbacks run synchronously in QuickJS under a shared execution deadline. Browsers can delay background ticks, so use `Date.now()` for elapsed time. Changing page, remounting, or unmounting releases the binding. The GrafanaCON keynote example keeps the deadline, formatting, and stop condition in its after-render script.

## Lifecycle and review points

1. The host bounds and renders the current page. For interactive Per row templates it transforms and sanitizes each visible block independently, so markup from one row cannot enclose another row's controls.
2. After mounting, the protected iframe validates each disclosure. It sends the action name, logical target name, and initial hidden state. Invalid pairs produce a panel warning. CSS-only updates preserve the mounted controls.
3. The host checks frame source, origin, channel, revision, and payload before invoking the same QuickJS instance that rendered the template. After-render code and click handlers execute inside the VM with its memory and execution limits. Native activation sends only a row index. The host validates visibility, a tick subscription flag, and optional plain text for the addressed row. The iframe writes only to the element it previously resolved.
4. New data, pagination, and script edits replace the bindings. A removed frame drops its listeners. Late messages from earlier revisions are ignored. After-render failures surface through panel notices and leave the rendered content available.

The original external-resource consent policy still applies. The bridge sends neither author code nor URL, HTML, or JavaScript operations to the iframe. Run the Text v2 Jest suite and the `text-quickjs.spec.ts` Playwright cases to exercise the guest, frame protocol, and keyboard interactions under CSP.

## Text input events

In an HTML template, name each control and give it a visible label:

```html
<span data-input="message">Message</span>
<div data-ref="reply"></div>
```

The protected frame replaces the marker with a labeled native text input. After-render JavaScript can read its current value, listen for edits, and write text back to a mounted control:

```js
const input = context.element.querySelector('input[data-input="message"]');
const reply = context.element.querySelector('[data-ref="reply"]');
input.addEventListener('input', (event) => {
  reply.textContent = event.currentTarget.value.toUpperCase();
});
```

Each row supports up to eight uniquely named inputs. Names follow the disclosure naming rules. Input values and text replies allow up to 512 UTF-16 code units. A guest assignment to `input.value` updates the native control without dispatching another input event. The event carries a value snapshot. Native events, live nodes and submission are outside the bridge.

Once mode keeps values across data refreshes for the same script and template. Per-row inputs belong to the mounted page and reset on remount. **Text panel features → Account search** uses Once mode to search the selected frame's bounded rows by name, email or role, then paginate the matches. The sample's search and page rules live entirely in its after-render file. **Account details** still demonstrates native disclosure buttons.
