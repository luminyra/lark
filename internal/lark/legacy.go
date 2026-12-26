package lark

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/beam/platforms"
	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/errs"
	"github.com/luminyra/ioc"
	"github.com/luminyra/lark/internal/adapter/persistence/migrations"
	"github.com/luminyra/lark/internal/adapter/providers"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
)

// What a configuration file held before the apps moved to the database. Only
// lark import reads it.

type legacyConfig struct {
	Apps   []legacyApp `toml:"apps"`
	Groups struct {
		MaxMembers           int  `toml:"max_members" env:"MAX_MEMBERS" default:"1000"`
		MembersCanAdd        bool `toml:"members_can_add" env:"MEMBERS_CAN_ADD" default:"true"`
		MembersCanMentionAll bool `toml:"members_can_mention_all" env:"MEMBERS_CAN_MENTION_ALL"`
		ReadReceipts         bool `toml:"read_receipts" env:"READ_RECEIPTS"`
	} `toml:"groups" env:"GROUPS"`
	Messages struct {
		RecallWindow     time.Duration `toml:"recall_window" env:"RECALL_WINDOW" default:"2m"`
		EditWindow       time.Duration `toml:"edit_window" env:"EDIT_WINDOW" default:"24h"`
		ModeratorsRecall bool          `toml:"moderators_recall" env:"MODERATORS_RECALL" default:"true"`
		StrictMentions   bool          `toml:"strict_mentions" env:"STRICT_MENTIONS"`
	} `toml:"messages" env:"MESSAGES"`
	Reactions struct {
		Enabled    bool `toml:"enabled" env:"ENABLED"`
		MaxPerUser int  `toml:"max_per_user" env:"MAX_PER_USER" default:"10"`
		MaxEmojis  int  `toml:"max_emojis" env:"MAX_EMOJIS" default:"50"`
	} `toml:"reactions" env:"REACTIONS"`
	Reports struct {
		Kinds         []string      `toml:"kinds" env:"KINDS" default:"spam,harassment,hate,violence,sexual,illegal,other"`
		CopyRetention time.Duration `toml:"copy_retention" env:"COPY_RETENTION" default:"2160h"`
	} `toml:"reports" env:"REPORTS"`
	Filter legacyFilter `toml:"filter" env:"FILTER"`
	Push   struct {
		HidePreviews bool `toml:"hide_previews" env:"HIDE_PREVIEWS"`
	} `toml:"push" env:"PUSH"`
}

// legacyVariables are the environment variables that set what moved.
var legacyVariables = []string{
	"LARK_GROUPS_MAX_MEMBERS", "LARK_GROUPS_MEMBERS_CAN_ADD", "LARK_GROUPS_MEMBERS_CAN_MENTION_ALL", "LARK_GROUPS_READ_RECEIPTS",
	"LARK_MESSAGES_RECALL_WINDOW", "LARK_MESSAGES_EDIT_WINDOW", "LARK_MESSAGES_MODERATORS_RECALL", "LARK_MESSAGES_STRICT_MENTIONS",
	"LARK_REACTIONS_ENABLED", "LARK_REACTIONS_MAX_PER_USER", "LARK_REACTIONS_MAX_EMOJIS",
	"LARK_REPORTS_KINDS", "LARK_REPORTS_COPY_RETENTION", "LARK_FILTER_MODE", "LARK_FILTER_WORDS", "LARK_FILTER_RELOAD", "LARK_PUSH_HIDE_PREVIEWS",
}

// legacySections are the settings that moved, by section. Those of apps, and a
// nil list, are all of the section.
var legacySections = map[string][]string{
	"groups":    {"max_members", "members_can_add", "members_can_mention_all", "read_receipts"},
	"messages":  {"recall_window", "edit_window", "moderators_recall", "strict_mentions"},
	"reactions": nil, "reports": nil, "filter": nil, "push": {"hide_previews"},
}

