// Package mcp serves the API of lark's console as the tools of an MCP server,
// for an AI that an operator signed in. A tool is a method of
// lark.admin.v1.AdminService: a call goes through the HTTP gateway with the
// operator's own token, as one of the console does. lark.chat.v1.AdminService
// is for the apps' backends, and has no tools.
package mcp

import (
	_ "embed"
	"log/slog"
	"maps"
	"net/http"

	"github.com/luminyra/dock"
	"github.com/luminyra/dock/httptools"
	"github.com/luminyra/dock/prototools"
	adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
)

// Path is where the console's MCP endpoint is.
const Path = "/console/mcp"

// comments has the comments of lark's .proto files. scripts/generate.sh
// writes it.
//
//go:embed comments.binpb
var comments []byte

const instructions = `lark is the chat of apps: direct conversations and groups of their users, and the messages that members report. ` +
	`list_apps has the app IDs. list_reports with state REPORT_STATE_OPEN has the reports that wait for a decision. ` +
	`Reading needs any role of lark's console. Acting on groups, members and reports, and opening the messages of a report, need an admin role, and settings a settings role; neither includes the other. ` +
	`No tool reads, lists or searches the messages of a conversation, or tells who talks with whom directly: only open_report_messages shows what was said, as a report copied it, and the audit log records that, so open only what is needed. ` +
	`Changes take effect at once, members' devices hear of them without a name, and the audit log has them under the operator.`

// pushSettings are the names of the settings of each push service, which the
// README explains. The .proto file has them as a map.
const pushSettings = ` The names, with * for those that are secrets and go in secrets:
apns: apns.team_id, apns.key_id, apns.topic and apns.key* (the content of the .p8 file); and if needed apns.push_type, apns.token_refresh, apns.endpoint, apns.development. The same under apns_sandbox, for the tokens of development builds.
fcm: fcm.credentials* (the JSON of a service account); and if needed fcm.project_id, fcm.channel, fcm.validate_only, fcm.endpoint.
wns: wns.tenant_id, wns.client_id, wns.client_secret*; and if needed wns.token_url, wns.scope.
ttl, if needed: how long a push service keeps a notification for a device that is off.`

// What arguments mean that many tools have.
const (
	appID          = "The app's ID at ward, from list_apps."
	conversationID = "The group's ID, from list_groups, list_user_groups or a report."
	reportID       = "The report's ID, from list_reports."
	userID         = "The user's whole ID at ward."
	pageToken      = "The nextPageToken of the page before, with the other arguments unchanged."
	reason         = "Why: 1 to 500 characters, for the audit log. Members do not see it."
	changed        = " When somebody changed it since, it fails with LARK_SETTINGS_CHANGED: read it again."
)

