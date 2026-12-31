# 网盘 MCP 本地 HTTP 桥接服务（`cmd/netdisk-mcp-bridge`）

本工具将主仓现有的 `type=api` 动态卡密能力（`internal/adapter/api_delivery_client.go`）与百度网盘 MCP 解耦连接，**不修改主仓发货状态机、数据库或 OpenAPI 契约**。同时支持标准 Streamable HTTP 和百度官方网盘使用的老式 SSE MCP 传输。

## 安全与风控约束

- 上游令牌和本机桥接密钥均通过环境变量（`mcp_auth_env`、`bridge_api_key_env`）注入，禁止把明文 Token、Cookie 或密码写入 JSON 配置文件、日志或仓库。
- 仅允许 `item_path_map` 显式白名单内的商品触发分享（优先匹配 `"item_id:spec_value"`，未命中回退 `"item_id"`），未登记商品返回 `404`。
- 按主仓传入的 `idempotency_key` 做在途并发去重与原子 JSON 文件持久化，避免网络重试重复创建外链。
- 内置上游调用最小间隔节流（默认 `3000ms`）与连续失败熔断（默认 3 次失败后冷却 `60000ms`）。文件解析、分享和探测各自受单次请求超时限制，不会为批量路径并发扇出请求。
- `/health` 只暴露本地运行状态和 Token 到期提醒，不暴露 Token、Cookie 或商品路径；`/probe` 必须通过与 `/deliver` 相同的 Bearer 鉴权（未配置本机密钥时依赖回环地址隔离）。

## 启动步骤

1. 复制 `config.example.json` 为本机私有配置（如 `netdisk-mcp-bridge.json`，勿提交仓库），填入核实后的官方 MCP 地址、工具名、参数名与商品白名单路径映射。
2. 在运行环境中设置环境变量 `NETDISK_BRIDGE_API_KEY` 与 `NETDISK_MCP_TOKEN`。若暂时不配置 `bridge_api_key_env`，请确认监听地址仍为 `127.0.0.1`。
3. 启动服务：

```bash
go run ./cmd/netdisk-mcp-bridge -config netdisk-mcp-bridge.json
```

4. 健康检查：

```bash
curl -fsS http://127.0.0.1:59189/health
```

## 传输模式

`transport` 支持三个取值，缺省为 `auto`：

| 配置值 | 行为 |
| --- | --- |
| `auto` | `mcp_url` 的路径以 `/sse` 或 `/sse/` 结尾时使用老式 SSE，否则使用 Streamable HTTP；查询参数不参与判断。 |
| `sse` | 强制使用老式 SSE，即使 URL 路径不是 `/sse`。 |
| `streamable_http` | 强制保留原有 Streamable HTTP 单请求模式，即使 URL 路径包含 `/sse`。 |

### 老式 SSE MCP 流程

1. 客户端向 `mcp_url` 发起 `GET`，要求 `text/event-stream`。
2. 从 `event: endpoint` 的 `data` 读取消息地址。相对地址按 RFC URL 规则基于原始 `sseURL` 解析，包括其中的查询参数；最终地址必须与 SSE 地址具有相同的 scheme、主机名和有效端口。带用户信息、非 HTTP(S) 或跨源地址会被拒绝，重定向也不会自动跟随，以降低 SSRF 和认证头泄露风险。
3. 客户端向该 endpoint 发送 JSON-RPC 2.0 `tools/call` POST。任意 2xx 只表示请求已接收，工具结果不取 POST 正文。
4. 从长连接的 `event: message` / `data` 中读取 JSON-RPC 响应，按数字或十进制字符串形式的 `id` 分发给对应请求；并发请求可以乱序回传。
5. 每次调用都有 Context 取消和超时。取消只移除自己的 pending 请求，不会误关其他请求共享的 SSE 流；断流会唤醒等待者并清理会话，下一次调用按需重连，**不会自动重放已经 POST 的分享请求**。服务退出或调用 `Close` 会取消流并等待读取 goroutine 退出。

Streamable HTTP 模式继续支持 `application/json` 和一次性的 `text/event-stream` 响应，但不会把一次性 SSE 响应误认为老式 endpoint 会话。

