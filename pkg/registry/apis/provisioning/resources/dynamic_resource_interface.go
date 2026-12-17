package resources

//go:generate mockery --srcpkg k8s.io/client-go/dynamic --name ResourceInterface --structname MockDynamicResourceInterface --output . --outpkg resources --filename dynamic_resource_interface_mock.go --with-expecter
