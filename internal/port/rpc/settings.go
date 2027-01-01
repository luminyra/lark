package rpc

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/luminyra/conf/stored"
	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
	"github.com/luminyra/lark/internal/adapter/wire"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
	ward "github.com/luminyra/ward/sdk/go"
)

// The methods of AdminService about the apps, their keys, push services
// and word lists. None of them returns a secret, but for CreateAppKey the key that it
// made.

// InUse tells which settings are in use, as *live.Settings does.
type InUse interface {
	InUse(app string) (settings.App, bool)
	PushProblem(app string) error
	PushWaits(app string) bool
	FilterProblem(app string) error
}

// problem says in English why settings are not in use, without a value of them.
func problem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, stored.ErrSealed):
		return "The secrets cannot be opened with the keys of [secrets] in lark's configuration. Enter them again."
	case errors.Is(err, chat.ErrInvalid):
		return "The stored settings are not valid for this version of lark. Save them again."
	}
	return "The stored settings cannot be read. Save them again."
}

// inUse returns a with the rules that lark uses in place of those that it
// cannot read, from which an operator goes on who saves it anew. Without any it
// has none.
func (s *ConsoleServer) inUse(a settings.App) settings.App {
	if a.Problem != nil {
		if now, ok := s.Live.InUse(a.ID); ok {
			a.Rules = now.Rules
		}
	}
	return a
}

func (s *ConsoleServer) view(a settings.App, p ward.AppProfile) *adminv1.App {
	out := &adminv1.App{AppId: a.ID, Name: p.Name, IconUrl: p.IconURL, Enabled: a.Enabled, Reports: a.Enabled && a.Reports.Enabled, ReportKinds: a.Reports.Kinds, Problem: problem(a.Problem)}
	if a.Problem != nil {
		_, inUse := s.Live.InUse(a.ID)
		out.Stopped = !inUse
	}
	return out
}

func (s *ConsoleServer) ListApps(ctx context.Context, _ *adminv1.ListAppsRequest) (*adminv1.ListAppsResponse, error) {
	apps, err := s.Settings.Apps(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(apps))
	for i, a := range apps {
		ids[i], apps[i] = a.ID, s.inUse(a)
	}
	profiles := s.Settings.Profiles(ctx, ids...)
	return &adminv1.ListAppsResponse{Apps: each(apps, func(a settings.App) *adminv1.App { return s.view(a, profiles[a.ID]) })}, nil
}

func (s *ConsoleServer) appSettings(ctx context.Context, a settings.App, err error) (*adminv1.AppSettings, error) {
	if err != nil {
		return nil, err
	}
	a = s.inUse(a)
	out := &adminv1.AppSettings{
		App: s.view(a, s.Settings.Profiles(ctx, a.ID)[a.ID]), Revision: a.Revision, Rules: rulesOf(a.Rules), WardKeyHint: a.WardKeyHint,
		CreateTime: wire.Timestamp(a.CreateTime), UpdateTime: wire.Timestamp(a.UpdateTime),
		DefaultLimits: defaultLimits(s.Defaults),
	}
	if _, err := a.OpenWardKey(s.Settings.Secrets); err != nil {
		out.WardKeyProblem = problem(err)
	}
	return out, nil
}

