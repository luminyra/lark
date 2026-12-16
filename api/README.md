# lark/api

The contract of [lark](https://github.com/luminyra/lark), shared by its server and the backends that call it:

- `proto`: `lark.chat.v1.ChatService`, with its HTTP bindings and access rules, `lark.chat.v1.AdminService` for the apps' trusted backends, over gRPC alone, and the frames lark exchanges over [pier](https://github.com/luminyra/pier).
- `gen/go`: the generated Go, `chatv1`.

```sh
go get github.com/luminyra/lark/api
```

A Go backend calls lark through [`sdk`](https://github.com/luminyra/lark/tree/main/sdk), and reads its events with [`event`](https://github.com/luminyra/lark/tree/main/event). Regenerate the Go code with `make generate` in the repository root.
