package lark

import (
	"context"
	"log/slog"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/live"
	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/adapter/providers"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/otelwrit"
)

// layers are the outermost layers of every command.
func layers(c *ioc.Container) []writ.Layer {
	return []writ.Layer{
		otelwrit.Middleware(c.Need[*telemetry.Instruments](), otelwrit.RefusedWhen(chats.Refused)),
		writ.Log(c.Need[*slog.Logger](), writ.RefusedWhen(chats.Refused)),
	}
}

// registerSettings adds what the apps need: the use cases that change them in
// the database, and the settings in use.
func registerSettings(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*safe.Keyring, error) {
		cfg := c.Need[Config]()
		keys, err := cfg.keyring()
		if err != nil {
			return nil, srv.UsageError(err)
		}
		return keys, nil
	})
	c.Provide(func(c *ioc.Container) (*providers.Providers, error) {
		return providers.New(c.Need[Config]().Push.AllowNetworks)
	})
	c.Provide(func(c *ioc.Container) (*live.Settings, error) {
		known := c.Need[*providers.Providers]()
		return live.New(live.Config{
			Source: c.Need[*persistence.Store]().Settings(), Secrets: c.Need[*safe.Keyring](),
			Open: func(values map[string]string) (delivery.Sender, error) {
				router, err := known.Open(values)
				if err != nil {
					return nil, err
				}
				return router, nil
			},
			ConsoleApp: c.Need[Config]().Console.App, Logger: c.Need[*slog.Logger](),
		}), nil
	})
	c.Provide(func(c *ioc.Container) (delivery.Senders, error) {
		if s := c.Need[Options]().Senders; s != nil {
			return s, nil
		}
		return c.Need[*live.Settings](), nil
	})
	c.Provide(func(c *ioc.Container) (*apps.Directory, error) {
		d := &apps.Directory{URL: c.Need[Config]().Auth.wardOrigin()}
		if id := c.Need[membership]().identity; id != nil {
			d.Client = id.HTTPClient("ward")
		}
		return d, nil
	})
	c.Provide(func(c *ioc.Container) (*settings.Service, error) {
		return &settings.Service{
			Store: c.Need[*persistence.Store]().Settings(), Secrets: c.Need[*safe.Keyring](), Providers: c.Need[*providers.Providers](),
			Ward: c.Need[*apps.Directory](), ConsoleApp: c.Need[Config]().Console.App, Changed: c.Need[*live.Settings]().Changed,
			Audit: c.Need[*wake.Recorder](), Layers: layers(c), Commit: writ.Transaction(c.Need[*cask.DB]()),
		}, nil
	})
}

// loadSettings seals again what an earlier key sealed, and reads the settings
// for the first time.
func loadSettings(ctx context.Context, store persistence.Settings, keys *safe.Keyring, use *live.Settings, logger *slog.Logger) error {
	sealed, lost, err := store.Reseal(ctx, keys)
	switch {
	case err != nil:
		return err
	case lost > 0:
		logger.ErrorContext(ctx, "stored secrets cannot be opened with the keys of [secrets]; put the key that sealed them in secrets.previous, or enter them again",
			slog.Int("count", lost))
	default:
		logger.InfoContext(ctx, "every stored secret is sealed with the current key")
	}
	if sealed > 0 {
		logger.InfoContext(ctx, "sealed the stored secrets with the current key", slog.Int("count", sealed))
	}
	return use.Refresh(ctx)
}
