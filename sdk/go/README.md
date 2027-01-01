# Lark Go SDK

Install with `go get github.com/luminyra/lark/sdk/go@latest` using Go 1.27+.
Create a shared gRPC client at startup and close it on shutdown. `Dial`
connects lazily over TLS. Use `Connect` with `rpc.ClientOptions` for custom
trust, interceptors or a discoverer resolving `disc:///lark`.

```go
import (
    "context"
    lark "github.com/luminyra/lark/sdk/go"
)

func send(ctx context.Context, c *lark.Client, token, messageID, text string, conversationID int64) error {
    _, _, err := c.SendText(lark.AsUser(ctx, token), lark.Text{
        ConversationID: conversationID, ClientMsgID: messageID, Text: text,
    })
    return err
}
```

Initialize with `c, err := lark.Dial(lark.ClientConfig{Address: "lark.example.org:9090"})`.
Check the error before calling methods. Use a context deadline for each operation.

| Identity | Methods |
| --- | --- |
| `AsUser(ctx, token)` for a Ward access token, or `As(ctx, caller)` with the backend's `IdentitySecret` | The generated `c.Chat` service, `SendText`, `CreateGroup`, `MarkUnread`, `Rules`, `NotificationSettings`, `UpdateNotificationSettings`, `ReportMessages`, `React`, `Unreact`, `StartStream` |
| Same chat identity | Iterators `History`, `Conversations`, `ConversationsWith`, `Members`, `Search`, `Reactions` |
| `ClientConfig.AdminKey` for one app | The generated `c.Admin` service, `SetDirectAccess`, `CreateGroupFor`, `SetAttributes` |

Keep the signing secret on trusted gateways and backends. It can act on behalf
of users. Missing signing or administration credentials produce
`ErrNoIdentitySecret` or `ErrNoAdminKey`. Inspect gRPC failures with
`status.Code(err)`. Check each iterator's error before consuming its value.

Reuse `ClientMsgID` for retries of one message and `ClientGroupID` for retries
of one group creation. For streamed replies, retain the handle from
`StartStream`, call `Append` in order, retry a failed piece with identical
text and call `Finish` to publish or `Abort` to cancel.

Use `Events`, `Dove`, `Subjects` and `NewConsumer` for
[Lark events](../../README.md#telling-other-backends). Scope the consumer and
`Events.AppID` to your app. Deduplicate repeated event deliveries.

## Operator API (`sdk/admin`)

`Admin` here is `lark.admin.v1.AdminService`, covering the console's apps, keys, groups, reports, audit and settings. The server checks viewer, admin and settings roles separately. The original `lark.Client.Admin` is `lark.chat.v1.AdminService`, scoped to one app by `AdminKey`. Keep chat traffic and app moderation on that client. The server registers this service only when its console is configured. Use the operator's Ward access token for that console app.

Import the [admin subpackage](admin) in a trusted Go backend from a revision
that includes it. Keep credentials off the frontend. Dial once, share the
connection across requests and call `Close` at shutdown. Use `Connect` with
`rpc.ClientOptions` for service discovery (`disc:///lark`), custom TLS or
interceptors. TLS is on by default.

```go
import (
    "context"
    adminv1 "github.com/luminyra/lark/api/gen/go/lark/admin/v1"
    "github.com/luminyra/lark/sdk/go/admin"
)

func listApps(ctx context.Context, c *admin.Client, token string) (*adminv1.ListAppsResponse, error) {
    return c.Admin.ListApps(admin.AsOperator(ctx, token), &adminv1.ListAppsRequest{})
}
```

Create `c` with `admin.Dial(admin.ClientConfig{Address: "lark.example.org:9090"})`
and check the error. Pass a context with a deadline and the raw token without
`Bearer `. Calls replace outgoing authorization and remove delegated identities.
A missing or malformed credential returns `admin.ErrOperatorToken` locally.
The server authenticates the operator and enforces permissions. Use
`c.Admin.GetOperator` to read the caller's role before showing controls.
