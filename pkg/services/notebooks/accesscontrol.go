package notebooks

// Notebook actions are independent of dashboard permissions.
const (
	ScopeNotebooksRoot = "notebooks"
	// ScopeNotebooksAll bypasses folder permissions. Fixed roles use folder scopes instead.
	ScopeNotebooksAll = "notebooks:*"

	ActionNotebooksCreate = "notebooks:create"
	ActionNotebooksRead   = "notebooks:read"
	ActionNotebooksWrite  = "notebooks:write"
	ActionNotebooksDelete = "notebooks:delete"
)
