import { test, type Locator } from '@playwright/test';

import { EditActions } from './EditActions';
import { PageObject, type PageObjectArgs } from './PageObject';

// Buttons of a tab's edit actions popover, by accessible name. Add a button = one member of this union.
type TabAction = 'Tab settings' | 'Copy to clipboard' | 'Duplicate' | 'Delete';

/**
 * Tab bar of a tabs layout (top-level or nested in a row).
 * Pass `rows.getContent(...)` as `scope` to look up a tab inside a specific row.
 */
export class Tabs extends PageObject {
  private readonly editActions: EditActions<TabAction>;

  constructor(args: PageObjectArgs) {
    super(args);
    this.editActions = new EditActions<TabAction>(args);
  }

  /**
   * Returns all rendered tab title elements in DOM order, including nested tabs
   * @param scope container to search within, defaults to the whole page
   */
  getTitles(scope?: Locator): Locator {
    return (scope ?? this.page).locator(`[data-testid^="${this.selectors.components.Tab.title('')}"]`);
  }

  /**
   * Returns the first matching tab title element in the tab bar
   * @param scope container to search within, defaults to the whole page
   */
  getTitle(tabTitle: string, scope?: Locator): Locator {
    return (scope ?? this.page).getByTestId(this.selectors.components.Tab.title(tabTitle)).first();
  }

  /**
   * Returns the layout container holding the tab's content
   * @param scope container to search within, defaults to the whole page
   */
  getContent(tabTitle: string, scope?: Locator): Locator {
    return (scope ?? this.page).getByTestId(this.selectors.components.LayoutContainer(`tab ${tabTitle}`));
  }

  /**
   * Returns the left or right scroll button in the tab bar
   * @param scope container to search within (e.g. `rows.getContent(...)`), defaults to the whole page
   */
  getScrollButton(direction: 'left' | 'right', scope?: Locator): Locator {
    return (scope ?? this.page).getByRole('tablist').getByRole('button', {
      name: `Scroll tabs ${direction}`,
      exact: true,
    });
  }

  /**
   * Selects a tab by clicking its title; an array extends the selection via shift-clicks
   * @param tabTitle a string to select one tab, an array of them to multi-select
   */
  async select(tabTitle: string | string[]) {
    if (!Array.isArray(tabTitle)) {
      await test.step(`Select tab "${tabTitle}"`, async () => {
        await this.getTitle(tabTitle).click();
      });
    } else {
      await test.step(`Select multiple tabs: ${tabTitle.join(', ')}`, async () => {
        for (const [index, title] of tabTitle.entries()) {
          // first click selects; subsequent shift-clicks extend the multi-selection
          await this.getTitle(title).click(index === 0 ? undefined : { modifiers: ['Shift'] });
        }
      });
    }
  }

  /**
   * Rests the pointer on the tab title, which opens the tab's edit actions popover, and returns the popover
   * @param scope container to search within, defaults to the whole page
   */
  async openActionsPopover(tabTitle: string, scope?: Locator): Promise<Locator> {
    return test.step(`Open the edit actions popover of tab "${tabTitle}"`, () =>
      this.editActions.openPopover(this.getTitle(tabTitle, scope)));
  }

  /**
   * Opens the tab's settings in the sidebar via its edit actions popover
   * @param scope container to search within, defaults to the whole page
   */
  async openSettings(tabTitle: string, scope?: Locator) {
    await test.step(`Open settings of tab "${tabTitle}"`, async () => {
      await this.editActions.clickAction(this.getTitle(tabTitle, scope), 'Tab settings');
    });
  }
}
