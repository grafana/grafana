import { test, type Locator } from '@playwright/test';

import { PageObject } from './PageObject';

/** Controls above the dashboard: timepicker, refresh button, edit button, save button, share menu, and the variables submenu */
export class Controls extends PageObject {
  /** Returns the controls container above the dashboard */
  getContainer(): Locator {
    return this.getByGrafanaSelector(this.selectors.pages.Dashboard.Controls);
  }

  /** Returns the dashboard Undo button */
  getUndoButton(): Locator {
    return this.getContainer().getByTestId(this.selectors.pages.Dashboard.EditHistory.undo);
  }

  /** Returns the dashboard Redo button */
  getRedoButton(): Locator {
    return this.getContainer().getByTestId(this.selectors.pages.Dashboard.EditHistory.redo);
  }

  /** Undoes the latest dashboard edit */
  async undo() {
    await test.step('Undo dashboard edit', async () => {
      await this.getUndoButton().click();
    });
  }

  /** Redoes the last undone dashboard edit */
  async redo() {
    await test.step('Redo dashboard edit', async () => {
      await this.getRedoButton().click();
    });
  }

  /** Returns the edit-mode toolbar button matching the given label ("Edit" or "Exit edit") */
  private getEditButton(buttonLabel: RegExp): Locator {
    return this.getByGrafanaSelector(this.selectors.components.NavToolbar.editDashboard.editButton).filter({
      hasText: buttonLabel,
    });
  }

  /** Enters dashboard edit mode by clicking the "Edit" button */
  async enterEditMode() {
    await test.step('Enter edit mode', async () => {
      await this.getEditButton(/^Edit$/).click();
    });
  }

  /**
   * Exits dashboard edit mode.
   * @param discardChanges when true, confirms Discard in the unsaved changes dialog
   */
  async exitEditMode({ discardChanges = false }: { discardChanges?: boolean } = {}) {
    await test.step(discardChanges ? 'Exit edit mode and discard changes' : 'Exit edit mode', async () => {
      await this.getEditButton(/^Exit edit$/).click();

      if (discardChanges) {
        await this.page
          .getByRole('dialog', { name: 'Unsaved changes' })
          .getByRole('button', { name: 'Discard', exact: true })
          .click();
      }
    });
  }

  /**
   * Saves the dashboard through the save drawer
   * @param dashboardTitle when provided, fills the save-as title input before saving
   */
  async saveDashboard(dashboardTitle?: string) {
    await test.step(dashboardTitle ? `Save dashboard with title "${dashboardTitle}"` : 'Save dashboard', async () => {
      await this.getByGrafanaSelector(this.selectors.components.NavToolbar.editDashboard.saveButton).click();

      if (dashboardTitle) {
        await this.page
          .getByTestId(this.selectors.components.Drawer.DashboardSaveDrawer.saveAsTitleInput)
          .fill(dashboardTitle);
      }

      await this.getByGrafanaSelector(this.selectors.components.Drawer.DashboardSaveDrawer.saveButton).click();
    });
  }

  /** Opens the save drawer without saving */
  async openSaveDrawer() {
    await test.step('Open save drawer', async () => {
      await this.getByGrafanaSelector(this.selectors.components.NavToolbar.editDashboard.saveButton).click();
    });
  }

  /** Returns the open save drawer */
  getSaveDrawer(): Locator {
    return this.page.getByRole('dialog', { name: 'Save dashboard', exact: true });
  }

  /** Returns the Save button inside the save drawer */
  getSaveDrawerSaveButton(): Locator {
    return this.getSaveDrawer().getByTestId(this.selectors.components.Drawer.DashboardSaveDrawer.saveButton);
  }

  /** Closes the save drawer without saving */
  async closeSaveDrawer() {
    await test.step('Close save drawer', async () => {
      await this.getSaveDrawer().getByTestId(this.selectors.components.Drawer.General.close).click();
    });
  }

  /** Opens the share snapshot drawer via the share button's arrow menu */
  async openShareSnapshotDrawer() {
    await test.step('Open share snapshot drawer', async () => {
      await this.getByGrafanaSelector(this.selectors.pages.Dashboard.DashNav.newShareButton.arrowMenu).click();
      await this.getByGrafanaSelector(this.selectors.pages.Dashboard.DashNav.newShareButton.menu.shareSnapshot).click();
    });
  }

