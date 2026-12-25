package lark

import (
	"context"
	"io"
	"testing"

	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf/conftest"
)

// No secret of the configuration shows in the log or in an error, whether it
// is right, malformed or of the wrong type.
func TestHidesSecrets(t *testing.T) {
	noVars := func(string) (string, bool) { return "", false }
	program, _ := Program(noVars)
	conftest.HidesSecrets(t, conftest.Secrets[Config]{
		Program: program,
		Encode:  toml.Marshal,
		Config: `
http.addr = "127.0.0.1:0"
grpc.addr = "127.0.0.1:0"
internal.addr = "127.0.0.1:0"
auth = { issuer = "https://ward.test", gateway_secrets = ["BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="] }
ward = { address = "127.0.0.1:1", webhook = { secrets = ["whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"], app_secrets.app-1 = ["whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"] } }
database.url = "postgres://lark:hunter2@127.0.0.1:1/lark"
nats.url = "nats://nats:hunter2@127.0.0.1:1"

[[apps]]
id = "app-1"
secret_key = "sk_1"
`,
		Run: func(ctx context.Context, args []string, out io.Writer) error {
			return Run(ctx, args, Options{Log: out, Lookup: noVars})
		},
	})
}