func rulesOf(r chats.Rules) *adminv1.AppRules {
	additions := adminv1.GroupAdditions_GROUP_ADDITIONS_ADMINS
	switch {
	case r.AdminAdditions:
		additions = adminv1.GroupAdditions_GROUP_ADDITIONS_BACKEND
	case r.Groups.MembersCanAdd:
		additions = adminv1.GroupAdditions_GROUP_ADDITIONS_MEMBERS
	}
	return &adminv1.AppRules{
		RestrictedDirectAccess: r.DirectAccess == chat.AccessRestricted, DirectReadReceipts: r.DirectReceipts, GroupReadReceipts: r.GroupReceipts,
		GroupAdditions: additions, MembersCanMentionAll: r.Groups.MembersCanMentionAll, MaxGroupMembers: wire.Count(r.Groups.MaxMembers),
		GroupRates:     &adminv1.GroupRates{Created: wire.Count(r.GroupRates.Created), Added: wire.Count(r.GroupRates.Added)},
		StrictMentions: r.StrictMentions, RecallWindowSeconds: int64(r.RecallWindow / time.Second), EditWindowSeconds: int64(r.EditWindow / time.Second),
		ModeratorsRecall: r.ModeratorsRecall,
		Reactions:        &adminv1.ReactionRules{Enabled: r.Reactions.Enabled, MaxPerUser: wire.Count(r.Reactions.MaxPerUser), MaxEmojis: wire.Count(r.Reactions.MaxEmojis)},
		ReportsEnabled:   r.Reports.Enabled, ReportKinds: r.Reports.Kinds, ReportCopyRetentionSeconds: int64(r.Reports.CopyRetention / time.Second),
		HidePreviews: r.HidePreviews, Limits: limitsOf(r.Limits),
	}
}

func rateOf(r *chats.Rate) *adminv1.Rate {
	if r == nil {
		return nil
	}
	// A part of a second, which the configuration may have, counts as one.
	return &adminv1.Rate{Max: wire.Count(r.Max), WindowSeconds: int64((r.Window + time.Second - 1) / time.Second)}
}

func limitsOf(l chats.LimitRules) *adminv1.UserLimits {
	out := &adminv1.UserLimits{
		SendRate: rateOf(l.Send), TypingRate: rateOf(l.Typing), SearchRate: rateOf(l.Search), ReportRate: rateOf(l.Report),
		DailyUploads: l.DailyUploads, DailyUploadBytes: l.DailyBytes,
	}
	if l.MaxMentions != nil {
		out.MaxMentions = new(wire.Count(*l.MaxMentions))
	}
	return out
}

func defaultLimits(l chats.UserLimits) *adminv1.UserLimits {
	return limitsOf(chats.LimitRules{
		Send: &l.Send, Typing: &l.Typing, Search: &l.Search, Report: &l.Report,
		DailyUploads: &l.Uploads.Uploads, DailyBytes: &l.Uploads.Bytes, MaxMentions: &l.MaxMentions,
	})
}

func limitRules(x *adminv1.UserLimits) chats.LimitRules {
	if x == nil {
		return chats.LimitRules{}
	}
	rate := func(r *adminv1.Rate) *chats.Rate {
		if r == nil {
			return nil
		}
		return &chats.Rate{Max: int(r.GetMax()), Window: seconds(r.GetWindowSeconds())}
	}
	out := chats.LimitRules{
		Send: rate(x.GetSendRate()), Typing: rate(x.GetTypingRate()), Search: rate(x.GetSearchRate()), Report: rate(x.GetReportRate()),
		DailyUploads: x.DailyUploads, DailyBytes: x.DailyUploadBytes,
	}
	if x.MaxMentions != nil {
		out.MaxMentions = new(int(x.GetMaxMentions()))
	}
	return out
}

// seconds returns the time that a request gives in seconds, or a negative one,
// which no rule may be, when there is no such time.
func seconds(n int64) time.Duration {
	if n < 0 || n > math.MaxInt64/int64(time.Second) {
		return -1
	}
	return time.Duration(n) * time.Second
}

func (s *ConsoleServer) GetApp(ctx context.Context, r *adminv1.GetAppRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.App(ctx, r.GetAppId())
	return s.appSettings(ctx, a, err)
}

func (s *ConsoleServer) CreateApp(ctx context.Context, r *adminv1.CreateAppRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.CreateApp(ctx, settings.CreateApp{App: r.GetAppId()})
	return s.appSettings(ctx, a, err)
}