  /** Returns to the dashboard by clicking the "Back to dashboard" button in the edit toolbar */
  async goBackToDashboard() {
    await test.step('Go back to dashboard', async () => {
      await this.getByGrafanaSelector(this.selectors.components.NavToolbar.editDashboard.backToDashboardButton).click();
    });
  }

  /** Returns the panel editor's Discard button in the edit toolbar */
  getDiscardButton(): Locator {
    return this.getByGrafanaSelector(this.selectors.components.NavToolbar.editDashboard.discardChangesButton);
  }

  /** Discards the panel editor's changes and closes the editor */
  async discardPanelChanges() {
    await test.step('Discard panel changes', async () => {
      await this.getDiscardButton().click();
    });
  }

  /** Opens the dashboard controls menu */
  async openControlsMenu() {
    await test.step('Open controls menu', async () => {
      await this.getByGrafanaSelector(this.selectors.pages.Dashboard.ControlsButton).click();
    });
  }

  async refresh() {
    await test.step('Refresh', async () => {
      await this.getByGrafanaSelector(this.selectors.components.RefreshPicker.runButtonV2).click();
    });
  }

  readonly timeRange = {
    /** Sets an absolute time range through the timepicker's from/to fields */
    set: async (from: string, to: string) => {
      await test.step(`Set time range from "${from}" to "${to}"`, async () => {
        await this.getByGrafanaSelector(this.selectors.components.TimePicker.openButton).click();
        const fromField = this.getByGrafanaSelector(this.selectors.components.TimePicker.fromField);
        await fromField.click();
        await fromField.fill(from);
        const toField = this.getByGrafanaSelector(this.selectors.components.TimePicker.toField);
        await toField.click();
        await toField.fill(to);
        await this.getByGrafanaSelector(this.selectors.components.TimePicker.applyTimeRange).click();
      });
    },
    /** Selects a time range preset (e.g. "Last 6 hours") from the timepicker overlay */
    selectPreset: async (presetLabel: string) => {
      await test.step(`Select time range preset "${presetLabel}"`, async () => {
        await this.getByGrafanaSelector(this.selectors.components.TimePicker.openButton).click();
        await this.getByGrafanaSelector(this.selectors.components.TimePicker.overlayContent)
          .getByText(presetLabel)
          .click();
      });
    },
  };

