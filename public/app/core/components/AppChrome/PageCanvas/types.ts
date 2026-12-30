import { type IconName } from '@grafana/data';

/** What a tab shows: the plugin's content in the canvas pane, or the live Grafana page at the tab's `href`. */
type PageCanvasTabShows = 'pane' | 'page';

/** A spinner (`working`) or a dot (`updated`) after a tab's label, with the label screen readers announce. */
export interface PageCanvasTabIndicator {
  kind: 'working' | 'updated';
  label: string;
}

/** One tab of a page canvas. */
export interface PageCanvasTab {
  id: string;
  label: string;
  icon?: IconName;
  /** A count badge, for example the number of sources. */
  count?: number;
  indicator?: PageCanvasTabIndicator;
  closable: boolean;
  reorderable: boolean;
  shows: PageCanvasTabShows;
  /**
   * The tab's Grafana page, as a path in this Grafana. Required when the tab shows the page; on a pane tab it is
   * where "Open as a Grafana page" goes.
   */
  href?: string;
}

/**
 * The tabs a plugin shows above the page, and the callbacks core calls when the user acts on them. The plugin owns
 * which tabs exist and which is active; core renders them and reports what the user asked for.
 */
export interface PageCanvasModel {
  /** Accessible name of the tab strip, for example "Canvas". */
  label: string;
  /** Open tabs, in strip order. */
  tabs: PageCanvasTab[];
  activeTabId: string;
  /** Closed tabs whose content still exists, most recently closed first. */
  closedTabs: PageCanvasTab[];
  /** Selects a tab. Called with a closed tab's id, it reopens and selects it. */
  onSelect(tabId: string): void;
  /** Closes tabs; the plugin picks the next active tab. */
  onClose(tabIds: string[]): void;
  /** Reopens closed tabs without selecting one. */
  onReopen(tabIds: string[]): void;
  /** The open tabs' new order. */
  onReorder(tabIds: string[]): void;
  /** Core has navigated to the tab's page; the plugin removes the canvas and leaves the user there. */
  onOpenAsPage?(tabId: string): void;
  onCloseCanvas(): void;
}

/** The Grafana page under the canvas. */
interface PageCanvasPage {
  /** The page's name as its breadcrumbs end, for example "Alert rules". */
  title: string;
}

/** Props core passes to the `grafana/page-canvas/v0-alpha` component. */
export interface PageCanvasProps {
  /** Shows the canvas for `model`, or removes it with `null`. Call it again whenever the model changes. */
  setCanvas(model: PageCanvasModel | null): void;
  /** The page under the canvas. Undefined while no page has set its navigation. */
  page?: PageCanvasPage;
}
