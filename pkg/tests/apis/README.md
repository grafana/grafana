# K8s integration tests

This directory contains integration tests for the Kubernetes API services.

For isolated, parallel API-server tests, use the shared
[API integration test migration guide](../apiserver/AGENTS.md). Keep migrated tests
in their existing packages and register production builders or app installers.
The IAM user suite and `TestIntegrationPlaylist` use the isolated environment's
clients, requests, fixtures, and production HTTP routes. Keep full Grafana
startup for application wiring such as `TestIntegrationPlaylistRouted`.
