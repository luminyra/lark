package chat

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

var limits = Limits{MaxTextBytes: 10, MaxCustomBytes: 4}

func TestDraftValidate(t *testing.T) {
	att := func(a Attachment) Content { return Content{Attachment: &a} }
	tests := []struct {
		name  string
		draft Draft
		want  error
		field string
	}{
		{"text", Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: "hi"}}, nil, ""},
		{"no client id", Draft{Kind: Text, Content: Content{Text: "hi"}}, ErrInvalid, "client_msg_id"},
		{"spaced client id", Draft{ClientMsgID: "a b", Kind: Text, Content: Content{Text: "hi"}}, ErrInvalid, "client_msg_id"},
		{"long client id", Draft{ClientMsgID: strings.Repeat("x", 65), Kind: Text, Content: Content{Text: "hi"}}, ErrInvalid, "client_msg_id"},
		{"system", Draft{ClientMsgID: "1", Kind: System, Content: Content{System: &SystemEvent{}}}, ErrInvalid, "kind"},
		{"text with attachment", Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: "x", Attachment: &Attachment{}}}, ErrInvalid, "kind"},
		{"blank text", Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: "  "}}, ErrInvalid, "text"},
		{"long text", Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: strings.Repeat("x", 11)}}, ErrTooLarge, "text"},
		{"bad utf-8", Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: "\xff"}}, ErrInvalid, "text"},
		{"image", Draft{ClientMsgID: "1", Kind: Image, Content: att(Attachment{Key: "p/k", ThumbnailKey: "p/t", Caption: "c"})}, nil, ""},
		{"image with text", Draft{ClientMsgID: "1", Kind: Image, Content: Content{Text: "x", Attachment: &Attachment{Key: "p/k"}}}, ErrInvalid, "kind"},
		{"no attachment", Draft{ClientMsgID: "1", Kind: File}, ErrInvalid, "attachment.key"},
		{"foreign key", Draft{ClientMsgID: "1", Kind: File, Content: att(Attachment{Key: "q/k"})}, ErrInvalid, "attachment.key"},
		{"foreign thumbnail", Draft{ClientMsgID: "1", Kind: Video, Content: att(Attachment{Key: "p/k", ThumbnailKey: "q/t"})}, ErrInvalid, "attachment.thumbnail_key"},
		{"negative size", Draft{ClientMsgID: "1", Kind: Audio, Content: att(Attachment{Key: "p/k", DurationMS: -1})}, ErrInvalid, "attachment"},
		{"long name", Draft{ClientMsgID: "1", Kind: File, Content: att(Attachment{Key: "p/k", Name: strings.Repeat("n", 256)})}, ErrInvalid, "attachment.name"},
		{"long caption", Draft{ClientMsgID: "1", Kind: Image, Content: att(Attachment{Key: "p/k", Caption: strings.Repeat("c", 11)})}, ErrTooLarge, "attachment.caption"},
		{"custom", Draft{ClientMsgID: "1", Kind: Custom, Content: Content{Custom: &CustomContent{Type: "t", Data: []byte("1234"), FallbackText: "f"}}}, nil, ""},
		{"custom with text", Draft{ClientMsgID: "1", Kind: Custom, Content: Content{Text: "x", Custom: &CustomContent{Type: "t"}}}, ErrInvalid, "kind"},
		{"custom without type", Draft{ClientMsgID: "1", Kind: Custom, Content: Content{Custom: &CustomContent{}}}, ErrInvalid, "custom.type"},
		{"custom too large", Draft{ClientMsgID: "1", Kind: Custom, Content: Content{Custom: &CustomContent{Type: "t", Data: []byte("12345")}}}, ErrTooLarge, "custom.data"},
		{"unknown kind", Draft{ClientMsgID: "1", Kind: Edit, Content: Content{Text: "x"}}, ErrInvalid, "kind"},
		{"reply", Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: "x"}, ReplyToSeq: 3}, nil, ""},
		{"negative reply", Draft{ClientMsgID: "1", Kind: Text, Content: Content{Text: "x"}, ReplyToSeq: -1}, ErrInvalid, "reply_to_seq"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.draft.Validate(limits, "p/")
			if !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
				t.Fatalf("Validate() = %v, want %v", err, tt.want)
			}
			if field, _ := Field.Outer(err); field != tt.field {
				t.Errorf("field %q, want %q", field, tt.field)
			}
		})
	}
}

