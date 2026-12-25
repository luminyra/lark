// Package wardtest is a fake of ward's gRPC UserService for tests: it serves
// the push targets set for each app's users to callers with the app's secret
// key, and records the tokens unregistered.
package wardtest

import (
	"context"
	"net"
	"slices"
	"sync"
	"testing"

	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Target is a push target that the fake serves.
type Target struct {
	SessionID, Provider, Token, Environment string
}

// Server serves ward's UserService on a local address.
type Server struct {
	userv1.UnimplementedUserServiceServer
	// Addr is the address to dial.
	Addr string

	keys map[string]string // secret key -> app

	mu           sync.Mutex
	targets      map[string][]Target // "<app>/<user>"
	missing      map[string]bool
	unregistered []string
	reads        map[string]int
}

// Start serves until the test ends, to callers with keys, by secret key the
// app each one is of. opts are those of its gRPC server, such as TLS.
func Start(t testing.TB, keys map[string]string, opts ...grpc.ServerOption) *Server {
	t.Helper()
	lis, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Addr: lis.Addr().String(), keys: keys, targets: map[string][]Target{}, missing: map[string]bool{}, reads: map[string]int{}}
	g := grpc.NewServer(opts...)
	userv1.RegisterUserServiceServer(g, s)
	go func() { _ = g.Serve(lis) }()
	t.Cleanup(g.Stop)
	return s
}

// Set sets the push targets of a user of app.
func (s *Server) Set(app, user string, targets ...Target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.targets[app+"/"+user] = targets
}

// Missing makes a user of app one that ward does not have.
func (s *Server) Missing(app, user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.missing[app+"/"+user] = true
}

// Unregistered returns the tokens unregistered, as "<app>/<provider>:<token>".
func (s *Server) Unregistered() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.unregistered)
}

// Reads returns how often the targets of a user of app were read.
func (s *Server) Reads(app, user string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads[app+"/"+user]
}

func (s *Server) app(ctx context.Context) (string, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	for _, v := range md.Get("authorization") {
		for key, app := range s.keys {
			if v == "Bearer "+key {
				return app, nil
			}
		}
	}
	return "", status.Error(codes.Unauthenticated, "no secret key")
}

// ListPushTargets serves the targets of a user.
func (s *Server) ListPushTargets(ctx context.Context, r *userv1.ListPushTargetsRequest) (*userv1.ListPushTargetsResponse, error) {
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	key := app + "/" + r.GetUserId()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads[key]++
	if s.missing[key] {
		return nil, status.Error(codes.NotFound, "no such user")
	}
	out := &userv1.ListPushTargetsResponse{}
	for _, t := range s.targets[key] {
		out.PushTargets = append(out.PushTargets, &userv1.PushTarget{SessionId: t.SessionID, Provider: t.Provider, Token: t.Token, Environment: t.Environment})
	}
	return out, nil
}

// UnregisterPushToken records the token.
func (s *Server) UnregisterPushToken(ctx context.Context, r *userv1.UnregisterPushTokenRequest) (*userv1.UnregisterPushTokenResponse, error) {
	app, err := s.app(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unregistered = append(s.unregistered, app+"/"+r.GetProvider()+":"+r.GetToken())
	return &userv1.UnregisterPushTokenResponse{}, nil
}
