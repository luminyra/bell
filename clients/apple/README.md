# LuminyraBell

Swift 6.2 用户端 SDK，支持 iOS 16、Mac Catalyst 16 和 macOS 13 起的系统。提供收件箱、未读数、标记已读和通知偏好能力，运行时仅依赖系统框架。

## Swift Package Manager

在应用的 `Package.swift` 中引用相邻仓库，再把产品加入应用目标的依赖列表。

```swift
// Package.dependencies
.package(path: "../bell")

// Target.dependencies
.product(name: "LuminyraBell", package: "bell")
```

远程集成使用仓库根地址 `https://github.com/luminyra/bell.git`，选择已包含此客户端的提交或标签。

## 使用

```swift
import Foundation
import LuminyraBell

func example(baseURL: URL, token: @escaping Bell.AccessToken) async throws {
    let client = try BellClient(baseURL: baseURL, accessToken: token)
    let result = try await client.listInbox()
    // 在应用中使用 result
    _ = result
}
```

有下一页时将 `nextPageToken` 原样传入 `listInbox(.init(pageToken: token))`。更新通知偏好用 `updatePreferences(.init(preferences: .init(locale: "zh")))`，客户端会按服务契约将偏好对象直接写入请求体。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。

`Bell.ClientError` 表示客户端校验或响应格式错误。`Bell.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraBell/API.swift)。

## 维护接口

`clients/rpc.json` 是各端共用的用户接口清单。生成器依据 `api/proto` 的 HTTP 绑定和消息定义生成 Swift 方法、请求和响应类型。按 protobuf JSON 约定，64 位整数使用十进制字符串，时间戳使用 RFC 3339 字符串，字节使用 Base64 字符串。

使用 Node.js 在仓库根目录执行以下操作。只检查差异时保留 `--check`，更新 `API.swift` 时去掉该选项。应用构建无须 Node.js。

```sh
tmp=$(mktemp -d)
npm install --prefix "$tmp" --ignore-scripts protobufjs@8
NODE_PATH="$tmp/node_modules" node clients/apple/Tools/generate.cjs --check
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only bell -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。

### 收件箱、实时提醒与 APNs

`BellInbox(client: client, pageSize: 20, unreadOnly: false)` 按账号隔离。用 `for await state in await inbox.updates()` 观察最新列表、未读数和是否可翻页。先 `refresh()` 再 `nextPage()`，只更新角标可用 `refreshBadge()`。`markRead(ids:)` 最多 500 项，`markAllRead(before:)` 可限制到用户已看到的时间。标记成功后重拉首页，若重拉失败请再次刷新。并发手动写入会收到 `Bell.InboxError.busy`。

收到 APNs 或应用实时通道提醒时调用 `try await inbox.receivedPush()`，SDK 会合并并发提醒并向 Bell 拉取真实状态。前台无推送时可在独立 Task 中 `try await inbox.poll(every: .seconds(60))`，退出页面时取消。SDK 无需订阅内部消息总线。

```swift
let device = BellPushDevice(environment: .production) { provider, token, env in
    _ = try await ward.setPushToken(.init(provider: provider, token: token, environment: env))
}
try await device.register(deviceToken)
```

由应用向系统请求通知权限。注册或刷新 APNs 令牌后传入系统回调的 Data，退出账号前 `try await device.unregister()`。设备令牌归 Ward 当前会话管理，Bell 包不依赖 Ward。
