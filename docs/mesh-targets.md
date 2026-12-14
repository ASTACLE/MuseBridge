# MuseMesh 目标解析与节点名单（MB 侧）

节点给对端发文件/派任务时，目标 `to` 不必是 account_id，
三种写法都认（`internal/gateway/mesh.go` 的
`resolveMeshTarget`，`POST /api/v1/mesh/send-file` 与
`POST /api/v1/mesh/submit` 共用）：

1. **account_id**（如 `tok_…`）：最准，永远不歧义。停用账号
   按 id 仍能解析到，随后回「目标账号已停用」拒绝（与文件
   传输开关关闭的文案区分，修法不同）。
2. **账号名**（MB 账号页上的名字）：只匹配活跃账号。
3. **节点名**（节点工具在 `POST /api/v1/node/status` 的
   `name` 字段自报的名字，去首尾空白、≤64 字；没报或报空
   时回退账号名）：只匹配活跃账号。peers 的 `node_name`
   就是这个上报名。

账号名与节点名合并判定：同一个名字对应多个不同账号时
**不猜**，回 `409` 并列出候选（标注「账号名 X / 节点名 Y」
+ account_id 后缀），调用方改用 account_id 重发。名字谁都
不对应时回 `404`，文案列出当前可用目标名（活跃账号的
账号名、以及与账号名不同的节点名，重名带 id 后缀），
不暴露任何 hash/密钥。

## 节点名单 GET /api/v1/mesh/peers

需 Bearer 认证（任意有效账号）。返回每个账号一行：

```json
{"peers":[
  {"account_id":"tok_…","name":"主号","node_name":"htch-runtime",
   "status":"active","online":true,"virtual_ip":"10.0.0.22",
   "network_up":true,"version":"v0.3.1","self":false}
]}
```

- `online`：节点最近 3 分钟内上报过状态；从未上报的账号
  `online:false` 且无节点字段，不造假数据。
- `network_up`：只在在线且节点自报组网正常时为 true，
  过期上报不冒充组网正常。
- `virtual_ip`：节点自报优先，没有则用 MB 配对时分配的地址。
- `self`：标记调用方自己那一行。
- 不含 hash、密钥或任何凭据材料。

节点侧协议说明（send-file/submit 的 `to` 语义、peers 用法）
以 MuseMesh 仓 `docs/protocol.md` 为准，两边同步维护。
