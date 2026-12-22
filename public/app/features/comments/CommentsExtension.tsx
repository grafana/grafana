import { type ComponentType, type ReactNode } from 'react';

import { locationService } from '@grafana/runtime';

/** What is being commented on. Mirrors `spec.target` of the comments API. */
interface CommentsTarget {
  /** The kind of resource, e.g. `Notebook`. The comments app only accepts kinds it has registered. */
  kind: string;
  /** The resource's name (its uid). Empty while there is nothing to comment on yet, e.g. an unsaved notebook. */
  name: string;
}

export interface CommentsProviderProps {
  target: CommentsTarget;
  children: ReactNode;
}

/**
 * What a feature gets for one anchor, to build its own entry point with. The comments UI supplies the
 * behavior; the feature supplies the component and decides where it shows.
 */
export interface CommentsAnchor {
  /** How many comments, replies included, are open on the anchor. */
  count: number;
  /**
   * Whether this is the anchor the user is on. Every anchor with comments shows its box all the time; the
   * active one is the one highlighted, and the feature should highlight its own element to match.
   */
  isActive: boolean;
  /** Makes the anchor the active one, e.g. because the user went into the feature's element. */
  activate: () => void;
  /**
   * Activates the anchor, or deactivates it when it already is. On an anchor with no comments, an active
   * anchor shows a box for a first one.
   */
  toggle: () => void;
  /** Deactivates whichever anchor is active, unless it is this one. */
  release: () => void;
  /**
   * Call with the element the box should float beside, as a ref callback: `ref={anchor.setElement}`. Its
   * parent is taken to be the thing the anchor belongs to (a cell, a panel): a click anywhere outside that
   * parent and the boxes makes the anchor inactive again.
   * (Not named `ref`: the React Compiler lint takes any object with a `ref` property for a ref.)
   */
  setElement: (element: HTMLElement | null) => void;
  /**
   * Optionally, as a ref callback: the part of the parent that is the thing itself, when the parent also
   * holds space around it (a gutter, padding). A click there is then a click away, not one on the thing.
   * Without it the whole parent is the thing.
   */
  setContent: (element: HTMLElement | null) => void;
  /** Whether the user may add comments; without it they can only read what is there. */
  canWrite: boolean;
  /**
   * Whether what is commented on has no name yet, such as an unsaved notebook. Comments are on for it, but
   * cannot be added until it exists, so an entry point can show itself disabled and say why.
   */
  targetPending: boolean;
}

type UseCommentsAnchor = (anchorId: string) => CommentsAnchor | undefined;

interface CommentsImplementation {
  Provider: ComponentType<CommentsProviderProps>;
  /** The boxes, bubbles and rail beside the anchors */
  Layer?: ComponentType;
  useAnchor: UseCommentsAnchor;
  /** The comments panel, for a pane of the page's sidebar, which is under the provider. */
  PanelSlot?: ComponentType<{ onClose?: () => void }>;
  /** Whether a provider with comments is mounted, so the page may offer the panel. */
  usePanelAvailable?: () => boolean;
}

let internal: CommentsImplementation | undefined;

/** Called by enterprise at boot, once comments are enabled for at least one kind. */
export function registerComments(implementation: CommentsImplementation) {
  internal = implementation;
}

/**
 * Wrap what should be commentable in this, naming the target. Renders only its children in OSS, with no
 * implementation registered, and on the PDF render route.
 */
export function CommentsProvider({ target, children }: CommentsProviderProps) {
  const Provider = internal?.Provider;
  if (!Provider || isRenderRoute()) {
    return <>{children}</>;
  }
  return <Provider target={target}>{children}</Provider>;
}

const useNoAnchor: UseCommentsAnchor = () => undefined;

/**
 * The hook a feature builds its entry point with: attach `setElement` and `toggle` to whatever element and
 * handler it likes, and put it wherever its layout wants it (a gutter, a panel header, a line of text).
 * Returns undefined, so the feature renders nothing, in OSS, outside a `CommentsProvider`, on the PDF
 * render route, and when comments are off for the kind.
 */
export function useCommentsAnchor(anchorId: string): CommentsAnchor | undefined {
  // Fixed at boot, so every render calls the same hook.
  const useAnchor = internal?.useAnchor ?? useNoAnchor;
  return useAnchor(anchorId);
}

// The PDF render route (see notebookRenderUrl) reads the notebook for a screenshot and takes no part in
// comments, so it should not even ask for them.
function isRenderRoute(): boolean {
  return locationService.getLocation().pathname.endsWith('/render');
}

const useNoPanel = () => false;

/**
 * Whether the page should offer to open the comments panel: only when comments are on for what is shown
 * and the user can read them. False in OSS, on the PDF render route, and when comments are off for the kind.
 */
export function useCommentsPanelAvailable(): boolean {
  const usePanelAvailable = internal?.usePanelAvailable ?? useNoPanel;
  return usePanelAvailable() && !isRenderRoute();
}

/**
 * The boxes of the comments, beside their anchors. Put it right after the document, under the provider: the
 * room the boxes ask of the page is the room of the element it is in. Renders nothing in OSS, without a
 * provider, and on the PDF render route.
 */
export function CommentsLayer() {
  const Layer = internal?.Layer;
  return Layer && !isRenderRoute() ? <Layer /> : null;
}

/**
 * The comments panel, for the pane of a sidebar the page opens. It shows the comments of the nearest
 * `CommentsProvider` above it, so the sidebar must be under the one the document is under. `onClose`, which must
 * be stable, is how the page closes that pane: a cell's button that starts a comment calls it, for the room.
 */
export function CommentsPanelSlot({ onClose }: { onClose?: () => void }) {
  const Slot = internal?.PanelSlot;
  return Slot ? <Slot onClose={onClose} /> : null;
}
