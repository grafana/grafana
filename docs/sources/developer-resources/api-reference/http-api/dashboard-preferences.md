---
canonical: https://grafana.com/docs/grafana/latest/developer-resources/api-reference/http-api/dashboard-preferences/
description: Grafana Dashboard preferences HTTP API
keywords:
  - grafana
  - http
  - documentation
  - api
  - dashboard
  - preferences
  - dashboard preferences
labels:
  products:
    - enterprise
    - oss
    - cloud
title: Dashboard preferences HTTP API
weight: 100
---

# Dashboard preferences HTTP API

{{< admonition type="note" >}}
Available in Grafana 13.4 and later.

This API complies with the new Grafana API structure. To learn more refer to documentation about the [API structure in Grafana](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).

**This document may not contain the latest version of the API. For the most up-to-date list of available endpoints, refer to [dashboard.grafana.app/v2beta1](https://play.grafana.org/swagger?api=dashboard.grafana.app-v2beta1) in Swagger.**

This API is **experimental**. It's turned off by default, and it might change or be removed in future releases.

{{< /admonition >}}

Use this API to manage dashboard preferences: the starting values that new dashboards get, such as the default time range, the auto refresh interval, and the shared crosshair or tooltip. You can set dashboard preferences for the whole organization, for a folder, and for yourself.

Dashboard preferences only apply when a dashboard is created. Changing them never changes dashboards that already exist.

## Before you begin

Before you use this API, ensure you have the following:

- **The feature toggle:** Dashboard preferences are behind the experimental `grafana.dashboardPreferences` feature toggle, which is off by default. Experimental feature toggles aren't listed on the feature toggles page. While the toggle is off, requests to the endpoints on this page return `403`.
- **A user identity for your own preferences:** Only the user they belong to can read or change user preferences. To call the API for them, authenticate as that user, for example with [basic auth](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/authentication/#basic-auth). Service account tokens work for the organization and folder preferences.

To turn on the feature toggle, add it to the `[feature_toggles]` section of your Grafana configuration file and restart Grafana:

```ini
[feature_toggles]
grafana.dashboardPreferences = true
```

For more information, refer to [Configure feature toggles](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#feature_toggles).

This API is in the `v2beta1` version of the `dashboard.grafana.app` group. For more details about versioning, refer to [New API versioning](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/#version-version).

## Requirements

Access depends on the tier that a dashboard preferences object belongs to, not on its own role-based access control actions:

- **Organization:** Every user and service account in the organization can read the organization preferences. Changing them requires the `orgs.preferences:write` action, which users and service accounts with the Admin role have by default.
- **Folder:** Users and service accounts that can view a folder can read its preferences. Changing them requires the Admin permission on the folder, directly or through a parent folder. For more information, refer to [Folder access control](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/administration/roles-and-permissions/folder-access-control/).
- **User:** Only the user they belong to can read or change user preferences. Organization administrators and service accounts can't read or change the preferences of other users.

The following restrictions also apply:

- **Anonymous access:** Anonymous users and image rendering requests can't use this API.
- **Access policy tokens:** Access policy tokens can only delete dashboard preferences objects, with the permissions that the token grants.
- **Git Sync:** You can't manage dashboard preferences with [Git Sync](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/as-code/git-sync/). Requests that set the `grafana.app/managedBy` or `grafana.app/managerId` annotations return `400`.
- **Folder annotation:** Dashboard preferences objects aren't stored in folders, even for the folder tier. Requests that set the `grafana.app/folder` annotation return `400`.

## Endpoints

The following table lists the main endpoints.

**Base path:** `/apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/`

Replace `{namespace}` with your namespace. To learn which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).

| Method | Summary                                                               | Path                          |
| ------ | --------------------------------------------------------------------- | ----------------------------- |
| GET    | [Get merged dashboard preferences](#get-merged-dashboard-preferences) | `dashboardpreferences/merged` |
| GET    | [List dashboard preferences](#list-dashboard-preferences)             | `dashboardpreferences`        |
| POST   | [Create dashboard preferences](#create-dashboard-preferences)         | `dashboardpreferences`        |
| GET    | [Get dashboard preferences](#get-dashboard-preferences)               | `dashboardpreferences/{name}` |
| PUT    | [Replace dashboard preferences](#replace-dashboard-preferences)       | `dashboardpreferences/{name}` |
| PATCH  | [Update dashboard preferences](#update-dashboard-preferences)         | `dashboardpreferences/{name}` |
| DELETE | [Delete dashboard preferences](#delete-dashboard-preferences)         | `dashboardpreferences/{name}` |

Watching changes and deleting collections aren't supported. Those requests return `403`.

## Tiers and precedence

Each dashboard preferences object belongs to one tier: the organization, a folder, or a user. Its name, `metadata.name`, identifies the tier, so you can't change the tier of an existing object:

| Tier         | Name                  | Applies to                                                | Example           |
| ------------ | --------------------- | --------------------------------------------------------- | ----------------- |
| Organization | `namespace`           | New dashboards in the organization                        | `namespace`       |
| Folder       | `folder-{folder_uid}` | New dashboards in the folder and in its subfolders        | `folder-c7d8e9f0` |
| User         | `user-{user_uid}`     | New dashboards that the user creates, in the organization | `user-a1b2c3d4`   |

`{folder_uid}` and `{user_uid}` are UIDs, not numeric IDs or logins. To get your user UID, use the `uid` field returned by `GET /api/user`. The top level of the organization has no folder tier: its preferences are the organization preferences, so `folder-general` isn't a valid name.

When you create a dashboard, each field comes from the first tier that sets or resets it, in this order:

1. Your user preferences.
1. The preferences of the folder you create the dashboard in.
1. The preferences of its parent folders, nearest first. Parent folders apply even if you can't view them.
1. The organization preferences.
1. The built-in Grafana default.

To get the result for a folder, use [Get merged dashboard preferences](#get-merged-dashboard-preferences).

Grafana deletes dashboard preferences objects that no longer apply to anything:

- **Folder:** When you delete a folder, Grafana deletes its folder preferences.
- **User:** When a user is removed from an organization, Grafana deletes their user preferences in that organization. When a user is deleted, Grafana deletes their user preferences in every organization.

## Dashboard preferences fields

The `spec` of a dashboard preferences object has the following fields. All fields are optional. A field that isn't set inherits its value from the next tier, as described in [Tiers and precedence](#tiers-and-precedence).

`spec.dashboard` holds the starting values for new dashboards:

- **preload:** Whether the dashboard loads all panels when it opens, instead of only the visible ones. `true` or `false`.
- **autoRefresh:** The auto refresh interval, such as `1m`, or `auto`. An empty string turns auto refresh off. At most 32 characters.
- **autoRefreshIntervals:** The intervals offered in the refresh picker, such as `["30s", "1m", "5m"]`. Up to 30 intervals of 1 to 32 characters each. `auto` isn't an interval: the refresh picker always offers it. An empty list `[]` returns `422`. To clear the field, send `null` in a merge patch, or leave it out of a `PUT`.
- **timeRange:** The default time range, as an object with `from` and `to`, such as `{"from": "now-6h", "to": "now"}`. Set both values, of 1 to 64 characters each.
- **cursorSync:** How panels share the cursor: `Off`, `Crosshair`, or `Tooltip`.

Grafana checks `autoRefresh` and each entry in `autoRefreshIntervals` against the [`min_refresh_interval`](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/setup-grafana/configure-grafana/#min_refresh_interval) setting. A value shorter than the minimum, or one that isn't a valid duration, returns `422`. Grafana only checks values that change, so a value saved before the minimum was raised doesn't block changes to other fields.

`spec.reset` is a list of fields that use the built-in Grafana default at this tier, instead of inheriting a value from the next tier. For example, a folder can reset `dashboard.timeRange` so that new dashboards in it use the Grafana default time range, even if the organization sets one. List each field by its path:

- `dashboard.preload`
- `dashboard.autoRefresh`
- `dashboard.autoRefreshIntervals`
- `dashboard.timeRange`
- `dashboard.cursorSync`

The list holds at most 64 entries, and each field can appear only once. A field can't be both set and reset in the same object. To set a field that the object resets, remove it from `spec.reset` in the same request.

`spec.panels` is reserved for panel preferences, which aren't supported yet. Requests that set `spec.panels`, or reset a `panels.*` path, return `422`.

## Get merged dashboard preferences

`GET /apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/dashboardpreferences/merged`

Returns the values that a dashboard you create in a folder starts from, after combining all tiers, and the tier that each value comes from.

**Path parameters**:

- `{namespace}`: To learn more about which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).

**Query parameters**:

- **`folder`** (optional): The UID of the folder the dashboard is created in. Omit it, or use `general`, for the top level of the organization.
- **`includeUser`** (optional): Whether your user preferences apply: `true` or `false`. The default is `true`. With `false`, the response shows what any user starts from when they create a dashboard in the folder, including the folder preferences. To get what a folder inherits from its parents, set `folder` to the UID of its parent folder.

Service accounts have no user preferences, so their response never includes the user tier.

**Required permissions**: Read access to the organization preferences, and the View permission on `folder`, if you set it. Refer to [Requirements](#requirements).

### Example request

The following example shows a request, authenticated as a user, to get the merged dashboard preferences for the folder with UID `c7d8e9f0`:

```http
GET /apis/dashboard.grafana.app/v2beta1/namespaces/default/dashboardpreferences/merged?folder=c7d8e9f0 HTTP/1.1
Accept: application/json
Authorization: Basic <BASE64_CREDENTIALS>
```

Replace `<BASE64_CREDENTIALS>` with the base64-encoded `<USERNAME>:<PASSWORD>` of the user.

### Example response

The following example shows the response:

```http
HTTP/1.1 200
Content-Type: application/json

{
  "kind": "DashboardPreferencesMerged",
  "apiVersion": "dashboard.grafana.app/v2beta1",
  "spec": {
    "dashboard": {
      "preload": true,
      "timeRange": {
        "from": "now-6h",
        "to": "now"
      },
      "cursorSync": "Crosshair"
    }
  },
  "sources": {
    "dashboard.preload": {
      "tier": "folder",
      "name": "folder-c7d8e9f0"
    },
    "dashboard.autoRefresh": {
      "tier": "user",
      "name": "user-a1b2c3d4",
      "reset": true
    },
    "dashboard.timeRange": {
      "tier": "org",
      "name": "namespace"
    },
    "dashboard.cursorSync": {
      "tier": "folder"
    }
  }
}
```

The response has the following fields:

- **spec:** The combined values. It only includes the fields that some tier sets.
- **sources:** Where each field comes from, keyed by its path, as in `spec.reset`. Each entry has the following fields:
  - **tier:** `user`, `folder`, or `org`.
  - **name:** The name of the dashboard preferences object. It's left out for a parent folder that you can't view, like the `dashboard.cursorSync` entry in the example.
  - **reset:** `true` if the tier resets the field, so the field uses the built-in Grafana default and isn't in `spec`.

A field without an entry in `sources` uses the built-in Grafana default.

## List dashboard preferences

`GET /apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/dashboardpreferences`

Returns the dashboard preferences objects that you can read: the organization preferences, your user preferences, and the preferences of the folders you can view. Objects that don't exist aren't included.

Folder preferences are paged by folder. The first page also includes the organization and user preferences, and the following pages only include folder preferences. A page can include fewer objects than `limit`, or none, and still return a `continue` token. Keep requesting pages until the response has no `continue` token.

**Path parameters**:

- `{namespace}`: To learn more about which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).

**Query parameters**:

- **`limit`** (optional): The maximum number of folders that a page covers, up to 500. The default is 500.
- **`continue`** (optional): The `continue` token from the previous page. An invalid token returns `400`.
- **`fieldSelector`** (optional): Use `metadata.name=<NAME>` to get a single dashboard preferences object. If you can't read that object, the request returns `403`. Other field selectors return `400`.

The API doesn't support filtering with `labelSelector`. Requests that set it return `400`.

**Required permissions**: None. The response only includes the dashboard preferences that you can read.

### Example request

The following example shows a request, authenticated as a user, to list dashboard preferences:

```http
GET /apis/dashboard.grafana.app/v2beta1/namespaces/default/dashboardpreferences HTTP/1.1
Accept: application/json
Authorization: Basic <BASE64_CREDENTIALS>
```

Replace `<BASE64_CREDENTIALS>` with the base64-encoded `<USERNAME>:<PASSWORD>` of the user.

### Example response

The following example shows the response:

```http
HTTP/1.1 200
Content-Type: application/json

{
  "kind": "DashboardPreferencesList",
  "apiVersion": "dashboard.grafana.app/v2beta1",
  "metadata": {},
  "items": [
    {
      "kind": "DashboardPreferences",
      "apiVersion": "dashboard.grafana.app/v2beta1",
      "metadata": {
        "name": "namespace",
        "namespace": "default",
        "resourceVersion": "1765350000000000",
        "creationTimestamp": "2026-12-10T07:00:00Z",
        "labels": {
          "dashboard.grafana.app/preferences-tier": "org"
        }
      },
      "spec": {
        "dashboard": {
          "timeRange": {
            "from": "now-6h",
            "to": "now"
          }
        }
      }
    },
    {
      "kind": "DashboardPreferences",
      "apiVersion": "dashboard.grafana.app/v2beta1",
      "metadata": {
        "name": "user-a1b2c3d4",
        "namespace": "default",
        "resourceVersion": "1765351800000000",
        "creationTimestamp": "2026-12-10T07:30:00Z",
        "labels": {
          "dashboard.grafana.app/preferences-tier": "user"
        }
      },
      "spec": {
        "reset": ["dashboard.autoRefresh"]
      }
    },
    {
      "kind": "DashboardPreferences",
      "apiVersion": "dashboard.grafana.app/v2beta1",
      "metadata": {
        "name": "folder-c7d8e9f0",
        "namespace": "default",
        "resourceVersion": "1765353600000000",
        "creationTimestamp": "2026-12-10T08:00:00Z",
        "labels": {
          "dashboard.grafana.app/preferences-tier": "folder"
        }
      },
      "spec": {
        "dashboard": {
          "preload": true
        }
      }
    }
  ]
}
```

Grafana sets the `dashboard.grafana.app/preferences-tier` label from the name of the object. It replaces any value that you send.

## Create dashboard preferences

`POST /apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/dashboardpreferences`

Creates the dashboard preferences for a tier. If you don't set `metadata.name`, Grafana creates the organization preferences, `namespace`. You can also use [Replace dashboard preferences](#replace-dashboard-preferences) or [Update dashboard preferences](#update-dashboard-preferences), which create the object if it doesn't exist yet.

**Path parameters**:

- `{namespace}`: To learn more about which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).

**Required permissions**: Write access for the tier of `metadata.name`. Refer to [Requirements](#requirements).

### Example request

The following example shows a request to create the organization preferences:

```http
POST /apis/dashboard.grafana.app/v2beta1/namespaces/default/dashboardpreferences HTTP/1.1
Accept: application/json
Content-Type: application/json
Authorization: Bearer <SERVICE_ACCOUNT_TOKEN>

{
  "spec": {
    "dashboard": {
      "autoRefresh": "1m",
      "timeRange": {
        "from": "now-6h",
        "to": "now"
      }
    }
  }
}
```

Replace `<SERVICE_ACCOUNT_TOKEN>` with the token of a service account that has the `orgs.preferences:write` action, for example a service account with the Admin role.

JSON body schema:

- **metadata.name:** Optional. `namespace`, `folder-{folder_uid}`, or `user-{user_uid}`. The default is `namespace`. To create folder preferences, the folder must exist.
- **spec:** The dashboard preferences. For details, refer to [Dashboard preferences fields](#dashboard-preferences-fields).

### Example response

The following example shows the response:

```http
HTTP/1.1 201
Content-Type: application/json

{
  "kind": "DashboardPreferences",
  "apiVersion": "dashboard.grafana.app/v2beta1",
  "metadata": {
    "name": "namespace",
    "namespace": "default",
    "uid": "3f9b2c1e-7a4d-4e8b-9c6f-1d2e3f4a5b6c",
    "resourceVersion": "1765350000000000",
    "generation": 1,
    "creationTimestamp": "2026-12-10T07:00:00Z",
    "labels": {
      "dashboard.grafana.app/preferences-tier": "org"
    },
    "annotations": {
      "grafana.app/createdBy": "service-account:cef2t2rfm73lsb"
    }
  },
  "spec": {
    "dashboard": {
      "autoRefresh": "1m",
      "timeRange": {
        "from": "now-6h",
        "to": "now"
      }
    }
  }
}
```

## Get dashboard preferences

`GET /apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/dashboardpreferences/{name}`

Returns the dashboard preferences object with the given name.

**Path parameters**:

- `{namespace}`: To learn more about which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).
- `{name}`: `namespace`, `folder-{folder_uid}`, or `user-{user_uid}`.

**Required permissions**: Read access for the tier. Refer to [Requirements](#requirements).

### Example request

The following example shows a request to get the preferences of the folder with UID `c7d8e9f0`:

```http
GET /apis/dashboard.grafana.app/v2beta1/namespaces/default/dashboardpreferences/folder-c7d8e9f0 HTTP/1.1
Accept: application/json
Authorization: Bearer <SERVICE_ACCOUNT_TOKEN>
```

Replace `<SERVICE_ACCOUNT_TOKEN>` with the token of a service account that can view the folder.

### Example response

The following example shows the response:

```http
HTTP/1.1 200
Content-Type: application/json

{
  "kind": "DashboardPreferences",
  "apiVersion": "dashboard.grafana.app/v2beta1",
  "metadata": {
    "name": "folder-c7d8e9f0",
    "namespace": "default",
    "uid": "8a7b6c5d-4e3f-4a1b-8c9d-0e1f2a3b4c5d",
    "resourceVersion": "1765353600000000",
    "generation": 1,
    "creationTimestamp": "2026-12-10T08:00:00Z",
    "labels": {
      "dashboard.grafana.app/preferences-tier": "folder"
    }
  },
  "spec": {
    "dashboard": {
      "preload": true
    }
  }
}
```

## Replace dashboard preferences

`PUT /apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/dashboardpreferences/{name}`

Replaces the dashboard preferences object with the given name. If it doesn't exist yet, Grafana creates it. Fields you leave out are cleared, so they inherit from the next tier.

**Path parameters**:

- `{namespace}`: To learn more about which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).
- `{name}`: `namespace`, `folder-{folder_uid}`, or `user-{user_uid}`.

**Required permissions**: Write access for the tier. Refer to [Requirements](#requirements).

### Example request

The following example shows a request to replace the preferences of the folder with UID `c7d8e9f0`:

```http
PUT /apis/dashboard.grafana.app/v2beta1/namespaces/default/dashboardpreferences/folder-c7d8e9f0 HTTP/1.1
Accept: application/json
Content-Type: application/json
Authorization: Bearer <SERVICE_ACCOUNT_TOKEN>

{
  "metadata": {
    "name": "folder-c7d8e9f0",
    "resourceVersion": "1765353600000000"
  },
  "spec": {
    "dashboard": {
      "preload": true,
      "autoRefreshIntervals": ["1m", "5m", "15m"],
      "cursorSync": "Tooltip"
    },
    "reset": ["dashboard.timeRange"]
  }
}
```

Replace `<SERVICE_ACCOUNT_TOKEN>` with the token of a service account that has the Admin permission on the folder.

JSON body schema:

- **metadata.name:** Required. It must match `name` in the path.
- **metadata.resourceVersion:** Optional. The resource version you're replacing. If the object changed since you read it, the request fails with `409`.
- **spec:** The complete dashboard preferences. For details, refer to [Dashboard preferences fields](#dashboard-preferences-fields).

### Example response

The response contains the saved dashboard preferences, with `201` if Grafana created the object. For an example, refer to the response in [Get dashboard preferences](#get-dashboard-preferences).

## Update dashboard preferences

`PATCH /apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/dashboardpreferences/{name}`

Changes some fields of the dashboard preferences object with the given name, and keeps the others. If the object doesn't exist yet, Grafana creates it.

Send a JSON merge patch with `Content-Type: application/merge-patch+json`. Strategic merge patches and server-side apply aren't supported.

A merge patch works as follows:

- **Set a field:** Include the field with its new value.
- **Clear a field:** Set the field to `null`, so it inherits from the next tier.
- **Change `spec.reset`:** Send the complete list. A merge patch replaces the whole list. To clear it, send `null`.

**Path parameters**:

- `{namespace}`: To learn more about which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).
- `{name}`: `namespace`, `folder-{folder_uid}`, or `user-{user_uid}`.

**Required permissions**: Write access for the tier. Refer to [Requirements](#requirements).

### Example request

The following example shows a request, authenticated as the user with UID `a1b2c3d4`, that sets the user's `cursorSync`, clears their `preload`, and resets `autoRefresh` to the Grafana default:

```http
PATCH /apis/dashboard.grafana.app/v2beta1/namespaces/default/dashboardpreferences/user-a1b2c3d4 HTTP/1.1
Accept: application/json
Content-Type: application/merge-patch+json
Authorization: Basic <BASE64_CREDENTIALS>

{
  "spec": {
    "dashboard": {
      "cursorSync": "Crosshair",
      "preload": null
    },
    "reset": ["dashboard.autoRefresh"]
  }
}
```

Replace `<BASE64_CREDENTIALS>` with the base64-encoded `<USERNAME>:<PASSWORD>` of the user.

### Example response

The response contains the saved dashboard preferences, with `201` if Grafana created the object. For an example, refer to the response in [Get dashboard preferences](#get-dashboard-preferences).

## Delete dashboard preferences

`DELETE /apis/dashboard.grafana.app/v2beta1/namespaces/{namespace}/dashboardpreferences/{name}`

Deletes the dashboard preferences object with the given name. After that, every field inherits from the next tier.

**Path parameters**:

- `{namespace}`: To learn more about which namespace to use, refer to the [API overview](https://grafana.com/docs/grafana/<GRAFANA_VERSION>/developer-resources/api-reference/http-api/apis/).
- `{name}`: `namespace`, `folder-{folder_uid}`, or `user-{user_uid}`.

**Required permissions**: Write access for the tier. Refer to [Requirements](#requirements).

### Example request

The following example shows a request to delete the preferences of the folder with UID `c7d8e9f0`:

```http
DELETE /apis/dashboard.grafana.app/v2beta1/namespaces/default/dashboardpreferences/folder-c7d8e9f0 HTTP/1.1
Accept: application/json
Authorization: Bearer <SERVICE_ACCOUNT_TOKEN>
```

Replace `<SERVICE_ACCOUNT_TOKEN>` with the token of a service account that has the Admin permission on the folder.

### Example response

The following example shows the response:

```http
HTTP/1.1 200
Content-Type: application/json

{
  "kind": "Status",
  "apiVersion": "v1",
  "metadata": {},
  "status": "Success",
  "details": {
    "name": "folder-c7d8e9f0",
    "group": "dashboard.grafana.app",
    "kind": "dashboardpreferences",
    "uid": "8a7b6c5d-4e3f-4a1b-8c9d-0e1f2a3b4c5d"
  }
}
```

## Status codes

The endpoints on this page return the following status codes:

| Code  | Meaning                                                                                                                                                                     | Returned by                                                                                                                                                                                                                                          |
| ----- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `200` | OK.                                                                                                                                                                         | [Get merged](#get-merged-dashboard-preferences), [List](#list-dashboard-preferences), [Get](#get-dashboard-preferences), [Replace](#replace-dashboard-preferences), [Update](#update-dashboard-preferences), [Delete](#delete-dashboard-preferences) |
| `201` | Created.                                                                                                                                                                    | [Create](#create-dashboard-preferences), [Replace](#replace-dashboard-preferences), [Update](#update-dashboard-preferences)                                                                                                                          |
| `400` | Bad request, for example invalid JSON, an invalid name in `metadata.name`, or a `grafana.app/folder`, `grafana.app/managedBy`, or `grafana.app/managerId` annotation.       | [Create](#create-dashboard-preferences), [Replace](#replace-dashboard-preferences), [Update](#update-dashboard-preferences)                                                                                                                          |
| `400` | Bad request: a `labelSelector`, an unsupported `fieldSelector`, or an invalid `continue` token.                                                                             | [List](#list-dashboard-preferences)                                                                                                                                                                                                                  |
| `400` | Bad request: an invalid `includeUser` value, or a `folder` that can't hold dashboards.                                                                                      | [Get merged](#get-merged-dashboard-preferences)                                                                                                                                                                                                      |
| `401` | Unauthorized.                                                                                                                                                               | All endpoints                                                                                                                                                                                                                                        |
| `403` | Access denied, the feature toggle is off, or `{name}` isn't a dashboard preferences name. Watch and delete collection requests also return `403`.                           | All endpoints                                                                                                                                                                                                                                        |
| `403` | Access denied: you can't view `folder`.                                                                                                                                     | [Get merged](#get-merged-dashboard-preferences)                                                                                                                                                                                                      |
| `404` | The dashboard preferences object doesn't exist.                                                                                                                             | [Get](#get-dashboard-preferences), [Delete](#delete-dashboard-preferences)                                                                                                                                                                           |
| `404` | The folder of a new folder preferences object doesn't exist.                                                                                                                | [Create](#create-dashboard-preferences), [Replace](#replace-dashboard-preferences), [Update](#update-dashboard-preferences)                                                                                                                          |
| `404` | The folder doesn't exist.                                                                                                                                                   | [Get merged](#get-merged-dashboard-preferences)                                                                                                                                                                                                      |
| `409` | Conflict: the dashboard preferences object already exists.                                                                                                                  | [Create](#create-dashboard-preferences)                                                                                                                                                                                                              |
| `409` | Conflict: the dashboard preferences object changed since you read it.                                                                                                       | [Replace](#replace-dashboard-preferences), [Update](#update-dashboard-preferences)                                                                                                                                                                   |
| `422` | Invalid dashboard preferences, for example an unknown `cursorSync` value, a refresh interval shorter than the minimum, a field that's both set and reset, or `spec.panels`. | [Create](#create-dashboard-preferences), [Replace](#replace-dashboard-preferences), [Update](#update-dashboard-preferences)                                                                                                                          |