func TestContent(t *testing.T) {
	if got := (Content{Attachment: &Attachment{Name: "a.pdf"}}).FileName(); got != "a.pdf" {
		t.Errorf("FileName() = %q", got)
	}
	cases := []struct {
		c       Content
		preview string
		texts   int
	}{
		{Content{Text: "hi"}, "hi", 1},
		{Content{Attachment: &Attachment{Caption: "cap"}}, "cap", 1},
		{Content{Attachment: &Attachment{}}, "", 0},
		{Content{Custom: &CustomContent{FallbackText: "fb"}}, "fb", 1},
		{Content{System: &SystemEvent{}}, "", 0},
	}
	for _, c := range cases {
		if got := c.c.Preview(); got != c.preview {
			t.Errorf("Preview() = %q, want %q", got, c.preview)
		}
		if c.c.FileName() != "" {
			t.Errorf("FileName() = %q", c.c.FileName())
		}
		if got := len(c.c.Texts()); got != c.texts {
			t.Errorf("Texts() has %d, want %d", got, c.texts)
		}
	}
}

func TestMentions(t *testing.T) {
	got, err := Mentions([]string{"b", "a", "b", "agent:1", "a"}, 3)
	if err != nil || strings.Join(got, ",") != "b,a,agent:1" {
		t.Errorf("Mentions() = %v, %v", got, err)
	}
	if got, err := Mentions(nil, 3); got != nil || err != nil {
		t.Errorf("no mentions = %v, %v", got, err)
	}
	for name, ids := range map[string][]string{
		"empty":    {""},
		"spaced":   {"a b"},
		"long":     {strings.Repeat("x", MaxUserID+1)},
		"too many": {"a", "b", "c", "d"},
	} {
		_, err := Mentions(ids, 3)
		if field, _ := Field.Outer(err); !errors.Is(err, ErrInvalid) || field != "mentions" {
			t.Errorf("%s: %v (field %q)", name, err, field)
		}
	}
	c := Content{Mentions: []string{"a"}}
	if !c.Mentioned("a") || c.Mentioned("b") || !(Content{MentionAll: true}).Mentioned("b") {
		t.Error("Mentioned")
	}
}

func TestRecallAndEditRules(t *testing.T) {
	now := time.Now()
	m := Message{SenderID: "a", Kind: Text, CreatedAt: now.Add(-time.Minute)}
	if err := m.CanRecall("a", Member, false, false, time.Hour, now); err != nil {
		t.Errorf("own recall: %v", err)
	}
	if err := m.CanRecall("a", Member, false, false, time.Second, now); !errors.Is(err, ErrRecallExpired) {
		t.Errorf("late recall: %v", err)
	}
	if err := m.CanRecall("b", Member, true, true, time.Second, now); !errors.Is(err, ErrForbidden) {
		t.Errorf("member recalls another's: %v", err)
	}
	if err := m.CanRecall("b", Admin, true, true, time.Second, now); err != nil {
		t.Errorf("moderator recall: %v", err)
	}
	if err := (Message{Kind: System}).CanRecall("a", Owner, true, true, 0, now); !errors.Is(err, ErrNotRecallable) {
		t.Errorf("recall an event: %v", err)
	}
	if err := (Message{Kind: Text, Recalled: true}).CanRecall("a", Owner, true, true, 0, now); !errors.Is(err, ErrNotRecallable) {
		t.Errorf("recall twice: %v", err)
	}
	if err := m.CanEdit("a", time.Hour, now); err != nil {
		t.Errorf("own edit: %v", err)
	}
	if err := m.CanEdit("a", time.Second, now); !errors.Is(err, ErrEditExpired) {
		t.Errorf("late edit: %v", err)
	}
	if err := m.CanEdit("b", 0, now); !errors.Is(err, ErrForbidden) {
		t.Errorf("edit another's: %v", err)
	}
	if err := (Message{Kind: Image, SenderID: "a"}).CanEdit("a", 0, now); !errors.Is(err, ErrNotEditable) {
		t.Errorf("edit an image: %v", err)
	}
}

