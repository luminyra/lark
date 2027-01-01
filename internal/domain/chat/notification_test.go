package chat

import (
	"errors"
	"strings"
	"testing"
)

func TestNotificationSettingsWant(t *testing.T) {
	type message struct{ direct, mentioned, machine bool }
	group, direct, mention := message{}, message{direct: true}, message{mentioned: true}
	machine, machineDirect, machineMention := message{machine: true}, message{direct: true, machine: true}, message{mentioned: true, machine: true}
	all := []message{group, direct, mention, machine, machineDirect, machineMention}
	for name, c := range map[string]struct {
		settings NotificationSettings
		want     []bool
	}{
		"never set":                  {NotificationSettings{}, []bool{true, true, true, true, true, true}},
		"all":                        {NotificationSettings{Level: NotifyAll}, []bool{true, true, true, true, true, true}},
		"mentions":                   {NotificationSettings{Level: NotifyMentions}, []bool{false, true, true, false, true, true}},
		"none":                       {NotificationSettings{Level: NotifyNone}, []bool{false, false, false, false, false, false}},
		"without machines":           {NotificationSettings{MuteMachines: true}, []bool{true, true, true, false, false, true}},
		"mentions, without machines": {NotificationSettings{Level: NotifyMentions, MuteMachines: true}, []bool{false, true, true, false, false, true}},
	} {
		for i, m := range all {
			if got := c.settings.Wants(m.direct, m.mentioned, m.machine); got != c.want[i] {
				t.Errorf("%s: %+v: %v", name, m, got)
			}
		}
	}
}

func TestNotificationSettingsValidate(t *testing.T) {
	if s := (NotificationSettings{}).WithDefaults(); s != (NotificationSettings{Level: NotifyAll, Preview: PreviewFull}) || s.Validate() != nil {
		t.Errorf("defaults %+v, %v", s, s.Validate())
	}
	for _, language := range []string{"zh", "zh-Hans-CN", "en-US", "ja", "es-419", "en-u-ca-buddhist"} {
		if err := (NotificationSettings{Language: language}).WithDefaults().Validate(); err != nil {
			t.Errorf("%s: %v", language, err)
		}
	}
	for _, s := range []NotificationSettings{
		{Level: 4}, {Level: -1}, {Preview: 4}, {Preview: -1}, {Language: "zh_CN"}, {Language: "e"}, {Language: "en-"}, {Language: "en\n"}, {Language: "en" + strings.Repeat("-abcd", 20)},
	} {
		if err := s.WithDefaults().Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", s, err)
		}
	}
}
