package lark

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/seal/box"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// ErrNoIdentitySecret reports a call made with As by a client that has no
// IdentitySecret to sign it with.
var ErrNoIdentitySecret = errors.New("lark: As needs ClientConfig.IdentitySecret")

// ErrNoAdminKey reports a call of Admin by a client that has no AdminKey.
var ErrNoAdminKey = errors.New("lark: Admin needs ClientConfig.AdminKey")

// ClientConfig says how a backend reaches lark.
type ClientConfig struct {
	// Address is lark's gRPC address, its grpc.addr: host:port, or disc:///lark with a discoverer.
	Address string `toml:"address" json:"address" env:"ADDRESS" required:"true" usage:"lark's gRPC address, host:port or disc:///lark"`
	// IdentitySecret is one of lark's auth.gateway_secrets, base64 of at
	// least 32 bytes, with which the client signs the identity of the calls
	// made with As. Whoever holds it can act as any user of lark's apps:
	// keep it to trusted backends. Empty allows AsUser alone.
	IdentitySecret string `toml:"identity_secret" json:"identity_secret" env:"IDENTITY_SECRET" secret:"true" usage:"one of lark's auth.gateway_secrets, to call as any user with As"`
	// AdminKey is an admin key of one app, which lark admin-key made and
	// the app's admin_keys list, for the calls of Client.Admin. It acts for
	// the app, never for a user. Empty leaves Admin refusing every call.
	AdminKey string `toml:"admin_key" json:"admin_key" env:"ADMIN_KEY" secret:"true" usage:"an admin key of the app, for the AdminService"`
	// Issuer is written in Identity-Issuer of the calls made with As, such
	// as ward's issuer URL. Empty sends none.
	Issuer string `toml:"issuer" json:"issuer" env:"ISSUER" usage:"the issuer named in signed identities"`
	// Insecure connects without TLS, inside a private network only: access
	// tokens and signed identities are sent in the clear.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE" usage:"connect without TLS, inside a private network only"`
}

// Client calls lark over one connection. It is safe for concurrent use.
type Client struct {
	// Chat is lark's ChatService. Call it with a context from AsUser or
	// As.
	Chat chatv1.ChatServiceClient
	// Admin is lark's AdminService, for the app's trusted backend. Its
	// calls carry ClientConfig.AdminKey, whatever their context says.
	Admin chatv1.AdminServiceClient

	conn *grpc.ClientConn
}

// Dial returns a client of the lark that cfg names. It connects when first
// used. opts add to the connection, such as interceptors. Statuses come back
// as lark returned them.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	return Connect(cfg, rpc.ClientOptions{DialOptions: opts, TrustStatus: true})
}

// Connect returns a client of the lark that cfg names over a connection that
// github.com/luminyra/trans/rpc dials with opts. It connects when first
// used. cfg.Address may be disc:///lark when opts.Discoverer can resolve it,
// and opts carry the interceptors and stats handlers of the calls, such as
// those that github.com/luminyra/obs/oteltrans.Client returns. The calls
// use TLS, from opts.TLS when it is set, unless cfg.Insecure.
func Connect(cfg ClientConfig, opts rpc.ClientOptions) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("lark: Address is required")
	}
	var signer *pass.Signer
	if cfg.IdentitySecret != "" {
		secret, err := box.DecodeBase64(cfg.IdentitySecret)
		if err != nil {
			return nil, fmt.Errorf("lark: IdentitySecret: %w", err)
		}
		if signer, err = pass.NewSigner(pass.SignerConfig{Secret: secret}); err != nil {
			return nil, fmt.Errorf("lark: IdentitySecret: %w", err)
		}
	}
	conn, err := rpc.DialTLS(cfg.Address, cfg.Insecure, opts)
	if err != nil {
		return nil, err
	}
	return &Client{
		Chat:  chatv1.NewChatServiceClient(rpc.WithContext(conn, signed(signer, cfg.Issuer))),
		Admin: chatv1.NewAdminServiceClient(rpc.WithContext(conn, keyed(strings.TrimSpace(cfg.AdminKey)))),
		conn:  conn,
	}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// AsUser makes the calls of the context as the user of a ward access token,
// such as one a backend received from that user's client. It replaces
// an authorization the context already carries, such as an earlier AsUser:
// lark refuses a call with more than one.
func AsUser(ctx context.Context, accessToken string) context.Context {
	return rpc.WithBearer(ctx, accessToken)
}

// Caller is who the calls of a context made with As are made as.
type Caller struct {
	// App is the ward app, one that lark serves. Required.
	App string
	// User is the user's ID, or an agent's, as the messages it sends name
	// their sender. Required.
	User string
	// Session, Device and Platform describe the caller's sign-in and
	// device, and may be empty.
	Session, Device, Platform string
}

type callerKey struct{}

// As makes the calls of the context as caller, in Identity-* headers that
// the client signs with its IdentitySecret when it makes each call. lark
// takes them as it takes pier's and quay's.
func As(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

// signed returns the preparation of a ChatService call: it signs the caller
// of a context that As made, and leaves other contexts as they are.
func signed(signer *pass.Signer, issuer string) func(context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) {
		caller, ok := ctx.Value(callerKey{}).(Caller)
		if !ok {
			return ctx, nil
		}
		if signer == nil {
			return ctx, ErrNoIdentitySecret
		}
		if caller.App == "" || caller.User == "" {
			return ctx, errors.New("lark: As needs a caller with App and User")
		}
		headers := pass.MapCarrier{}
		err := signer.Write(headers, pass.Identity{
			Issuer: issuer, Subject: caller.User, App: caller.App, Session: caller.Session,
			Device: caller.Device, Platform: caller.Platform, AuthMethod: "service",
		})
		if err != nil {
			return ctx, fmt.Errorf("lark: %w", err)
		}
		md, _ := metadata.FromOutgoingContext(ctx)
		md = md.Copy()
		for k, v := range headers {
			md.Set(k, v)
		}
		return metadata.NewOutgoingContext(ctx, md), nil
	}
}

// keyed returns the preparation of an AdminService call: it carries key as
// its Bearer authorization, and no signed identity or other authorization.
func keyed(key string) func(context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) {
		if key == "" {
			return ctx, ErrNoAdminKey
		}
		md, _ := metadata.FromOutgoingContext(ctx)
		md = md.Copy()
		maps.DeleteFunc(md, func(k string, _ []string) bool { return strings.HasPrefix(k, "identity-") })
		return rpc.WithBearer(metadata.NewOutgoingContext(ctx, md), key), nil
	}
}
