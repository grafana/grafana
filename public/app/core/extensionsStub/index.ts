// Stand-in for the extensions entry point when public/app/extensions is absent.
//
// `app/extensions` is aliased by the bundler: to the extensions source when it lives outside
// public/, otherwise to this directory. Grafana core calls these two hooks
// unconditionally during boot (see app.ts), so the OSS build needs real no-ops
// rather than an absent module.

export function addExtensionReducers(): void {}

export function init(): void {}
