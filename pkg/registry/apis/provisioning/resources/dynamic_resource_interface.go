package resources

import "k8s.io/client-go/dynamic"

// DynamicResourceInterface exists so mockery can generate a mock of the client-go
// interface. Mockery cannot load the client-go package directly.
//
//go:generate mockery --name DynamicResourceInterface --structname MockDynamicResourceInterface --inpackage --filename dynamic_resource_interface_mock.go --with-expecter
type DynamicResourceInterface interface {
	dynamic.ResourceInterface
}
