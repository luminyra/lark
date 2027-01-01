package delivery

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/luminyra/beam"
	"github.com/luminyra/dove"
	"github.com/luminyra/lark/internal/adapter/ward"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestNotificationWording(t *testing.T) {
	p := newPush(&store{}, &cache{}, &sender{}, &unregisterer{}, nil)
	team, direct := chat.Conversation{Type: chat.Group, Name: "Team"}, chat.Conversation{Type: chat.Direct}
	zh := chat.NotificationSettings{Language: "zh-Hans-CN"}
	with := func(s chat.NotificationSettings, preview chat.NotificationPreview) chat.NotificationSettings {
		s.Preview = preview
		return s
	}
	text := chats.NotifyEvent{Kind: chat.Text, Preview: "hi"}
	mention := chats.NotifyEvent{Kind: chat.Text, Preview: "hi", Mentions: []string{"bob"}}
	for name, c := range map[string]struct {
		event       chats.NotifyEvent
		in          chat.Conversation
		sender      string
		settings    chat.NotificationSettings
		title, body string
	}{
		"image":                    {chats.NotifyEvent{Kind: chat.Image, FileName: "IMG_1.jpg"}, direct, "Ada", zh, "Ada", "[图片]"},
		"image with a caption":     {chats.NotifyEvent{Kind: chat.Image, Preview: "海边", FileName: "IMG_1.jpg"}, direct, "Ada", zh, "Ada", "[图片] 海边"},
		"file":                     {chats.NotifyEvent{Kind: chat.File, Preview: "看看", FileName: "报告.pdf"}, team, "Ada", zh, "Team", "Ada: [文件] 报告.pdf"},
		"file of an earlier event": {chats.NotifyEvent{Kind: chat.File}, direct, "Ada", zh, "Ada", "[文件]"},
		"voice":                    {chats.NotifyEvent{Kind: chat.Audio, FileName: "a.m4a"}, direct, "Ada", zh, "Ada", "[语音]"},
		"video":                    {chats.NotifyEvent{Kind: chat.Video, FileName: "a.mp4"}, direct, "Ada", zh, "Ada", "[视频]"},
		"custom":                   {chats.NotifyEvent{Kind: chat.Custom}, direct, "Ada", zh, "Ada", "[消息]"},
		"custom with a text":       {chats.NotifyEvent{Kind: chat.Custom, Preview: "card"}, direct, "Ada", zh, "Ada", "card"},
		"English":                  {chats.NotifyEvent{Kind: chat.File, FileName: "a.pdf"}, direct, "Ada", chat.NotificationSettings{Language: "en-GB"}, "Ada", "[File] a.pdf"},
		"Japanese":                 {chats.NotifyEvent{Kind: chat.Image}, direct, "Ada", chat.NotificationSettings{Language: "JA"}, "Ada", "[画像]"},
		"English voice":            {chats.NotifyEvent{Kind: chat.Audio}, direct, "Ada", chat.NotificationSettings{Language: "en"}, "Ada", "[Voice]"},
		"Japanese voice":           {chats.NotifyEvent{Kind: chat.Audio}, direct, "Ada", chat.NotificationSettings{Language: "ja"}, "Ada", "[音声]"},
		"no language":              {chats.NotifyEvent{Kind: chat.Image, Preview: "sea"}, direct, "Ada", chat.NotificationSettings{}, "Ada", "[I] sea"},
		"another language":         {chats.NotifyEvent{Kind: chat.Image}, direct, "Ada", chat.NotificationSettings{Language: "fr"}, "Ada", "[I]"},
		"mention":                  {mention, team, "Ada", zh, "Team", "[有人@我] Ada: hi"},
		"everyone":                 {chats.NotifyEvent{Kind: chat.Text, Preview: "hi", MentionAll: true}, team, "Ada", zh, "Team", "[有人@我] Ada: hi"},
		"sender alone":             {text, direct, "Ada", with(zh, chat.PreviewSender), "Ada", "发来一条消息"},
		"sender alone, group":      {mention, team, "Ada", with(zh, chat.PreviewSender), "Team", "[有人@我] Ada: 发来一条消息"},
		"hidden":                   {mention, team, "Ada", with(zh, chat.PreviewHidden), "新消息", ""},
		"no name":                  {chats.NotifyEvent{Kind: chat.Text, SenderID: "u-1", Preview: "hi"}, direct, "", zh, "新消息", "hi"},
		"no name, group":           {chats.NotifyEvent{Kind: chat.Text, SenderID: "u-1", Preview: "hi"}, team, "", zh, "Team", "hi"},
		"hidden when it was sent":  {chats.NotifyEvent{Kind: chat.Text}, direct, "Ada", zh, "Ada", "发来一条消息"},
	} {
		n := p.notification(c.event, c.in, c.sender, "bob", c.settings)
		if n.Title != c.title || n.Body != c.body || n.Sound != "default" {
			t.Errorf("%s: %q, %q, sound %q", name, n.Title, n.Body, n.Sound)
		}
	}
	if n := p.notification(text, direct, "Ada", "bob", chat.NotificationSettings{Silent: true}); n.Sound != "" || n.Body != "hi" {
		t.Errorf("silent: %+v", n)
	}
	for language, words := range languages {
		v := reflect.ValueOf(words)
		for i := range v.NumField() {
			if v.Field(i).String() == "" {
				t.Errorf("%s has no %s", language, v.Type().Field(i).Name)
			}
		}
	}
}

