package authn

import (
	"context"
	"sync"
)

type principalContextKey struct{}

func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(Principal)
	return principal, ok
}

// PrincipalSink lets a middleware that runs before authentication (for example
// the request logger) learn the principal that an inner middleware validates.
type PrincipalSink struct {
	mu        sync.Mutex
	principal Principal
	set       bool
}

func (s *PrincipalSink) Set(principal Principal) {
	s.mu.Lock()
	s.principal = principal
	s.set = true
	s.mu.Unlock()
}

func (s *PrincipalSink) Get() (Principal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.principal, s.set
}

type principalSinkKey struct{}

func WithPrincipalSink(ctx context.Context, sink *PrincipalSink) context.Context {
	return context.WithValue(ctx, principalSinkKey{}, sink)
}

func PrincipalSinkFromContext(ctx context.Context) (*PrincipalSink, bool) {
	sink, ok := ctx.Value(principalSinkKey{}).(*PrincipalSink)
	return sink, ok && sink != nil
}
