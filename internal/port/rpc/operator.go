package rpc

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc"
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
// gives the audit log their address. A machine is no operator.
func (o *Operators) authorize(ctx context.Context, method string) (context.Context, error) {
	id, ok := ward.FromContext(ctx)
	if !ok || id.UserID == "" || id.IsMachine() {
		return ctx, errNotOperator
	}
	op := operator{ID: id.UserID, Name: id.Username, Admin: id.HasRole(o.AdminRoles...), Settings: id.HasRole(o.SettingsRoles...)}
	if op.Name == "" {
		op.Name = id.Email
	}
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
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.UserActor(op.ID), Client: wake.Client{IP: mw.PeerIP(ctx)}})
	return context.WithValue(ctx, operatorKey{}, op), nil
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

// split sends the operators' calls through operators, and all others through
// apps. A streaming call of an operator, of which there is none, is refused.
func split(operators, apps []mw.Server) mw.Server {
	operatorUnary, _ := mw.ServerChain(operators...)
	unary, stream := mw.ServerChain(apps...)
	return mw.Server{
		Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			chain := unary
			if strings.HasPrefix(info.FullMethod, operatorPrefix) {
				chain = operatorUnary
			}
			for _, step := range slices.Backward(chain) {
				after := next
				next = func(ctx context.Context, req any) (any, error) { return step(ctx, req, info, after) }
			}
			return next(ctx, req)
		},
		Stream: func(impl any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			if strings.HasPrefix(info.FullMethod, operatorPrefix) {
				return errNotOperator
			}
			for _, step := range slices.Backward(stream) {
				after := next
				next = func(impl any, ss grpc.ServerStream) error { return step(impl, ss, info, after) }
			}
			return next(impl, ss)
		},
	}
}