## fsid_list 模式：从网盘路径解析文件标识

百度分享工具需要 `fsid_list` 时，在配置中设置：

```json
{
  "mcp_fsid_arg": "fsid_list",
  "mcp_file_list_tool": "file_list",
  "mcp_file_search_tool": "file_keyword_search",
  "mcp_directory_arg": "dir",
  "mcp_keyword_arg": "keyword"
}
```

- `item_path_map` 仍填写网盘绝对路径，例如 `/原创资料/示例.zip`。客户端先以父目录调用 `file_list`（默认参数 `dir`），按完整路径优先、唯一文件名兜底匹配 `fsid`/`fs_id`/`fsId`。
- 列表未命中时，以文件名调用一次 `file_keyword_search`（默认参数 `keyword`）再次匹配。多个不同 fsid 的同名结果会拒绝自动选择，不会随机发错文件；工具调用失败与“未命中”不同，不会无意义地继续扇出请求。
- 成功后发送的 `fsid_list` 是 **JSON 数组字符串**，例如 `["9007199254740993"]`，不是数字数组或裸数字。JSON 解码使用精确数字模式，避免大 fsid 被浮点数舍入。
- 解析结果按规范化路径写入默认最多 128 条的 FIFO 内存缓存，`fsid_cache_size` 可调；进程重启后缓存自动重建。缓存命中不会重复调用列表或搜索。
- 已知文件标识时，在 `item_share_overrides` 中设置 `fsid`，即可跳过 `file_list` 和 `file_keyword_search`，直接传递该数字字符串。条目键与 `item_path_map` 使用相同的 `"item_id"` 或 `"item_id:spec_value"` 粒度。
- 还可在 `mcp_extra_args` 中显式配置 `fsid_list`，接受裸数字字符串（如 `"123"`）、JSON 数组字符串（如 `"[\"111\",\"222\"]"`）或字符串/数字数组。桥接层统一转换为字符串数组文本，非空十进制校验失败或空数组会被拒绝；条目 `fsid` 的优先级更高。固定 `fsid_list` 适用于所有条目共享同一目标文件的场景，多商品不同文件应改用条目覆盖或路径解析。
- `mcp_path_arg` 与 `mcp_fsid_arg` 同时配置时，fsid 模式优先，不再发送旧的路径参数；不配置 `mcp_fsid_arg` 就完全保留旧路径分享行为。

条目覆盖示例：

```json
{
  "item_share_overrides": {
    "item-100": {
      "pwd": "cd34",
      "period": 30
    },
    "item-100:完整版": {
      "fsid": "123456789",
      "pwd": "Zz99",
      "period": 0
    }
  }
}
```

规格级条目存在时采用该条目的完整覆盖对象；没有规格级条目时使用商品级条目，未设置的 pwd/period 再继承全局默认值。

## pwd 与 period

### 提取码 pwd

- fsid 模式默认将参数名设为 `pwd`，可通过 `mcp_pwd_arg` 改名；此模式要求每次分享都有提取码，使用全局 `share_pwd` 或对应条目的 `pwd`。
- 提取码必须严格为 **4 位 ASCII 字母或数字**，例如 `ab12`；空格、符号、中文和长度不符都会在配置或调用前被拒绝。
- 条目 `pwd` 非空时覆盖全局 `share_pwd`。如果上游成功响应没有返回提取码，桥接层会把本次实际使用的 pwd 补入发货文本。
- 旧路径模式只有在显式配置 `mcp_pwd_arg` 时才要求并发送 pwd，因此旧配置不需要新增字段。

### 有效期 period

- `mcp_period_arg` 默认为 fsid 模式的 `period`，`share_period_days` 是全局默认有效天数，条目 `period` 为正整数时优先使用条目值。
- 为兼容旧配置，当配置了 `mcp_period_arg` 且 `share_period_days` 为 `0` 时，仍自动使用 7 天；旧路径模式未配置该参数名时不发送 period。
- `disable_share_period: true` 关闭全局默认 period；条目显式 `period` 仍可覆盖。条目 `period: 0` 表示该条目明确不发送 period，`period` 缺省或 `null` 表示继承全局设置。
- `mcp_extra_args` 中的固定参数会先合并；显式 `fsid_list` 保留直传且条目 `fsid` 优先，其他模式计算出的路径以及 pwd、period 会覆盖同名固定值，避免配置互相矛盾。

