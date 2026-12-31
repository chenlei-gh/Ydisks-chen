# 网盘 MCP 本地 HTTP 桥接服务（`cmd/netdisk-mcp-bridge`）

本工具将主仓现有的 `type=api` 动态卡密能力（`internal/adapter/api_delivery_client.go`）与标准 MCP Streamable HTTP（JSON-RPC 2.0 `tools/call`）解耦连接，**不修改主仓发货状态机、数据库或 OpenAPI 契约**。

## 为什么不在源码里预置百度网盘地址和工具名

当前尚未在真实账号下核实百度网盘官方 MCP 的实际网关 URL、Tool 名称及参数名，因此本工具要求全部通过配置文件显式提供，**禁止内置未验证的外部接口猜测**。

## 安全与风控约束

- 令牌通过环境变量（`bridge_api_key_env`、`mcp_auth_env`）注入，禁止把明文 Token 写入 JSON 配置文件或仓库。
- 仅允许 `item_path_map` 显式白名单内的商品触发分享（优先匹配 `"item_id:spec_value"`，未命中回退 `"item_id"`），未登记商品返回 `404`。
- 按主仓传入的 `idempotency_key` 做在途并发去重与原子 JSON 文件持久化，避免网络重试重复创建外链。
- 内置上游调用最小间隔节流（默认 `3000ms`）与连续失败熔断（默认 3 次失败后冷却 `60000ms`）。

## 启动步骤

1. 复制 `config.example.json` 为本机私有配置（如 `netdisk-mcp-bridge.json`，勿提交仓库），填入核实后的官方 MCP 地址、工具名、参数名与商品白名单路径映射。
2. 在运行环境中设置环境变量 `NETDISK_BRIDGE_API_KEY` 与 `NETDISK_MCP_TOKEN`。
3. 启动服务：

```bash
go run ./cmd/netdisk-mcp-bridge -config netdisk-mcp-bridge.json
```

4. 健康检查：

```bash
curl -fsS http://127.0.0.1:59189/health
```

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

## 当前限制

- 仅实现 **Streamable HTTP** 传输（支持 `application/json` 与 `text/event-stream` SSE）；若目标官方 MCP 仅支持 `stdio`，需在其外层挂载 HTTP 适配或后续再扩展 stdio 传输。
- 若上游返回的链接/提取码字段不在默认候选键（`link`/`share_url`/`shareUrl`/`url`/`shorturl` 与 `pwd`/`extract_code`/`extractCode`/`code`/`password`）内，请通过 `link_field`、`code_field` 显式指定。
