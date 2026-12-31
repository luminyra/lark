# Lark for Kotlin, Android and iOS

Send, synchronize and stream messages, manage conversations and groups, and request attachment URLs.

## Local integration

This Kotlin Multiplatform library runs on the JVM, Android 8 (API 26) or newer, and iOS on arm64 devices and simulators. It is built with JDK 17, Kotlin 2.5.0, Ktor 3.6.3 and Android Gradle Plugin 9.5.3, so the build needs the Android SDK, also for a JVM app. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../lark/sdk/kotlin") { name = "luminyra-lark" }
```

Keep the name, which tells the SDKs of different services apart. In the module's `build.gradle.kts`, use the local dependency with Google's Maven repository and Maven Central enabled. In a multiplatform module it belongs to `commonMain`.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-lark:local")
}
```

An Android app needs compile SDK 37 or newer. If its root project already selects Kotlin 2.5.0, keep that setting. Otherwise, the `apply false` declaration updates the Kotlin compiler used by Android Gradle Plugin 9.5.3 so it can read the SDK's metadata.

```kotlin
plugins {
    id("com.android.application") version "9.5.3"
    kotlin("jvm") version "2.5.0" apply false
}

android {
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig { minSdk = 26 }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
```

Android apps need `android.permission.INTERNET`. Use the HTTPS endpoint for your deployment. Cleartext is allowed only on loopback. The suspending token provider supplies the current user access token without a Bearer prefix. Never embed service keys in an app.

```kotlin
import dev.luminyra.lark.*

suspend fun example(endpoint: String, token: suspend () -> String?, conversation: String, messageId: String, text: String): SendMessageResponse {
    val client = LarkClient(endpoint, token)
    return client.sendMessage(SendMessageRequest(
        conversationId = conversation, clientMsgId = messageId,
        kind = MessageKind.MESSAGE_KIND_TEXT, text = text
    ))
}
```

`sendMessage` and `startStream` require a stable `clientMsgId` of 1–64 UTF-8 bytes without ASCII spaces, control bytes or DEL. Preserve it when retrying. To send directly to a peer use `conversationId = "0"` and set `peerId`. Append pieces using the stream’s next index, then finish or abort.

Coroutine cancellation cancels the underlying HTTP call. Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures throw `kotlinx.io.IOException`, which is `java.io.IOException` on the JVM and Android. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries. A request takes at most 30 seconds, plus the wait of a long poll. Requests go through OkHttp on the JVM and Android and through URLSession on iOS. You can pass a Ktor `HttpClient` of your own, without the `HttpCookies` and `HttpRedirect` plugins. If it has `HttpTimeout`, its limits apply instead.

## Contract

The generated [LarkClient and models](src/commonMain/kotlin/dev/luminyra/lark/LarkClient.kt) follow ProtoJSON. Pass 64-bit integers as decimal strings. An enumeration keeps a value that this version does not know, so give every `when` an `else` branch. Review user permissions before changing the [RPC list](../../sdk/contract/rpc.json). After editing that list or the [service definitions](../../api/proto/), regenerate from the repository root. One [generator](../typescript/tool/generate.mjs) writes all three clients.

```sh
cd sdk/typescript
npm ci
npm run generate
```

Gradle uses the checked-in sources directly and does not require Node.js.

## Realtime messages and streams

`decodePush(command, payload)` decodes the seven binary Pier commands into `MessagePush`, `ConversationNotice`, `ReadReceipt`, `TypingNotice`, `ChangeNotice`, `StreamDelta` and `StreamNotice`. Unknown commands return null. Invalid known payloads throw. The generator derives [Push.kt](src/commonMain/kotlin/dev/luminyra/lark/Push.kt) from the socket and resource protobuf contracts.

For automatic recovery, use one `LarkRealtime` per user. This example runs inside `coroutineScope` with the optional Pier and Ward clients. Use a suspending `saveEvent` callback that stores events idempotently.

```kotlin
val live = LarkRealtime(LarkClient(endpoint, ward::accessToken), sink = ::saveEvent)
val consumer = launch { live.run() }
val pier = PierSession(
    socketUrl, ward::accessToken, { ward.expiresAtMs }, { ward.refresh()?.accessToken },
    onPush = { live.offer(it.command, it.payload) },
)
try {
    pier.run { live.catchUp() }
} finally {
    consumer.cancelAndJoin()
}
```

Collect `live.events` before connecting for live UI updates. There is no replay. The sink runs before delivery progress advances and must not call back into the same instance. Save `checkpoint()` after durable delivery and pass it as `initial` when restarting the same account. Scope storage to the app and identity. Discard the instance on logout.

Each `catchUp()` pages through changes and fills message gaps. A missing or expired cursor rebuilds the conversation list. Pulled and live messages share sequence deduplication per conversation. `watchStreams(id)` lists active streams on entry and reconnect. Observe `LarkEvent.StreamUpdated` for merged text and snapshots after a missing delta. Use `watchStreams(id, false)` on exit. An overflowing push queue schedules a resync. Ephemeral events such as typing may be lost. Handle failures in the owning coroutine and call `catchUp()` again after recovery.

## Tests

From the Luminyra workspace root run `tug dev run -C lark/sdk/kotlin -- gradle test`. Tests use a simulated transport and require no credentials. On a Mac, `gradle iosSimulatorArm64Test` runs them on an iOS simulator, and `-Pios.simulator=<name>` on one that has already started.

## Pending messages

Create `LarkOutbox(owner, saved, client::sendMessage)` with an owner unique
to the app, account and device. Call `enqueue(input)`, then `flush()`.
Only one flush may run at a time. On failure, retry explicitly with the same
clientMsgId or call `discard(clientMsgId)` to remove a permanent failure.
Store `snapshot()` securely since it contains message bodies. Clear storage
and call `close()` before changing users. Closing cannot undo delivered writes.