## 连通性探测 `/probe`

配置本机密钥后，使用同样的 Bearer 鉴权调用：

```bash
curl -fsS -X POST \
  -H "Authorization: Bearer ${NETDISK_BRIDGE_API_KEY}" \
  http://127.0.0.1:59189/probe
```

接口依次调用上游 `user_info` 与 `get_quota`，成功响应示例：

```json
{
  "status": "ok",
  "user_info_ok": true,
  "get_quota_ok": true,
  "quota_total_bytes": 1000,
  "quota_used_bytes": 250,
  "quota_remaining_bytes": 750
}
```

任一工具失败时返回 `502`，`status` 为 `unavailable`，并保留两个工具的布尔结果；固定错误提示不会包含上游原始错误、响应正文、用户名、Token 或 Cookie。未授权返回 `401`，不支持探测的替代创建器返回 `501`。容量字段只从数字字段提取，其他上游内容不会透传。

## Token 到期提醒 `/health`

可选配置 `token_expires_at`，支持 RFC3339/ISO 8601 字符串（例如 `2027-06-30T00:00:00Z`）或 Unix 秒数数字（例如 `1814313600`）。健康响应新增：

```json
{
  "status": "ok",
  "cached_count": 0,
  "circuit_open": false,
  "token_status": "expiring_soon",
  "token_expires_at": "2027-06-30T00:00:00Z",
  "token_remaining_seconds": 123456,
  "token_expiring_soon": true
}
```

- `token_status`：`not_configured`（未配置）、`valid`、`expiring_soon`（有效且剩余不超过 7 天）或 `expired`。
- `token_remaining_seconds` 是到期的整秒差值，过期后保留负数；未配置时省略到期时间和剩余秒数。
- `token_expiring_soon` 只表示仍在有效期内但已进入 7 天提醒窗口，已过期由 `token_status=expired` 表示。
- `/health` 的 `status=ok` 仅表示本地进程存活，不等于上游 Token 已通过验证；需要实际验证时请调用 `/probe`。

## 旧配置兼容

升级前的 Streamable HTTP 配置无需增加字段。例如：

```json
{
  "mcp_url": "https://example.invalid/mcp",
  "mcp_tool": "share_create",
  "mcp_path_arg": "path",
  "mcp_period_arg": "period",
  "item_path_map": {"item-1": "/ppt/a.zip"}
}
```

未填写 `transport` 时按 `auto` 处理；若旧服务虽使用 `/sse` 路径但实际是 Streamable HTTP，可显式设置 `transport: "streamable_http"` 关闭自动老式 SSE 识别。旧路径模式不会因新增 fsid 功能而自动查询文件或强制 pwd。

## 主仓 `type=api` 卡券配置模板

在管理后台新建「API 卡券」时，填入如下字段（`Authorization` 值替换为你的 `NETDISK_BRIDGE_API_KEY`）：

- URL：`http://127.0.0.1:59189/deliver`
- Method：`POST`
- Content-Type：`application/json`
- Headers：`{"Authorization": "Bearer <NETDISK_BRIDGE_API_KEY>"}`
- Body：

```json
{
  "order_id": "{order_id}",
  "item_id": "{item_id}",
  "spec_value": "{spec_value}",
  "idempotency_key": "{idempotency_key}"
}
```

- Response Path：`content`
- 开启重试（主仓检测到请求体携带 `{idempotency_key}` 后才允许安全重试）

## 返回字段与限制

- 若上游返回的链接/提取码字段不在默认候选键（`link`/`share_url`/`shareUrl`/`url`/`shorturl` 与 `pwd`/`extract_code`/`extractCode`/`code`/`password`）内，请通过 `link_field`、`code_field` 显式指定。
- 本工具不实现 stdio 传输；若目标 MCP 仅支持 stdio，需要在其外层挂载 HTTP 适配。