type legacyApp struct {
	ID                 string           `toml:"id"`
	Name               string           `toml:"name"`
	SecretKey          string           `toml:"secret_key"`
	Push               platforms.Config `toml:"push"`
	DirectAccess       string           `toml:"direct_access"`
	DirectReadReceipts *bool            `toml:"direct_read_receipts"`
	GroupAdditions     string           `toml:"group_additions"`
	Reports            bool             `toml:"reports"`
	AdminKeys          []legacyKey      `toml:"admin_keys"`
}

type legacyKey struct {
	Name string `toml:"name"`
	ID   string `toml:"id"`
	Hash string `toml:"hash"`
}

type legacyFilter struct {
	Mode   string        `toml:"mode" env:"MODE" default:"off"`
	Words  []string      `toml:"words" env:"WORDS"`
	Reload time.Duration `toml:"reload" env:"RELOAD" default:"1m"`
}

// readLegacy reads what moved out of a configuration file, whose other settings
// are none of its business, as lark did: with each ${VAR} replaced, and with the
// variables LARK_... over it. set names those of them that are set.
func readLegacy(path string, lookup func(string) (string, bool), environ []string) (cfg legacyConfig, set []string, err error) {
	if cfg, err = conf.Load[legacyConfig](conf.File(path, conf.Expand(decodeLegacy, lookup))); err != nil {
		return cfg, nil, err
	}
	// One at a time, to name those that cannot be read, and not their values.
	var bad []string
	for _, name := range legacyVariables {
		if _, ok := lookup(name); !ok {
			if _, ok := lookup(name + "_FILE"); !ok {
				continue
			}
		}
		set = append(set, name)
		only := func(key string) (string, bool) {
			if key != name && key != name+"_FILE" {
				return "", false
			}
			return lookup(key)
		}
		if conf.Lookup("LARK", only)(&cfg) != nil {
			bad = append(bad, name)
		}
	}
	for _, x := range environ {
		name, _, _ := strings.Cut(x, "=")
		for _, section := range []string{"LARK_APPS", "LARK_REACTIONS_", "LARK_REPORTS_", "LARK_FILTER_"} {
			if strings.HasPrefix(name, section) && !slices.Contains(legacyVariables, strings.TrimSuffix(name, "_FILE")) {
				bad = append(bad, name)
			}
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return cfg, nil, fmt.Errorf("these environment variables cannot be read, or are none of lark's: %s; correct or unset them", strings.Join(slices.Compact(bad), ", "))
	}
	if len(cfg.Apps) == 0 {
		return cfg, nil, fmt.Errorf("%s has no [[apps]]: there is nothing to import", path)
	}
	return cfg, set, nil
}

// decodeLegacy decodes the settings of a document that moved.
func decodeLegacy(data []byte, v any) error {
	var all map[string]any
	if err := toml.Unmarshal(data, &all); err != nil {
		return err
	}
	keep := func(from map[string]any, names ...string) map[string]any {
		out := maps.Clone(from)
		maps.DeleteFunc(out, func(name string, _ any) bool { return !slices.Contains(names, name) })
		return out
	}
	moved := keep(all, append(slices.Collect(maps.Keys(legacySections)), "apps")...)
	for section, names := range legacySections {
		if table, ok := moved[section].(map[string]any); ok && names != nil {
			moved[section] = keep(table, names...)
		}
	}
	data, err := toml.Marshal(moved)
	if err != nil {
		return err
	}
	return toml.Unmarshal(data, v)
}

// movedApp is an app as it goes into the database.
type movedApp struct {
	settings.App
	name, wardKey  string
	keys           []legacyKey
	push           bool // whether it has push services.
	plain, secrets map[string]string
	filter         *settings.Filter
}

// rules returns the rules that all apps shared.
func (c legacyConfig) rules() chats.Rules {
	return chats.Rules{
		GroupReceipts: c.Groups.ReadReceipts,
		Groups: chat.GroupRules{
			MaxMembers: c.Groups.MaxMembers, MembersCanAdd: c.Groups.MembersCanAdd, MembersCanMentionAll: c.Groups.MembersCanMentionAll,
		},
		GroupRates:   settings.DefaultGroupRates, // there were none
		RecallWindow: c.Messages.RecallWindow, EditWindow: c.Messages.EditWindow,
		ModeratorsRecall: c.Messages.ModeratorsRecall, StrictMentions: c.Messages.StrictMentions,
		Reactions:    chats.ReactionRules{Enabled: c.Reactions.Enabled, MaxPerUser: c.Reactions.MaxPerUser, MaxEmojis: c.Reactions.MaxEmojis},
		Reports:      chats.ReportRules{Kinds: c.Reports.Kinds, CopyRetention: c.Reports.CopyRetention},
		HidePreviews: c.Push.HidePreviews,
	}
}

// move turns the old configuration into what the database holds. dir is where
// the paths of its word lists start from. Every problem is reported, without a
// secret.
func (c legacyConfig) move(known *providers.Providers, dir string) ([]movedApp, error) {
	var problems []error
	words, err := c.Filter.read(dir)
	if err != nil {
		problems = append(problems, fmt.Errorf("filter: %s", public(err)))
	}
	seen, used := map[string]bool{}, map[string]bool{}
	var out []movedApp
	for i, a := range c.Apps {
		problem := func(field string, err error) {
			if err != nil {
				problems = append(problems, fmt.Errorf("apps[%d].%s: %s", i, field, public(err)))
			}
		}
		if seen[a.ID] {
			problem("id", errors.New("is listed twice"))
		}
		seen[a.ID] = true
		problem("id", settings.CreateApp{App: a.ID}.Validate())
		x := movedApp{ID: a.ID, Enabled: true, Rules: c.rules(), name: a.Name, wardKey: a.SecretKey, keys: a.AdminKeys}
		x.Reports.Enabled, x.DirectReceipts = a.Reports, a.DirectReadReceipts == nil || *a.DirectReadReceipts
		switch a.DirectAccess {
		case "", "open":
		case "restricted":
			x.DirectAccess = chat.AccessRestricted
		default:
			problem("direct_access", errors.New("must be open or restricted"))
		}
		switch a.GroupAdditions {
		case "", "open":
		case "admin":
			// Members add nobody then, whatever groups.members_can_add said.
			x.AdminAdditions, x.Groups.MembersCanAdd = true, false
		default:
			problem("group_additions", errors.New("must be open or admin"))
		}
		problem("rules", settings.Check(x.Rules))
		problem("secret_key", settings.SetWardKey{App: a.ID, Key: a.SecretKey}.Validate())
		for j, k := range a.AdminKeys {
			field := at("admin_keys", j)
			problem(field, settings.CreateKey{App: a.ID, Name: k.Name}.Validate())
			if b, err := hex.DecodeString(k.Hash); err != nil || len(b) != sha256.Size {
				problem(field+".hash", errors.New("must be the hex SHA-256 that lark admin-key printed"))
			}
			digest := strings.ToLower(k.Hash)
			if used[digest] {
				problem(field, errors.New("is used twice"))
			}
			used[digest] = true
		}
		if len(a.AdminKeys) > settings.MaxKeys {
			problem("admin_keys", fmt.Errorf("must be at most %d", settings.MaxKeys))
		}
		if a.Push.Configured() {
			x.push = true
			x.plain, x.secrets = stored.Flatten(a.Push)
			values := maps.Clone(x.plain)
			maps.Copy(values, x.secrets)
			problem("push", known.Check(values))
		}
		if words != nil {
			x.filter = &settings.Filter{App: a.ID, Mode: words.Mode, Words: words.Words}
		}
		out = append(out, x)
	}
	return out, errors.Join(problems...)
}

// read reads the word lists into one, nil when the filter was off and had none.
func (f legacyFilter) read(dir string) (*settings.SaveFilter, error) {
	mode := settings.Mode(cmp.Or(f.Mode, string(settings.Off)))
	if mode == settings.Off && len(f.Words) == 0 {
		return nil, nil
	}
	var all strings.Builder
	for _, pattern := range f.Words {
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(dir, pattern)
		}
		names, err := filepath.Glob(pattern)
		if err != nil || len(names) == 0 {
			return nil, fmt.Errorf("%s names no file here; run this where the word lists are", pattern)
		}
		for _, name := range names {
			raw, err := os.ReadFile(name) //nolint:gosec // the operator names the file.
			if err != nil {
				return nil, err
			}
			// A section starts anew, so that one of the file before does not go on.
			category := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
			if category == "allow" {
				category = "words" // else its words would be let through.
			}
			_, _ = fmt.Fprintf(&all, "[%s]\n%s\n", category, strings.TrimPrefix(string(raw), "\uFEFF"))
		}
	}
	c := settings.SaveFilter{Mode: mode, Words: all.String()}
	return &c, c.Validate()
}

