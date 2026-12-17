package v3

import (
	"context"
	"crypto/sha256"
	"time"

	authnlib "github.com/grafana/authlib/authn"
)

// NewLocalPolicyExchanger returns a token exchanger that signs tokens for
// policy in this process, as the local token exchange endpoint does for a
// plugin process. It is for apps Grafana runs in its own process, which have
// no access policy token to send to the endpoint.
//
// A token is reused for the exact same request, for at most half its lifetime
// and never past the subject token's expiry, as LocalTokenExchanger does.
// Requests with an asserted subject, a lifetime or restricted permissions are
// signed afresh.
func NewLocalPolicyExchanger(policy LocalAccessPolicy) (authnlib.TokenExchanger, error) {
	e, err := sharedLocalExchanger()
	if err != nil {
		return nil, err
	}
	return &localPolicyExchanger{
		signer: e,
		policy: policy,
		tokens: localTokenCache{tokens: map[[sha256.Size]byte]cachedLocalToken{}},
	}, nil
}

type localPolicyExchanger struct {
	signer *localExchanger
	policy LocalAccessPolicy
	// tokens holds this policy's tokens only: the cache key does not name the
	// policy.
	tokens localTokenCache
}

// Exchange implements [authnlib.TokenExchanger].
func (p *localPolicyExchanger) Exchange(ctx context.Context, req authnlib.TokenExchangeRequest) (*authnlib.TokenExchangeResponse, error) {
	now := time.Now()
	cacheable := req.Subject == nil && req.ExpiresIn == nil && len(req.RestrictedDelegatedPermissions) == 0
	var key [sha256.Size]byte
	if cacheable {
		key = localTokenKey(req)
		if token, ok := p.tokens.get(key, now); ok {
			return &authnlib.TokenExchangeResponse{Token: token}, nil
		}
	}
	token, err := p.signer.signForPolicy(ctx, p.policy, req)
	if err != nil {
		return nil, err
	}
	if cacheable {
		reuseUntil := now.Add(localTokenReuse)
		if req.SubjectToken != "" {
			// signForPolicy has verified the subject token.
			_, expiry, err := actorFromSubjectToken(req.SubjectToken)
			if err != nil {
				return &authnlib.TokenExchangeResponse{Token: token}, nil
			}
			if !expiry.IsZero() && expiry.Before(reuseUntil) {
				reuseUntil = expiry
			}
		}
		p.tokens.add(key, cachedLocalToken{token: token, reuseUntil: reuseUntil}, now)
	}
	return &authnlib.TokenExchangeResponse{Token: token}, nil
}
