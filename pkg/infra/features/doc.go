// Package features provides helpers for setting up OpenFeature with a remote
// OFREP (OpenFeature Remote Evaluation Protocol) provider, and for carrying
// per-tenant evaluation context from OTel baggage into flag evaluations.
//
// Initialization and use are separate steps:
//
//   - At startup, call [InitOpenFeature] once. See the InitOpenFeature example.
//   - Per request, evaluate flags with an OpenFeature client. Install
//     [WithTransactionContextMiddleware] on HTTP handlers, or call
//     [WithTransactionContextFromBaggage] at other entry points such as gRPC,
//     so evaluations see the caller's baggage. See the
//     WithTransactionContextMiddleware and WithTransactionContextFromBaggage
//     examples.
package features
