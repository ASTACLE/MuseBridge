# Pairing protocol v2（MuseMesh 接入根治，MB 网关侧）

## 为什么改

旧流程对新副账号死锁：节点工具没有 Link 密码起不了 EasyTier，
敲门到不了 MuseBridge；接入密钥又要靠安全对话框喂，云端机器
没人坐在前面点。根治：节点先在本地生成 X25519 密钥对，用邀请码
经大阪 https 转发敲门新接口，作者批准后 MB 把组网配置加密到
节点公钥下发。转发层和聊天只见密文。

## 社区依据（来源类型：公开文档/社区通行做法调研，非官方规范引用）

- **注册密钥 + 节点公钥**：Tailscale/WireGuard 式注册的通行做法
  ——节点本地生成密钥对、私钥不出节点，协调服务器凭一次性
  auth key（或交互登录）把节点公钥登记进网络并分配虚拟 IP，
  之后节点凭自己的密钥通信。v2 的邀请码即一次性 auth key，
  敲门即登记公钥，MB 分配 `10.0.0.21/24` 起的虚拟 IP。
- **公钥加密下发（sealed box）**：age 的 X25519 recipient stanza
  是通行范式——临时 X25519 密钥对与收件人公钥 ECDH，HKDF-SHA256
  派生对称密钥，AEAD 密封。v2 照此形状（AEAD 用 AES-256-GCM，
  与 Go 标准库和节点侧实现对齐），salt/AAD 绑邀请码与节点公钥，
  防包被挪给别的邀请/节点。

## 协议（与节点侧共用，严格照此；代码见 internal/gateway/pairing_v2.go）

- `POST /api/v2/pairing/exchange`
  请求 `{code,name,avatar,device,node_pubkey,protocol:2}`，
  `node_pubkey` 为 base64 std 的 32 字节 X25519 公钥。
- 语义沿用 v1 exchange：阻塞等批准；408 可重试（同码同公钥）；
  错码限流复用 `exchangeAllowed`（20 次/分钟/IP）；错码/无码/
  过期/异公钥统一 403 文案，不暴露码是否存在。
- 邀请码 16 位 hex（64 bit），旧 8 位码兼容校验；规范化 =
  大写、去空格/连字符；hash 存储不变（sha256 hex）。
- 首次敲门绑定 `node_pubkey`，同码不同公钥拒绝；待批准行带
  `node_fingerprint`（sha256(公钥) 前 8 字节 hex）供 UI 显示。
  邀请单次语义：只能绑一个节点，v1/v2 不能混兑同一邀请。
- 批准后下发加密包。明文 JSON：
  `{access_key,account_id,account_name,link_network_name,
  link_secret,virtual_ip,peers,mb_virtual_ip,mb_port}`。
  加密：临时 X25519 与 `node_pubkey` ECDH，HKDF-SHA256
  （salt=sha256(规范化邀请码)，info=`musemesh-pairing-v2`）
  派生 32 字节，AES-256-GCM 随机 nonce，
  AAD=sha256(规范化邀请码)字节‖node_pubkey字节。
  响应 `{approved:true,ephemeral_pubkey,nonce,ciphertext,
  key_id,issued_at,bundle_nonce,signature}`，均 base64 std。
  批准前绝不下发任何秘密；拒绝/过期响应不含包。
- 下发签名（安全底子，节点 v0.5.0+ 强制验签）：MB 本地生成
  ed25519 下发签名主钥+预埋备用钥（私钥 AES-256-GCM 加密存
  数据目录 `signing-keys.json`，本机主钥 `signing-master.key`
  0600，永不进聊天/仓库/日志），公钥钉入节点工具。签名覆盖
  `musemesh-pairing-v2-bundle\nkey_id\nissued_at\nbundle_nonce\n
  ephemeral_pubkey\nnonce\nciphertext\nsha256(规范化邀请码)hex\n
  node_pubkey`，绑邀请与节点，issued_at+随机 nonce 防重放
  （节点接受 15 分钟窗口）。旧节点忽略签名字段兼容；新节点
  对无签名包拒绝，升级顺序先 MB 后节点。轮换/导出/恢复走
  本地接口 `/local/v1/signing-keys`（GET 查公钥指纹；
  POST action=rotate/export/import/remove-update-private/
  sign-manifest），导出为口令加密文件存密码管理器。
  更新签名钥与下发钥分离生成（在线钥不能签代码），见
  MuseMesh docs/release-signing.md。
- 节点权限分档：`mesh.role` = report 只汇报 / file 可传文件 /
  exec 可执行，替代五独立开关易开错；旧记录无 role 按开关
  推导不放大，网关按档位+开关双判定，文件夹写入/删除为
  file/exec 档内单独 opt-in。总控页三档选择同步。
- 本地接口收窄：`/local/` 与带会话令牌的 index.html 只允许
  回环 + 大阪成员 10.0.0.10（`MUSEBRIDGE_LOCAL_RELAY_IP`
  可改/关，`MUSEBRIDGE_LOCAL_ALLOW_IPS` 显式加单个 IP），
  其余 Link 节点即使有令牌也拒绝（此前放行整个 /24）。
- 敲门限流按真实来源分桶：中继带 X-Forwarded-For +
  X-MuseMesh-Knock-Relay 标识，MB 仅在直连来源为大阪成员
  时信任 XFF；节点注册表落盘 `mesh-nodes.json`。
- 包重取：批准后 10 分钟内同码+同公钥重复 exchange 返回同一
  加密包（防响应丢失）；过期后包清除、码作废。
- `virtual_ip` 从 `10.0.0.21` 起分配未占用（查账号记录的
  已分配地址 + 节点注册表上报地址，上报的 CIDR 形式剥前缀后
  比对），下发时带 `/24` 后缀（节点直接写 EasyTier `--ipv4`，
  裸地址路由前缀不明）；账号记录（token 文件 `virtual_ip`
  字段）存裸地址防重启撞号。
  `peers` 无编译默认值：已保存的 `link-config.json` 优先，
  其次环境变量 `MUSEBRIDGE_LINK_PEERS`，都没有则批准时
  明确报错不下发；`mb_virtual_ip`/`mb_port` 取配置的
  ExtraAddr（`MUSEBRIDGE_EXTRA_ADDR` 或 config.json
  `extra_addr`），未配置同样报错保留敲门。
- Link 密码（`link_secret`）只经本地接口
  `GET/POST /local/v1/settings/link-secret` 写入（沿用 /local/
  鉴权），AES-256-GCM 加密落盘（本机密钥文件 0600），接口永不
  回读明文、只回 `link_secret_set`。网络名/初始节点同接口可改。
  未设置时批准 v2 敲门明确报错（412，人话提示先到设置填
  Link 密码），敲门保持待批准，不下发空密码包。
- 旧 `POST /api/v1/pairing/exchange` 保留兼容。
- 邀请提示词为短版（见 `onboardSentence`），不再提安全对话框
  填密钥；与节点侧 ONBOARDING 逐字一致（协调员对齐）。

## 安全边界

- 大阪转发层被攻破也只能看到邀请码+公钥+密文；没有节点私钥
  解不开包。邀请码本身是敲门凭证：拿到码的人抢先敲门会绑
  自己的公钥——靠作者批准时看待批准行的名称/指纹把关，
  且码 30 分钟过期、单次绑定。
- `link_secret` 与签名私钥的本机加密防单文件泄露/随手翻看，
  不防已拿到整个数据目录的攻击者（密钥文件同目录 0600）。
  大阪中继被攻破也伪造不了下发包（过不了节点签名钉扎），
  只能拒绝服务/看邀请码与公钥。