// Each recipient gets what their own settings say, which are read at once for
// all of them, and again before a retry.
func TestPushSettings(t *testing.T) {
	s := &store{
		conv: chat.Conversation{ID: 1, Type: chat.Group, Name: "Team"}, names: map[string]string{"a": "Ada", "machine_1": "Helper"},
		members: members("a", "machine_1", "unset", "zh", "mentions", "none", "people"),
		settings: map[string]chat.NotificationSettings{
			"zh": {Language: "zh", Silent: true}, "mentions": {Level: chat.NotifyMentions}, "none": {Level: chat.NotifyNone}, "people": {MuteMachines: true},
		},
	}
	c := &cache{targets: map[string][]ward.Target{}}
	for _, m := range s.members[2:] {
		c.targets[m.UserID] = []ward.Target{{Provider: "fcm", Token: m.UserID}}
	}
	b := &sender{}
	var staged []dove.Message
	p := newPush(s, c, b, &unregisterer{}, &staged)
	p.Machines = chat.Machines{chat.MachinePrefix}
	sent := func(e chats.NotifyEvent) []string {
		t.Helper()
		e.App, e.ConversationID, e.Seq = "app", 1, 2
		b.targets, b.sent, s.settingsCalls = nil, nil, 0
		if err := p.Publish(t.Context(), msg(t, TopicNotify, notice{NotifyEvent: e})); err != nil {
			t.Fatal(err)
		}
		if s.settingsCalls != 1 {
			t.Errorf("read settings %d times", s.settingsCalls)
		}
		var out []string
		for _, tg := range b.targets {
			out = append(out, tg.Token)
		}
		slices.Sort(out)
		return out
	}
	for name, tc := range map[string]struct {
		event chats.NotifyEvent
		want  []string
	}{
		"a person":  {chats.NotifyEvent{SenderID: "a", Kind: chat.Image}, []string{"people", "unset", "zh"}},
		"a machine": {chats.NotifyEvent{SenderID: "machine_1", Kind: chat.Image}, []string{"unset", "zh"}},
		"a machine mentions everyone": {
			chats.NotifyEvent{SenderID: "machine_1", Kind: chat.Image, MentionAll: true}, []string{"mentions", "people", "unset", "zh"},
		},
	} {
		if got := sent(tc.event); !slices.Equal(got, tc.want) {
			t.Errorf("%s: sent to %v, want %v", name, got, tc.want)
		}
	}
	sent(chats.NotifyEvent{SenderID: "a", Kind: chat.Image})
	var bodies []string
	for _, n := range b.sent {
		bodies = append(bodies, n.Body+"/"+n.Sound)
	}
	slices.Sort(bodies)
	if want := []string{"Ada: [I]/default", "Ada: [I]/default", "Ada: [图片]/"}; !slices.Equal(bodies, want) {
		t.Errorf("sent %q, want %q", bodies, want)
	}

	event := chats.NotifyEvent{App: "app", ConversationID: 1, Seq: 2, SenderID: "a", Kind: chat.Image}
	again := msg(t, TopicPushRetry, retry{Event: &event, App: "app", User: "unset", Target: beam.Target{Provider: "fcm", Token: "t"}, Attempt: 2, Notification: beam.Notification{Body: "old"}})
	s.settings["unset"] = chat.NotificationSettings{Language: "ja"}
	b.sent = nil
	if err := p.Publish(t.Context(), again); err != nil || len(b.sent) != 1 || b.sent[0].Body != "Ada: [画像]" {
		t.Errorf("a retry: %+v, %v", b.sent, err)
	}
	s.settings["unset"] = chat.NotificationSettings{Level: chat.NotifyNone}
	b.sent = nil
	if err := p.Publish(t.Context(), again); err != nil || len(b.sent) != 0 {
		t.Errorf("a retry for who wants none: %+v, %v", b.sent, err)
	}
	s.settingsErr = errDown
	if err := p.Publish(t.Context(), again); !errors.Is(err, errDown) {
		t.Errorf("a retry without the settings: %v", err)
	}
}

