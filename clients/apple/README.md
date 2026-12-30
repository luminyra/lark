# LuminyraLark

Swift 6.2 用户端 SDK，支持 iOS 16、Mac Catalyst 16 和 macOS 13 起的系统。提供会话、群成员、消息收发、同步、附件和流式消息能力，运行时仅依赖系统框架。

## Swift Package Manager

在应用的 `Package.swift` 中引用相邻仓库，再把产品加入应用目标的依赖列表。

```swift
// Package.dependencies
.package(path: "../lark")

// Target.dependencies
.product(name: "LuminyraLark", package: "lark")
```

远程集成使用仓库根地址 `https://github.com/luminyra/lark.git`，选择已包含此客户端的提交或标签。

## 使用

```swift
import Foundation
import LuminyraLark

func example(baseURL: URL, token: @escaping Lark.AccessToken) async throws {
    let client = try LarkClient(baseURL: baseURL, accessToken: token)
    let result = try await client.listConversations()
    // 在应用中使用 result
    _ = result
}
```

`sendMessage` 和 `startStream` 要求 `clientMsgId`，同一消息的重试请复用它。按 UTF-8 字节计长度为 1–64，不能包含 ASCII 0–32 和 127。流式发送依次使用 `startStream`、`appendStream` 和 `finishStream`，中止使用 `abortStream`。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。

`Lark.ClientError` 表示客户端校验或响应格式错误。`Lark.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraLark/API.swift)。

## 维护接口

`clients/rpc.json` 是各端共用的用户接口清单。生成器依据 `api/proto` 的 HTTP 绑定和消息定义生成 Swift 方法、请求和响应类型。按 protobuf JSON 约定，64 位整数使用十进制字符串，时间戳使用 RFC 3339 字符串，字节使用 Base64 字符串。

使用 Node.js 在仓库根目录执行以下操作。只检查差异时保留 `--check`，更新 `API.swift` 时去掉该选项。应用构建无须 Node.js。

```sh
tmp=$(mktemp -d)
npm install --prefix "$tmp" --ignore-scripts protobufjs@8
NODE_PATH="$tmp/node_modules" node clients/apple/Tools/generate.cjs --check
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only lark -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。

## 发送队列

用 `try LarkOutbox(owner: owner, saved: snapshot) { try await client.sendMessage($0) }`
创建当前应用、账号和设备独占的队列。调用 `try await queue.enqueue(input)` 后显式
`try await queue.flush()`，失败时保留失败项和后续消息，用原 clientMsgId 重试。
永久失败可用 `discard(clientMsgId:)` 移除。快照包含消息正文，需由宿主安全保存。
切换身份之前调用 `await queue.close()` 并清除快照，已送达的消息无法撤回。

## 实时订阅与恢复

Lark 无须依赖具体连接库。应用若同时使用 `LuminyraPier`，可按以下方式转交帧。在启动连接前先用 `await live.subscribe(conversationId: id)` 获取事件流并在单独任务中消费，省略会话 ID 即接收全部事件。

```swift
import LuminyraPier

func run(live: LarkRealtime, url: URL, token: @escaping PierClient.AccessToken) async throws {
    let (events, listener) = AsyncStream<PierConnection.Event>.makeStream()
    let pier = try PierConnection(url: url, accessToken: token, onEvent: { listener.yield($0) })
    await pier.start()
    do {
        for await event in events {
            switch event {
            case .connected: try await live.recover()
            case .push(let frame): try await live.receive(command: frame.command, payload: frame.payload)
            case .stopped(let error):
                if let error { throw error }
                listener.finish()
            default: break
            }
        }
    } catch {
        await pier.close()
        throw error
    }
    await pier.close()
}
```

用 `LarkRealtime(client: client, checkpoint: saved)` 创建实例。`recover(conversationIds:)` 根据游标分页同步会话变化并补拉消息，恢复已订阅、已知或显式传入的会话流。空游标从当前时点开始，历史消息用 `pullMessages` 获取。应用按账号保存 `await live.checkpoint`，只持久化已实际消费落库的游标和序号。切换账号时取消连接及订阅任务，再创建独立实例。

`Lark.Push.decode(command:payload:)` 解码消息、会话通知、已读、输入、变更、流增量和流通知七类二进制推送。未知命令返回 nil，损坏载荷抛错。`receive` 按会话序号去重并在缺口处补拉，流增量跳号时查询快照恢复。连接事件须按序转交，以免异步任务调度改变帧顺序。上述生成命令同时检查或更新 `Push.swift`。