  readonly variables = {
    /** Returns every variable control in the controls bar, in display order (controls menu items are not included) */
    getControls: (): Locator => this.getContainer().getByTestId(this.selectors.pages.Dashboard.SubMenu.submenuItem),
    getControl: (variableLabel: string): Locator =>
      this.variables
        .getControls()
        .filter({ has: this.variables.getLabel(variableLabel) })
        .first(),
    getEditActions: (): Locator => this.getByGrafanaSelector(this.selectors.components.EditActionsPopover.container),
    clickEditAction: async (
      variableLabel: string,
      action: 'Variable settings' | 'Edit query' | 'Edit values' | 'Duplicate' | 'Delete'
    ) => {
      await test.step(`Click "${action}" in the popover for variable "${variableLabel}"`, async () => {
        const control = this.variables.getControl(variableLabel);
        const popoverId = await control.getAttribute('data-edit-actions-id');
        await control.hover();
        await this.page.locator(`[id="${popoverId}"]`).getByRole('button', { name: action, exact: true }).click();
      });
    },
    getDescriptionIcon: (variableLabel: string): Locator =>
      this.variables.getLabel(variableLabel).getByLabel('Variable description', { exact: true }),
    /** Returns the variable's label in the submenu */
    getLabel: (variableLabel: string): Locator =>
      this.getByGrafanaSelector(this.selectors.pages.Dashboard.SubMenu.submenuItemLabels(variableLabel)),
    /** Returns the variable's dropdown trigger */
    getDropdownTrigger: (variableLabel: string): Locator => {
      // the trigger is the next sibling of its label
      return this.variables.getLabel(variableLabel).locator('+ *');
    },
    /** Returns the variable's value input */
    getInput: (variableLabel: string): Locator => {
      // the input has no selector of its own: like the dropdown trigger, it lives in the label's next sibling.
      // Ad hoc filters with group by enabled also render a group by input after the filters input.
      return this.variables.getLabel(variableLabel).locator('+ *').locator('input').first();
    },
    /** Returns an ad hoc variable's applied filter pill; its text is "<key> <operator> <value>" */
    getFilter: (variableLabel: string, key: string): Locator =>
      this.variables
        .getDropdownTrigger(variableLabel)
        .getByRole('button', { name: `Edit filter with key ${key}`, exact: true }),
    getGroupBy: (variableLabel: string, key: string): Locator =>
      this.variables.getDropdownTrigger(variableLabel).getByRole('button', { name: `Group by ${key}`, exact: true }),
    addGroupBy: async (variableLabel: string, key: string) => {
      await test.step(`Group variable "${variableLabel}" by "${key}"`, async () => {
        await this.variables.getDropdownTrigger(variableLabel).getByPlaceholder('+ key', { exact: true }).click();
        await this.page.getByRole('listbox').getByRole('option', { name: key, exact: true }).click();
      });
    },
    /** Returns every option of the open dropdown, in display order */
    getOptions: (): Locator =>
      // like getOption(), we match the ARIA role: the control's virtualized Select menu renders no listbox to anchor to, and a
      // Select-specific testid would break once the control moves to Combobox, which also renders role="option" items
      this.page.getByRole('option'),
    /** Returns the dropdown option with the given label (the dropdown must be open) */
    getOption: (optionLabel: string): Locator => this.page.getByRole('option', { name: optionLabel, exact: true }),
    /** Opens the variable's dropdown by clicking its input */
    openDropdown: async (variableLabel: string) => {
      await test.step(`Open dropdown of variable "${variableLabel}"`, async () => {
        // clicking the input itself and not the trigger avoids the value chips and clear icon
        await this.variables.getInput(variableLabel).click();
      });
    },
    /** Selects an option in the variable's dropdown; throws if a multi-value option is already selected */
    selectOption: async (variableLabel: string, optionLabel: string) => {
      await test.step(`Select option "${optionLabel}" of variable "${variableLabel}"`, async () => {
        await this.variables.openDropdown(variableLabel);
        const option = this.variables.getOption(optionLabel);

        // ensure options are rendered before inspecting the checkbox (locator.count below does not wait)
        await option.waitFor();

        // multi-value options render a checkbox, we throw if already selected so we don't toggle it off
        const checkbox = option.getByRole('checkbox');
        if ((await checkbox.count()) > 0 && (await checkbox.isChecked())) {
          throw new Error(
            `Cannot select option "${optionLabel}" of variable "${variableLabel}": it is already selected`
          );
        }

        await option.click();
      });
    },
    /** Deselects an option of a multi-value variable (options rendered as checkboxes); throws if it is not selected */
    deselectOption: async (variableLabel: string, optionLabel: string) => {
      await test.step(`Deselect option "${optionLabel}" of variable "${variableLabel}"`, async () => {
        await this.variables.openDropdown(variableLabel);

        const option = this.variables.getOption(optionLabel);
        if (!(await option.getByRole('checkbox').isChecked())) {
          throw new Error(`Cannot deselect option "${optionLabel}" of variable "${variableLabel}": it is not selected`);
        }

        await option.click();
      });
    },
    /** Sets the variable's value by typing into its input and pressing Enter */
    setValue: async (variableLabel: string, text: string) => {
      await test.step(`Set value of variable "${variableLabel}" to "${text}"`, async () => {
        const input = this.variables.getInput(variableLabel);
        await input.click();
        await input.clear();
        await input.fill(text);
        await input.press('Enter');
      });
    },
    /**
     * Adds a filter to an ad hoc filters variable
     * @param filter a [label, operator, value] tuple
     */
    addFilter: async (variableLabel: string, filter: [string, string, string]) => {
      await test.step(`Add filter "${filter[0]}${filter[1]}\"${filter[2]}\"" to variable "${variableLabel}"`, async () => {
        await this.variables
          .getDropdownTrigger(variableLabel)
          .getByRole('combobox', { name: variableLabel, exact: true })
          .click();

        const listbox = this.page.getByRole('listbox');
        await listbox.getByRole('option', { name: filter[0], exact: true }).click();
        await listbox.getByRole('option', { name: new RegExp(`^${filter[1]} `) }).click();
        await listbox.getByRole('option', { name: filter[2], exact: true }).click();
      });
    },
  };
}
