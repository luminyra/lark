// Command lark is the message service of an instant messaging platform.
//
//	lark -config lark.toml        serve
//	lark check -config lark.toml  validate the configuration and exit
//	lark keygen                   print a new key for [secrets]
//	lark import OLD.toml [-yes] [-config lark.toml]
//	                              move the apps of an old configuration file to
//	                              the database, once; without -yes only say what
//	lark user delete APP [ID...] [-yes] [-config lark.toml]
//	                              find the users whom ward deleted without lark
//	                              hearing of it, and with -yes delete what lark
//	                              keeps of them
//	lark version                  print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/luminyra/lark/internal/lark"
	"github.com/luminyra/seal/safe"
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
	case "keygen":
		_, err := fmt.Fprintln(stdout, safe.GenerateKey())
		return err
	case "import":
		return lark.Import(ctx, args[1:], lark.Options{Version: srv.Version(), Lookup: lookup}, stdout)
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
	if _, err := lark.Load(args, lookup, stdout); err != nil {
		return err
	}
	_, err := fmt.Fprintln(stdout, "configuration ok")
	return err
}
