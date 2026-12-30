# Bell Protobuf-first 契约与 SDK 试点

这份文档记录 Bell 的统一契约边界，以及在不改变现有服务行为的前提下引入标准 SDK 生成器的步骤。

## 主契约

Bell 的主契约是 `api/proto` 下的 Protobuf 文件。

| 契约 | 路径 | 用途 |
| --- | --- | --- |
| 用户与应用 API | `api/proto/bell/v1/bell.proto` | 通知、收件箱、偏好和应用模板 |
| 公共资源消息 | `api/proto/bell/v1/resources.proto` | 多个服务共用的消息、枚举和资源 |
| 管理 API | `api/proto/bell/admin/v1/admin.proto` | 控制台操作者使用的应用、渠道、模板和诊断接口 |

每个 RPC 方法在同一个 Protobuf 描述中声明请求、响应、访问策略和 HTTP 绑定。

```proto
rpc ListInbox(ListInboxRequest) returns (ListInboxResponse) {
  option (google.api.http) = {get: "/v1/inbox"};
  option (trans.v1.access) = {};
}
```

`google.api.http` 是 REST 路径和请求体的契约。`trans.v1.access` 是 Luminyra 的访问策略扩展。它们必须跟随 RPC 一起评审，不能在某个语言的 SDK 中另写一份路径或鉴权规则。

## 当前生成链路

默认链路由 `api/buf.gen.yaml` 和 `scripts/generate.sh` 负责。

- `protoc-gen-go` 生成消息类型到 `api/gen/go`。
- `protoc-gen-go-grpc` 生成 gRPC client、server interface 和注册代码到 `api/gen/go`。
- `protoc-gen-go-trans` 读取 `google.api.http`，生成 `trans/rest` 的 HTTP 注册代码到 `api/gen/go`。Bell 服务端通过 `Register*Trans` 同时提供 gRPC 和 HTTP/JSON，不在本次试点切换到 grpc-gateway。
- `api/gen/go` 是当前 Go 服务和 Go SDK 使用的已提交生成结果。默认 `make generate` 继续只更新这一组文件。

Bell 还保留面向消费者的手写 facade。

- `sdk/` 是 Go 后端的业务友好封装，负责凭据、连接和领域参数，不应被低级生成代码覆盖。
- `sdk/typescript/tool/generate.mjs` 读取同一组 Protobuf 和 `sdk/contract/rpc.json`，生成浏览器 TypeScript、Swift 和 Kotlin 的用户端 API。
- `sdk/contract/rpc.json` 是当前三端用户方法的筛选清单。它限制了客户端公开面，不能被默认为完整的服务描述。

## 试点 Buf 模板

`api/buf.gen.sdk.yaml` 是显式调用的试点模板。它包含以下可执行目标。

| 目标 | 插件 | 输出 | 状态 |
| --- | --- | --- | --- |
| Go Protobuf | `protoc-gen-go` | `api/gen/sdk/go` | 试点可执行 |
| Go gRPC | `protoc-gen-go-grpc` | `api/gen/sdk/go` | 试点可执行 |
| Go Connect | `protoc-gen-connect-go` | `api/gen/sdk/connect-go` | 试点可执行 |

由于 Bell 的 Proto 依赖 `trans/v1/access.proto`，不能直接在 `api` 目录裸跑
`buf generate`。使用下面的 staging 脚本会注入已锁定版本的 `trans` 扩展，输出落在独立的
`api/gen/sdk` 目录，不会替换 `api/gen/go`。

```sh
scripts/generate-sdk.sh
```

脚本也接受自定义 Go 与 Buf 可执行文件路径，例如
`scripts/generate-sdk.sh /opt/go/bin/go /opt/buf/bin/buf`。

独立 Generator 或 CI 可以调用隔离校验脚本。它会生成到临时目录，检查 Go、gRPC
和 Connect 产物，并比较生成前后的 `api/gen/go` 文件摘要。脚本还会验证把
`SDK_OUTPUT_DIR` 指向默认 API 目录时被拒绝。

```sh
scripts/check-sdk-generator.sh
```

`generate-sdk.sh` 也会拒绝 `api/gen/go` 及其子目录作为输出路径。这样即使 CI
错误传入了输出参数，SDK 试点仍不会覆盖默认 API 生成结果。

## 多语言 target 登记

`api/sdk-targets.yaml` 是多语言 target registry。它记录每个目标的状态、开源
Buf/protoc 插件、版本、runtime、输出路径和执行前置条件。该文件是审查清单，
不是默认生成链路的输入。

当前状态如下。

| 目标 | 状态 | 插件与 runtime | 输出 |
| --- | --- | --- | --- |
| Go Protobuf/gRPC/Connect | `executable` | Go 官方 Protobuf、gRPC 和 Connect 插件，版本已锁定 | `gen/sdk` |
| TypeScript | `planned` | `buf.build/bufbuild/es`、`buf.build/connectrpc/es`，`@bufbuild/protobuf` 和 `@connectrpc/connect` | `gen/sdk/typescript` |
| Swift | `planned` | `buf.build/apple/swift`、`buf.build/connectrpc/connect-swift`，SwiftProtobuf 和 Connect-Swift | `gen/sdk/swift` |
| Kotlin | `planned` | `protoc-gen-grpc-kotlin` 加 Protocol Buffers Java/Kotlin codegen，protobuf-kotlin 和 grpc-kotlin runtime | `gen/sdk/kotlin` |

