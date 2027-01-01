package rpc

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/luminyra/dock/httptools"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// operatorPrefix begins the methods of lark.admin.v1.AdminService, which only
// operators call.
const operatorPrefix = "/lark.admin.v1.AdminService/"

var (
	errNotOperator = ErrorDomain.Error(trans.PermissionDenied, "LARK_FORBIDDEN", "You need one of the console's roles, which ward gives.")
	errNoSettings  = ErrorDomain.Error(trans.PermissionDenied, "LARK_FORBIDDEN", "Changing settings needs one of the console's settings roles, which you do not have.")
	errViewerOnly  = ErrorDomain.Error(trans.PermissionDenied, "LARK_FORBIDDEN", "You may only look. This needs one of the console's admin roles.")
)

// viewerMethods are the methods that a viewer may call: those that change
// nothing and show nothing of what a message says, and settingsMethods those
// that change how lark serves apps, which need a role of their own. Any other
// method, a new one included, needs an admin.
var viewerMethods = map[string]bool{
	"GetOperator": true, "ListApps": true, "GetOverview": true, "ListGroups": true, "GetGroup": true, "ListGroupMembers": true,
	"ListReports": true, "GetReport": true, "GetUser": true, "ListUserGroups": true, "ListAuditEvents": true,
	"GetApp": true, "ListAppKeys": true, "GetPush": true, "GetWordList": true,
}

var settingsMethods = map[string]bool{
	"CreateApp": true, "UpdateApp": true, "SetWardKey": true, "DeleteApp": true, "CreateAppKey": true, "RevokeAppKey": true,
	"SavePush": true, "DeletePush": true, "SaveWordList": true,
}

// Operators authenticates the people who use the console: by ward's access
// tokens of the console's app, and by nothing else.
type Operators struct {
	// Verifier checks access tokens of the console's app. It has no gateway
	// secrets, so that a gateway's signed headers do not make an operator.
	Verifier *ward.Verifier
	// AdminRoles are the roles in that app that let someone act on groups,
	// members and reports, SettingsRoles those that let them change settings,
	// and ViewerRoles those that only let them read, as the others do too.
	AdminRoles, SettingsRoles, ViewerRoles []string
}

// operator is who is calling.
type operator struct {
	ID, Name string
	// Admin says that they may act on groups, members and reports, and
	// Settings that they may change settings.
	Admin, Settings bool
}

type operatorKey struct{}

func operatorOf(ctx context.Context) operator {
	op, _ := ctx.Value(operatorKey{}).(operator)
	return op
}

// authorize lets an operator through to a method that their roles allow, and
// gives the audit log their address and MCP client. A machine is no operator.
func (o *Operators) authorize(ctx context.Context, method string) (context.Context, error) {
	id, ok := ward.UserFromContext(ctx)
	if !ok {
		return ctx, errNotOperator
	}
	op := operator{ID: id.UserID, Name: id.DisplayName(), Admin: id.HasRole(o.AdminRoles...), Settings: id.HasRole(o.SettingsRoles...)}
	method = strings.TrimPrefix(method, operatorPrefix)
	switch {
	case !op.Admin && !op.Settings && !id.HasRole(o.ViewerRoles...):
		return ctx, errNotOperator
	case viewerMethods[method]:
	case settingsMethods[method]:
		if !op.Settings {
			return ctx, errNoSettings
		}
	case !op.Admin:
		return ctx, errViewerOnly
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.UserActor(op.ID), Client: wake.Client{IP: mw.PeerIP(ctx), UserAgent: mcpClient(ctx)}})
	return context.WithValue(ctx, operatorKey{}, op), nil
}

// mcpClient is what the audit log has of the client of a call that came over
// MCP: "mcp" and the client's name for itself. It is empty for any other call.
func mcpClient(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	if !slices.Contains(md.Get(httptools.HeaderVia), "mcp") {
		return ""
	}
	return strings.TrimSpace("mcp " + strings.Join(md.Get(httptools.HeaderClient), " "))
}

// middleware authenticates and authorizes the operators' calls.
func (o *Operators) middleware(logger *slog.Logger) []mw.Server {
	roles := mw.Server{Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		ctx, err := o.authorize(ctx, info.FullMethod)
		if err != nil {
			return nil, err
		}
		return next(ctx, req)
	}}
	return []mw.Server{mw.Authenticate(o.Verifier.Authenticate), mw.Log(logger, mw.LogConfig{}), roles, mw.MapErrors(toPublic)}
}
