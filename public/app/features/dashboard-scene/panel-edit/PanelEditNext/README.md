# PanelEditNext — Datasource Logic

## The core difference from v1

V1 had a panel-level datasource picker. Every datasource change in the editor — whether on open or from user interaction — flowed through a single method: `onChangeDataSource`. That method owned everything: it updated `queryRunner`, handled the Mixed transition, then explicitly called `loadDataSource`. One entry point, one class, no subscription needed.

```
V1 entry points
───────────────
onActivate → loadDataSource()
user picks DS → onChangeDataSource() → queryRunner.setState() → loadDataSource()
```

V2 removes that top-level picker. Every query row has its own per-query datasource selector. That one change is the reason the logic looks more spread out — it's the same v1 logic, just forced across three callsites instead of one class.

```
V2 entry points
───────────────
onActivate → resolveDatasourceRef() + loadDatasource()
user picks DS per query → changeDataSource() → queryRunner.setState(Mixed) → subscription → loadDatasource()
per query row render → useSelectedQueryDatasource()
```

The subscription is the only genuinely new wiring. V1 didn't need it because `onChangeDataSource` called `loadDataSource` explicitly. In V2, `changeDataSource` writes Mixed to `queryRunner.state` and the subscription reacts — because there's no longer a single method that owns the whole transition.

---

## The three `queryRunner.state.datasource` states

```
undefined              →  "use the configured default"
                          Panels saved without an explicit selection arrive this way.

{ uid, type }          →  Explicit panel-level datasource.
                          All queries inherit this unless they set their own datasource property.

{ uid: '-- Mixed --' } →  Mixed mode.
                          Every query MUST carry its own explicit datasource property.
                          The Mixed plugin has no QueryEditor — it only delegates.
```

---

## Flow 1 — Panel editor opens (`onActivate`)

V1 did all of this inline in a single `loadDataSource`. V2 splits it into a sync resolution step and an async load step, with one important difference: `resolveDatasourceRef` **returns** a ref rather than writing it to `queryRunner`. V1's equivalent code wrote directly to `queryRunner.setState` in the localStorage path. Both the V1 and V2 serializers read `queryRunner.state.datasource` on save, so that mutation would silently bake an explicit UID onto panels that were saved without one.

```mermaid
flowchart TD
    A([onActivate]) --> B[resolveDatasourceRef]

    B --> C{Explicit ref already set?}
    C -- Yes --> D[return undefined]
    C -- No --> E{localStorage has valid entry?}

    E -- Yes --> F[return localStorage ref]
    E -- No --> G{Default DS resolvable?}
    G -- Yes --> H[return default ref]
    G -- No --> I[return undefined]

    D --> J[loadDatasource]
    F --> J
    H --> J
    I --> J

    J --> K{DS ref resolved?}
    K -- No --> M[Clear state]
    K -- Yes --> N[Load DS plugin]

    N --> O{Success?}
    O -- Yes --> P[Set datasource + dsSettings]
    O -- No --> Q[Try default DS]
    Q --> R{Default loads?}
    R -- Yes --> S[Set state with default]
    R -- No --> T[Set dsError]

    style B fill:#4a90d9,color:#fff
    style J fill:#4a90d9,color:#fff
    style P fill:#27ae60,color:#fff
    style S fill:#e67e22,color:#fff
    style T fill:#e74c3c,color:#fff
    style M fill:#95a5a6,color:#fff
```