`PIN_REQUIRED` 表示版本尚未冻结和验证，不能当作已经接入。Kotlin 的
`protoc-gen-grpc-kotlin` 只负责 gRPC service wrapper。消息类型需要配合 Protocol
Buffers 的 Java/Kotlin codegen，不能把一个未经验证的 `protoc-gen-kotlin` 可执行
插件写成现状。Swift 仍需在 Connect-Swift 与 gRPC Swift 之间冻结传输方案。

TypeScript、Swift 和 Kotlin target 目前保持 dry-run。仓库现有的
`sdk/typescript/tool/generate.mjs` 仍负责三端用户 API 的实际生成，并处理
`sdk/contract/rpc.json` 方法筛选、HTTP runtime、ProtoJSON 兼容、令牌校验和收件箱状态。
`sdk/swift` 与 `sdk/kotlin` 也继续使用现有的手写/共享生成器产物。
manifest 中登记的 runtime 依赖不表示这些客户端已经切换到对应运行时。

`scripts/check-sdk-generator.sh` 会校验 manifest 的 target 区块、状态、插件、runtime
和输出路径，并检查插件名称与 `api/buf.gen.sdk.yaml` 的注释登记一致。它随后只执行
Go/Connect 试点生成，比较 `api/gen/go` 的摘要，并拒绝把 `SDK_OUTPUT_DIR` 指向默认
API 目录。当前没有按 target 选择多语言生成的参数，避免在版本、包名和发布边界冻结
前误生成不可发布的 SDK。

## SDK 分层边界

Bell 的 SDK 分成三个层次。

1. 低级契约层由 Protobuf 消息、gRPC client 和 Connect client 组成。它应当保持方法名、字段编号和错误状态与服务一致。
2. HTTP 层由 `google.api.http` 绑定和 `trans/rest` 生成结果组成。TypeScript、Swift 和 Kotlin 目前通过共享生成器读取这些绑定，不能手写第二份路由表。
3. 业务 facade 负责用户体验和安全边界。`sdk/`、`clients/*` 以及 `sdk/contract/rpc.json` 属于这一层。它们可以隐藏低级请求对象，但不得改变服务语义。

普通用户 API 与管理 API 必须分开发布。

- `bell.v1.NotificationService`、`InboxService` 和 `TemplateService` 面向应用后端或已登录用户，凭据和可见数据范围不同。
- `bell.admin.v1.AdminService` 只面向控制台操作者，要求控制台应用的 Ward operator token。它不能进入浏览器用户 SDK，也不能与普通 `sdk/` facade 共用凭据入口。

## 迁移步骤

迁移按阶段推进，每个阶段先通过契约和生成检查再进入下一阶段。

### 阶段一，冻结输入

- 以 `api/proto` 作为唯一服务契约目录。
- 保留 `api/buf.yaml` 的 lint 和 breaking change 规则。
- 把 HTTP 绑定、访问扩展和 `go_package` 变更纳入 API 评审。

### 阶段二，验证 Go 生成

- 使用 `SDK_OUTPUT_DIR` 指向临时目录，运行 `scripts/generate-sdk.sh`。脚本会准备
  `trans` 依赖后调用 `api/buf.gen.sdk.yaml`。
- 对比消息描述、gRPC 方法和 Connect 方法的签名。
- 不把试点输出接入服务启动，也不覆盖 `api/gen/go`。

### 阶段三，接入统一 Generator

- 为 TypeScript、Swift 和 Kotlin 固定插件及运行时版本。
- 把生成器的输入固定为 Buf image 或同一份 Protobuf 目录，并继续读取 `sdk/contract/rpc.json` 的用户端筛选规则。
- 明确每个语言的包名、发布仓库和生成文件所有权。
- 先生成一个只读用户 API，管理 API 单独建立目标和权限测试。

### 阶段四，切换消费者

- 先让测试和示例同时验证旧 facade 与生成 client 的请求路径、ProtoJSON、鉴权头和错误映射。
- 再逐个消费者切换，保留 facade 作为兼容层。
- 当所有消费者完成切换后，才考虑把试点输出移动到正式的发布目录。

## 回滚与验收边界

本试点不修改 RPC 名称、字段编号、HTTP 路径、访问策略、服务注册或已提交的 `api/gen/go`。如果 Connect 插件或未来语言插件不兼容，只需停止调用 `buf.gen.sdk.yaml`，默认 `scripts/generate.sh` 仍可生成原有 Go、gRPC 和 trans 绑定。

验收至少包括以下内容。

- Buf lint 和 breaking change 检查通过。
- 生成结果没有写入 `api/gen/go`。
- gRPC 与 HTTP/JSON 的方法集合和路径与 Protobuf 选项一致。
- 普通用户 SDK 不暴露 `AdminService`，管理 SDK 使用独立 operator token。
- 任一语言的生成失败不会阻断 Bell 服务的默认构建链路。
