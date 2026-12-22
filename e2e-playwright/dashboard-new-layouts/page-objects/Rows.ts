import { type Locator, test } from '@playwright/test';

import { EditActions } from './EditActions';
import { PageObject, type PageObjectArgs } from './PageObject';

// Buttons of a row's edit actions popover, by accessible name. Add a button = one member of this union.
type RowAction = 'Row settings' | 'Copy to clipboard' | 'Duplicate' | 'Delete';

/** A row of a rows layout in the dashboard canvas */
export class Rows extends PageObject {
  private readonly editActions: EditActions<RowAction>;

  constructor(args: PageObjectArgs) {
    super(args);
    this.editActions = new EditActions<RowAction>(args);
  }

  /** Returns the row wrapper, including its header and panels */
  getContainer(rowTitle: string): Locator {
    return this.getByGrafanaSelector(this.selectors.components.DashboardRow.wrapper(rowTitle));
  }

  /** Returns the row's own header, excluding headers of nested rows */
  getRowHeader(rowTitle: string): Locator {
    return this.getContainer(rowTitle).locator('> .dashboard-row-header');
  }

  /** Returns the row's collapse or expand button */
  getToggle(rowTitle: string): Locator {
    return this.getRowHeader(rowTitle).getByTestId(this.selectors.components.DashboardRow.toggle(rowTitle));
  }

  /** Returns the row header's copy-link button, available in view mode */
  getCopyLinkButton(rowTitle: string): Locator {
    return this.getRowHeader(rowTitle).getByRole('button', { name: 'Copy link to row', exact: true });
  }

  /**
   * Returns all row title elements matching the given title
   * @param rowTitle row title to match; omit it to get the titles of every rendered row, in display order
   */
  getTitles(rowTitle?: string): Locator {
    if (rowTitle === undefined) {
      return this.page.locator(`[data-testid^="${this.selectors.components.DashboardRow.title('')}"]`);
    }

    return this.getRowHeader(rowTitle).getByTestId(this.selectors.components.DashboardRow.title(rowTitle));
  }

  /** Returns the first row title element matching the given title */
  getTitle(rowTitle: string): Locator {
    return this.getTitles(rowTitle).first();
  }

  /** Returns the row's content wrapper (grid or nested tabs) after the row header */
  getContent(rowTitle: string): Locator {
    // The row's content (grid or nested tabs) is the sibling div after the row header that
    // carries the id the row toggle's aria-controls points at.
    // It's not always the adjacent sibling: while the row's edit actions popover is open, its
    // floating-ui portal renders hidden focus-guard spans right after the header.
    // Note: it's not LayoutContainer(`row ...`): that testid
    // only exists when the row's body is a grid, never when it hosts a tabs layout.
    return this.page
      .getByTestId(this.selectors.components.DashboardRow.wrapper(rowTitle))
      .locator('> .dashboard-row-header ~ div[id]');
  }

  /**
   * Selects a row by clicking its title; an array extends the selection via shift-clicks
   * @param rowTitle a string to select one row, an array of them to multi-select
   */
  async select(rowTitle: string | string[]) {
    if (!Array.isArray(rowTitle)) {
      await test.step(`Select row "${rowTitle}"`, async () => {
        await this.getTitle(rowTitle).click();
      });
    } else {
      await test.step(`Select multiple rows: ${rowTitle.join(', ')}`, async () => {
        for (const [index, title] of rowTitle.entries()) {
          // first click selects; subsequent shift-clicks extend the multi-selection
          await this.getTitle(title).click(index === 0 ? undefined : { modifiers: ['Shift'] });
        }
      });
    }
  }

  /** Rests the pointer on the row title, which opens the row's edit actions popover, and returns the popover */
  async openActionsPopover(rowTitle: string): Promise<Locator> {
    return test.step(`Open the edit actions popover of row "${rowTitle}"`, () =>
      this.editActions.openPopover(this.getTitle(rowTitle)));
  }

  /** Opens the row's settings in the sidebar via its edit actions popover */
  async openSettings(rowTitle: string) {
    await test.step(`Open settings of row "${rowTitle}"`, async () => {
      await this.editActions.clickAction(this.getTitle(rowTitle), 'Row settings');
    });
  }

  /** Collapses an expanded row, expands a collapsed one */
  async toggle(rowTitle: string) {
    await test.step(`Toggle row "${rowTitle}"`, async () => {
      await this.getToggle(rowTitle).click();
    });
  }
}
