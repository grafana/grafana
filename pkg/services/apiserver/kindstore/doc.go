// Package kindstore serves a kind declared in a plugin SDK group definition
// through unified storage.
//
// The kind is stored as an unstructured object. Its schema prunes, defaults and
// validates writes; status is writable only through its subresource; admission
// capabilities are reviewed with the plugin; printer columns reach table
// output; and its selectable fields can be used as field selectors.
package kindstore
