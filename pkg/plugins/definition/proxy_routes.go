package definition

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"k8s.io/kube-openapi/pkg/spec3"
	"k8s.io/kube-openapi/pkg/validation/spec"

	"github.com/grafana/grafana-app-sdk/routes"
	"github.com/grafana/grafana/pkg/plugins"
)

func cloneTokenAuth(auth *routes.ProxyTokenAuth) *routes.ProxyTokenAuth {
	if auth == nil {
		return nil
	}
	clone := *auth
	return &clone
}

// ProxyRouteFromOperation returns the plugin route an operation declared under
// specPath forwards with, or false when it declares none. specPath is relative
// to the proxy root. The route's path is
// rebuilt in the plugin proxy's pattern syntax, with its parameters renamed,
// since the proxy only reads what a final * matches.
func ProxyRouteFromOperation(specPath, method string, op *spec3.Operation) (*plugins.Route, bool, error) {
	target, ok, err := routes.ProxyTargetFromOperation(op)
	if !ok || err != nil {
		return nil, ok, err
	}
	routePath, err := proxyRoutePath(specPath)
	if err != nil {
		return nil, true, err
	}
	route := &plugins.Route{
		Path:         routePath,
		Method:       method,
		ReqRole:      target.ReqRole,
		ReqAction:    target.ReqAction,
		URL:          target.URL,
		URLParams:    slices.Clone(target.URLParams),
		Headers:      slices.Clone(target.Headers),
		AuthType:     target.AuthType,
		TokenAuth:    cloneTokenAuth(target.TokenAuth),
		JwtTokenAuth: cloneTokenAuth(target.JwtTokenAuth),
		Body:         target.Body,
	}
	return route, true, nil
}

func proxyRoutePath(specPath string) (string, error) {
	segments := strings.Split(strings.TrimPrefix(specPath, "/"), "/")
	// The last parameter, before any trailing slash, as app-sdk reads a path.
	last := len(segments) - 1
	if last > 0 && segments[last] == "" {
		last--
	}
	for i, segment := range segments {
		if len(segment) < 2 || segment[0] != '{' || segment[len(segment)-1] != '}' {
			if strings.ContainsAny(segment, "{}:*") {
				return "", fmt.Errorf("unsupported segment %q in %s", segment, specPath)
			}
			continue
		}
		name := segment[1 : len(segment)-1]
		// app-sdk also matches the rest of the path with a last {path}.
		if strings.HasSuffix(name, ":*") || strings.HasSuffix(name, "...") || (name == "path" && i == last) {
			if i != last {
				return "", fmt.Errorf("only the last segment can match the rest of %s", specPath)
			}
			segments[i] = "*"
			segments = segments[:i+1] // the * matches a trailing slash too
			break
		}
		segments[i] = ":p" + strconv.Itoa(i)
	}
	return strings.Join(segments, "/"), nil
}

// WithoutProxyExtension returns a copy of props whose operations do not carry
// routes.ExtensionProxy, for publishing. The operations are copied
// because they are shared with the served routes.
func WithoutProxyExtension(props spec3.PathProps) spec3.PathProps {
	out := props
	for _, op := range []**spec3.Operation{
		&out.Get, &out.Head, &out.Delete, &out.Post,
		&out.Put, &out.Patch, &out.Trace, &out.Options,
	} {
		if *op == nil {
			continue
		}
		cp := **op
		var ext spec.Extensions
		for k, v := range cp.Extensions {
			if k == routes.ExtensionProxy {
				continue
			}
			if ext == nil {
				ext = spec.Extensions{}
			}
			ext[k] = v
		}
		cp.Extensions = ext
		*op = &cp
	}
	return out
}

func operationFor(props *spec3.PathProps, method string) **spec3.Operation {
	switch method {
	case http.MethodGet:
		return &props.Get
	case http.MethodHead:
		return &props.Head
	case http.MethodPost:
		return &props.Post
	case http.MethodPut:
		return &props.Put
	case http.MethodPatch:
		return &props.Patch
	case http.MethodDelete:
		return &props.Delete
	case http.MethodOptions:
		return &props.Options
	case http.MethodTrace:
		return &props.Trace
	}
	panic("unexpected method " + method)
}