func (s *ConsoleServer) UpdateApp(ctx context.Context, r *adminv1.UpdateAppRequest) (*adminv1.AppSettings, error) {
	x := r.GetRules()
	c := settings.UpdateApp{App: r.GetAppId(), Revision: r.GetRevision(), Enabled: r.GetEnabled(),
		DirectReceipts: x.GetDirectReadReceipts(), GroupReceipts: x.GetGroupReadReceipts(),
		Groups:         chat.GroupRules{MaxMembers: int(x.GetMaxGroupMembers()), MembersCanMentionAll: x.GetMembersCanMentionAll()},
		StrictMentions: x.GetStrictMentions(), RecallWindow: seconds(x.GetRecallWindowSeconds()), EditWindow: seconds(x.GetEditWindowSeconds()),
		ModeratorsRecall: x.GetModeratorsRecall(),
		Reactions: chats.ReactionRules{
			Enabled: x.GetReactions().GetEnabled(), MaxPerUser: int(x.GetReactions().GetMaxPerUser()), MaxEmojis: int(x.GetReactions().GetMaxEmojis()),
		},
		Reports:      chats.ReportRules{Enabled: x.GetReportsEnabled(), Kinds: x.GetReportKinds(), CopyRetention: seconds(x.GetReportCopyRetentionSeconds())},
		HidePreviews: x.GetHidePreviews(), GroupRates: settings.DefaultGroupRates, Limits: limitRules(x.GetLimits()),
	}
	if g := x.GetGroupRates(); g != nil {
		c.GroupRates = chats.GroupRates{Created: int(g.GetCreated()), Added: int(g.GetAdded())}
	}
	if x.GetRestrictedDirectAccess() {
		c.DirectAccess = chat.AccessRestricted
	}
	switch x.GetGroupAdditions() {
	case adminv1.GroupAdditions_GROUP_ADDITIONS_MEMBERS:
		c.Groups.MembersCanAdd = true
	case adminv1.GroupAdditions_GROUP_ADDITIONS_ADMINS:
	case adminv1.GroupAdditions_GROUP_ADDITIONS_BACKEND:
		c.AdminAdditions = true
	default:
		return nil, chat.Invalid("group_additions", "group_additions: must be members, admins or backend")
	}
	a, err := s.Settings.UpdateApp(ctx, c)
	return s.appSettings(ctx, a, err)
}

func (s *ConsoleServer) SetWardKey(ctx context.Context, r *adminv1.SetWardKeyRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.SetWardKey(ctx, settings.SetWardKey{App: r.GetAppId(), Key: r.GetKey()})
	return s.appSettings(ctx, a, err)
}

func (s *ConsoleServer) DeleteApp(ctx context.Context, r *adminv1.DeleteAppRequest) (*adminv1.DeleteAppResponse, error) {
	return &adminv1.DeleteAppResponse{}, s.Settings.DeleteApp(ctx, r.GetAppId())
}

// each turns every one of list into its message.
func each[T, M any](list []T, message func(T) M) []M {
	out := make([]M, len(list))
	for i, x := range list {
		out[i] = message(x)
	}
	return out
}

func keyOf(k settings.Key) *adminv1.AppKey {
	return &adminv1.AppKey{KeyId: k.ID, Name: k.Name, Hint: k.Hint, CreateTime: wire.Timestamp(k.CreateTime), CreatedBy: k.CreatedBy}
}

