package inline

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"

	"github.com/fullstorydev/grpchan"
	authnlib "github.com/grafana/authlib/authn"
	"github.com/grafana/authlib/types"
	"github.com/grafana/grafana-app-sdk/logging"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/grafana/grafana-app-sdk/resource"
	inlinev1beta1 "github.com/grafana/grafana/apps/secret/inline/v1beta1"
	secretv1beta1 "github.com/grafana/grafana/apps/secret/pkg/apis/secret/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/apis/common/v0alpha1"
	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
)

type GRPCInlineClient struct {
	conn                       *grpc.ClientConn
	tracer                     trace.Tracer
	tokenExchanger             authnlib.TokenExchanger
	tokenExchangerNamespaceAll bool
}

var _ contracts.InlineSecureValueSupport = (*GRPCInlineClient)(nil)

type TLSConfig struct {
	UseTLS             bool
	CAFile             string
	ServerName         string
	InsecureSkipVerify bool
}

func NewGRPCInlineClient(
	tokenExchanger authnlib.TokenExchanger,
	tracer trace.Tracer,
	address string,
	tlsConfig TLSConfig,
	clientLoadBalancingEnabled bool,
	tokenExchangerNamespaceAll bool,
) (*GRPCInlineClient, error) {
	var opts []grpc.DialOption
	if tlsConfig.UseTLS {
		creds, err := createTLSCredentials(tlsConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to setup TLS: %w", err)
		}

		opts = append(opts, grpc.WithTransportCredentials(creds))
	} else {
		opts = append(opts, grpc.WithTransportCredentials(insecure.NewCredentials()))
	}

	opts = append(opts, grpc.WithStatsHandler(otelgrpc.NewClientHandler()))

	if clientLoadBalancingEnabled {
		// Use round_robin to balances requests more evenly over the available replicas.
		opts = append(opts, grpc.WithDefaultServiceConfig(`{"loadBalancingPolicy":"round_robin"}`))

		// Disable looking up service config from TXT DNS records.
		// This reduces the number of requests made to the DNS servers.
		opts = append(opts, grpc.WithDisableServiceConfig())
	}

	conn, err := grpc.NewClient(address, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to grpc server at %s: %w", address, err)
	}

	return &GRPCInlineClient{
		conn:                       conn,
		tracer:                     tracer,
		tokenExchanger:             tokenExchanger,
		tokenExchangerNamespaceAll: tokenExchangerNamespaceAll,
	}, nil
}

func createTLSCredentials(config TLSConfig) (credentials.TransportCredentials, error) {
	tlsConfig := &tls.Config{}

	if config.CAFile != "" {
		caCert, err := os.ReadFile(config.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA: %w", err)
		}

		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to append CA")
		}
		tlsConfig.RootCAs = caCertPool
	}

	if config.ServerName != "" {
		tlsConfig.ServerName = config.ServerName
	}

	if config.InsecureSkipVerify {
		tlsConfig.InsecureSkipVerify = true
	}

	return credentials.NewTLS(tlsConfig), nil
}

// Close will close the underlying gRPC connection. After it is closed, the client cannot be used anymore.
func (g *GRPCInlineClient) Close() error {
	if g.conn != nil {
		return g.conn.Close()
	}
	return nil
}

func (g *GRPCInlineClient) CanReference(ctx context.Context, owner v0alpha1.ObjectReference, names ...string) error {
	client, err := g.getClient(owner.Namespace, referenceSubjectToken(ctx))
	if err != nil {
		return err
	}

	req := &inlinev1beta1.CanReferenceRequest{
		Owner: toProtoObjectReference(owner),
		Names: names,
	}

	_, err = client.CanReference(ctx, req)
	return err
}

func (g *GRPCInlineClient) CreateInline(ctx context.Context, owner v0alpha1.ObjectReference, value resource.RawSecureValue, desc *string) (string, error) {
	client, err := g.getClient(owner.Namespace, noForwardSubjectToken)
	if err != nil {
		return "", err
	}

	if value.IsZero() {
		return "", fmt.Errorf("empty value provided for CreateInline")
	}

	req := &inlinev1beta1.CreateInlineRequest{
		Owner:       toProtoObjectReference(owner),
		Value:       value.DangerouslyExposeAndConsumeValue(),
		Description: desc,
	}

	resp, err := client.CreateInline(ctx, req)
	if err != nil {
		return "", err
	}

	return resp.GetName(), nil
}

