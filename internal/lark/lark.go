// Package lark assembles and runs the lark process in an ioc container: its
// configuration, its adapters, the use cases and the servers, relays and
// workers that srv runs. It is the only package that knows every layer; the
// layers know nothing of ioc.
package lark

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/luminyra/conf"
	"github.com/luminyra/ioc"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
)

// Options are the parts of Run that a test or a main function chooses.
type Options struct {
	// Version is reported in telemetry.
	Version string
	// Log receives the log; nil means standard error.
	Log io.Writer
	// Lookup reads the environment; nil means os.LookupEnv.
	Lookup func(string) (string, bool)
	// Started, when set, is called once every listener accepts, with the
	// bound address of each: "http", "grpc" and "internal".
	Started func(map[string]net.Addr)
	// Senders, when set, replace the push services of the apps, such as
	// with fakes in tests.
	Senders delivery.Senders
	// AppSweep is how often to look for apps that ward deleted without lark
	// hearing of it. Zero is an hour; a test has less time.
	AppSweep time.Duration
}

// Run serves until ctx ends, reloading the configuration while it runs.
// args are the command-line arguments.
func Run(ctx context.Context, args []string, o Options) (err error) {
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	live, err := WatchConfig(args, o.Lookup, out)
	if err != nil {
		return err
	}
	cfg := *live.Get()
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)

	c := ioc.New()
	Register(c, live, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	service, err := c.Resolve[*Service]()
	if err != nil {
		return err
	}
	service.Watch(live)
	return service.Run(ctx)
}

// Register adds every part of lark to c. Nothing is built until a Resolve,
// usually of *Service.
func Register(c *ioc.Container, live *conf.Live[Config], o Options, logger *slog.Logger) {
	c.Supply(o)
	c.Supply(live)
	// The configuration lark started with: the sections tagged
	// reload:"restart" are read from it.
	c.Supply(*live.Get())
	c.Supply(baseLogger{logger})
	// Everything logs through the telemetry's handler, which also sends
	// records to the collector with telemetry.otlp_logs.
	c.Provide(func(c *ioc.Container) (*slog.Logger, error) {
		logger := slog.New(c.Need[*telemetry.Instruments]().LogHandler(logger.Handler()))
		slog.SetDefault(logger)
		return logger, nil
	})
	registerAdapters(c)
	registerSettings(c)
	registerUseCases(c)
	registerService(c)
}

// baseLogger is the logger before telemetry wraps it: the telemetry reports
// failed exports to it, so that they are not exported in turn.
type baseLogger struct{ *slog.Logger }
