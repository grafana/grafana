import { isRowUpdate } from './afterRender';
import { prepareDisclosure } from './frameDisclosure';
import { captureInputs, prepareInputs } from './frameInputs';
import { MAX_RENDERED_ROWS } from './limits';
import type { RenderDiagrams } from './sandboxMermaid';
import {
  MAX_BLOCKED_URL_CHARS,
  RESOURCE_DIRECTIVES,
  resourceOrigin,
  type BlockedResource,
  type BlockedUrl,
} from './sandboxPolicy';
import {
  CSP_CHECK_URL,
  randomId,
  TEXT_FRAME_PROTOCOL,
  type FrameNotification,
  type RenderCommand,
  type MermaidCommand,
  type StylesCommand,
  type InteractionCommand,
} from './sandboxProtocol';

const bootstrap = document.currentScript;
if (!(bootstrap instanceof HTMLScriptElement)) {
  throw new Error('Text runtime must be initialized by its bootstrap script');
}
const channel = bootstrap.dataset.channel!;
const parentOrigin = bootstrap.dataset.parentOrigin!;
const policy = bootstrap.dataset.policy;
const nonce = bootstrap.nonce;
const documentId = randomId();
bootstrap.remove();

// srcdoc inherits Trusted Types enforcement, but not the parent's policies. Match Grafana's
// default HTML policy for library DOM writes; protected panel HTML is sanitized by the parent.
window.trustedTypes?.createPolicy('default', {
  createHTML: (html) => html.replace(/<script/gi, '&lt;script'),
});
// Only the fixed Mermaid bundle received through the authenticated parent channel uses this policy.
const scriptPolicy = window.trustedTypes?.createPolicy('grafana-text-panel-runtime', {
  createScript: (source) => source,
});

let disposed = false;
let verified = policy === undefined;
let revision = -1;
let styleRevision = -1;
let panelStyle: HTMLStyleElement | undefined;
let style: HTMLStyleElement | undefined;
let globalCss: string | undefined;
let diagramWork: Promise<void> = Promise.resolve();
let violationTimer = 0;
let verificationTimer = 0;
let readyTimer = 0;
let observer: ResizeObserver | undefined;
let tickTimer = 0;
const tickingRows = new Set<number>();
let inputControls: Array<Map<string, HTMLInputElement>> = [];
let inputScope: string | undefined;
let savedInputs: ReturnType<typeof captureInputs> | undefined;
let disclosures: Array<ReturnType<typeof prepareDisclosure>> = [];
let content: HTMLDivElement | undefined;
let lastDimensions: { height: number; contentHeight: number } | undefined;
let receiveMermaid: ((source?: string) => void) | undefined;
// Reused documents keep the evaluated bundle; re-sending and re-evaluating it per update costs megabytes.
let mermaidRenderer: RenderDiagrams | undefined;
const resources: Array<{
  directive: string;
  origin?: string;
  violations?: Map<string, BlockedUrl>;
  chars: number;
  truncated?: boolean;
}> = [];
const check = document.createElement('img');

function send(message: FrameNotification) {
  if (!disposed) {
    window.parent.postMessage(
      { ...message, protocol: TEXT_FRAME_PROTOCOL, channel, ...(message.type !== 'ready' && { revision }) },
      parentOrigin
    );
  }
}

function onViolation(event: SecurityPolicyViolationEvent) {
  if (policy === undefined || event.disposition !== 'enforce') {
    return;
  }
  if (!verified) {
    if (event.blockedURI === CSP_CHECK_URL || event.blockedURI === new URL(CSP_CHECK_URL).origin) {
      // An inherited deployment policy may report the same probe too. Drain both before accepting content.
      clearTimeout(verificationTimer);
      verificationTimer = window.setTimeout(() => {
        verified = true;
        check.remove();
        send({ type: 'ready', document: documentId });
      }, 0);
    }
    return;
  }
  const origin =
    event.originalPolicy === policy && RESOURCE_DIRECTIVES.has(event.effectiveDirective)
      ? resourceOrigin(event.blockedURI)
      : undefined;
  let resource = resources.find((entry) => entry.directive === event.effectiveDirective && entry.origin === origin);
  if (resource && origin === undefined) {
    return;
  }
  if (!resource) {
    resource = { directive: event.effectiveDirective, origin, chars: 0 };
    resources.push(resource);
  }
  if (origin !== undefined) {
    record(resource, event.blockedURI);
  }
  // Batch queued violations without interrupting permitted content or later reports.
  clearTimeout(violationTimer);
  violationTimer = window.setTimeout(() => {
    const references = countReferences();
    send({ type: 'blocked', resources: resources.map((resource) => report(resource, references)) });
  }, 0);
}