// public returns the message of err for people.
func public(err error) string {
	if message, ok := errs.Public.Outer(err); ok {
		return message
	}
	return err.Error()
}

// describe says what is moved, without a secret.
func (x movedApp) describe(out io.Writer) {
	_, _ = fmt.Fprintf(out, "app %s\n", x.ID)
	if x.name != "" && x.name != x.ID {
		_, _ = fmt.Fprintf(out, "  name       %q is left out: lark shows what ward calls the app\n", x.name)
	}
	push, words := "none", "none"
	if x.push {
		var services []string
		for name := range maps.Keys(x.secrets) {
			service, _, _ := strings.Cut(name, ".")
			services = append(services, service)
		}
		slices.Sort(services)
		push = strings.Join(slices.Compact(services), ", ")
	}
	if x.filter != nil {
		words = fmt.Sprintf("%s, %d bytes", x.filter.Mode, len(x.filter.Words))
	}
	yes := func(on bool) string { return map[bool]string{true: "on", false: "off"}[on] }
	for _, line := range [][2]string{
		{"keys", fmt.Sprint(len(x.keys))}, {"ward key", map[bool]string{true: "yes", false: "none"}[x.wardKey != ""]},
		{"reactions", yes(x.Reactions.Enabled)}, {"reports", yes(x.Reports.Enabled)}, {"push", push}, {"word list", words},
	} {
		_, _ = fmt.Fprintf(out, "  %-10s %s\n", line[0], line[1])
	}
}

