import { openAssistant, type OpenAssistantProps } from '@grafana/assistant';
import { locationService } from '@grafana/runtime';

import { getTemplateStartFrom } from './templateStartFrom';

/**
 * Opens the Assistant with `request` on the template at `templateUrl`: on its draft where the Assistant can start
 * from it, so the template page never shows, and otherwise on the template page, opened first so the prompt goes out
 * on it rather than on the page being left.
 */
export async function openTemplateForAssistant(templateUrl: string, request: OpenAssistantProps): Promise<void> {
  const startFrom = await getTemplateStartFrom(templateUrl);
  if (!startFrom) {
    locationService.push(templateUrl);
  }
  openAssistant({ ...request, startFrom });
}
