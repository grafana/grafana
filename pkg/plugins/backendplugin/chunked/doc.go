// Package chunked implements the chunked datasource query response helpers for Grafana:
// HTTP text/jsonl streaming, QueryData-to-chunk fallback converters, a typed ResponseCollector,
// and JSONL test accumulation.
//
// See PROTOCOL.md in this directory for the wire protocol specification.
package chunked
