// Package features provides shared setup code for connecting to remote
// OpenFeature-compatible feature flag providers over OFREP
// (OpenFeature Remote Evaluation Protocol), such as go-feature-flag.
//
// The Multi-tenant Feature Flag service (MTFF, features.grafana.app) and its
// token exchange helpers are deprecated and will be removed. Connect to an
// OFREP provider directly instead.
//
// # Connecting to an OFREP provider
//
//	// Create an HTTP client for the provider.
//	httpClient, err := features.CreateHTTPClient(features.HTTPClientOptions{
//		Timeout:   10 * time.Second,
//		CacheTTL:  time.Minute,
//		UserAgent: "my-service",
//	})
//	if err != nil {
//		return err
//	}
//
//	// Initialize OpenFeature with the OFREP provider.
//	providerURL, err := url.Parse("http://go-feature-flag:1031")
//	if err != nil {
//		return fmt.Errorf("failed to parse provider URL: %w", err)
//	}
//
//	config := features.OpenFeatureConfig{
//		URL:          providerURL,
//		HTTPClient:   httpClient,
//		TargetingKey: "stacks-123",
//		ContextAttrs: map[string]any{
//			"cluster": "cluster-1",
//			"region":  "us-east-1",
//		},
//	}
//
//	if err := features.InitOpenFeature(config); err != nil {
//		return err
//	}
//
//	// Use OpenFeature client.
//	client := openfeature.NewDefaultClient()
//	enabled, err := client.BooleanValue(
//		context.Background(),
//		"myFeatureFlag",
//		false,
//		openfeature.TransactionContext(ctx),
//	)
package features