func (s *ConsoleServer) ListAppKeys(ctx context.Context, r *adminv1.ListAppKeysRequest) (*adminv1.ListAppKeysResponse, error) {
	keys, err := s.Settings.Keys(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	return &adminv1.ListAppKeysResponse{Keys: each(keys, keyOf)}, nil
}

func (s *ConsoleServer) CreateAppKey(ctx context.Context, r *adminv1.CreateAppKeyRequest) (*adminv1.CreateAppKeyResponse, error) {
	k, err := s.Settings.CreateKey(ctx, settings.CreateKey{App: r.GetAppId(), Name: r.GetName()})
	if err != nil {
		return nil, err
	}
	return &adminv1.CreateAppKeyResponse{Key: keyOf(k.Key), Secret: k.Secret}, nil
}

func (s *ConsoleServer) RevokeAppKey(ctx context.Context, r *adminv1.RevokeAppKeyRequest) (*adminv1.RevokeAppKeyResponse, error) {
	return &adminv1.RevokeAppKeyResponse{}, s.Settings.RevokeKey(ctx, r.GetAppId(), r.GetKeyId())
}

func (s *ConsoleServer) push(p settings.Push, err error) (*adminv1.PushSettings, error) {
	if err != nil {
		return nil, err
	}
	out := &adminv1.PushSettings{Enabled: p.Enabled, Revision: p.Revision, Settings: p.Plain, SecretHints: p.Hints, UpdateTime: wire.Timestamp(p.UpdateTime)}
	switch _, sealed := p.Secrets(s.Settings.Secrets, p.Binding()); {
	case p.Problem != nil:
		out.Problem = problem(p.Problem)
	case sealed != nil: // also of one that is turned off.
		out.Problem = problem(sealed)
	default:
		out.Problem = problem(s.Live.PushProblem(p.App))
	}
	if out.Waiting = s.Live.PushWaits(p.App); out.Waiting {
		out.MaxWaitSeconds = int64(s.MaxPushWait / time.Second)
		if out.Problem == "" {
			out.Problem = "The app's key at ward cannot be opened with the keys of [secrets] in lark's configuration, so push tokens cannot be read. Set it again."
		}
	}
	return out, nil
}

func (s *ConsoleServer) GetPush(ctx context.Context, r *adminv1.GetPushRequest) (*adminv1.PushSettings, error) {
	return s.push(s.Settings.Push(ctx, r.GetAppId()))
}

func (s *ConsoleServer) SavePush(ctx context.Context, r *adminv1.SavePushRequest) (*adminv1.PushSettings, error) {
	return s.push(s.Settings.SavePush(ctx, settings.SavePush{
		App: r.GetAppId(), Revision: r.GetRevision(), Enabled: r.GetEnabled(),
		Plain: r.GetSettings(), Secrets: r.GetSecrets(), Keep: r.GetKeepSecrets(),
	}))
}

func (s *ConsoleServer) DeletePush(ctx context.Context, r *adminv1.DeletePushRequest) (*adminv1.DeletePushResponse, error) {
	return &adminv1.DeletePushResponse{}, s.Settings.DeletePush(ctx, r.GetAppId())
}

var modes = map[settings.Mode]adminv1.WordListMode{
	settings.Off: adminv1.WordListMode_WORD_LIST_MODE_OFF, settings.Mask: adminv1.WordListMode_WORD_LIST_MODE_MASK,
	settings.Reject: adminv1.WordListMode_WORD_LIST_MODE_REJECT,
}

func (s *ConsoleServer) wordList(f settings.Filter, err error) (*adminv1.WordList, error) {
	if err != nil {
		return nil, err
	}
	return &adminv1.WordList{Mode: modes[f.Mode], Words: f.Words, Revision: f.Revision, Problem: problem(s.Live.FilterProblem(f.App)), UpdateTime: wire.Timestamp(f.UpdateTime)}, nil
}

func (s *ConsoleServer) GetWordList(ctx context.Context, r *adminv1.GetWordListRequest) (*adminv1.WordList, error) {
	return s.wordList(s.Settings.Filter(ctx, r.GetAppId()))
}

func (s *ConsoleServer) SaveWordList(ctx context.Context, r *adminv1.SaveWordListRequest) (*adminv1.WordList, error) {
	c := settings.SaveFilter{App: r.GetAppId(), Revision: r.GetRevision(), Words: r.GetWords()}
	for mode, wire := range modes {
		if wire == r.GetMode() {
			c.Mode = mode
		}
	}
	return s.wordList(s.Settings.SaveFilter(ctx, c))
}