function record(resource: (typeof resources)[number], url: string) {
  const violations = (resource.violations ??= new Map());
  const entry = violations.get(url);
  if (entry) {
    entry.count++;
  } else if (resource.chars + url.length <= MAX_BLOCKED_URL_CHARS) {
    violations.set(url, { url, count: 1 });
    resource.chars += url.length;
  } else {
    resource.truncated = true;
  }
}

// Browsers may load a repeated URL once, so a single violation can stand for many elements.
function countReferences() {
  const counts = new Map<string, number>();
  for (const element of content?.querySelectorAll('img, source, video, audio, iframe, embed') ?? []) {
    const urls = new Set<string>();
    for (const url of [Reflect.get(element, 'src'), Reflect.get(element, 'poster')]) {
      if (typeof url === 'string' && url) {
        urls.add(withoutFragment(url));
      }
    }
    for (const url of urls) {
      counts.set(url, (counts.get(url) ?? 0) + 1);
    }
  }
  return counts;
}

// CSP reports leave out the fragment, so references must too to match them.
function withoutFragment(url: string) {
  const hash = url.indexOf('#');
  return hash === -1 ? url : url.slice(0, hash);
}

function report(
  { directive, origin, violations, truncated }: (typeof resources)[number],
  references: Map<string, number>
): BlockedResource {
  if (!violations) {
    return { directive, origin };
  }
  return {
    directive,
    origin,
    urls: Array.from(violations.values(), (entry) => ({
      ...entry,
      count: Math.max(entry.count, references.get(entry.url) ?? 0),
    })),
    ...(truncated && { truncated }),
  };
}

function measure() {
  if (!content || disposed) {
    return;
  }
  const first = content.firstElementChild;
  const last = content.lastElementChild;
  const contentHeight =
    first instanceof HTMLElement && last instanceof HTMLElement
      ? last.offsetTop + last.offsetHeight - first.offsetTop
      : 0;
  const height = Math.max(1, Math.ceil(content.getBoundingClientRect().height));
  // Width-only observations need no parent message unless wrapping changes a reported height.
  if (lastDimensions?.height === height && lastDimensions.contentHeight === contentHeight) {
    return;
  }
  lastDimensions = { height, contentHeight };
  send({ type: 'resize', height, contentHeight });
}

async function renderDiagrams(command: RenderCommand, container: HTMLElement) {
  const isCancelled = () => disposed || revision !== command.revision;
  if (!command.mermaid || !container.querySelector('code.language-mermaid, pre.mermaid') || isCancelled()) {
    return;
  }
  mermaidRenderer ??= await loadMermaid();
  if (!mermaidRenderer || isCancelled()) {
    return;
  }
  await mermaidRenderer(command, container, isCancelled);
}

/** Resolves undefined when a newer render cancels the request. */
async function loadMermaid(): Promise<RenderDiagrams | undefined> {
  const source = await new Promise<string | undefined>((resolve) => {
    receiveMermaid = resolve;
    send({ type: 'mermaid-needed' });
  });
  if (source === undefined || disposed) {
    return undefined;
  }
  let renderer: RenderDiagrams | undefined;
  const script = Object.assign(document.createElement('script'), {
    nonce,
    textContent: scriptPolicy?.createScript(source) ?? source,
    registerMermaid: (registered: RenderDiagrams) => {
      renderer = registered;
    },
  });
  document.head.append(script);
  script.remove();
  if (!renderer) {
    throw new Error('Text diagram runtime did not initialize');
  }
  return renderer;
}