// service says of each method what its .proto file does not.
func service() prototools.Service {
	read, write, destroy := httptools.Read(), httptools.Write(), httptools.Destroy()
	s := prototools.Service{
		Descriptor: adminv1.File_lark_admin_v1_admin_proto.Services().ByName("AdminService"),
		Comments:   comments,
		Methods: map[string]prototools.Method{
			"GetOperator": {Description: "Returns who is calling, and whether they may act on groups, members and reports (admin), and change settings (settings)."},

			"ListApps": {Description: "Lists the apps that lark serves, those that are turned off among them, with their IDs, names and the kinds of report that members choose from. problem says why an app's settings cannot be used."},
			"GetApp":   {Description: "Returns an app's settings: whether it is on, its rules, the limits that it has where its rules set none, and the revision that update_app takes. Of its key at ward it tells only how it ends."},
			"CreateApp": {
				Annotations: write, Required: []string{"appId"},
				Description: "Adds an app of ward to those that lark serves, once ward says that it has it. It starts turned on with the default rules, and without reactions, reports, a word list and push notifications. Needs a settings role.",
				Fields:      map[string]string{"appId": "The app's ID at ward. It cannot be the console's own app."},
			},
			"UpdateApp": {
				Annotations: write, Required: []string{"revision", "enabled", "rules"},
				Description: "Replaces all settings of an app at once, which hold within about a second. Read them with get_app, change what should change and give all of them back: of the rules, what is left out is turned off or zero, which for recallWindowSeconds and editWindowSeconds means always; groupRates gets its default, and each of limits what lark's configuration says. A shorter reportCopyRetentionSeconds also deletes, for good, the copies of messages in reports that were settled longer ago. With enabled false the app's backends and users are refused and its notifications dropped; what there is of it stays. Needs a settings role.",
				Fields: map[string]string{
					"revision": "The revision that get_app returned." + changed,
					"enabled":  "Whether lark serves the app's backends and users.",
					"rules":    "All rules, those that stay as they are among them. groupAdditions cannot be left out. Of those that say little themselves, groupReadReceipts is whether the members of a group hear how far the others read, in groups that are not too large; recallWindowSeconds and editWindowSeconds are for how long after sending a sender may recall a message, and edit a text; reactions are off, or up to maxPerUser emoji of one member and maxEmojis different ones on a message; and dailyUploads and dailyUploadBytes of limits are how many files one user uploads a day, and of how many bytes together.",
				},
			},
			"SetWardKey": {
				Annotations: write, Required: []string{"key"},
				Description: `Sets the app's secret key at ward, or removes it. With it lark reads the push tokens of the users, so without one there are no push notifications, and the command "lark user delete" asks who was deleted. ward is asked first whether the key is one of the app's. Needs a settings role.`,
				Fields:      map[string]string{"key": "One of the app's secret keys at ward, which start with sk_ or rk_. With an rk_ key, which only reads, lark cannot tell ward of push tokens that no longer work. Empty removes the key that lark has."},
			},
			"DeleteApp": {
				Annotations: destroy,
				Description: "Deletes an app from lark with its keys, push settings and word list, for good. Only one that has never been used can be deleted: any other fails with LARK_APP_IN_USE, and can be turned off with update_app. The app at ward stays. Needs a settings role.",
			},

			"ListAppKeys": {Description: "Lists the keys of an app's backends, the oldest first: their IDs, names and who made them, but of the keys themselves only how they end."},
			"CreateAppKey": {
				Annotations: write, Required: []string{"name"},
				Description: "Makes a key for the app's backends, with which they decide who may talk, make groups and add members. The answer has the key itself in secret, this once: nobody can read it again. An app has at most 20. Needs a settings role.",
				Fields:      map[string]string{"name": "What people call the key, such as what uses it."},
			},
			"RevokeAppKey": {
				Annotations: destroy,
				Description: "Deletes a key for good. Backends that use it are refused within about a second. Needs a settings role.",
				Fields:      map[string]string{"keyId": "The key's ID, from list_app_keys."},
			},

			"GetPush": {Description: "Returns with which push services an app's notifications are sent, and the revision that save_push takes, which is 0 when push is not set up. Of the secrets it tells only which there are, in secretHints, and how they end. problem says why the settings cannot be used, and waiting whether notifications wait for that to be repaired."},
			"SavePush": {
				Annotations: write, Required: []string{"revision", "enabled", "settings", "keepSecrets"},
				Description: "Sets up the push services of an app, or replaces all their settings. Read them with get_push, change what should change and give all of them back: a setting that is left out is unset, and a secret that is neither in secrets nor in keepSecrets is dropped. An address in an internal network fails with LARK_INTERNAL_ADDRESS, unless lark's configuration allows it. Notifications also need the app's key at ward: see set_ward_key. Needs a settings role.",
				Fields: map[string]string{
					"revision":    "The revision that get_push returned, 0 when push is not set up." + changed,
					"enabled":     "Whether the app's notifications are sent. Turned off, they are dropped, and not sent later.",
					"settings":    "All settings that are no secret, by name; those left out are not set." + pushSettings,
					"secrets":     "The secrets that are new, by name.",
					"keepSecrets": "The names of the secrets that stay as they are, from secretHints of get_push; any other is dropped. One cannot stay when the endpoint or token_url of its service changes.",
				},
			},
			"DeletePush": {
				Annotations: destroy,
				Description: "Deletes the push settings of an app with their secrets, for good. Its notifications are dropped from then on. To stop them for a while, use save_push with enabled false. Needs a settings role.",
			},

			"GetWordList": {Description: "Returns the words that an app's texts are checked against, what happens to a text that has one, and the revision that save_word_list takes, which is 0 when none was ever saved."},
			"SaveWordList": {
				Annotations: write, Required: []string{"revision", "mode", "words"},
				Description: "Replaces the whole list of words that the app's texts are checked against, and what happens to a text that has one. Read it with get_word_list first: a word that is left out is no longer checked. It holds for texts written from then on. Needs a settings role.",
				Fields: map[string]string{
					"revision": "The revision that get_word_list returned, 0 when none was ever saved." + changed,
					"words":    "All words, one to a line, at most 1 MiB. A line [allow] begins words that are never hits, [name] those of a category of that name, and # a remark. With WORD_LIST_MODE_OFF it may be empty.",
				},
			},

			"GetOverview": {Description: "Counts an app's groups and open reports, and its messages of each of the last 30 days, in UTC."},

			"ListGroups": {
				Description: "Lists the groups of an app that fit every filter given, the newest first. Direct conversations are never listed.",
				Fields:      map[string]string{"ownerId": "Only groups of this owner, by their whole ID at ward.", "memberId": "Only groups with this member, by their whole ID at ward."},
			},
			"GetGroup":         {Description: "Returns a group with its owner, state, attributes that the app's backend keeps on it, and how many members are silenced and reports open. It has no messages. A direct conversation is not found."},
			"ListGroupMembers": {Description: "Lists a group's members in the order they joined, with their role and until when they are silenced."},
			"SetGroupSilence": {
				Annotations: write, Required: []string{"silenceAll", "reason"},
				Description: "Leaves speaking in a group to its owner and admins, or lets every member speak again. A system message that names nobody tells the members, and the owner and admins can undo it. Needs an admin role.",
				Fields:      map[string]string{"silenceAll": "True to silence all members but the owner and admins, false to let them speak again. Members who are silenced themselves stay so."},
			},
			"DisbandGroup": {
				Annotations: destroy, Required: []string{"reason"},
				Description: "Deletes a group with all its messages, for every member and for good: nothing brings it back. The copies of messages in reports stay. Needs an admin role.",
			},
			"SetMemberSilence": {
				Annotations: write, Required: []string{"reason"},
				Description: "Silences a member of a group, the owner included, until a time, or lets them speak again. Give exactly one of until and clear. The member, the owner and the admins hear of it, and those who may silence the member can lift it. Needs an admin role.",
				Fields: map[string]string{
					"userId": "The member's ID at ward, from list_group_members.",
					"until":  "Until when they are silenced, in the future.",
					"clear":  "True to let them speak again.",
				},
			},
			"RemoveGroupMember": {
				Annotations: destroy, Required: []string{"reason"},
				Description: "Removes a member from a group, who no longer sees it. What they wrote stays. When it is the owner, the group passes on as if they had left. The last member cannot be removed: use disband_group. Needs an admin role.",
				Fields:      map[string]string{"userId": "The member's ID at ward, from list_group_members."},
			},

			"ListReports": {
				Description: "Lists the reports of an app that fit every filter given: who reported whose messages, of which kind, where, and what became of it. It does not have what the messages or the reporter's note say; open_report_messages has.",
				Fields: map[string]string{
					"kind":           "Only reports of this kind, one of reportKinds of list_apps, or one that the app had.",
					"reportedUserId": "Only reports of messages that this user sent, by their whole ID at ward.",
					"reporterId":     "Only reports that this user made, by their whole ID at ward.",
					"conversationId": "Only reports of messages in this conversation.",
					"order":          "The newest first, or those that wait longest first. A pageToken of one order does not work in the other.",
				},
			},
			"GetReport": {Description: "Returns a report: who reported whose messages, of which kind, where, its state, and how and by whom it was settled. messagesAvailable says whether open_report_messages still has what the messages say."},
			"OpenReportMessages": {
				Annotations: read,
				Description: "Shows what the messages of a report said when it was made, and the reporter's note. It changes nothing, but the audit log records who opened which report. It fails with LARK_REPORT_EXPIRED once the copies were deleted. Needs an admin role.",
			},
			"RecallReportedMessage": {
				Annotations: destroy, Required: []string{"reason"},
				Description: "Recalls one of a report's messages for everyone in the conversation, whatever its age: nobody can read it there again. The report stays open; settle_report closes it, and can recall all its messages at once. Needs an admin role.",
				Fields:      map[string]string{"seq": "The message, one of seqs of the report."},
			},
			"SettleReport": {
				Annotations: destroy, Required: []string{"reason"},
				Description: "Closes an open report, once and for good: either dismiss alone, which does nothing about the messages, or recall, silenceUserIds or both. All of it is done or nothing. Settling again fails with LARK_REPORT_SETTLED. Look at the report first, and at its messages with open_report_messages. Needs an admin role.",
				Fields: map[string]string{
					"dismiss":        "True to find nothing wrong. It goes with none of the others.",
					"recall":         "True to recall every message of the report for everyone in the conversation, for good.",
					"silenceUserIds": "Users to silence in the group until silenceUntil, of the report's reportedUsers. They must still be members. Nobody can be silenced in a direct conversation. A silence that ends later stays as it is.",
					"silenceUntil":   "Until when they are silenced, in the future. Needed with silenceUserIds.",
				},
			},

			"GetUser":        {Description: "Returns what lark knows of a user of an app: in how many groups and direct conversations they are, their silences in force, and how many reports they made and are the subject of, which list_reports lists. With whom they talk directly, it does not tell. All is zero for somebody whom lark has never seen."},
			"ListUserGroups": {Description: "Lists the groups that a user is in, the newest group first, with their role there and until when they are silenced."},

			"ListAuditEvents": {
				Description: "Lists what operators changed, and which reports they opened, the newest first. It never has what a message says, nor the values of settings.",
				Fields: map[string]string{
					"appId":        "Only what was done in this app, by its ID from list_apps. Empty is all apps.",
					"actorId":      "Only what this operator did, by their ID at ward.",
					"action":       "Only this action: group.silence, group.unsilence, group.disband, member.silence, member.unsilence, member.remove, message.recall, report.open, report.settle, app.create, app.update, app.ward_key, app.delete, key.create, key.revoke, push.save, push.delete or filter.save.",
					"resourceType": "Only what was done to a group, report, app, key, push or filter. Changes of members are to their group. Needed with resourceId.",
					"resourceId":   "Only what was done to the one with this ID.",
					"since":        "Only what was done at this time or later.",
					"until":        "Only what was done before this time.",
				},
			},
		},
	}
	for arg, text := range map[string]string{
		"appId": appID, "conversationId": conversationID, "reportId": reportID, "userId": userID, "pageToken": pageToken, "reason": reason,
	} {
		describe(s, arg, text)
	}
	return s
}

// describe says what an argument is that many methods of s have, where a
// method does not say it itself.
func describe(s prototools.Service, arg, text string) {
	for i := range s.Descriptor.Methods().Len() {
		d := s.Descriptor.Methods().Get(i)
		if d.Input().Fields().ByJSONName(arg) == nil {
			continue
		}
		m := s.Methods[string(d.Name())]
		fields := map[string]string{arg: text}
		maps.Copy(fields, m.Fields)
		m.Fields = fields
		s.Methods[string(d.Name())] = m
	}
}

// New returns the endpoint. gateway serves AdminService over HTTP/JSON, and
// authenticate lets through those who signed in to the console's app.
func New(gateway http.Handler, authenticate func(http.Handler) http.Handler, version string, logger *slog.Logger) (http.Handler, error) {
	tools, err := service().Tools()
	if err != nil {
		return nil, err
	}
	return httptools.New(httptools.Config{
		Handler: gateway, Tools: tools, Authenticate: authenticate,
		Server: dock.Options{Name: "lark", Version: version, Instructions: instructions, Logger: logger},
	})
}