func (g *GRPCInlineClient) DeleteWhenOwnedByResource(ctx context.Context, owner v0alpha1.ObjectReference, names ...string) error {
	client, err := g.getClient(owner.Namespace, noForwardSubjectToken)
	if err != nil {
		return err
	}

	req := &inlinev1beta1.DeleteWhenOwnedByResourceRequest{
		Owner: toProtoObjectReference(owner),
		Names: names,
	}

	_, err = client.DeleteWhenOwnedByResource(ctx, req)
	return err
}

func (g *GRPCInlineClient) Bind(ctx context.Context, owner v0alpha1.ObjectReference, names ...string) error {
	client, err := g.getClient(owner.Namespace, referenceSubjectToken(ctx))
	if err != nil {
		return err
	}

	_, err = client.Bind(ctx, &inlinev1beta1.BindRequest{
		Owner: toProtoObjectReference(owner),
		Names: names,
	})
	// The secrets service is deployed separately and may predate Bind; its values then stay reserved
	if status.Code(err) == codes.Unimplemented {
		return nil
	}
	return err
}

func toProtoObjectReference(owner v0alpha1.ObjectReference) *inlinev1beta1.ObjectReference {
	return &inlinev1beta1.ObjectReference{
		ApiGroup:   owner.APIGroup,
		ApiVersion: owner.APIVersion,
		Kind:       owner.Kind,
		Namespace:  owner.Namespace,
		Name:       owner.Name,
		Uid:        string(owner.UID),
	}
}

func (g *GRPCInlineClient) getClient(namespace, subjectToken string) (inlinev1beta1.InlineSecureValueServiceClient, error) {
	_, err := types.ParseNamespace(namespace)
	if err != nil {
		return nil, err
	}

	tokenExchangerNamespace := namespace
	// Forwarded callers must stay scoped to the resource's namespace.
	if g.tokenExchangerNamespaceAll && subjectToken == "" {
		tokenExchangerNamespace = "*"
	}

	tokenExchangerInterceptor := authnlib.NewGrpcClientInterceptor(
		g.tokenExchanger,
		authnlib.WithClientInterceptorTracer(g.tracer),
		authnlib.WithClientInterceptorNamespace(tokenExchangerNamespace),
		authnlib.WithClientInterceptorAudience([]string{secretv1beta1.APIGroup}),
		authnlib.WithClientInterceptorSubjectToken(subjectToken),
	)

	clientConn := grpchan.InterceptClientConn(
		g.conn,
		tokenExchangerInterceptor.UnaryClientInterceptor,
		tokenExchangerInterceptor.StreamClientInterceptor,
	)

	return inlinev1beta1.NewInlineSecureValueServiceClient(clientConn), nil
}

const noForwardSubjectToken = ""

func referenceSubjectToken(ctx context.Context) string {
	info, ok := types.AuthInfoFrom(ctx)
	if !ok || info == nil {
		return noForwardSubjectToken
	}

	accessToken := info.GetAccessToken()
	if types.IsIdentityType(info.GetIdentityType(), types.TypeAccessPolicy) {
		return accessToken
	}

	// Anything that is not a user, service account, or (previously checked) access policy, don't forward.
	if !types.IsIdentityType(info.GetIdentityType(), types.TypeUser, types.TypeServiceAccount) {
		return noForwardSubjectToken
	}

	// Preserve an existing actor chain.
	// A separate ID token may accompany an access token that only represents the service, so that access token cannot always be the subject.
	if parsed, err := authnlib.Parse(accessToken); err == nil {
		var claims authnlib.AccessTokenClaims
		// Authentication already verified the incoming token, the auth signer verifies it again on token exchange.
		if err := parsed.UnsafeClaimsWithoutVerification(&claims); err == nil && claims.IsOnBehalfOfUser() {
			return accessToken
		}
	}

	// Tokenless legacy/internal calls can still check ownership.
	// Without an ordinary securevalues:get grant, their service token cannot authorize shared references.
	idToken := info.GetIDToken()
	if idToken == "" {
		logging.FromContext(ctx).Debug(
			"secret grpc inline can reference found an empty id token for identity",
			"identity", info.GetUID(),
		)
	}
	return idToken
}
