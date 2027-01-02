package rpc

import (
	"context"
	"net/http"
	"strings"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans/rpc/mw"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// TokenFirst refuses a request with a body whose caller is nobody before it
// reads any of the body: the gateway reads it whole before the call, and only
// that checks the caller, so that anyone could hold a connection for as long
// as a body may take. Every method of lark needs a caller. The console's have
// their own, and check the token of an operator. refuse answers with an error,
// as the gateway does.
func TokenFirst(auth Auth, refuse func(http.ResponseWriter, *http.Request, error), next http.Handler) http.Handler {
	// The very check of the calls, for the same answers.
	check, _ := mw.ServerChain(mw.Authenticate(auth.Authenticate))
	method := &grpc.UnaryServerInfo{FullMethod: chatv1.ChatService_SendMessage_FullMethodName}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength == 0 || strings.HasPrefix(r.URL.Path, "/v1/admin/") {
			next.ServeHTTP(w, r)
			return
		}
		md := metadata.MD{}
		for name, values := range r.Header {
			if name == "Authorization" || strings.HasPrefix(name, pass.Prefix) {
				md[strings.ToLower(name)] = values
			}
		}
		for _, c := range check {
			if _, err := c(metadata.NewIncomingContext(r.Context(), md), nil, method, func(context.Context, any) (any, error) { return nil, nil }); err != nil {
				// What is left of the body is not waited for. The server reads
				// it before it closes the connection, unless its time is up.
				w.Header().Set("Connection", "close")
				refuse(w, r, err)
				_ = http.NewResponseController(w).SetReadDeadline(time.Now())
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
