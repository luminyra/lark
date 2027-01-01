// Package lark is what a Go backend needs to use lark, the message service
// of an instant messaging platform:
//
//   - Dial calls lark's ChatService over gRPC. Each call is made as a user:
//     with the user's own ward access token, through AsUser, or, with
//     ClientConfig.IdentitySecret, as any user or agent of an app that the
//     backend names with As, in Identity-* headers it signs as a gateway
//     does.
//   - SendText sends a text message; History, Conversations,
//     ConversationsWith and Members walk lark's paged lists.
//   - CreateGroup makes a group, once for each ClientGroupID however often it
//     is retried, MarkUnread marks a conversation unread, and ReportMessages
//     reports messages to lark's operators.
//   - Rules reads the rules and limits of the caller's app, and
//     NotificationSettings and UpdateNotificationSettings the caller's own
//     settings of push notifications.
//   - StartStream writes a text a piece at a time, such as an agent's
//     answer, which members' devices watch grow: Stream numbers the pieces,
//     so retried appends land once, and Finish posts the message.
//   - With ClientConfig.AdminKey, Admin calls AdminService as the app's
//     backend: SetDirectAccess decides whether two users may talk,
//     CreateGroupFor makes a group for a user with the backend's metadata on
//     it, and SetAttributes changes a conversation's metadata.
//   - Events, Dove and NewConsumer receive the events that lark publishes
//     to NATS JetStream, with the types of github.com/luminyra/lark/event.
//
// The package is named lark and its path ends in sdk, so import it by name:
//
//	import lark "github.com/luminyra/lark/sdk/go"
package lark
