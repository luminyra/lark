// Command lark is the message service of an instant messaging platform.
//
//	lark -config lark.toml        serve
//	lark check -config lark.toml  validate the configuration and exit
//	lark version                  print the version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/luminyra/lark/internal/lark"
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
	case "version":
		_, err := fmt.Fprintln(stdout, version())
		return err
	}
	return lark.Run(ctx, args, lark.Options{Version: version(), Lookup: lookup})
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

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "devel"
}