// With NotifyMentions, a group whose only person is the recipient is as direct
// as a direct conversation, at once and before a retry.
func TestPushToTheOnlyPerson(t *testing.T) {
	mentions := chat.NotificationSettings{Level: chat.NotifyMentions}
	quiet := chat.NotificationSettings{Level: chat.NotifyMentions, MuteMachines: true}
	large := []string{"bob"}
	for i := range 300 {
		large = append(large, fmt.Sprint("u", i))
	}
	large = append(large, "machine_1")
	for name, tc := range map[string]struct {
		members  []string
		settings chat.NotificationSettings
		muted    bool
		want     int
	}{
		"a machine":                     {[]string{"bob", "machine_1"}, mentions, false, 1},
		"machines":                      {[]string{"machine_1", "bob", "machine_2", "agent:x"}, mentions, false, 1},
		"another person and a machine":  {[]string{"bob", "ada", "machine_1"}, mentions, false, 0},
		"a large group":                 {large, mentions, false, 0},
		"a machine, without machines":   {[]string{"bob", "machine_1"}, quiet, false, 0},
		"a machine, none at all":        {[]string{"bob", "machine_1"}, chat.NotificationSettings{Level: chat.NotifyNone}, false, 0},
		"a machine, conversation muted": {[]string{"bob", "machine_1"}, mentions, true, 0},
	} {
		s := &store{
			conv: chat.Conversation{ID: 1, Type: chat.Group, Name: "Team"}, members: members(tc.members...),
			settings: map[string]chat.NotificationSettings{"bob": tc.settings},
		}
		for i := range s.members {
			s.members[i].Muted = tc.muted
		}
		b := &sender{}
		var staged []dove.Message
		p := newPush(s, &cache{targets: map[string][]ward.Target{"bob": {{Provider: "fcm", Token: "t"}}}}, b, &unregisterer{}, &staged)
		p.Machines = chat.Machines{chat.MachinePrefix, "agent:"}
		event := chats.NotifyEvent{App: "app", ConversationID: 1, Seq: 2, SenderID: "machine_1", Kind: chat.Text, Preview: "done"}
		for what, m := range map[string]dove.Message{
			"at once": msg(t, TopicNotify, notice{NotifyEvent: event}),
			"a retry": msg(t, TopicPushRetry, retry{Event: &event, App: "app", User: "bob", Target: beam.Target{Provider: "fcm", Token: "t"}, Attempt: 2}),
		} {
			b.targets = nil
			if err := p.Publish(t.Context(), m); err != nil {
				t.Fatal(err)
			}
			got := 0
			for _, tg := range b.targets {
				if tg.Token == "t" {
					got++
				}
			}
			if got != tc.want {
				t.Errorf("%s, %s: sent %d, want %d", name, what, got, tc.want)
			}
		}
	}
}