func TestGroupRules(t *testing.T) {
	if _, err := CheckName(" "); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank name: %v", err)
	}
	if name, err := CheckName(" Team "); err != nil || name != "Team" {
		t.Errorf("name %q, %v", name, err)
	}
	if err := CheckUser("user_id", "a b"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad user: %v", err)
	}
	users, err := Users("member_ids", []string{"b", "a", "b", "self"}, "self")
	if err != nil || len(users) != 2 {
		t.Errorf("Users() = %v, %v", users, err)
	}
	// As many as a request can carry are refused at once, and as many as a
	// group can have take no time.
	many := make([]string, MaxMembers+1)
	for i := range many {
		many[i] = strconv.Itoa(i)
	}
	if _, err := Users("member_ids", many, "self"); !errors.Is(err, ErrInvalid) {
		t.Errorf("Users() of too many: %v", err)
	}
	start := time.Now()
	if users, err := Users("member_ids", many[1:], "self"); err != nil || len(users) != MaxMembers {
		t.Errorf("Users() = %d, %v", len(users), err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Users() took %v", took)
	}
	if _, err := Users("member_ids", []string{""}, "self"); err == nil {
		t.Error("empty user ID accepted")
	}
	rules := GroupRules{MaxMembers: 3}
	if rules.CanAdd(Member) == nil || rules.CanAdd(Admin) != nil || (GroupRules{MembersCanAdd: true}).CanAdd(Member) != nil {
		t.Error("CanAdd")
	}
	group, direct := Conversation{Type: Group}, Conversation{Type: Direct}
	if rules.CanMentionAll(group, Admin) != nil || rules.CanMentionAll(group, Owner) != nil ||
		!errors.Is(rules.CanMentionAll(group, Member), ErrForbidden) ||
		(GroupRules{MembersCanMentionAll: true}).CanMentionAll(group, Member) != nil ||
		!errors.Is(rules.CanMentionAll(direct, Owner), ErrNotGroup) {
		t.Error("CanMentionAll")
	}
	if rules.Fits(2, 1) != nil || !errors.Is(rules.Fits(2, 2), ErrGroupFull) || (GroupRules{}).Fits(100, 100) != nil {
		t.Error("Fits")
	}
	if CanRemove(Admin, Member) != nil || CanRemove(Admin, Admin) == nil || CanRemove(Member, Member) == nil || CanRemove(Owner, Admin) != nil {
		t.Error("CanRemove")
	}
	if CanUpdate(Admin) != nil || CanUpdate(Member) == nil {
		t.Error("CanUpdate")
	}
	if CanSetRole(Owner, Member, Admin) != nil || CanSetRole(Admin, Member, Admin) == nil || CanSetRole(Owner, Owner, Member) == nil || !errors.Is(CanSetRole(Owner, Member, Owner), ErrInvalid) {
		t.Error("CanSetRole")
	}
	members := []Membership{{UserID: "o", Role: Owner}, {UserID: "m", Role: Member}, {UserID: "a", Role: Admin}}
	if s, ok := Successor(members, "o"); !ok || s.UserID != "a" {
		t.Errorf("successor %v", s)
	}
	if s, ok := Successor(members[:2], "o"); !ok || s.UserID != "m" {
		t.Errorf("successor %v", s)
	}
	if _, ok := Successor(members[:1], "o"); ok {
		t.Error("successor of a lone owner")
	}
	for _, r := range []Role{Owner, Admin, Member} {
		if !r.Valid() {
			t.Errorf("%d not valid", r)
		}
	}
	if Role(9).Valid() {
		t.Error("role 9 valid")
	}
}

func TestConversation(t *testing.T) {
	if DirectKey("b", "a") != DirectKey("a", "b") || DirectKey("ab", "c") == DirectKey("a", "bc") {
		t.Error("DirectKey")
	}
	c := Conversation{Type: Direct, DirectKey: DirectKey("alice", "bob"), MsgCount: 5}
	if c.IsGroup() || c.Peer("alice") != "bob" || c.Peer("bob") != "alice" {
		t.Errorf("peer of %q", c.DirectKey)
	}
	if (Conversation{Type: Group}).Peer("x") != "" {
		t.Error("group has a peer")
	}
	m := Membership{ReadCount: 3}
	if m.Unread(c) != 2 || (Membership{ReadCount: 9}).Unread(c) != 0 {
		t.Error("Unread")
	}
}

func TestEnum(t *testing.T) {
	if k := Enum[Kind](int32(Text)); k != Text {
		t.Fatalf("text: %d", k)
	}
	if r := Enum[Role](int16(Member)); r != Member {
		t.Fatalf("member: %d", r)
	}
	// 257 would wrap around to 1, Text, and -255 too.
	for _, n := range []int32{257, -255, 1 << 20} {
		if k := Enum[Kind](n); k != 0 {
			t.Fatalf("%d: %d", n, k)
		}
	}
}
