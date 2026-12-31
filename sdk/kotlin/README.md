# Bell for Kotlin, Android and iOS

Read and mark inbox items, inspect unread counts and update notification preferences.

## Local integration

This Kotlin Multiplatform library runs on the JVM, Android 8 (API 26) or newer, and iOS on arm64 devices and simulators. It is built with JDK 17, Kotlin 2.5.0, Ktor 3.6.3 and Android Gradle Plugin 9.5.3, so the build needs the Android SDK, also for a JVM app. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../bell/sdk/kotlin") { name = "luminyra-bell" }
```

Keep the name, which tells the SDKs of different services apart. In the module's `build.gradle.kts`, use the local dependency with Google's Maven repository and Maven Central enabled. In a multiplatform module it belongs to `commonMain`.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-bell:local")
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
import dev.luminyra.bell.*

suspend fun example(endpoint: String, token: suspend () -> String?, cursor: String? = null): ListInboxResponse {
    val client = BellClient(endpoint, token)
    return client.listInbox(ListInboxRequest(pageSize = 20, pageToken = cursor))
}
```

Pass `nextPageToken` to the next call and keep the same filters. Stop when the token is empty. `updatePreferences` sends the preferences object as the request body.

Coroutine cancellation cancels the underlying HTTP call. Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures throw `kotlinx.io.IOException`, which is `java.io.IOException` on the JVM and Android. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries. A request takes at most 30 seconds, plus the wait of a long poll. Requests go through OkHttp on the JVM and Android and through URLSession on iOS. You can pass a Ktor `HttpClient` of your own, without the `HttpCookies` and `HttpRedirect` plugins. If it has `HttpTimeout`, its limits apply instead.

## Contract

The generated [BellClient and models](src/commonMain/kotlin/dev/luminyra/bell/BellClient.kt) follow ProtoJSON. Pass 64-bit integers as decimal strings. An enumeration keeps a value that this version does not know, so give every `when` an `else` branch. Review user permissions before changing the [RPC list](../../sdk/contract/rpc.json). After editing that list or the [service definitions](../../api/proto/), regenerate from the repository root. One [generator](../typescript/tool/generate.mjs) writes all three clients.

```sh
cd sdk/typescript
npm ci
npm run generate
```

Gradle uses the checked-in sources directly and does not require Node.js.

## Foreground inbox and FCM

Create one inbox and device binding per Ward session. Register the latest FCM token on sign-in and on rotation. Unregister before logout. The binding delegates to the app's Ward client, so the Bell module does not depend on Ward or Firebase.

```kotlin
val inbox = BellInbox(client, unreadOnly = true)
val device = BellDevice { token ->
    ward.setPushToken(SetPushTokenRequest(provider = "fcm", token = token))
}
device.register(fcmToken)
val watcher = foregroundScope.launch { inbox.watch() }
inbox.onPush() // Call from the app's notification handler.
inbox.loadMore()
inbox.markRead(listOf(itemId))
watcher.cancel()
```

Collect `inbox.state` for items, unread count and pagination. Push bursts wake one first-page refresh. While foregrounded the watcher polls just the count every minute. Call `refresh()` to reset pagination or `markAllRead(before = newestSeenCreateTime)` to avoid marking newer arrivals. Marking updates the count then reloads server read times. A reload failure can follow a successful mark. Transport failures propagate to the caller, which can restart the watcher with its own backoff.

## Tests

From the Luminyra workspace root run `tug dev run -C bell/sdk/kotlin -- gradle test`. Tests use a simulated transport and require no credentials. On a Mac, `gradle iosSimulatorArm64Test` runs them on an iOS simulator, and `-Pios.simulator=<name>` on one that has already started.
