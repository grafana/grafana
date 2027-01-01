package userstorage

plugin: apis: "userstorage.grafana.app": {
	versions: v0alpha1: {}
	kinds: UserStorage: {
		resource:     "user-storage"
		folderScoped: false
		// The router identifies the owner from the service and user UID in the name.
		capabilities: {
			storage: listKeys: false
			search: {endpoint: false, trash: false, hybrid: false, global: false}
		}
		versions: v0alpha1: userStorageV0alpha1
	}
}
