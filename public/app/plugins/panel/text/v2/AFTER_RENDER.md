# After-render bindings in Text v2

In **Text panel features**, open an HTML or Markdown panel in Split view and choose **File → After render TS/JS**. This script runs synchronously in the same QuickJS instance that rendered the template, after the protected iframe mounts its sanitized HTML. It receives the before-render context for this output block, including its data and registered helpers, plus `context.element` and `context.onTick`. See [script inputs](QUICKJS.md#script-inputs).

## Declare controls in the template

| Template markup                                                                                         | Guest selector                       | Supported operations                                                                                                      |
| ------------------------------------------------------------------------------------------------------- | ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------- |
| `<button type="button" data-action="more" aria-controls="details">More</button>` with a matching target | `button[data-action="more"]`         | Listen for native button activation with `addEventListener('click', fn)` and `removeEventListener('click', fn)`.          |
| `<div data-ref="details" hidden>…</div>` paired with the button                                         | `[data-ref="details"]` or `#details` | Read or set `hidden`. The frame assigns a unique DOM ID and synchronizes `aria-controls` and `aria-expanded`.             |
| A leaf `div` or `section`, such as `<div data-ref="reply"></div>`, in a row without a disclosure button | `[data-ref="reply"]` or `#reply`     | Read or set `hidden` and `textContent`. The frame writes plain text.                                                      |
| `<span data-input="message">Message</span>`                                                             | `input[data-input="message"]`        | Read or set `value`. Register or remove an `input` listener. The frame turns the marker into a labeled native text input. |

Pass a selector from the table to `context.element.querySelector(selector)`. Lookup is synchronous, scoped to the mounted row, and returns `null` for missing controls or unsupported selectors. Attribute selectors use double quotes. Names start with an ASCII letter and contain up to 64 ASCII letters, digits, underscores, or hyphens.

A row can contain one disclosure or one text target, plus up to eight uniquely named inputs. Inputs can also stand alone. Each input marker needs a nonempty plain-text label and no child elements. Labels, input values, and plain-text replies allow up to 512 UTF-16 code units each. Give each disclosure button visible label text.

## Read an edit and write back

Use this template with **After render TS/JS**:

```html
<span data-input="message">Message</span>
<div data-ref="reply"></div>
```

```js
const input = context.element.querySelector('input[data-input="message"]');
const reply = context.element.querySelector('[data-ref="reply"]');

if (input && reply) {
  input.addEventListener('input', (event) => {
    reply.textContent = event.currentTarget.value.toUpperCase();
  });
}
```

The iframe sends the edited value to QuickJS. The callback can also assign to a mounted input, for example `input.value = ''`. The frame applies that write without firing another input event. For both `input` and `click`, the guest event exposes `type`, `target`, and `currentTarget`. Both targets and a regular listener function's `this` refer to the control proxy. Registering the same callback twice is idempotent. Pass that function to `removeEventListener` to detach it.

**Account search** uses two inputs. Its after-render script filters the bounded rows in `context.data` by name, email, or role, resets the page input when the query changes, and paginates the matches. Filtering and paging are application code in this example. The input bridge itself transfers named text values.

## Toggle a disclosure

**Account details** formats account names in **Before render TS/JS** and renders a button for each row:

```html
<button class="btn btn-secondary" type="button" data-action="details" aria-controls="details">
  Details for {{fullName}}
</button>
<div data-ref="details" hidden>{{email}} · {{role}}</div>
```

```js
const button = context.element.querySelector('button[data-action="details"]');
const details = context.element.querySelector('[data-ref="details"]');
if (button && details) {
  button.addEventListener('click', () => {
    details.hidden = !details.hidden;
  });
}
```

Enter and Space activate the native button. Its caret follows `aria-expanded`. If collapsing the target would hide the focused element, the frame returns focus to the button.

## Update text on a tick

**GrafanaCON 2027 opening keynote** uses a named text target. Its script owns the deadline, formatting, and stop condition. For a clock that shows the current time:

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

One callback per row can subscribe. The frame requests one batched tick per wall-clock second for subscribed rows. Callbacks run under a shared execution deadline. Browsers can delay background ticks, so derive elapsed time from the clock.

## Lifetime and boundaries

- **Once** gets one root for the whole output. Within the same frame document, named inputs retain their values across data refreshes with the same template and scripts. The runtime also restores focus and selection for the active input when possible.
- **Per row** gets a separate root and closure for each rendered row. A page change or remount resets its inputs. Rows can reuse the same control names.
- A new render replaces listeners and tick subscriptions. Script or template edits reset the input scope. CSS-only updates preserve mounted controls. A new iframe document starts fresh.
- Registering a callback, reading a value, or setting a property operates on a guest proxy. The host validates the addressed row, mounted input names, and bounded updates before the frame applies them. Author code has no live DOM, native event, HTML setter, form submission, or Grafana service object. Script errors surface through panel notices.

See the [guest element and tick interfaces](guestDisclosure.ts), [guest input interface](guestInputs.ts), [message shapes and limits](afterRender.ts), and [frame security contract](SANDBOX.md).
