import { type Locator, test } from '@playwright/test';

import { PageObject } from './PageObject';

// Buttons of the edit actions popover of a row or tab. The value is the button's accessible name (aria-label).
// Add a button = one member of this union.
type SectionActionName = 'Row settings' | 'Tab settings' | 'Copy to clipboard' | 'Duplicate' | 'Delete';

/**
 * The hover popover of a row or tab in edit mode. The popover is portalled, so it is found through the
 * `data-edit-actions-id` its element carries. Panels use their own popover, see `Panels.getActionsPopover`.
 */
export class EditActions extends PageObject {
  /**
   * Rests the pointer on the element, which opens its popover, and returns the popover
   * @param reference the row title or tab title element, or any element inside the one the popover belongs to
   */
  async openPopover(reference: Locator): Promise<Locator> {
    await reference.hover();
    // Read after hovering: an element that was just created can re-render with a new id.
    const owner = reference.locator('xpath=ancestor-or-self::*[@data-edit-actions-id][1]');
    const popoverId = await owner.getAttribute('data-edit-actions-id');
    return this.page.locator(`[id="${popoverId}"]`);
  }

  /**
   * Opens the popover of the element and clicks one of its buttons
   * @param reference the row title or tab title element, or any element inside the one the popover belongs to
   * @param action the button's accessible name
   */
  async clickAction(reference: Locator, action: SectionActionName) {
    await test.step(`Click "${action}" in the edit actions popover`, async () => {
      const popover = await this.openPopover(reference);
      await popover.getByRole('button', { name: action, exact: true }).click();
    });
  }
}
