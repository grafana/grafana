package apis

import "github.com/grafana/grafana/pkg/tests/apiserver"

type TypedClient[T any, L any] = apiserver.TypedClient[T, L]
