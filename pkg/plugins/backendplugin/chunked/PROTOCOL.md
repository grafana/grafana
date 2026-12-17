# Chunked Query Response Protocol

This document specifies the wire protocol for chunked datasource query responses across its two wire hops:

1. **Plugin to Grafana (gRPC):** `pluginv2.Data.QueryChunkedData` server-streaming RPC defined in `proto/backend.proto` (`grafana-plugin-sdk-go`).
2. **Datasource API server to streaming consumer (HTTP `text/jsonl`):** Newline-delimited JSON stream served by the Grafana Datasource API server. The query API (`/apis/query.grafana.app/.../query`) serves the same format when it streams a single-datasource query, and both servers end a failed stream with the same `Status` line (`pkg/registry/apis/datasource/querystatus`).

Built-in (in-process) plugins and single-tenant Grafana use the same logical frame, continuation, and error rules without gRPC or HTTP `text/jsonl`; see [Grafana Implementation Notes](#grafana-implementation-notes).

### Conventions

The key words **MUST**, **MUST NOT**, **SHOULD**, **SHOULD NOT**, and **MAY** in this document are to be interpreted as described in RFC 2119.

---

## Architecture Overview

```mermaid
sequenceDiagram
    participant C as Streaming Consumer (e.g. Query Service)
    participant API as Datasource API Server (Grafana)
    participant P as Datasource Plugin (gRPC)

    C->>API: POST .../datasources/{name}/query (Accept: text/jsonl)
    API->>P: gRPC Data.QueryChunkedData (Format: JSON)
    loop Per emitted chunk
        P-->>API: QueryChunkedDataResponse (JSON or Arrow)
        API-->>C: JSONL line + HTTP Flush (HTTP 200, Content-Type: text/jsonl)
    end
    alt Clean completion
        P-->>API: io.EOF
        API-->>C: Clean HTTP chunked EOF
    else Whole-request failure after first chunk
        P-->>API: gRPC error
        API-->>C: Single compact Kubernetes Status JSON line (status: "Failure")
    end
```

---

## Hop 1: Plugin to Grafana (gRPC)

### Service and Request

Defined in `grafana-plugin-sdk-go/proto/backend.proto`:

```protobuf
service Data {
  rpc QueryData(QueryDataRequest) returns (QueryDataResponse);
  rpc QueryChunkedData(QueryChunkedDataRequest) returns (stream QueryChunkedDataResponse);
}

enum DataFrameFormat {
  ARROW = 0; // Full Arrow IPC file (schema + data) per chunk
  JSON  = 1; // JSON-encoded DataFrame (schema + data on first chunk, data only on later chunks)
}

message QueryChunkedDataRequest {
  PluginContext pluginContext = 1;
  map<string,string> headers = 2;
  repeated DataQuery queries = 3;
  DataFrameFormat format = 4;
}
```

#### Format Selection and `Unimplemented` Fallback

- **Format negotiation:** Callers requesting `DataFrameFormat_JSON` allow plugins to encode JSON directly for downstream JSONL forwarding without an intermediate decode/re-encode step. Callers decoding typed frames in memory request `DataFrameFormat_ARROW`.
- **Fallback on `codes.Unimplemented`:** A gRPC server stream MAY report `codes.Unimplemented` either when opening the stream or on the first `Recv()`. If `codes.Unimplemented` arrives **before any chunk has been received**, the client MAY fall back to unary `QueryData` and cache that capability. Once at least one chunk has arrived, the client **MUST NOT** fall back to `QueryData`.
- **Early cancellation:** If a receiver fails while consuming chunks, it **MUST** cancel the stream context so the plugin stops executing and does not leak the gRPC stream.

### Response Message (`QueryChunkedDataResponse`)

```protobuf
message QueryChunkedDataResponse {
  string refId = 1;
  string frameId = 2;
  bytes frame = 3;
  string error = 4;
  int32 status = 5;
  string errorSource = 6;
  DataFrameFormat format = 7;
}
```

| Field | Type | Rules |
|---|---|---|
| `refId` | `string` | **MUST** be non-empty. Identifies the query within the request. |
| `frameId` | `string` | Logical frame identifier within `refId`. Producers **MUST** set a non-empty `frameId` on every frame chunk and **MUST** omit it (`""`) on error/status-only chunks. If a receiver sees a frame chunk with empty `frameId`, it **MUST** treat it as a standalone frame that no later chunk can extend or continue. |
| `frame` | `bytes` | Encoded frame payload in `format`. Empty (`len == 0`) on error-only or status-only chunks. |
| `error` | `string` | Per-query error message for `refId`. Empty on normal data chunks. |
| `status` | `int32` | HTTP-equivalent status code (`200` on normal frame chunks; `0` means unset). See [Per-Query Status and Error Precedence](#per-query-status-and-error-precedence). |
| `errorSource` | `string` | Error attribution (`"downstream"`, `"plugin"`, or `""`). Meaningful when `error` is non-empty. |
| `format` | `DataFrameFormat` | Encoding of `frame`: `ARROW` (`0`, default) or `JSON` (`1`). Left unset (`0`) on chunks without a frame. |

### First Chunk vs. Later Chunk on Hop 1

#### `DataFrameFormat_ARROW` (`format = 0`)

- **First chunk of `(refId, frameId)`:** Complete Arrow IPC file containing schema, frame name, `FrameMeta`, field labels/config, and zero or more rows.
- **Later chunk of the same `(refId, frameId)`:** Complete Arrow IPC file with the exact same field count and field types as the first chunk. Receivers append rows in place and **MUST** ignore the later chunk's frame name and `FrameMeta`.

#### `DataFrameFormat_JSON` (`format = 1`)

- **First chunk of `(refId, frameId)`:** Compact single-line JSON object containing both `"schema"` and `"data"`:
  ```json
  {"schema":{"name":"table","refId":"A","fields":[{"name":"id","type":"number","typeInfo":{"frame":"int64"}}]},"data":{"values":[[1,2]]}}
  ```
- **Later chunk of the same `(refId, frameId)`:** Compact single-line JSON object containing `"data"` only (**MUST NOT** include `"schema"`):
  ```json
  {"data":{"values":[[3,4]]}}
  ```

---

## Hop 2: Datasource API Server to Consumer (HTTP `text/jsonl`)

### Content Negotiation and HTTP Headers

- **Request:** A consumer opts into chunked streaming by sending `Accept: text/jsonl` on `POST /apis/{plugin}.datasource.grafana.app/v0alpha1/namespaces/{namespace}/datasources/{name}/query` (case-sensitive media type token match after splitting on `;`, `,`, and spaces).
- **Response `Content-Type`:**
  - When streaming, the server responds with `Content-Type: text/jsonl`. HTTP status `200 OK` and response headers are committed on the first write to the response body (or when the handler returns cleanly with zero chunks).
  - Consumers **MUST** inspect the response `Content-Type` header: if a server ignores `Accept: text/jsonl` and returns `application/json`, the consumer **MUST** decode a standard unary `QueryDataResponse`.
- **Single-line framing and flushing:** Each record **MUST** be a single compact JSON object terminated by `\n` (LF) and flushed immediately. Frame conversion and validation **MUST** complete before any bytes of a record are written, so a conversion failure never leaves a truncated line in the response body. Producers sending `DataFrameFormat_JSON` **SHOULD** emit one compact JSON object without embedded raw newlines; if raw `\r` or `\n` bytes are present, the server compacts the JSON before writing and aborts on invalid JSON without writing partial bytes.

### JSONL Record Schema

Each line is either one `QueryChunkedDataResponse` record or a terminal Kubernetes `Status` object (see [Whole-Request Failure](#2-whole-request-failure)).

| Property | JSON Type | Presence Rule | Semantics |
|---|---|---|---|
| `refId` | `string` | **MUST** be present and non-empty on query records. | Query reference ID. |
| `frameId` | `string` | Omitted when empty. | Logical frame ID within `refId`. |
| `frame` | `object` | Omitted when absent (**MUST NOT** be `null`; consumers **MUST** reject `"frame": null`). | Raw compact JSON-encoded DataFrame (`schema`+`data` on first chunk, `data` only on later chunks). |
| `status` | `integer` | Omitted when `0`. | HTTP-equivalent status code for `refId` (distinguished from Kubernetes `Status`, where `"status"` is the string `"Failure"`). |
| `error` | `string` | Omitted when empty. | Per-query error message for `refId`. |
| `errorSource` | `string` | Emitted only when both `error` and `errorSource` are non-empty. | Error source (`"downstream"` or `"plugin"`). |

### Arrow-to-JSON Transcoding

When a plugin returns `DataFrameFormat_ARROW` to a JSONL server:

1. The server decodes the Arrow payload **before** writing any bytes to the HTTP response, so a corrupt Arrow payload never leaves a partial line in the body or commits HTTP `200` headers.
2. For a non-empty `frameId`, the server tracks seen `(refId, frameId)` pairs (updated only after the write succeeds):
   - **First chunk:** encodes `"schema"` and `"data"`.
   - **Later chunks:** encodes `"data"` only (stripping `"schema"`, frame name, and `meta`).
3. For an empty `frameId`, the server always encodes `"schema"` and `"data"` because every chunk without a `frameId` is a standalone frame.
4. Forwarding servers **MUST NOT** join frames with `meta.continues`; they forward those chunks intact.

### First Chunk vs. Later Chunk on Hop 2

- **First chunk of `(refId, frameId)`:**
  ```json
  {"refId":"A","frameId":"1","frame":{"schema":{"name":"table","refId":"A","fields":[{"name":"id","type":"number","typeInfo":{"frame":"int64"}}]},"data":{"values":[[1,2]]}},"status":200}
  ```
- **Later chunk of the same `(refId, frameId)`:**
  ```json
  {"refId":"A","frameId":"1","frame":{"data":{"values":[[3,4]]}},"status":200}
  ```

---

## Frame Identity, Ordering, and Continuation Rules

### Frame Identity (`(refId, frameId)`)

1. **Composite key:** Logical frame identity is the pair `(refId, frameId)`. The same `frameId` under two different `refId`s (for example `("A", "1")` and `("B", "1")`) identifies two independent frames.
2. **Distinct IDs stay separate:** Two different `frameId`s under the same `refId` (for example `("A", "1")` and `("A", "2")`) always create separate frames even if their schemas are identical, unless the second frame explicitly continues the first via `meta.continues`.
3. **Frame order:** Within each `refId`, assembled frames **MUST** appear in the order of their **first** chunk.
4. **Empty `frameId`:** Producers **MUST** supply a non-empty `frameId` for every frame chunk. If a receiver encounters a frame chunk with `frameId == ""`, it **MUST** treat that chunk as a standalone frame that no later chunk can append to or continue, and **MUST** ignore any `meta.continues` on that chunk.
5. **Schema consistency:** Later chunks of `(refId, frameId)` **MUST** have the exact same column count and field types as the first chunk, and every chunk **MUST** have equal-length columns. Mismatched or ragged chunks **MUST** fail the stream.
6. **Metadata on later chunks:** Receivers **MUST** keep the frame name and `FrameMeta` from the first chunk only and ignore them on later chunks. Adding notices discovered after the first chunk is not currently supported by this protocol.
7. **Empty initial chunk:** The first chunk of `(refId, frameId)` **MAY** carry a schema with zero rows (`values: [[], ...]`), followed by later chunks carrying rows.

### Frame Continuation (`meta.continues`)

Because later chunks of an existing `frameId` carry data only, a producer cannot add new columns to a frame it has already started (for example, when converting a long-format time series to wide format in batches and a new series appears in batch 2).

To handle schema expansion without breaking parity with `QueryData`, the producer starts a **new** non-empty `frameId` containing all fields (existing + new) and sets `meta.continues` (`data.FrameContinuation`) on its **first** chunk:

```json
"meta": {
  "continues": {
    "frameId": "1",
    "fields": [0, -1, 1],
    "fillValue": 0
  }
}
```

| Field | JSON Type | Rules |
|---|---|---|
| `frameId` | `string` | Required. The earlier `frameId` within the same `refId` being continued. |
| `fields` | `int[]` | Required. Length **MUST** equal the field count of the continuing frame. Entry `i` is either the 0-based index of the matching field (with identical `FieldType`) in the earlier frame, or `-1` for a newly added field. Every field of the earlier frame **MUST** appear exactly once. |
| `fillValue` | `number` | Optional (`omitempty`). Value used to backfill newly added fields across the rows of the earlier frame. When omitted (`null`), earlier rows receive the zero value of the field type (`null` for nullable fields). |

#### Continuation Invariants

1. **Joining vs. forwarding receivers:**
   - **Buffering/joining receivers** **MUST** join the continuing frame into the earlier frame in place. The joined frame keeps the **position**, **name**, and **`FrameMeta`** of the earlier frame (with `Meta.UniqueRowIDFields` remapped to the new field indices) and adopts the field order of the continuing frame.
   - **Forwarding receivers** **MUST NOT** join; they forward the continuing frame's chunks with `meta.continues` intact on the first chunk of the new `frameId` and data-only payloads on later chunks of that new `frameId`.
2. **At-most-once and retirement:** A frame **MUST** be continued at most once. Once frame `B` continues frame `A`, frame `A`'s `frameId` is retired: any later chunk for `A` or any second continuation targeting `A` **MUST** be rejected as an error.
3. **Chaining:** Later chunks of `B` append rows to the joined frame. A subsequent frame `C` **MAY** continue `B` (`1 -> 2 -> 3`).
4. **Same `refId` and known target:** `continues.frameId` **MUST** reference an already-seen frame in the same `refId`; unknown targets **MUST** be rejected.
5. **Non-empty `frameId` required:** A chunk with `frameId == ""` **MUST NOT** continue an earlier frame and cannot be continued.
6. **Memory / cell limit (Consumer Requirement):** Buffering consumers enforcing a maximum response size **SHOULD** bound continuation backfill (for example, `max(1, maxResponseSizeBytes / 8)` cells) before allocating new fields and abort the stream if exceeded.
7. **Producer retry safety:** Producers **SHOULD** commit sent/continued state only after a write succeeds, so a failed write does not retire the earlier frame and can be retried with its schema.

---

## Multi-Query Interleaving and Queries Without Chunks

### Interleaving

Chunks for different `refId`s and different `frameId`s within the same request **MAY** arrive in any order (for example, when queries execute concurrently or multiple time series flush incrementally).

### Queries Without Chunks (Silent Queries)

A query that returns no frames and no errors is not required to emit a chunk on the wire (producers and fallback converters **MAY** either omit it or emit a status-only chunk `{"refId":"A","status":200}`).

- **Request-aware buffering consumers** (consumers that see the original query request, such as a query service or single-tenant collector) **MUST** pre-seed every requested `refId` with `status: 200` and no frames so silent queries still appear in the assembled `QueryDataResponse`.
- **Stream-only accumulators** (utilities that read only the chunk stream without the original request) cannot synthesize entries for unmentioned `refId`s and only include `refId`s that emitted at least one chunk.

---

## Failure Modes

Chunked queries distinguish three failure modes:

### 1. Per-Query Error (Single `refId`)

A plugin or middleware (such as a request guardrail rejecting one query in a multi-query batch) emits a chunk without `"frame"` carrying `"error"`, `"status"`, and `"errorSource"` for one `refId`:

```json
{"refId":"B","status":403,"error":"query blocked by guardrail","errorSource":"downstream"}
```

- **Isolation:** Other `refId`s in the same request are unaffected and continue streaming normally.
- **Partial frames preserved:** Frames already emitted for that `refId` remain in its `DataResponse.Frames`. A frame emitted after an error is also kept without clearing the error.
- **HTTP transport stays 200:** On Hop 2, per-query errors travel inside the HTTP `200 OK` `text/jsonl` stream. After clean EOF, a buffering consumer derives the effective HTTP status of the assembled `QueryDataResponse` (matching unary `QueryData`).

#### Per-Query Status and Error Precedence

When multiple chunks arrive for the same `refId`:

1. **Initial default:** A `refId` starts at `status: 200` with no error.
2. **Error chunk (`error != ""`):** Replaces any previous `error`, `errorSource`, and `status` for that `refId`. If `status == 0` on the error chunk, wire accumulators default it to `500`.
3. **Non-error chunk (`error == ""`) with `status != 0`:** Updates `status` **only** if the `refId`'s current status is unset (`0`) or `2xx` (`200 <= status < 300`). Once a `refId` has a non-`2xx` status (whether from an earlier error chunk or a status-only failure chunk such as `401`), a subsequent `status: 200` frame chunk or another status-only chunk **MUST NOT** overwrite it. Only a subsequent chunk with a non-empty `error` can replace a non-`2xx` status.

### 2. Whole-Request Failure

A failure affecting the entire request (plugin crash, gRPC transport error, frame conversion failure, authentication failure, server-side timeout, or unrecoverable server error) aborts the entire response:

- **Hop 1 (gRPC):** `QueryChunkedData` returns a non-nil gRPC error. Callers **MUST** discard all partial data.
- **Hop 2 (HTTP) before the first chunk:** No `text/jsonl` bytes have been written yet.
  - Request deadlines (`context.DeadlineExceeded`) return an HTTP `504` Kubernetes `metav1.Status` (`reason: "Timeout"`, `message: "request timed out"`).
  - Frame conversion/compaction failures return an HTTP `500` Kubernetes `metav1.Status` (`reason: "InternalError"`, `message: "Failed to encode query response"`).
  - Other downstream and cancellation errors MAY be emitted as per-query JSONL error lines for each requested `refId` to preserve downstream error attribution.
  - All other errors return a standard HTTP 4xx/5xx `Content-Type: application/json` Kubernetes `metav1.Status` response with the error's status code, reason, details, and public message.
- **Hop 2 (HTTP) after the first chunk:** HTTP `200 OK` and `Content-Type: text/jsonl` have already been committed. **All** mid-stream whole-request failures are emitted as a **single compact `\n`-terminated Kubernetes `Status` line** so consumers always discard partial frames rather than returning a truncated dataset as a per-query error:
  - Request cancellation produces `code: 499`, `message: "request canceled"`.
  - Request deadlines produce `code: 504`, `reason: "Timeout"`, `message: "request timed out"`.
  - Frame conversion/compaction failures produce `code: 500`, `reason: "InternalError"`, `message: "Failed to encode query response"`.
  - Other errors preserve their `APIStatus` HTTP `code`, `reason`, `details`, and public `message`:
  ```json
  {"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"Data source became unavailable during request. Please try again.","reason":"InternalError","details":{"uid":"plugin.connectionUnavailable"},"code":500}
  ```
- **Intentional SLO and timeout differences from unary `QueryData`:**
  - Chunked request deadlines intentionally return a whole-request `504 Timeout` Kubernetes `Status` both pre-stream and mid-stream (whereas the unary path returns a per-query `408` marked downstream), so chunked timeouts are classified consistently regardless of whether chunks were already flushed.
  - Mid-stream whole-request failures intentionally emit a `Status` line without per-query `errorSource` (so consumers discard partial frames and attribute non-`499`/non-`Timeout` aborted streams as server/plugin errors rather than returning truncated data).

#### Consumer Requirements for `Status` Lines

- A consumer **MUST** recognize a Kubernetes `Status` line when `kind == "Status"` OR (`kind == "" && refId == "" && status == "Failure"`). Because query records always have a numeric `status` (or omit it) and a non-empty `refId`, the two shapes are unambiguous.
- A `Status` object whose `status` field is not `"Failure"` **MUST** be rejected as a parse error.
- On `status == "Failure"`, the consumer **MUST** discard all buffered frames, surface the error (`code == 499` as cancellation, `reason == "Timeout"` as timeout, all others as a status error), and **MUST NOT** retry an already-started stream.

### 3. Early / Interrupted Stream and Malformed Records (Consumer Requirements)

- **Stream completion semantics:** The JSONL protocol has no explicit end-of-stream marker; clean HTTP chunked transfer EOF terminates the stream successfully.
- **Server requirement:** Because a clean EOF means success, a server **MUST NOT** end an incomplete stream with a clean EOF. If the server cannot write the trailing `Status` line, it **MUST** close the connection (HTTP/1.1) or reset the stream (HTTP/2), so that consumers see an interrupted stream.
- **Interrupted stream:** If the connection drops, resets, or times out mid-stream (even right after a complete `\n`-terminated JSONL line when HTTP chunked transfer framing is not cleanly closed, or on an incomplete JSON record at EOF), the consumer **MUST** discard all partial frames, **MUST NOT** retry an already-started stream (retries apply only to connection failures before any response is received), and **SHOULD** map cancellation to `499`, deadline exceeded to `504`, and other unexpected stream interruptions to `502 Bad Gateway`.
- **Malformed records and limits:** Consumers **MUST** fail the entire request and discard all buffered frames on any of the following:
  - Invalid JSON syntax, wrong field types (for example numeric `refId` or string `status` on a query record), or a top-level `null` line.
  - Missing or empty `refId` on a non-`Status` record.
  - Explicit `"frame": null`.
  - A first JSON chunk missing `"schema"` (or otherwise invalid frame), or a later JSON chunk that includes `"schema"`.
  - Column count mismatch, field type mismatch, ragged column lengths, or out-of-range `nanos`/`entities` indices.
  - Invalid `meta.continues` (unknown target, double continuation, post-continuation chunk on retired `frameId`, invalid `fields` mapping, or cell count exceeding the consumer's limit).
  - Total HTTP response body exceeding the consumer's response size limit.

---

## Wire Examples

### Example 1: One Frame in Many Chunks (SQL Table)

A SQL query (`refId = "A"`) streams 3 rows in two batches using one `frameId = "1"`.

**Hop 1 (gRPC, `Format = JSON`):**
1. Chunk 1: `RefId: "A"`, `FrameId: "1"`, `Format: JSON`, `Status: 200`, `Frame: {"schema":...,"data":{"values":[[1,2],["alice","bob"]]}}`
2. Chunk 2: `RefId: "A"`, `FrameId: "1"`, `Format: JSON`, `Status: 200`, `Frame: {"data":{"values":[[3],["carol"]]}}`
3. `io.EOF`

**Hop 2 (HTTP `text/jsonl`):**
```jsonl
{"refId":"A","frameId":"1","frame":{"schema":{"name":"users","refId":"A","fields":[{"name":"id","type":"number","typeInfo":{"frame":"int64"}},{"name":"name","type":"string","typeInfo":{"frame":"string"}}]},"data":{"values":[[1,2],["alice","bob"]]}},"status":200}
{"refId":"A","frameId":"1","frame":{"data":{"values":[[3],["carol"]]}},"status":200}
```

**Assembled `QueryDataResponse`:** One frame `"users"` under `"A"` with rows `(1, "alice")`, `(2, "bob")`, `(3, "carol")`, `status: 200`.

### Example 2: Many Frames for One Query (Prometheus / Loki)

A query (`refId = "A"`) emits two time series as separate frames (`frameId = "0"` and `frameId = "1"`), with chunks interleaved:

```jsonl
{"refId":"A","frameId":"0","frame":{"schema":{"name":"http_requests","refId":"A","fields":[{"name":"Time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"Value","type":"number","typeInfo":{"frame":"float64"},"labels":{"instance":"web-1"}}]},"data":{"values":[[1700000000000],[12.5]]}},"status":200}
{"refId":"A","frameId":"1","frame":{"schema":{"name":"http_requests","refId":"A","fields":[{"name":"Time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"Value","type":"number","typeInfo":{"frame":"float64"},"labels":{"instance":"web-2"}}]},"data":{"values":[[1700000000000],[8.0]]}},"status":200}
{"refId":"A","frameId":"0","frame":{"data":{"values":[[1700000060000],[14.0]]}},"status":200}
```

**Assembled `QueryDataResponse`:** Two frames under `"A"` in order of first appearance: `web-1` (2 rows) followed by `web-2` (1 row).

### Example 3: Wide Time-Series Continuation (`meta.continues`)

Batch 1 of query `"A"` contains only series `c` (`frameId = "1"`). Batch 2 discovers a new series `a` sorted before `c`, so the producer starts `frameId = "2"` continuing `"1"` with `fields: [0, -1, 1]` and `fillValue: 0`:

```jsonl
{"refId":"A","frameId":"1","frame":{"schema":{"name":"series","refId":"A","fields":[{"name":"time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"value","type":"number","typeInfo":{"frame":"float64"},"labels":{"metric":"c"}}]},"data":{"values":[[1700000000000],[1.0]]}},"status":200}
{"refId":"A","frameId":"2","frame":{"schema":{"name":"series","refId":"A","meta":{"continues":{"frameId":"1","fields":[0,-1,1],"fillValue":0}},"fields":[{"name":"time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"value","type":"number","typeInfo":{"frame":"float64"},"labels":{"metric":"a"}},{"name":"value","type":"number","typeInfo":{"frame":"float64"},"labels":{"metric":"c"}}]},"data":{"values":[[1700000060000],[40.0],[2.0]]}},"status":200}
{"refId":"A","frameId":"2","frame":{"data":{"values":[[1700000120000],[50.0],[3.0]]}},"status":200}
```

**Assembled `QueryDataResponse`:** One frame `"series"` under `"A"` with fields `[time, a, c]` and values `a = [0, 40, 50]`, `c = [1, 2, 3]`.

### Example 4: Multi-Query Interleaving, Guardrail Block, and Silent Query

Request contains queries `"A"`, `"B"`, and `"C"`. A request guardrail blocks `"B"` with `403`, `"A"` streams data and then hits a downstream error, and `"C"` matches no rows and emits no chunks:

```jsonl
{"refId":"B","status":403,"error":"query exceeds maximum time range","errorSource":"downstream"}
{"refId":"A","frameId":"1","frame":{"schema":{"name":"result","refId":"A","fields":[{"name":"value","type":"number","typeInfo":{"frame":"int64"}}]},"data":{"values":[[1,2]]}},"status":200}
{"refId":"A","status":400,"error":"ORA-01013: user requested cancel","errorSource":"downstream"}
```

**Assembled `QueryDataResponse`:**
- `"A"`: 1 frame `[1, 2]`, `status: 400`, `error: "ORA-01013: user requested cancel"`, `errorSource: "downstream"`.
- `"B"`: no frames, `status: 403`, `error: "query exceeds maximum time range"`, `errorSource: "downstream"`.
- `"C"`: present with no frames and `status: 200` on **request-aware** buffering consumers (which pre-seed requested `refId`s); omitted by stream-only accumulators such as `AccumulateJSONLines` and `datasourcetest.AccumulateJSON`.

### Example 5: Mid-Stream Whole-Request Failure

After `"A"` emits one batch (committing HTTP `200 OK`), the plugin connection fails and the Datasource API server appends a compact Kubernetes `Status` line:

```jsonl
{"refId":"A","frameId":"1","frame":{"schema":{"name":"result","refId":"A","fields":[{"name":"value","type":"number","typeInfo":{"frame":"int64"}}]},"data":{"values":[[1]]}},"status":200}
{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"Data source became unavailable during request. Please try again.","reason":"InternalError","details":{"uid":"plugin.connectionUnavailable"},"code":500}
```

**Consumer result:** All buffered frames for `"A"` are discarded, an `*apierrors.StatusError` (`code: 500`) is returned, and the request is not retried.

---

## Grafana Implementation Notes

The details below describe Grafana's current implementation and are informational rather than normative wire requirements:

- **Feature toggles:**
  - Single-tenant Grafana enables `QueryChunkedData` behind the `datasources.chunkedQueries` feature toggle, buffering chunks in memory via `chunked.ResponseCollector` (`pkg/plugins/backendplugin/chunked/collector.go`) over Hop 1 (`DataFrameFormat_ARROW`).
  - The Datasource API server (`pkg/registry/apis/datasource/sub_query.go`) enables HTTP `text/jsonl` streaming when `EnableChunkedQueryStreaming` (`datasources.chunkedQueryStreaming` feature toggle) is enabled. When disabled, it **currently** rejects `Accept: text/jsonl` with an HTTP `500` error before streaming begins.
- **Request deadlines:** `sub_query.go` ends the plugin query `min(500ms, remaining/10)` before the request deadline. At the deadline, the apiserver timeout filter drops all later writes, so the `504` `Status` line must be written before then. If a write is still blocked at the deadline, the timeout filter aborts the response with `http.ErrAbortHandler`. `WithPanicRecovery` swallows that panic because Grafana sets `utilruntime.ReallyCrash = false`, so `filters.WithAbortPropagation` (installed outside `DefaultBuildHandlerChain`) lets it reach `net/http`. Every handler chain that serves or proxies `text/jsonl` streams needs this filter, including the aggregator.
- **Built-in (in-process) plugins:** Built-in plugins run inside the Grafana process without gRPC (`pkg/plugins/backendplugin/coreplugin/core_plugin.go`). When invoked with a raw HTTP writer (`chunked.RawChunkReceiver`), `corePlugin.QueryChunkedData` wraps it in `backend.NewChunkedDataWriter(req.Format, raw.OnChunk)`. If the built-in plugin does not implement `QueryChunkedDataHandler`, `corePlugin` falls back to `QueryData` via `chunked.ProcessTypedResponse` (unlike external gRPC plugins, whose raw fallback uses `chunked.ProcessRawResponse`). Because `ProcessTypedResponse` emits status-only chunks for empty responses, a built-in plugin on the JSONL path emits `{"refId":"C","status":200}` for a silent query, whereas an external plugin's `ProcessRawResponse` fallback omits silent `200` queries.
- **Concurrency:** `backend.NewChunkedDataWriter` (SDK) and `chunked.ResponseCollector` are safe for concurrent writes. `rawChunkWriter` (`pkg/plugins/backendplugin/chunked/writer.go`) is **not** safe for concurrent use—it relies on serialized calls from `ClientV2`'s receive loop or through `backend.NewChunkedDataWriter`'s mutex. Middlewares **MUST NOT** call `rawChunkWriter.WriteError` concurrently from another goroutine while streaming chunks.
- **Error conversion and passthrough:** Arrow/JSON conversion errors in both `rawChunkWriter` and `ProcessRawResponse` return `chunked.ErrFrameConversion` (`errutil.Internal` with a safe public message), which `pkg/plugins/manager/client` passes through unchanged so encoding bugs are not wrapped as downstream user errors. In single-tenant `ResponseCollector.WriteError`, an error arriving with `status == 0` derives a fallback status via SDK unwrap rules (`os.IsTimeout` -> `504`, `os.IsPermission` -> `401`, `syscall.ECONNREFUSED` -> `502`, otherwise `500`).
- **Reference test suites:**
  - `pkg/plugins/backendplugin/chunked/` (`writer_test.go`, `accumulator_test.go`, `collector_test.go`): JSONL encoding, zero-copy framing, Arrow-to-JSON transcoding, newline compaction, `ProcessRawResponse`/`ProcessTypedResponse` fallbacks, `WriteJSONLine`, `Status` lines in `AccumulateJSONLines`, frame identity, continuations, and error/status precedence.
  - `pkg/registry/apis/datasource/sub_query_test.go`: HTTP `text/jsonl` negotiation, production error-wrapping shapes, pre-stream errors/timeouts/cancellations, downstream attribution, and mid-stream compact Kubernetes `Status` lines.
  - `pkg/plugins/manager/client/client_test.go`: `HandleQueryError` passthrough and classification (`ErrFrameConversion`, cancellations, gRPC errors).
  - `pkg/plugins/backendplugin/grpcplugin/client_v2_test.go`: gRPC `QueryChunkedData` client, `Unimplemented` fallback, and stream cancellation on writer errors.
  - `grafana-plugin-sdk-go` (`backend/chunked_test.go`, `data/frame_continuation_test.go`, `experimental/datasourcetest/chunking_test.go`): SDK writer state, `JoinContinuation`/`JoinContinuationWithLimit`, and Arrow/JSON frame assembly parity.