// store writes x in the transaction of ctx, which made the revision.
func (x movedApp) store(ctx context.Context, s *settings.Service, revision int64) error {
	a := x.App
	a.Revision = revision
	if err := a.SealWardKey(s.Secrets, x.wardKey); err != nil {
		return err
	}
	if _, err := s.AddApp(ctx, a); err != nil {
		return err
	}
	for _, k := range x.keys {
		// Only the hash was kept, so there is no end of the key to show.
		if _, err := s.AddKey(ctx, a.ID, k.Name, strings.ToLower(k.Hash), "ID "+k.ID); err != nil {
			return err
		}
	}
	if x.push {
		fields := slices.Sorted(maps.Keys(x.plain))
		fields = append(fields, slices.Sorted(maps.Keys(x.secrets))...)
		if _, err := s.PutPush(ctx, settings.Push{App: a.ID, Enabled: true, Revision: revision}, x.plain, x.secrets, fields); err != nil {
			return err
		}
	}
	if x.filter != nil {
		f := *x.filter
		f.Revision = revision
		if _, err := s.PutFilter(ctx, f, []string{"mode", "words"}); err != nil {
			return err
		}
	}
	return nil
}

const importUsage = "usage: lark import OLD.toml [-yes] [-config lark.toml]"

// Import moves the apps of an old configuration file into the database that the
// new one names, once. Without -yes it says what it would move and writes
// nothing. args are what follows "lark import".
func Import(ctx context.Context, args []string, o Options, stdout io.Writer) (err error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return srv.UsageError(errors.New(importUsage))
	}
	path, rest := args[0], args[1:]
	yes := func(arg string) bool { return arg == "-yes" || arg == "--yes" }
	write := slices.ContainsFunc(rest, yes)
	rest = slices.DeleteFunc(slices.Clone(rest), yes)
	lookup, environ := o.Lookup, []string(nil)
	if lookup == nil {
		lookup, environ = os.LookupEnv, os.Environ()
	}
	old, set, err := readLegacy(path, lookup, environ)
	if err != nil {
		return srv.UsageError(fmt.Errorf("lark import: %w", err))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	watched, err := WatchConfig(rest, o.Lookup, out)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("lark import: the new configuration, with [secrets] and without what moved to the database: %w", err)
	}
	// A command is over before a collector would see it, and must not fail
	// because there is none.
	watched.Get().Telemetry = telemetry.Config{}
	cfg := *watched.Get()
	cfg.Log.Level = slog.LevelWarn
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)
	c := ioc.New()
	Register(c, watched, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	known, err := c.Resolve[*providers.Providers]()
	if err != nil {
		return err
	}
	all, err := old.move(known, ".")
	if err != nil {
		return srv.UsageError(fmt.Errorf("lark import: %w", err))
	}
	for _, x := range all {
		x.describe(stdout)
	}
	if len(set) > 0 {
		_, _ = fmt.Fprintf(stdout, "note: read from the environment too, where they do nothing from now on; unset them: %s\n", strings.Join(set, ", "))
	}
	if cfg.Console.App == "" && slices.ContainsFunc(all, func(x movedApp) bool { return x.Reports.Enabled }) {
		return srv.UsageError(errors.New("lark import: an app has reports, which nobody can read without console.app in the new configuration"))
	}
	if cfg.Ward.Address == "" && slices.ContainsFunc(all, func(x movedApp) bool { return x.push }) {
		return srv.UsageError(errors.New("lark import: an app has push services, for which lark needs ward.address in the new configuration"))
	}
	service, err := c.Resolve[*settings.Service]()
	if err != nil {
		return err
	}
	db, err := c.Resolve[*cask.DB]()
	if err != nil {
		return err
	}
	absent := func(ctx context.Context) error {
		have, err := service.Store.Apps(ctx)
		if err != nil {
			return fmt.Errorf("read the apps in the database: %w", err)
		}
		if len(have) > 0 {
			return srv.UsageError(errors.New("the database has apps already; an import is done once, and changes are made through the operators' API"))
		}
		return nil
	}
	if !write {
		if fresh, err := empty(ctx, db); err != nil || fresh {
			if err != nil {
				return fmt.Errorf("lark import: %w", err)
			}
		} else if err := absent(ctx); err != nil {
			return fmt.Errorf("lark import: %w", err)
		}
		_, _ = fmt.Fprintln(stdout, "nothing was written; run this again with -yes to import")
		return nil
	}
	if err := db.Migrate(ctx, migrations.FS); err != nil {
		return err
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.SystemActor("import")})
	if err := db.Tx(ctx, func(ctx context.Context) error {
		revision, err := service.Store.Touch(ctx)
		if err != nil {
			return err
		}
		if err := absent(ctx); err != nil {
			return err
		}
		for _, x := range all {
			if err := x.store(ctx, service, revision); err != nil {
				return fmt.Errorf("app %s: %s", x.ID, public(err))
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("lark import: nothing was written: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "imported %d apps\n", len(all))
	return nil
}

// empty reports whether lark never ran on the database.
func empty(ctx context.Context, db *cask.DB) (bool, error) {
	return db.Get[bool](ctx, "SELECT to_regclass('settings_revision') IS NULL")
}
