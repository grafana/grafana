import { type Locator, type Page, test } from '@playwright/test';

/**
 * The hover popover of one panel, row or tab, bound to the element it belongs to.
 * Each subclass exposes one method per button its kind of element offers, so specs never spell out button labels.
 * A confirmation dialog a button may raise (e.g. deleting a populated row) stays the spec's to assert and answer.
 * @typeParam Action the accessible names of the buttons this kind of element offers
 */
abstract class EditActions<Action extends string> {
  /**
   * @param page the page the popover is portalled into
   * @param reference the panel header, row title or tab title element the popover opens from
   * @param description names the element in test steps, e.g. `row "Overview"`
   */
  constructor(
    private readonly page: Page,
    private readonly reference: Locator,
    private readonly description: string
  ) {}

  protected async click(action: Action) {
    await test.step(`Click "${action}" in the edit actions popover of ${this.description}`, async () => {
      const popover = await this.openPopover();
      await popover.getByRole('button', { name: action, exact: true }).click();
    });
  }

  // The popover is portalled, so it is found through the `data-edit-actions-id` its element carries.
  private async openPopover(): Promise<Locator> {
    await this.reference.hover();
    // Read after hovering: an element that was just created can re-render with a new id.
    const owner = this.reference.locator('xpath=ancestor-or-self::*[@data-edit-actions-id][1]');
    const popoverId = await owner.getAttribute('data-edit-actions-id');
    return this.page.locator(`[id="${popoverId}"]`);
  }
}

// Buttons of a panel's actions popover, by accessible name. Add a button = one member of this union.
type PanelAction = 'Panel settings' | 'Duplicate' | 'Delete';

/**
 * The actions popover of one panel. With several panels selected the popover offers the bulk actions,
 * so bind it to one of the selected panels.
 */
export class PanelEditActions extends EditActions<PanelAction> {
  /** Opens the panel's settings in the sidebar */
  async openSettings() {
    await this.click('Panel settings');
  }

  async duplicate() {
    await this.click('Duplicate');
  }

  async delete() {
    await this.click('Delete');
  }
}

type SectionKind = 'Row' | 'Tab';

// Buttons of a row's or tab's edit actions popover, by accessible name. Add a button = one member of this union.
type SectionAction<Kind extends SectionKind> = `${Kind} settings` | 'Copy to clipboard' | 'Duplicate' | 'Delete';

/** The edit actions popover of one row or tab */
export class SectionEditActions<Kind extends SectionKind> extends EditActions<SectionAction<Kind>> {
  constructor(
    page: Page,
    reference: Locator,
    description: string,
    private readonly kind: Kind
  ) {
    super(page, reference, description);
  }

  /** Opens the row's or tab's settings in the sidebar */
  async openSettings() {
    await this.click(`${this.kind} settings`);
  }

  async duplicate() {
    await this.click('Duplicate');
  }

  async delete() {
    await this.click('Delete');
  }
}
