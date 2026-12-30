package admin_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	"github.com/luminyra/lark/sdk/go/admin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type server struct {
	adminv1.UnimplementedAdminServiceServer
}

func (server) ListApps(ctx context.Context, _ *adminv1.ListAppsRequest) (*adminv1.ListAppsResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if !slices.Equal(md.Get("trace-id"), []string{"trace"}) || len(md.Get("identity-user")) != 0 {
		return nil, status.Error(codes.InvalidArgument, "unexpected operator metadata")
	}
	switch auth := md.Get("authorization"); {
	case slices.Equal(auth, []string{"Bearer header.operator.signature"}):
		return &adminv1.ListAppsResponse{}, nil
	case slices.Equal(auth, []string{"Bearer header.viewer.signature"}):
		return nil, status.Error(codes.PermissionDenied, "missing role")
	default:
		return nil, status.Error(codes.Unauthenticated, "unexpected token")
	}
}

func TestOperatorIsolation(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	s := grpc.NewServer()
	adminv1.RegisterAdminServiceServer(s, server{})
	go s.Serve(listener)
	defer s.Stop()
	c, err := admin.Dial(admin.ClientConfig{Address: "passthrough:///test", Insecure: true},
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer header.old.signature",
		"identity-user", "app-user", "trace-id", "trace")
	req := &adminv1.ListAppsRequest{}
	if _, err := c.Admin.ListApps(ctx, req); !errors.Is(err, admin.ErrOperatorToken) {
		t.Fatalf("inherited authorization: %v", err)
	}
	op := admin.AsOperator(ctx, "header.operator.signature")
	viewer := admin.AsOperator(op, "header.viewer.signature")
	if _, err := c.Admin.ListApps(viewer, req); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("operator status: %v", err)
	}
	if _, err := c.Admin.ListApps(op, req); err != nil {
		t.Fatal(err)
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	if !slices.Equal(md.Get("authorization"), []string{"Bearer header.old.signature"}) || len(md.Get("identity-user")) != 1 {
		t.Fatal("changed the original metadata")
	}
}

func TestInvalidCredentials(t *testing.T) {
	if strings.Contains(fmt.Sprint(admin.AsOperator(t.Context(), "header.private.signature")), "header.private.signature") {
		t.Fatal("context formatting exposed the credential")
	}
	if _, err := admin.Dial(admin.ClientConfig{}); err == nil {
		t.Fatal("accepted missing address")
	}
	c, err := admin.Dial(admin.ClientConfig{Address: "passthrough:///test"},
		grpc.WithUnaryInterceptor(func(context.Context, string, any, any, *grpc.ClientConn, grpc.UnaryInvoker, ...grpc.CallOption) error {
			t.Fatal("attempted an RPC with invalid credentials")
			return nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, token := range []string{"", "Bearer a.b.c", "a.b.c\n", "lark_sk_app", "a..c"} {
		ctx := admin.AsOperator(t.Context(), token)
		if _, err := c.Admin.ListApps(ctx, &adminv1.ListAppsRequest{}); !errors.Is(err, admin.ErrOperatorToken) {
			t.Fatalf("expected ErrOperatorToken, got %v", err)
		}
	}
}