function applyStyles(css: string) {
  if (!style) {
    style = document.createElement('style');
    const layoutStyle = document.createElement('style');
    layoutStyle.textContent =
      'html,body{height:auto!important;min-height:0!important;background:transparent!important}body{margin:0;overflow:hidden!important}.markdown-html{display:flow-root}.mermaid-diagram{margin:16px 0}.mermaid-diagram svg{max-width:100%;height:auto}.mermaid-diagram-error{color:var(--text-error,#f2495c);margin-bottom:4px}';
    document.head.append(style, layoutStyle);
  }
  if (globalCss !== css) {
    style.textContent = css;
    globalCss = css;
  }
}

function applyPanelStyles(customCSS?: string) {
  if (customCSS && policy !== undefined) {
    if (!panelStyle) {
      panelStyle = document.createElement('style');
      style!.after(panelStyle);
    }
    if (panelStyle.textContent !== customCSS) {
      panelStyle.textContent = customCSS;
    }
  } else {
    panelStyle?.remove();
    panelStyle = undefined;
  }
}

async function updateStyles(command: StylesCommand) {
  if (command.globalCss !== undefined) {
    applyStyles(command.globalCss);
  }
  applyPanelStyles(command.customCSS);
  await document.fonts.ready;
  if (!disposed && revision === command.revision && styleRevision === command.styleRevision) {
    measure();
  }
}

async function render(command: RenderCommand) {
  const isCancelled = () => disposed || revision !== command.revision;
  if (command.globalCss !== undefined) {
    applyStyles(command.globalCss);
  }
  // A second refresh can arrive while the first render still waits for fonts or diagrams.
  if (!command.inputScope || command.inputScope !== inputScope) {
    savedInputs = undefined;
  } else if (inputControls[0]) {
    savedInputs = captureInputs(inputControls[0]);
  }
  inputControls = [];
  inputScope = command.inputScope;
  applyPanelStyles(command.customCSS);
  content?.remove();
  content = document.createElement('div');
  content.className = 'markdown-html';
  content.setAttribute('data-text-blocks', '');
  document.body.append(content);
  if (policy === undefined) {
    // Legacy unsanitized HTML historically executes scripts. Use this document's range, not the parent's.
    const range = document.createRange();
    range.selectNodeContents(content);
    content.append(range.createContextualFragment(command.html));
  } else if (command.interactionRows) {
    for (const html of command.interactionRows) {
      const root = document.createElement('div');
      root.innerHTML = html;
      content.append(root);
    }
  } else {
    content.innerHTML = command.html;
  }
  const container = content;
  observer = new ResizeObserver(measure);
  observer.observe(content);
  await document.fonts.ready;
  if (isCancelled()) {
    return;
  }
  if (command.mermaid && container.querySelector('code.language-mermaid, pre.mermaid')) {
    // Mermaid uses document-global state and ids, so let cancelled work finish before starting another diagram.
    const work = diagramWork.then(() => renderDiagrams(command, container));
    diagramWork = work.catch(() => {});
    await work;
  }
  if (isCancelled()) {
    return;
  }
  if (policy !== undefined && command.interactionRows) {
    let invalid = false;
    disclosures = Array.from(container.children, (root, row) => {
      if (!(root instanceof HTMLElement)) {
        return undefined;
      }
      try {
        const disclosure = prepareDisclosure(root, () => {
          if (!isCancelled()) {
            send({ type: 'interaction', event: { type: 'click', row } });
          }
        });
        const controls = prepareInputs(
          root,
          (input) => {
            if (!isCancelled()) {
              send({ type: 'interaction', event: { type: 'input', row, ...input } });
            }
          },
          row === 0 ? savedInputs : undefined
        );
        inputControls[row] = controls;
        if (!controls.size) {
          return disclosure;
        }
        return {
          snapshot: {
            hidden: false,
            ...disclosure?.snapshot,
            inputs: Array.from(controls, ([name, input]) => ({ name, value: input.value })),
          },
          update: (hidden: boolean, text?: string) => disclosure?.update(hidden, text),
        };
      } catch {
        invalid = true;
        return undefined;
      }
    });
    savedInputs = undefined;
    send({
      type: 'interaction',
      event: { type: 'mount', rows: disclosures.map((item) => item?.snapshot ?? null), invalid },
    });
  }
  measure();
  // Hidden/offscreen cross-origin frames can suspend animation frames. Yield a task for queued CSP reports instead.
  readyTimer = window.setTimeout(() => {
    if (!isCancelled()) {
      send({ type: 'rendered' });
    }
  }, 0);
}