**Resolution priority** (mirrors v1's `loadDataSource`):

| Priority | Condition                                            | Action                                                 |
| -------- | ---------------------------------------------------- | ------------------------------------------------------ |
| 1        | `queryRunner.state.datasource` is set                | Return `undefined` — `loadDatasource` uses it directly |
| 2        | `queries[0].datasource` is set                       | Return `undefined` — same                              |
| 3        | localStorage has a resolvable UID for this dashboard | Return that `DataSourceRef`                            |
| 4        | `config.defaultDatasource` is resolvable             | Return the default `DataSourceRef`                     |

`loadDatasource` can be running more than once at the same time: activation and the subscription can both start one, and the runner's datasource can change again before a load finishes. Only the latest call writes `datasource`, `dsSettings`, `dsError` and the last used datasource. An older load that finishes later, fails or falls back to the default is dropped, so the editor can't end up on a datasource the runner has already left.

---

## Flow 2 — Per-query editor rendering (`useSelectedQueryDatasource`)

This is what replaces the panel-level picker in the UI. V1 rendered a single `<QueryGroupTopSection>` with one shared datasource for all query rows. V2 has no equivalent — instead, each query row independently resolves its own datasource to render the right query editor.

```mermaid
flowchart TD
    A([Query row renders]) --> B{query.datasource explicitly set?}

    B -- Yes --> C[Use query DS]
    B -- No --> D{panelDsSettings ready?}

    D -- No --> E[Return null]
    D -- Yes --> F{Panel is Mixed?}

    F -- Yes --> G[Use default DS]
    F -- No --> H[Inherit panel DS]

    C --> I[Load DS plugin]
    G --> I
    H --> I

    I --> J{Loaded?}
    J -- Yes --> K[Render QueryEditor]
    J -- No --> L[Return null]

    style G fill:#e67e22,color:#fff
    style K fill:#27ae60,color:#fff
```

The Mixed special-case exists because the Mixed plugin has no `QueryEditor` component — it only delegates to per-query datasources. If a query has no explicit datasource and the panel is in Mixed state (common during transitions), falling back to the configured default keeps the query editable.

---

## Flow 3 — User changes a query's datasource (`changeDataSource`)

V1's equivalent was `onChangeDataSource` — called once for the whole panel, it updated `queryRunner` and called `loadDataSource` explicitly. V2's `changeDataSource` is called per query, and instead of calling `loadDatasource` directly, it writes to `queryRunner.state` and lets the subscription handle the reload.

```mermaid
flowchart TD
    A([changeDataSource]) --> B{Different DS type?}

    B -- Yes --> C[Merge getDefaultQuery into target query]
    B -- No --> D[Update DS ref only]

    C --> E{Panel already Mixed?}
    D --> E

    E -- Yes --> F[Update target query]
    E -- No --> G[Stamp DS onto orphan queries]

    G --> H[Set panel DS to Mixed]
    H --> I[Subscription fires<br/>loadDatasource re-runs]

    F --> J[runQueries]
    I --> J

    style C fill:#9b59b6,color:#fff
    style G fill:#e67e22,color:#fff
    style H fill:#e74c3c,color:#fff
    style I fill:#4a90d9,color:#fff
```

**Orphan stamping:** before the Mixed transition, any query without an explicit `datasource` property would inherit from the panel — but the panel is about to become `-- Mixed --`, which has no QueryEditor. `changeDataSource` stamps the current panel DS ref onto every orphan first. This is identical to v1's behavior in `onSelectQueryFromLibrary`.

---

## Flow 4 — A query brings its own datasource (`addQuery`, `updateSelectedQuery`, `replaceQuery`)

Saved queries (Add saved query and Replace), queries a plugin adds through `onAddQuery`, and anything else that hands over a query with a datasource can bring one that isn't the panel's. A non-Mixed `SceneQueryRunner` sends every non-expression query to the panel datasource, whatever the query says, so the panel datasource has to follow the queries.

```mermaid
flowchart TD
    A1([addQuery]) --> B1{New query names a DS<br/>that isn't an expression,<br/>or panel is on Dashboard?}
    A2([updateSelectedQuery]) --> B2{Query DS uid changed?}
    A3([replaceQuery]) --> C
    A4([duplicateQuery]) --> B4{Panel is on Dashboard?}

    B1 -- No --> W[Write queries only]
    B2 -- No --> W
    B4 -- No --> W
    B1 -- Yes --> C
    B2 -- Yes --> C
    B4 -- Yes --> C

    C[setQueriesWithPanelDatasource] --> D[Inherited DS = panel DS,<br/>else first non-expression query DS<br/>before the change, else default]
    D --> E{Panel already Mixed?}

    E -- Yes --> F{Can one DS run all<br/>non-expression queries?}
    F -- Yes --> G[Switch panel DS to it]
    F -- No --> K[Write queries only<br/>panel DS unchanged]

    E -- No --> H{Can the inherited DS run all<br/>non-expression queries?}
    H -- Yes --> K
    H -- No --> I{Can one other DS<br/>run all of them?}
    I -- Yes --> G
    I -- No --> J[Stamp inherited DS<br/>onto orphan queries]
    J --> L[Set panel DS to Mixed]

    G --> M[One setState<br/>queries + panel DS]
    L --> M
    M --> N[Subscription fires<br/>loadDatasource re-runs]

    style C fill:#4a90d9,color:#fff
    style G fill:#27ae60,color:#fff
    style J fill:#e67e22,color:#fff
    style L fill:#e74c3c,color:#fff
    style N fill:#4a90d9,color:#fff
    style W fill:#95a5a6,color:#fff
    style K fill:#95a5a6,color:#fff
```

A datasource can run all the queries when they're all on it, except for `-- Dashboard --`. That one only runs the first query it gets, so a panel with more than one Dashboard query has to be Mixed, where each of them gets its own request. `getPanelDataSource` applies the same rule when a dashboard loads.

Where the panel datasource ends up:

| Datasources the queries use afterwards   | Panel datasource                                               |
| ---------------------------------------- | -------------------------------------------------------------- |
| Only the panel's one                     | Unchanged                                                      |
| One other datasource                     | That datasource                                                |
| More than one                            | `-- Mixed --`, orphans get the datasource they were running on |
| Panel was Mixed, now only one            | That datasource                                                |
| More than one query on `-- Dashboard --` | `-- Mixed --`, even when nothing else is in use                |

Expressions don't count. On a panel without its own datasource, the panel's one is what the runner falls back to: the datasource of the first query that isn't an expression and doesn't have a `null` ref, or the default when that query has none. Orphans run on it too, so that's the datasource they get when the panel goes Mixed. Only orphans get stamped: a query that names its datasource in any form, with or without a uid, keeps its ref. Refs are compared as they're written and variables aren't resolved, so the result doesn't depend on what a variable points at when the query comes in. On a `${ds}` panel only queries on `${ds}` count as the panel's one. A saved query on Prom US makes the panel Mixed even while `${ds}` points at Prom US, so it stays on Prom US when `${ds}` changes, and the queries on `${ds}`, stamped orphans included, keep following the variable. A query that names a variable moves a panel off a fixed datasource the same way, so it keeps following that variable. Queries and the panel datasource go out in a single `setState`, so the subscription reloads the datasource once.

This only runs when `addQuery` gets a query that names a datasource, when `updateSelectedQuery` changes a query's datasource, or on `replaceQuery`. Typing, blank queries and expressions leave the panel datasource alone. The one exception is a panel on `-- Dashboard --`, where a blank query or a duplicate is a second Dashboard query, so the panel goes Mixed. The loaded datasource's `getDefaultQuery()` goes into new blank queries and into queries for that same datasource, and a query for any other datasource is added as it is. Here a `${ds}` ref or a ref by name does count as the datasource it points at right now, because the defaults are only filled in once and don't decide where the query runs.

Replace goes through `replaceQuery`, with one saved query or several. Unlike `updateSelectedQuery`, which typing uses too, it works out the panel datasource even when the query's datasource stays the same, because a stored query can name a datasource its panel isn't on. The first saved query takes the replaced query's place and refId, the rest go right after it with new refIds and the same defaults `addQuery` would give them. The whole list is built before anything is written, so the runner gets a single update and the panel datasource never passes through one in between.

---

## How the flows connect

```mermaid
flowchart LR
    subgraph Scene["Scene state"]
        QR["queryRunner<br/>.datasource<br/>.queries"]
        PDP["PanelDataPaneNext<br/>.datasource<br/>.dsSettings<br/>.dsError"]
    end

    subgraph React["React"]
        CTX["QueryEditorContextWrapper<br/>(Scene → React bridge)"]
        F2["useSelectedQueryDatasource<br/>(per-query DS resolution)"]
        Sidebar["Sidebar<br/>(query list)"]
        Incoming["Add saved query, Replace,<br/>plugin onAddQuery"]
    end

    QR -- "Flow 1: onActivate" --> PDP
    PDP -- "via context" --> CTX
    CTX --> F2
    CTX --> Sidebar
    CTX --> Incoming
    Sidebar -- "Flow 3: changeDataSource" --> QR
    Incoming -- "Flow 4: addQuery, updateSelectedQuery,<br/>replaceQuery" --> QR

    style QR fill:#2c3e50,color:#fff
    style PDP fill:#4a90d9,color:#fff
    style CTX fill:#7f8c8d,color:#fff
    style F2 fill:#27ae60,color:#fff
    style Sidebar fill:#7f8c8d,color:#fff
    style Incoming fill:#7f8c8d,color:#fff
```

---

## Key files

| File                                              | Role                                                                           |
| ------------------------------------------------- | ------------------------------------------------------------------------------ |
| `PanelDataPaneNext.tsx`                           | Owns Flows 1, 3 & 4. The v2 equivalent of `PanelDataQueriesTab`.               |
| `QueryEditorContextWrapper.tsx`                   | Scene → React bridge. Passes state to all child components via context.        |
| `QueryEditor/hooks/useSelectedQueryDatasource.ts` | Flow 2. Replaces the v1 panel-level datasource picker for each query row.      |
| `QueryEditor/Sidebar/`                            | Query list. Each row triggers `changeDataSource` (Flow 3) on DS picker change. |
| `PanelDataPane/PanelDataQueriesTab.tsx`           | The v1 equivalent — single monolithic `loadDataSource` + `onChangeDataSource`. |
