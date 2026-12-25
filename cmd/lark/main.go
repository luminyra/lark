// Command lark is the message service of an instant messaging platform.
//
//	lark -config lark.toml        serve
//	lark check -config lark.toml  validate the configuration and exit
//	lark admin-key -name backend  make an admin key for apps[].admin_keys
//	lark user delete APP [ID...] [-yes] [-config lark.toml]
//	                              find the users whom ward deleted without lark
//	                              hearing of it, and with -yes delete what lark
//	                              keeps of them
//	lark version                  print the version
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/luminyra/lark/internal/lark"
	"github.com/luminyra/lark/internal/port/rpc"
	"github.com/luminyra/seal"
	"github.com/luminyra/srv"
)

func main() {
	srv.Main(func(ctx context.Context) error { return run(ctx, os.Args[1:], os.Stdout, nil) })
}

func run(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "check":
		return check(args[1:], stdout, lookup)
	case "admin-key":
		return adminKey(args[1:], stdout)
	case "user":
		if len(args) < 2 || args[1] != "delete" {
			return srv.UsageError(errors.New("usage: lark user delete APP [ID...] [-yes] [-config lark.toml]"))
		}
		return lark.DeleteUsers(ctx, args[2:], lark.Options{Version: srv.Version(), Lookup: lookup}, stdout)
	case "version":
		_, err := fmt.Fprintln(stdout, srv.Version())
		return err
	}
	return lark.Run(ctx, args, lark.Options{Version: srv.Version(), Lookup: lookup})
}

func check(args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	cfg, err := lark.Load(args, lookup, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "configuration ok: %d apps\n", len(cfg.Apps))
	return err
}

// adminKey prints a new admin key, to hand to the backend once, and the
// record that the app's admin_keys keep instead of it.
func adminKey(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("admin-key", flag.ContinueOnError)
	flags.SetOutput(stdout)
	name := flags.String("name", "", "whose key it is, such as the backend's name")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *name == "" || strings.ContainsAny(*name, "\"\n") {
		return srv.UsageError(errors.New("admin-key: -name is required, without quotes or line breaks"))
	}
	key, record, err := seal.GenerateAPIKey(rpc.AdminKeyPrefix)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, `# The key, for the backend alone. lark keeps only its hash.
%s

# Add the record to the app's admin_keys:
admin_keys = [{ name = %q, id = %q, hash = %q }]
`, key, *name, record.ID, hex.EncodeToString(record.Hash[:]))
	return err
}
