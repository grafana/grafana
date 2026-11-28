/** DOM ids carry a prefix so a schema property can never shadow an unrelated element or a window global. */
export function fieldDomId(fieldKey: string): string {
  return `settings-field-${fieldKey}`;
}

export function sectionDomId(sectionId: string): string {
  return `settings-section-${sectionId}`;
}
