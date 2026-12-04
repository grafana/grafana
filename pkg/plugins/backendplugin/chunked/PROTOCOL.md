# Chunked Query Response Protocol

This document specifies the wire protocol for chunked datasource query responses across its two hops:

1. **Plugin to Grafana (gRPC):** `pluginv2.Data.QueryChunkedData` server-streaming RPC defined in `proto/backend.proto` (`grafana-plugin-sdk-go`).
2. **Datasource API server to streaming consumer (HTTP `text/jsonl`):** Newline-delimited JSON stream produced by `pkg/plugins/backendplugin/chunked/writer.go` and `pkg/registry/apis/datasource/sub_query.go` in Grafana.

In single-tenant Grafana (behind the `datasources.chunkedQueries` feature toggle), `ClientV2` consumes Hop 1 directly into `pkg/plugins/backendplugin/chunked/collector.go` without Hop 2.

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

- **Raw streaming receivers** (implementing `chunked.RawChunkReceiver`, such as the Datasource API server's HTTP writer) preserve the caller's requested `format` (`DataFrameFormat_JSON` on the JSONL path) so plugins encode JSON directly without a Grafana decode/re-encode step.
- **Typed receivers** (implementing only `backend.ChunkedDataWriter`, such as single-tenant Grafana's `ResponseCollector`) force `format = DataFrameFormat_ARROW` in `ClientV2.QueryChunkedData` so Grafana can decode full `*data.Frame` values via `data.UnmarshalArrowFrame`.
- **Fallback on `codes.Unimplemented`:** A gRPC server stream reports `codes.Unimplemented` either when opening the stream or on the first `stream.Recv()`. If `codes.Unimplemented` arrives **before any chunk has been received**, `ClientV2` caches that the plugin does not implement `QueryChunkedData` and transparently falls back to unary `QueryData` (converting the response via `ProcessRawResponse` for raw receivers or `ProcessTypedResponse` for typed receivers). Once at least one chunk has arrived, `ClientV2` never falls back to `QueryData`.
- **Early cancellation:** If a receiver's writer returns an error while consuming chunks, `ClientV2` cancels the stream's child context immediately so the plugin stops executing and does not leak the gRPC stream.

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
| `refId` | `string` | Required. Identifies the query within the request. |
| `frameId` | `string` | Logical frame identifier within `refId`. Producers must set a non-empty `frameId` on every frame chunk (`backend.NewChunkedDataWriter` rejects empty `frameId`). Omitted (`""`) on error/status-only chunks. If a receiver sees a frame chunk with empty `frameId`, it treats it as a standalone frame that no later chunk can extend or continue. |
| `frame` | `bytes` | Encoded frame payload in `format`. Empty (`len == 0`) on error-only or status-only chunks. |
| `error` | `string` | Per-query error message for `refId`. Empty on normal data chunks. |
| `status` | `int32` | HTTP-equivalent status code (`200` on normal frame chunks from the SDK writer; `0` means unset). See [Per-Query Status and Error Precedence](#per-query-status-and-error-precedence). |
| `errorSource` | `string` | Error attribution (`"downstream"`, `"plugin"`, or `""`). Meaningful when `error` is non-empty. |
| `format` | `DataFrameFormat` | Encoding of `frame`: `ARROW` (`0`, default) or `JSON` (`1`). Unset (`0`) when `frame` is empty. |

### First Chunk vs. Later Chunk on Hop 1

#### `DataFrameFormat_ARROW` (`format = 0`)

- **First chunk of `(refId, frameId)`:** Complete Arrow IPC file (`frame.MarshalArrow()`) containing schema, frame name, `FrameMeta`, field labels/config, and zero or more rows.
- **Later chunk of the same `(refId, frameId)`:** Complete Arrow IPC file with the exact same field count and field types as the first chunk. Receivers append rows in place and **ignore the later chunk's frame name and `FrameMeta`**.

#### `DataFrameFormat_JSON` (`format = 1`)

- **First chunk of `(refId, frameId)`:** Compact single-line JSON object produced with `data.FrameToJSON(f, data.IncludeAll)` containing both `"schema"` and `"data"`:
  ```json
  {"schema":{"name":"table","refId":"A","fields":[{"name":"id","type":"number","typeInfo":{"frame":"int64"}}]},"data":{"values":[[1,2]]}}
  ```
- **Later chunk of the same `(refId, frameId)`:** Compact single-line JSON object produced with `data.FrameToJSON(f, data.IncludeDataOnly)` containing `"data"` only (no `"schema"`):
  ```json
  {"data":{"values":[[3,4]]}}
  ```
  Receivers append these rows with `data.AppendJSONData`, which rejects payloads containing `"schema"`.

---

## Hop 2: Datasource API Server to Consumer (HTTP `text/jsonl`)

### Content Negotiation and HTTP Headers

- **Request:** The consumer sends `Accept: text/jsonl` on `POST /apis/{plugin}.datasource.grafana.app/v0alpha1/namespaces/{namespace}/datasources/{name}/query`. The server checks `Accept` with `chunked.IsRequestingChunkedResponse` (case-sensitive token match for `text/jsonl` after splitting on `;`, `,`, and spaces).
- **Server toggle:** The Datasource API server enables streaming only when the `datasources.chunkedQueryStreaming` feature toggle is on. If off, the server rejects `Accept: text/jsonl` with an HTTP `500` error before streaming begins (it does not fall back to a unary `application/json` response).
- **Response `Content-Type`:**
  - When streaming, `chunked.NewChunkedHTTPWriter` sets `Content-Type: text/jsonl`. HTTP status `200 OK` and response headers are committed on the first `Write` to the response body (or when the handler returns cleanly with zero chunks).
  - Consumers must inspect the response `Content-Type` header: if a server ignores `Accept: text/jsonl` and responds with `application/json`, the consumer decodes a standard unary `QueryDataResponse`.
- **Single-line framing and flushing:** Each record is assembled completely in memory, written in a single `Write` terminated by `\n` (LF), and flushed immediately (`http.Flusher.Flush()`). String fields (`refId`, `frameId`, `error`, `errorSource`) are escaped with `encoding/json`, so quotes or newlines inside those fields never split a record across lines. For `DataFrameFormat_JSON`, `rawChunkWriter` forwards compact single-line `chunk.Frame` bytes verbatim; if raw `\n` or `\r` bytes are present, it compacts the JSON with `json.Compact` before writing and fails with `ErrFrameConversion` on invalid JSON without writing any bytes. Producers sending `DataFrameFormat_JSON` should emit one compact JSON object without embedded raw newlines (as `data.FrameToJSON` does). Any malformed JSON frame bytes that reach a consumer fail the entire stream, not just one `refId`.

### JSONL Record Schema

Each line is a single compact JSON object representing one `QueryChunkedDataResponse` (or a terminal Kubernetes `Status` object; see [Whole-Request Failure](#2-whole-request-failure)).

| Property | JSON Type | Presence Rule | Semantics |
|---|---|---|---|
| `refId` | `string` | Always present on query records (must be non-empty). | Query reference ID. |
| `frameId` | `string` | Omitted when `chunk.FrameId == ""`. | Logical frame ID within `refId`. |
| `frame` | `object` | Omitted when `len(chunk.Frame) == 0` (never emitted as `null`; consumers reject `"frame": null`). | Raw compact JSON-encoded DataFrame (`schema`+`data` on first chunk, `data` only on later chunks). |
| `status` | `integer` | Omitted when `chunk.Status == 0`. | HTTP-equivalent status code for `refId` (distinguished from Kubernetes `Status`, where `"status"` is the string `"Failure"`). |
| `error` | `string` | Omitted when `chunk.Error == ""`. | Per-query error message for `refId`. |
| `errorSource` | `string` | Emitted only when both `chunk.Error != ""` and `chunk.ErrorSource != ""`. | Error source (`"downstream"` or `"plugin"`). |

### Arrow-to-JSON Conversion in `rawChunkWriter`

The Datasource API server requests `Format: JSON` from the plugin, and `rawChunkWriter.OnChunk` forwards `DataFrameFormat_JSON` payloads verbatim as raw JSON bytes.

If a plugin still sends `DataFrameFormat_ARROW` (for example, older SDK versions before JSON support):

1. `rawChunkWriter` decodes the Arrow payload via `data.UnmarshalArrowFrame` **before** writing any bytes to the HTTP response, so a corrupt Arrow payload never leaves a partial line in the body or commits HTTP `200` headers.
2. For a non-empty `frameId`, `rawChunkWriter` tracks seen `(refId, frameId)` pairs (updated only after the write succeeds):
   - **First chunk:** encodes with `data.IncludeAll` (`"schema"` + `"data"`).
   - **Later chunks:** encodes with `data.IncludeDataOnly` (`"data"` only, stripping `"schema"`, frame name, and `meta`).
3. For an empty `frameId`, `rawChunkWriter` always encodes with `data.IncludeAll` because every chunk without a `frameId` is a standalone frame.
4. `rawChunkWriter` is a forwarding writer: it **does not join** frames with `meta.continues`.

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
3. **Frame order:** Within each `refId`, assembled frames appear in the order of their **first** chunk.
4. **Empty `frameId`:** Producers must supply a non-empty `frameId` for every frame chunk. If a receiver encounters a frame chunk with `frameId == ""`, it treats that chunk as a standalone frame that no later chunk can append to or continue, and it ignores any `meta.continues` on that chunk.
5. **Schema consistency:** Later chunks of `(refId, frameId)` must have the exact same column count and field types as the first chunk, and every chunk must have equal-length columns (`frame.RowLen()` must succeed). Mismatched or ragged chunks fail the stream.
6. **Metadata on later chunks:** Receivers keep the frame name and `FrameMeta` from the first chunk only and ignore them on later chunks. Adding notices discovered after the first chunk is not currently supported by this protocol.
7. **Empty initial chunk:** The first chunk of `(refId, frameId)` may carry a schema with zero rows (`values: [[], ...]`), followed by later chunks carrying rows.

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
| `fields` | `int[]` | Required. Length must equal the field count of the continuing frame. Entry `i` is either the 0-based index of the matching field (with identical `FieldType`) in the earlier frame, or `-1` for a newly added field. Every field of the earlier frame must appear exactly once. |
| `fillValue` | `number` | Optional (`omitempty`). Value used to backfill newly added fields across the rows of the earlier frame. When omitted (`null`), earlier rows receive the zero value of the field type (`null` for nullable fields), matching `data.LongToWide`. |

#### Continuation Invariants

1. **Joining vs. forwarding receivers:**
   - **Buffering/joining receivers** (such as a buffering query service consumer, single-tenant `ResponseCollector`, and `datasourcetest.Accumulate*`) join the continuing frame into the earlier frame in place using `data.JoinContinuation` or `data.JoinContinuationWithLimit`. The joined frame keeps the **position**, **name**, and **`FrameMeta`** of the earlier frame (with `Meta.UniqueRowIDFields` remapped to the new field indices) and adopts the field order of the continuing frame.
   - **Forwarding receivers** (`rawChunkWriter`) do **not** join; they forward the continuing frame's chunks with `meta.continues` intact on the first chunk of the new `frameId` and data-only payloads on later chunks of that new `frameId`.
2. **At-most-once and retirement:** A frame can be continued at most once. Once frame `B` continues frame `A`, frame `A`'s `frameId` is retired: any later chunk for `A` or any second continuation targeting `A` is rejected as an error.
3. **Chaining:** Later chunks of `B` append rows to the joined frame. A subsequent frame `C` may continue `B` (`1 -> 2 -> 3`).
4. **Same `refId` and known target:** `continues.frameId` must reference an already-seen frame in the same `refId`; unknown targets are rejected.
5. **Non-empty `frameId` required:** A chunk with `frameId == ""` cannot continue an earlier frame and cannot be continued.
6. **Memory / cell limit:** Buffering consumers that enforce a maximum response size can bound continuation backfill with `data.JoinContinuationWithLimit` (for example, `max(1, maxResponseSizeBytes / 8)` cells) before allocating new fields. Exceeding the limit returns `data.ErrorWideFrameTooLarge`, which aborts and discards the stream.
7. **Producer retry safety:** `backend.NewChunkedDataWriter` validates continuation state before writing and commits `sent`/`continued` state only after the write callback succeeds, so a failed write does not retire the earlier frame and can be retried with its schema.

---

## Multi-Query Interleaving and Queries Without Chunks

### Interleaving

Chunks for different `refId`s and different `frameId`s within the same request may arrive in any order (for example, when queries execute concurrently or multiple time series flush incrementally). Producers using `backend.NewChunkedDataWriter` and buffering collectors (`ResponseCollector`) are safe for concurrent writes.

### Queries Without Chunks (Silent Queries)

A query that returns no frames and no errors is not required to emit a chunk on the wire (for example, `ProcessRawResponse` omits silent `200` queries on the JSONL fallback path, while `ProcessTypedResponse` emits a status-only chunk on the typed fallback path).

Buffering receivers **pre-seed** every requested `refId` from the incoming request with `status: 200` and no frames. As a result, a silent query still appears in the assembled `QueryDataResponse` with status `200` and no frames.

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
- **HTTP transport stays 200:** On Hop 2, per-query errors travel inside the HTTP `200 OK` `text/jsonl` stream. After clean EOF, a buffering consumer derives the effective HTTP status of the assembled `QueryDataResponse` via `GetResponseCode` (matching unary `QueryData`).

#### Per-Query Status and Error Precedence

When multiple chunks arrive for the same `refId`:

1. **Initial default:** A `refId` starts at `status: 200` (`StatusOK`) with no error.
2. **Error chunk (`error != ""`):** Replaces any previous `error`, `errorSource`, and `status` for that `refId`.
   - If `status == 0` on the error chunk, JSONL and SDK accumulators default it to `500` (`StatusInternal`). Single-tenant `ResponseCollector.WriteError` classifies unclassified errors using the SDK unwrap rules (`os.IsTimeout` -> `504`, `os.IsPermission` -> `401`, `syscall.ECONNREFUSED` -> `502`, otherwise `500`).
3. **Non-error chunk (`error == ""`) with `status != 0`:** Updates `status` **only** if the `refId`'s current status is unset (`0`) or `2xx` (`200 <= status < 300`). Once a `refId` has a non-`2xx` status (whether from an earlier error chunk or a status-only failure chunk such as `401`), a subsequent `status: 200` frame chunk or another status-only chunk does **not** overwrite it. Only a subsequent chunk with a non-empty `error` can replace a non-`2xx` status.

### 2. Whole-Request Failure

A failure affecting the entire request (plugin crash, gRPC transport error, authentication failure, server-side timeout, or unrecoverable server error) aborts the entire response:

- **Hop 1 (gRPC):** `QueryChunkedData` returns a non-nil gRPC error (classified by `ClientV2` via `classifyGrpcQueryError`: `Unavailable`, `ResourceExhausted`, or gRPC error-source status details). Callers discard all partial data.
- **Hop 2 (HTTP) before the first chunk (`!cw.Started()`):** No `text/jsonl` bytes have been written yet.
  - Request deadlines (`context.DeadlineExceeded` on either the returned error or the request context) clear `Content-Type` and return an HTTP `504` Kubernetes `metav1.Status` (`reason: "Timeout"`, `message: "request timed out"`), matching mid-stream deadlines.
  - Frame conversion failures (`chunked.ErrFrameConversion`) pass through the plugin manager client without downstream wrapping, clear `Content-Type`, and return an HTTP `500` server error via `responder.Error`.
  - Other downstream and cancellation errors matching `downstreamDataResponse` (for example, `backend.DownstreamError` or downstream `errutil.Error`) are emitted as per-query JSONL error lines for each requested `refId` so downstream error attribution matches the unary path.
  - All other errors clear `Content-Type` and pass the unwrapped error to Kubernetes `responder.Error(err)`, returning a standard HTTP 4xx/5xx `Content-Type: application/json` Kubernetes `metav1.Status` response with the error's status code, reason, details, and public message.
- **Hop 2 (HTTP) after the first chunk (`cw.Started()`):** HTTP `200 OK` and `Content-Type: text/jsonl` have already been committed. **All** mid-stream whole-request failures—including errors wrapped with downstream attribution by the plugin manager client—are emitted via `WriteJSONLine` as a **single compact `\n`-terminated Kubernetes `Status` line** so consumers always discard partial frames rather than returning a truncated dataset as a per-query error:
  - Request cancellation (`context.Canceled` on either the error or request context) produces `code: 499`, `message: "request canceled"`.
  - Request deadlines (`context.DeadlineExceeded` on either the error or request context) produce `code: 504`, `reason: "Timeout"`, `message: "request timed out"`.
  - Other errors unwrap any `APIStatus` / `errutil.Error` to preserve HTTP `code`, `reason`, `details`, and public `message` (without carrying a per-query `errorSource`, so consumers attribute non-499/non-Timeout aborted streams as server/plugin errors):
  ```json
  {"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"Data source became unavailable during request. Please try again.","reason":"InternalError","details":{"uid":"plugin.connectionUnavailable"},"code":500}
  ```
- **Consumer handling:** A streaming consumer recognizes a Kubernetes `Status` line when `kind == "Status"` OR (`kind == "" && refId == "" && status == "Failure"`). Because query records always have a numeric `status` (or omit it) and a non-empty `refId`, the two shapes are unambiguous:
  - A `Status` object whose `status` field is not `"Failure"` is rejected as a parse error.
  - On `status == "Failure"`, the consumer **discards all buffered frames**, surfaces the status error (`code == 499` as cancellation, `reason == "Timeout"` as timeout, all others as `*apierrors.StatusError`), and **never retries** an already-started stream.

### 3. Early / Interrupted Stream and Malformed Records

- **Stream completion semantics:** The JSONL protocol has no explicit end-of-stream marker; clean HTTP chunked transfer EOF terminates the stream successfully.
- **Interrupted stream:** If the connection drops, resets, or times out mid-stream (for example, a proxy or timeout filter closing the socket after headers were committed—even right after a complete `\n`-terminated JSONL line—or an incomplete JSON record at EOF), the HTTP body reader returns an I/O error (`io.ErrUnexpectedEOF`, `context.Canceled`, `context.DeadlineExceeded`, etc.).
  - Context cancellation maps to HTTP `499`; deadline exceeded maps to HTTP `504`.
  - Other mid-stream read errors fail the request as an interrupted stream (HTTP `502 Bad Gateway`).
  - In all cases, **partial frames are discarded** and an already-started stream is **never retried** (retries apply only to connection failures before any response is received).
- **Malformed records and limits:** Any of the following fails the entire request and discards all buffered frames:
  - Invalid JSON syntax (including invalid bytes forwarded in `"frame"`), wrong field types (for example numeric `refId` or string `status` on a query record), or a top-level `null` line.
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
- `"C"`: no frames, `status: 200`, no error (pre-seeded from the request).

### Example 5: Mid-Stream Whole-Request Failure

After `"A"` emits one batch (committing HTTP `200 OK`), the plugin connection fails and the Datasource API server appends a compact Kubernetes `Status` line:

```jsonl
{"refId":"A","frameId":"1","frame":{"schema":{"name":"result","refId":"A","fields":[{"name":"value","type":"number","typeInfo":{"frame":"int64"}}]},"data":{"values":[[1]]}},"status":200}
{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"Data source became unavailable during request. Please try again.","reason":"InternalError","details":{"uid":"plugin.connectionUnavailable"},"code":500}
```

**Consumer result:** All buffered frames for `"A"` are discarded, an `*apierrors.StatusError` (`code: 500`) is returned, and the request is not retried.

---

## Reference Test Suites

The protocol rules in this document are exercised by the following public test suites:

- **Grafana (`pkg/plugins/backendplugin/chunked/`):** `writer_test.go`, `accumulator_test.go`, `collector_test.go` (JSONL encoding, Arrow-to-JSON conversion, `ProcessRawResponse`/`ProcessTypedResponse` fallbacks, corrupt-Arrow handling, `WriteJSONLine`, frame identity, continuations, and error/status precedence).
- **Grafana (`pkg/registry/apis/datasource/`):** `sub_query_test.go` (HTTP `text/jsonl` endpoint negotiation, pre-stream error handling, downstream attribution, and mid-stream compact Kubernetes `Status` lines).
- **Grafana (`pkg/plugins/backendplugin/grpcplugin/`):** `client_v2_test.go` (`QueryChunkedData` gRPC client, `Unimplemented` fallback, and stream cancellation on writer errors).
- **Plugin SDK (`grafana-plugin-sdk-go`):** `backend/chunked_test.go`, `data/frame_continuation_test.go`, and `experimental/datasourcetest/chunking_test.go` (SDK writer state, `JoinContinuation`/`JoinContinuationWithLimit`, and Arrow/JSON frame assembly parity).