function onMessage(event: MessageEvent<RenderCommand | MermaidCommand | StylesCommand | InteractionCommand>) {
  const command = event.data;
  if (
    event.source !== window.parent ||
    event.origin !== parentOrigin ||
    !command ||
    command.protocol !== TEXT_FRAME_PROTOCOL ||
    command.channel !== channel ||
    !verified ||
    disposed
  ) {
    return;
  }
  if (command.type === 'disclosure-state') {
    if (
      policy !== undefined &&
      revision === command.revision &&
      Array.isArray(command.updates) &&
      command.updates.length <= disclosures.length &&
      command.updates.every(isRowUpdate)
    ) {
      for (const { row, hidden, text, ticking, inputs } of command.updates) {
        disclosures[row]?.update(hidden, text);
        for (const { name, value } of inputs ?? []) {
          const input = inputControls[row]?.get(name);
          if (input && input.value !== value) {
            input.value = value;
          }
        }
        if (ticking) {
          tickingRows.add(row);
        } else {
          tickingRows.delete(row);
        }
      }
      if (!command.updates.length || !tickingRows.size) {
        clearTimeout(tickTimer);
        tickTimer = 0;
        tickingRows.clear();
      } else if (!tickTimer) {
        tickTimer = window.setTimeout(
          () => {
            tickTimer = 0;
            send({ type: 'interaction', event: { type: 'tick' } });
          },
          1000 - (Date.now() % 1000)
        );
      }
    }
    return;
  }
  if (command.type === 'styles') {
    if (
      !content ||
      command.revision !== revision ||
      !Number.isSafeInteger(command.styleRevision) ||
      command.styleRevision <= styleRevision ||
      (command.globalCss !== undefined && typeof command.globalCss !== 'string') ||
      (command.customCSS !== undefined && typeof command.customCSS !== 'string')
    ) {
      return;
    }
    // Style changes must not cancel diagrams, replay scripts, or discard reports for unchanged content.
    styleRevision = command.styleRevision;
    void updateStyles(command).catch(() => {
      if (!disposed && revision === command.revision && styleRevision === command.styleRevision) {
        send({ type: 'error' });
      }
    });
    return;
  }
  if (command.type === 'mermaid-source' && command.revision === revision && typeof command.source === 'string') {
    receiveMermaid?.(command.source);
    receiveMermaid = undefined;
    return;
  }
  if (
    command.type !== 'render' ||
    !Number.isSafeInteger(command.revision) ||
    command.revision <= revision ||
    (policy === undefined && revision >= 0) ||
    typeof command.html !== 'string' ||
    (command.interactionRows !== undefined &&
      (!Array.isArray(command.interactionRows) ||
        command.interactionRows.length > MAX_RENDERED_ROWS ||
        !command.interactionRows.every((html) => typeof html === 'string'))) ||
    (command.customCSS !== undefined && typeof command.customCSS !== 'string') ||
    (command.globalCss === undefined ? globalCss === undefined : typeof command.globalCss !== 'string')
  ) {
    return;
  }
  clearTimeout(tickTimer);
  tickTimer = 0;
  tickingRows.clear();
  disclosures = [];
  revision = command.revision;
  receiveMermaid?.();
  receiveMermaid = undefined;
  observer?.disconnect();
  clearTimeout(violationTimer);
  clearTimeout(readyTimer);
  resources.length = 0;
  lastDimensions = undefined;
  void render(command).catch(() => {
    if (revision === command.revision) {
      send({ type: 'error' });
    }
  });
}

function dispose() {
  clearTimeout(tickTimer);
  tickTimer = 0;
  tickingRows.clear();
  disposed = true;
  receiveMermaid?.();
  receiveMermaid = undefined;
  observer?.disconnect();
  clearTimeout(violationTimer);
  clearTimeout(readyTimer);
  clearTimeout(verificationTimer);
  document.removeEventListener('securitypolicyviolation', onViolation);
  window.removeEventListener('message', onMessage);
}

document.addEventListener('securitypolicyviolation', onViolation);
window.addEventListener('message', onMessage);
window.addEventListener('pagehide', dispose, { once: true });
if (verified) {
  send({ type: 'ready', document: documentId });
} else {
  check.src = CSP_CHECK_URL;
  document.body.append(check);
}
