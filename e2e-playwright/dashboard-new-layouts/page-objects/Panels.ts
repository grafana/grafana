import { test, type Locator } from '@playwright/test';

import { PageObject } from './PageObject';

// Buttons of the panel actions popover. The value is the button's accessible name.
type PopoverButton = 'Panel settings' | 'Duplicate' | 'Delete';

/**
 * The dashboard panels in the edit canvas: whole panels, headers, bodies, selection.
 * Plural getters return every match (assert counts, narrow in the spec);
 * singular getters return the first match.
 * Pass `rows.getContent(...)` or `tabs.getContent(...)` as `scope` to look up
 * panels inside a specific row or tab.
 */
export class Panels extends PageObject {
  /**
   * Returns all matching panel `<section>` containers (exact title match)
   * @param scope container to search within, defaults to the whole page
   */
  getPanels(panelTitle: string, scope?: Locator): Locator {
    // despite the Panel.title() naming, this data-testid is on the whole
    // panel <section> container, not the title text or header bar.
    // see PanelChrome.tsx and packages/grafana-e2e-selectors/src/selectors/components.ts
    return (scope ?? this.page).getByTestId(this.selectors.components.Panels.Panel.title(panelTitle));
  }

  /**
   * Returns the first matching panel `<section>` container
   * @param scope container to search within, defaults to the whole page
   */
  getPanel(panelTitle: string, scope?: Locator): Locator {
    return this.getPanels(panelTitle, scope).first();
  }

  /**
   * Returns panel header bars: a string matches the title exactly, a RegExp filters
   * headers by text, no argument returns all headers
   * @param scope container to search within, defaults to the whole page
   */
  getHeaders(panelTitle?: string | RegExp, scope?: Locator): Locator {
    if (typeof panelTitle === 'string') {
      // exact title match via the panel testid: a hasText filter would
      // also match longer titles containing this one as a substring
      // (e.g. "Panel repeat 1" would match "Panel repeat 10")
      return this.getPanels(panelTitle, scope).getByTestId(this.selectors.components.Panels.Panel.headerContainer);
    }
    const headers = (scope ?? this.page).getByTestId(this.selectors.components.Panels.Panel.headerContainer);
    return panelTitle === undefined ? headers : headers.filter({ hasText: panelTitle });
  }

  /**
   * Returns the first matching panel header bar
   * @param scope container to search within, defaults to the whole page
   */
  getHeader(panelTitle: string | RegExp, scope?: Locator): Locator {
    return this.getHeaders(panelTitle, scope).first();
  }

  /** Returns all rendered panel bodies below the header */
  getBodies(): Locator {
    return this.getByGrafanaSelector(this.selectors.components.Panels.Panel.content);
  }

  /**
   * Returns the body of the first panel with this exact title
   * @param scope container to search within, defaults to the whole page
   */
  getBody(panelTitle: string, scope?: Locator): Locator {
    return this.getPanel(panelTitle, scope).getByTestId(this.selectors.components.Panels.Panel.content);
  }

  /**
   * Selects a panel by clicking its header; an array extends the selection via shift-clicks
   * @param panelTitle a string or RegExp to select one panel, an array of them to multi-select
   */
  async selectByTitle(panelTitle: string | RegExp | Array<string | RegExp>) {
    if (!Array.isArray(panelTitle)) {
      await test.step(`Select panel "${panelTitle}"`, async () => {
        await this.getHeader(panelTitle).click();
      });
    } else {
      await test.step(`Select multiple panels: ${panelTitle.join(', ')}`, async () => {
        for (const [index, t] of panelTitle.entries()) {
          // first click selects; subsequent shift-clicks extend the multi-selection
          await this.getHeader(t).click(index === 0 ? undefined : { modifiers: ['Shift'] });
        }
      });
    }
  }

  /**
   * Selects panels by index by clicking their headers; an array extends the selection via shift-clicks
   * @param panelIndex a number to select one panel, an array of them to multi-select
   */
  async selectByIndex(panelIndex: number | number[]) {
    if (!Array.isArray(panelIndex)) {
      await test.step(`Select panel at index ${panelIndex}`, async () => {
        await this.getHeaders().nth(panelIndex).click();
      });
    } else {
      await test.step(`Select multiple panels at indexes: ${panelIndex.join(', ')}`, async () => {
        for (const [index, i] of panelIndex.entries()) {
          // first click selects; subsequent shift-clicks extend the multi-selection
          await this.getHeaders()
            .nth(i)
            .click(index === 0 ? undefined : { modifiers: ['Shift'] });
        }
      });
    }
  }

  /** Returns the panel actions popover, portalled outside the panel (`grafana.panelActionsPopover`) */
  getActionsPopover(): Locator {
    return this.page.getByRole('toolbar', { name: 'Panel actions' });
  }

  /** Rests the pointer on the panel body, which opens its panel actions popover */
  async openActionsPopover(panelTitle: string) {
    await test.step(`Open the panel actions popover of panel "${panelTitle}"`, async () => {
      await this.getBody(panelTitle).hover();
    });
  }

  /**
   * Rests the pointer on the panel header to open its actions popover and clicks one of its buttons.
   * With several panels selected the popover offers the bulk actions, so hover one of the selected panels.
   * @param panelTitle title of the panel to hover
   * @param button the button's accessible name
   */
  async clickActionsPopoverButton(panelTitle: string | RegExp, button: PopoverButton) {
    await test.step(`Click "${button}" in the actions popover of panel "${panelTitle}"`, async () => {
      await this.clickPopoverButtonOf(this.getHeader(panelTitle), button);
    });
  }

  /** Opens the panel's settings in the sidebar via its actions popover */
  async openSettings(panelTitle: string | RegExp) {
    await this.clickActionsPopoverButton(panelTitle, 'Panel settings');
  }

  /** Opens the settings in the sidebar of the panel at this index via its actions popover */
  async openSettingsByIndex(panelIndex: number) {
    await test.step(`Open settings of panel at index ${panelIndex}`, async () => {
      await this.clickPopoverButtonOf(this.getHeaders().nth(panelIndex), 'Panel settings');
    });
  }

  private async clickPopoverButtonOf(header: Locator, button: PopoverButton) {
    await header.hover();
    await this.getActionsPopover().getByRole('button', { name: button, exact: true }).click();
  }
}
