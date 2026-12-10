// Kept free of imports so the extensions can switch the tab on during startup without loading the rule viewer code.
let enrichmentSectionEnabled = false;

export function enableEnrichmentSection() {
  enrichmentSectionEnabled = true;
}

export function isEnrichmentSectionEnabled() {
  return enrichmentSectionEnabled;
}

// ONLY FOR TESTS
export function __resetEnrichmentSectionForTests() {
  enrichmentSectionEnabled = false;
}
