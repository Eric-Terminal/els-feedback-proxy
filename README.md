# ELS Feedback & Notification Service

面向 `ETOS LLM Studio` 的统一服务入口。当前承载反馈工单、客户端公告、意见征集、检查更新时间线、官方数据下发、上下文向导与匿名性能遥测。

## 功能概览
- `GET /v1/announcements`：返回已发布的客户端公告，支持 ETag 与 Cloudflare 边缘缓存
- `GET /v1/surveys`：返回已发布的意见征集，支持 ETag 与 Cloudflare 边缘缓存
- `POST /v1/surveys/:key/responses`：通过一次性 challenge、HMAC 与 PoW 保存匿名答卷
- `GET /v1/distribution/manifest`：返回客户端官方数据清单，支持 ETag 与 Cloudflare 边缘缓存
- `GET /v1/distribution/files/<sha256>/<文件名>`：下载内容寻址的不可变官方文件
- 官方数据清单也可下发 `provider.upsert` 配方，由客户端先预览再按合并策略写入 Provider 数据库
- `GET /v1/updates/timeline`：使用服务端 GitHub 凭据读取 `dev` 分支提交与 CI 状态，并通过内存、ETag 和 Cloudflare 共享缓存
- `POST /v1/guide/token`：签发按来源 IP 和 30 秒时间窗绑定的免费向导临时令牌
- `POST /v1/chat/completions`：提供标准 OpenAI Chat Completions SSE 接口；服务端固定免费模型、重建系统提示并限制单并发
- `GET /v1/guide/source-trees/<40 位 Commit SHA>`：返回固定 ETOS 仓库的完整源码树，并按不可变提交缓存
- `GET /v1/guide/source-packs/<40 位 Commit SHA>`：返回过滤后的纯文本源码 ZIP，供向导在客户端按当前版本缓存、全文搜索和分段读取
- `POST /v1/telemetry`：接收 iOS MetricKit 指标与诊断；不使用 PoW，不持久化来源 IP
- `GET /v1/admin/telemetry/status`：仅由管理监听器提供的遥测临时存储统计
- `GET /v1/admin/telemetry/manifest`：仅由管理监听器提供的待拉取文件清单
- `GET /v1/admin/telemetry/files/<payload_id>`：仅由管理监听器导出单个原始遥测文件
- `POST /v1/admin/telemetry/confirm`：仅在 Mac 完整校验落盘后精确确认并删除服务端文件
- `GET http://<内网地址>/`：仅由管理监听器提供的管理中心首页
- `GET http://<内网地址>/admin/announcements`：仅由管理监听器提供的公告编辑 WebUI
- `GET http://<内网地址>/admin/surveys`：仅由管理监听器提供的意见征集与私有统计 WebUI
- `GET http://<内网地址>/admin/distribution`：仅由管理监听器提供的官方数据管理 WebUI
- `POST /v1/feedback/challenge`：下发一次性 challenge（120 秒有效）
- `POST /v1/feedback/issues`：校验签名后先走 LLM 审核，再创建 GitHub Issue（可能为隐藏内容工单）
- `POST /v1/feedback/issues/:issue_number/comments`：在指定工单下发送评论（同样经过签名与 LLM 审核）
- `GET /v1/feedback/issues/:issue_number`：校验 ticket token 后返回过滤后的状态与公开评论
- `GET /v1/healthz`：健康检查
- `POST /v1/admin/self-update`：仅内网可用的自更新接口，下载指定 tag 的 Release 产物并替换当前二进制
- `GET /v1/admin/self-update/status`：仅内网可用的自动更新器状态接口

公告、意见征集、检查更新时间线、官方数据与反馈统一由 `https://feedback.els.ericterminal.com` 提供。检查更新接口只代理固定仓库的结构化提交数据，不接受任意 GitHub 地址；服务端复用 `GITHUB_TOKEN`，客户端不会接触 GitHub 凭据。意见征集定义保存在 `DATA_DIR/surveys.json`，匿名答卷保存在 `DATA_DIR/survey-responses.json`，仅包含答案、平台、应用版本、构建号、语言和提交时间，不记录 IP、设备标识或账号，也不会同步到 GitHub。客户端只能读取已发布内容，草稿、答卷和管理字段不会进入公开响应。

## 安全策略（方案B）
- UA 校验：必须包含 `ETOS LLM Studio`（兼容 `%20` 编码）
- 限流（固定窗口 15 分钟）
  - challenge：每 IP 30 次
  - 提交：每 IP 6 次
  - 查询：每 IP 60 次
- PoW（工作量证明）
  - challenge 下发 `pow_bits` 与 `pow_salt`
  - 提交时必须附带 `X-ELS-PoW-Nonce`（可选附带 `X-ELS-PoW-Hash`）
  - 服务端验证 `SHA256(METHOD\\nPATH\\nTIMESTAMP\\nBODY_HASH\\nCHALLENGE_ID\\nPOW_SALT\\nPOW_NONCE)` 前导零位
- challenge + HMAC 签名
  - 时间窗容忍：`±90 秒`
  - challenge 单次使用
  - 签名失败累计阈值：5 次，封禁 10 分钟
- 重复提交拦截：同 IP + 同内容摘要，10 分钟内重复返回 `409`
- LLM 审核
  - 非违规内容优先放行
  - 违规或审核异常（最多重试 3 次后仍失败）会走“隐藏内容工单”
  - 原文写入 `DATA_DIR/review-blocked/` 单条 Markdown 留档，GitHub 仅保留 archive_id 提示

## 环境变量
- `PORT`：监听端口（默认 `8080`）
- `ADMIN_LISTEN_ADDR`：管理服务监听地址；启用公告管理或自更新时必填，例如 `:8521`、`127.0.0.1:8521` 或 `192.168.31.102:8521`
- `GITHUB_TOKEN`：Fine-grained PAT（必填）
- `GITHUB_OWNER`：默认 `Eric-Terminal`
- `GITHUB_REPO`：默认 `ETOS-LLM-Studio`
- `GITHUB_TOKEN_LOGIN`：令牌所属账号 login（可选，不填会尝试自动调用 GitHub `/user` 获取）
- `DEVELOPER_GITHUB_LOGINS`：额外开发者账号列表（可选，逗号分隔）
- `DATA_DIR`：本地数据目录（默认 `./data`）
- `REQUIRED_UA_KEYWORD`：默认 `ETOS LLM Studio`
- `POW_DIFFICULTY_BITS`：PoW 难度（默认 `20`，范围 `0~30`）
- `MODERATION_ENABLED`：是否启用审核（默认 `true`）
- `MODERATION_API_BASE_URL`：审核 API 基础地址（必填，OpenAI 兼容接口）
- `MODERATION_API_KEY`：审核 API Key（必填）
- `MODERATION_MODEL`：审核模型名（必填）
- `MODERATION_TIMEOUT_SECONDS`：单次审核超时秒数（默认 `15`）
- `MODERATION_MAX_RETRIES`：审核失败重试次数（默认 `3`）
- `MODERATION_TEMPERATURE`：审核温度（默认 `0`）
- `GUIDE_ENABLED`：是否启用内置免费向导代理（默认 `false`）
- `GUIDE_TOKEN_SECRET`：签发 30 秒临时令牌的服务端秘密；启用向导时必填且至少 32 个字符
- `GUIDE_UPSTREAM_BASE_URL`：免费向导的 OpenAI 兼容上游地址（默认 `https://api.ericterminal.com/v1`）
- `GUIDE_UPSTREAM_API_KEY`：免费向导上游 API Key；只保存在服务端环境中
- `GUIDE_IP_CONCURRENCY`：同一来源 IP 的免费向导并发上限（默认 `1`，范围 `1~16`）
- `GUIDE_REQUEST_TIMEOUT_SECONDS`：免费向导等待上游开始响应的超时（默认 `180` 秒，范围 `30~600`）；流式回答开始后不限制总时长
- `REDIS_ADDR`：Redis 地址（可选，示例 `127.0.0.1:6379`）
- `REDIS_PASSWORD`：Redis 密码（可选）
- `REDIS_DB`：Redis DB（默认 `0`）
- `REDIS_KEY_PREFIX`：Redis Key 前缀（默认 `els-feedback`）
- `TRUSTED_PROXY_CIDRS`：可信反向代理网段（默认仅本机）；Tunnel 在其他主机时应填写其内网地址，例如 `192.168.31.101/32`
- `COMMENT_LIMIT_PER_WINDOW`：评论限流（默认 `20`，每 15 分钟）
- `SELF_UPDATE_SECRET`：自动更新 webhook 密钥；留空则禁用自动更新接口
- `SELF_UPDATE_REPO_OWNER`：自动更新下载源仓库 owner（默认 `Eric-Terminal`）
- `SELF_UPDATE_REPO_NAME`：自动更新下载源仓库名（默认 `els-feedback-proxy`）
- `SELF_UPDATE_GITHUB_TOKEN`：自动更新读取 Release 时使用的 GitHub Token（可选，公开仓库可不填）
- `SELF_UPDATE_SERVICE_NAME`：更新完成后重启的 systemd 服务名（默认 `els-feedback-proxy`）
- `SELF_UPDATE_WORKING_DIR`：自动更新工作目录（可选，默认取当前可执行文件所在目录）
- `ANNOUNCEMENT_ADMIN_TOKEN`：管理 CLI 与 API 访问令牌（至少 16 个字符）；与管理台网页登录凭据独立
- `ADMIN_WEB_USERNAME`：管理页面登录用户名（1~64 个字符，不含空白或控制字符）；启用管理 WebUI 时必须与 `ADMIN_WEB_PASSWORD` 同时配置
- `ADMIN_WEB_PASSWORD`：管理页面登录密码（至少 12 个字符）；不支持任何免登录模式
- `ANNOUNCEMENT_CACHE_MAX_AGE_SECONDS`：Cloudflare 边缘缓存秒数（默认 `300`，范围 `30~3600`）
- `ADMIN_LOGIN_LIMIT_PER_WINDOW`：管理页面每 IP 登录尝试上限（默认 `10`，每 15 分钟）
- `TELEMETRY_RATE_LIMIT_PER_MINUTE`：每个来源 IP 每分钟可提交的遥测批次数（默认 `30`，仅保存在进程内）
- `TELEMETRY_RETENTION_DAYS`：服务端临时遥测保留天数（默认 `30`，范围 `1~365`）
- `TELEMETRY_MAX_TOTAL_BYTES`：服务端临时遥测总字节上限（默认 `2147483648`）

当配置 `REDIS_ADDR` 且可连通时，限流与去重会自动升级为 Redis 全局模式；连接失败会自动回退到内存模式。

内置向导不复用反馈 challenge、PoW 或 App Attest。客户端系统消息会被丢弃，服务端重新注入固定职责边界，并把用户消息和工具结果作为低权限 JSON 数据包裹后再发往固定的 `Qwen/Qwen3.5-27B`。服务端不记录请求体、响应体或对话，只输出请求 ID、线路、状态、耗时和归一化错误类型。源码树与源码包接口和免费模型开关彼此独立；它们只代理配置仓库的完整 40 位 Commit SHA，并把不可变结果分别缓存到 `DATA_DIR/guide-source-trees/` 与 `DATA_DIR/guide-source-packs/`。源码包仅保留允许的 UTF-8 文本源码和配置文件，不包含图片、模型或其他二进制资源。

性能遥测是一个独立边界：它不使用反馈 challenge、PoW、Redis 限流或 App
Attest。来源 IP 只进入进程内一分钟固定窗口限流键，既不写入遥测文件，也不写入
磁盘去重状态。服务端同时接收旧客户端的 schema v1 和当前客户端的 schema v2，
并用请求版本回显响应；v2 在客户端把 MetricKit 递归调用栈压成带父帧编号与深度的
线性数组，避免异常深度数据在手机上反复递归解码和编码。服务端严格校验 schema、原始 payload SHA-256、时间、应用与平台
元数据，并要求聊天原文、API 请求体、API 响应体、凭据和用户标识五项隐私声明
全部为 `false`。

每次请求最多包含 16 条遥测且总请求体不超过 4 MiB，不接受压缩请求体。通过
校验的原始 envelope 按接收日期写入
`DATA_DIR/telemetry/records/YYYY-MM-DD/`，持久化去重键避免客户端重试产生副本。
默认临时保留 30 天、总量上限 2 GiB；启动、每次写入及每六小时会执行清理。
超出配额时先删除最旧普通指标，再删除最旧诊断；新普通指标不会为了腾出空间而
淘汰已有诊断。

## 管理页面

按零信任要求，管理页面不支持内网免登录。配置受保护的管理监听地址以及独立的网页登录用户名与密码（管理 CLI 继续使用 `ANNOUNCEMENT_ADMIN_TOKEN`）：

```text
ADMIN_LISTEN_ADDR=127.0.0.1:8521
ANNOUNCEMENT_ADMIN_TOKEN=<CLI_API_TOKEN>
ADMIN_WEB_USERNAME=admin
ADMIN_WEB_PASSWORD=<STRONG_WEB_PASSWORD>
```

访问以下页面时均需先通过用户名与密码认证；服务端维护有状态会话，退出登录或重启进程后旧会话立即失效：

```text
http://127.0.0.1:8521/
http://127.0.0.1:8521/admin/announcements
http://127.0.0.1:8521/admin/surveys
http://127.0.0.1:8521/admin/device-messages
http://127.0.0.1:8521/admin/distribution
```

公网监听器不会注册 `/admin/*` 和 `/v1/admin/*`。管理监听地址完全由部署配置决定；当前家庭服务器通过防火墙、端口映射和 Cloudflare Tunnel 路由保证 `8521` 不暴露到公网。

公告页面支持：

- 创建、编辑和删除公告
- 保存草稿或立即发布
- 为同一公告复制不同语言版本
- 限制 iOS、watchOS、最低构建号和最高构建号
- 预览客户端标题、正文与通知级别

公告编号相同的条目会被客户端视为同一公告的语言版本。客户端按语言选择最佳匹配项；需要同时发布多条独立公告时，使用不同编号。

意见征集页面支持：

- 创建单选、多选与允许自定义输入的问题
- 保存草稿或按语言、平台和构建号开始征集
- 查看只存在于服务端本地的选项统计和自定义回答
- 复制语言版本；收到首份答卷后冻结题目，只允许开始或停止征集

客户端通过 PoW 提交答卷，成功提交或主动关闭后不会再次展示同一条征集。客户端只显示简短的“匿名提交”提示。

官方数据页面支持：

- 上传、替换、停用和删除官方文件
- 为每个文件配置显示名称与客户端 `Documents` 内的目标目录
- 展示文件大小、SHA-256 和公开下载地址
- 单文件最大 32 MiB；目标目录不允许跳出客户端 `Documents`

公开下发的数据可以被任何客户端和访问者下载。不要在这里上传拥有服务端权限的 API Key、管理口令或其他机密；需要保密的能力应由服务端代为调用。

## 设备留言

在管理首页打开“设备留言”（`/admin/device-messages`），从新版本客户端创建的 GitHub 工单正文复制设备标识，填写标题、留言、可选的关联工单与内部备注。备注仅后台可见。可以添加文字、单选或多选问题；不添加问题时，客户端只需确认收到。

用户启动 iOS、watchOS 或 macOS 客户端时，通过 `GET /v1/device-messages` 获取本机待回答留言；`POST /v1/device-messages/:key/responses` 提交回答或拒绝。成功回答与关闭状态在同一次原子写入中保存，原答卷重试返回成功且不会覆盖已有回答。后台可查看回答、关闭留言、删除留言及其回答，继续追问需要新建留言。普通 GitHub 反馈流程不受影响；私密回答不调用 GitHub 或审核模型。

设备标识为 32 字节随机安装凭据的 SHA-256，小写十六进制。凭据仅保存在客户端应用沙盒并排除备份与同步；删除本地应用数据后产生新身份。标识可公开，凭据必须保密。客户端以 `Authorization: Bearer <64位十六进制凭据>` 与 `X-ELS-Device-ID` 认证留言请求；仅持有公开标识不能读取或回答留言。新反馈正文的可选 `device_id` 同样须匹配 Bearer 凭据，旧客户端省略该字段时沿用原有反馈验证。遥测协议及内容保持不变，不携带设备标识。

私密接口及错误响应均使用 `private, no-store` 和 CDN `no-store`，不要为 `/v1/device-messages*` 配置缓存，也不要记录 Authorization 请求头或回答正文。该路径必须在边缘缓存规则中保持绕过缓存，独立于公开公告。管理接口 `/v1/admin/device-messages`（GET/POST）、`/:key/close`（POST）及 `/:key`（DELETE）只在管理监听器注册，沿用管理认证与同源检查。

记录保存在 `DATA_DIR/device-messages.json`，文件权限为 `0600`，每台设备最多 10 条待处理留言、总计最多 10000 条记录。记录保留到管理员删除；请及时删除不再需要的联系方式。客户端每次启动最多自动显示一条，“稍后再说”不提交回答，下次启动仍可收到。旧反馈无法自动关联到新标识；清除本地身份后，原留言也无法再送达。

## 管理 CLI

CLI 通过独立管理监听器调用与 WebUI 相同的管理 API，不会直接修改数据文件。通过 SSH 登录服务器后，先将 `ANNOUNCEMENT_ADMIN_TOKEN` 注入当前进程环境，再执行：

```bash
./els-feedback-proxy announcement list
./els-feedback-proxy announcement create --file announcement.json
./els-feedback-proxy announcement update --key <公告-key> --file announcement.json
./els-feedback-proxy announcement delete --key <公告-key>

./els-feedback-proxy survey list
./els-feedback-proxy survey create --file survey.json
./els-feedback-proxy survey update --key <征集-key> --file survey.json
./els-feedback-proxy survey results --key <征集-key>
./els-feedback-proxy survey delete --key <征集-key>

./els-feedback-proxy distribution list
./els-feedback-proxy distribution upload --name <名称> --path /Documents/<目录> --file <本地文件>
./els-feedback-proxy distribution update --key <数据-key> --name <名称> --path /Documents/<目录> [--file <替换文件>]
./els-feedback-proxy distribution delete --key <数据-key>
./els-feedback-proxy distribution action list
./els-feedback-proxy distribution action upload --file docs/distribution-provider-action.example.json
./els-feedback-proxy distribution action update --key <操作-key> [--file <新配方.json>]
./els-feedback-proxy distribution action delete --key <操作-key>

./els-feedback-proxy telemetry status
./els-feedback-proxy telemetry manifest
./els-feedback-proxy telemetry export --payload-id <SHA-256>
printf '%s' '{"payload_ids":["<SHA-256>"]}' | ./els-feedback-proxy telemetry confirm --file -
```

默认管理 API 地址为 `http://127.0.0.1:8521`。使用其他监听地址时，可以设置 `ELS_ADMIN_URL`，也可以为单次命令传入 `--admin-url`：

```bash
ELS_ADMIN_URL=http://192.168.31.102:8521 ./els-feedback-proxy announcement list
```

公告与意见征集的 `create`、`update` 支持用 `--file -` 从标准输入读取 JSON。官方文件与 Provider 操作的 `upload`、`update` 可加 `--disabled` 暂停公开下发。Provider 操作只描述受支持字段的合并方式，不接受任意 SQL；客户端会在手动同步前显示将下载的文件和将修改的提供商。所有成功响应均输出格式化 JSON，方便人工查看或继续交给其他命令处理。完整用法可通过对应命令的 `--help` 查看。

Provider 操作配方可从 [`docs/distribution-provider-action.example.json`](docs/distribution-provider-action.example.json) 复制后修改。发布时应保持 Provider 和模型 UUID 稳定；每次改变同一操作的内容都必须递增 `revision`。合并策略支持以下值：

- `provider_fields`、`proxy_configuration`、`models.fields`、`models.is_activated`：`update_if_unmodified`、`server_wins`、`preserve_local`
- `api_keys`：`preserve_local_if_nonempty`、`server_wins`、`append_unique`、`update_if_unmodified`
- `header_overrides`：`update_if_unmodified`、`server_wins`、`preserve_local`、`merge_server_wins`
- `models.on_missing`：`insert`、`skip`；`models.on_removed`：`preserve`、`delete_if_unmodified`
- `models.user_models`：`preserve`、`delete`
- `if_user_deleted`：`keep_deleted`、`restore_on_manual_sync`、`force_restore`

通常使用示例中的保守策略：官方未被用户修改的字段随版本更新，本机 API Key、代理、模型启用状态和用户自建模型保持不变。服务端在上传时会校验配方结构、HTTPS 地址、UUID、策略值及同一操作的 revision 单调性。

遥测 `export` 会逐字节输出原始 JSON，不做格式化。只有接收端已经核对清单中的
`size_bytes`、`file_sha256` 且确认文件是有效 JSON 后，才可调用 `confirm`。
确认接口按 `payload_id` 精确删除，并允许网络重试导致的重复确认。

## Mac 遥测归档与分析

`scripts/telemetry-pull.sh` 是需要在 iTerm 中保持运行的前台脚本，不会安装
LaunchAgent 或后台服务。它通过 SSH 在服务器上加载 `.env` 并调用管理 CLI，
因此 `ANNOUNCEMENT_ADMIN_TOKEN` 不会进入 Mac 的参数、文件或日志。长期归档
默认写入运行命令时所在的目录，也可通过 `--archive` 显式指定。

执行单轮拉取或保持前台定时拉取：

```bash
cd /path/to/ETOS-Telemetry
/path/to/els-feedback-proxy/scripts/telemetry-pull.sh --host <SSH用户@服务器> --once
/path/to/els-feedback-proxy/scripts/telemetry-pull.sh --host <SSH用户@服务器> --interval 900
```

脚本会保存每轮服务端清单，并按服务端 UTC 接收日期写入
`raw/YYYY-MM-DD/`。每个文件必须通过清单字节数、文件 SHA-256、JSON schema
与五项隐私声明校验，之后才会从 `.partial` 原子替换为正式文件。所有文件完成
校验后，脚本最多每 512 个 ID 调用一次精确确认；中途中断时，下轮会重新验证已
落盘文件再确认。

分析脚本会按 App 构建、分发渠道、iOS 版本和设备类型生成原始索引，
按日期与构建的样本分组、MetricKit/MXSignpost 直方图的 P50/P90/P99、
CPU/内存/磁盘/网络等测量值、Signpost 调用次数、诊断列表与完整调用栈、
分析器未识别字段和解析失败清单、Markdown 摘要、逐文件符号化 JSON 与缺失
dSYM UUID 清单：

```bash
/path/to/els-feedback-proxy/scripts/telemetry-analyze.sh \
  --xcarchive '/path/to/Xcode Cloud Build.xcarchive'
```

可以重复传入 `--xcarchive` 或 `--dsym`。工具先使用 `dwarfdump --uuid` 做严格
UUID 匹配，再用 `atos` 将地址转换为函数和源码行；没有显式路径时默认按 UUID
使用 Spotlight 查找本机 dSYM。Apple 说明只有构建 UUID 匹配的 dSYM 才能正确
符号化，相关规则见
[Adding identifiable symbol names to a crash report](https://developer.apple.com/documentation/xcode/adding-identifiable-symbol-names-to-a-crash-report)。
直方图分位数以桶上界近似。跨构建比较时应保持分发渠道、iOS 版本、设备类型
与单位一致；摘要中的长尾和高频项是定位线索，不会自动证明某段代码就是根因。

分析优先使用每个 MetricKit 报告内部的构建号；`captured_build` 保留上传时的
外层构建号，`build_source` 说明归因来源。分组同时区分 Bundle、完整指标与仅
磁盘空间指标，以及 MetricKit 的 TestFlight 标记证据；标记与外层渠道冲突时
会明确保留冲突，不把其他 App 的诊断或不同覆盖范围的数据混为同一组。
直方图支持数组和字典两种桶格式；历史客户端把计数 0/1 写成布尔的情况仅在
已知计数字段还原。Signpost 优先读取 `totalSignpostCount`。

非有限、负数及特定磁盘字段中不合理的 EB 级读数单独写入
`measurement-outliers.csv`，保留来源和原值，不参与资源均值或分位数。
诊断详情逐线程保留深度、采样数和归因标记；只有明确归因的线程进入
`top_frame`，没有该标记时留空。原始文件不被改写。

本地回归包含损坏传输、重复确认、Swift 生成请求到 Go 再到 Mac 归档分析，以及
真实临时 dSYM/UUID/`atos` 符号化：

```bash
scripts/tests/telemetry-pull-test.sh
scripts/tests/telemetry-e2e-local.sh
scripts/tests/telemetry-symbolication-test.sh
```

## Cloudflare 缓存与防护

服务会为公告、意见征集定义、官方数据清单和文件返回 `Cloudflare-CDN-Cache-Control`。公告、征集与清单提供内容 ETag；文件 URL 包含 SHA-256，内容变化后 URL 也会变化，因此可以长期不可变缓存。建议在 Cloudflare Cache Rules 中缓存这些只读路径，同时让答卷和反馈提交接口保持绕过缓存。

推荐规则：

- `/v1/announcements`：Eligible for cache，Edge TTL 遵循源站缓存控制
- `/v1/surveys`：Eligible for cache，Edge TTL 遵循源站缓存控制
- `/v1/distribution/manifest`：Eligible for cache，Edge TTL 遵循源站缓存控制
- `/v1/distribution/files/*`：Eligible for cache，Edge TTL 遵循源站缓存控制
- `/v1/surveys/*`、`/v1/feedback/*`、`/v1/telemetry`、`/v1/github/webhooks`：Bypass cache；精确的 `/v1/surveys` 读取规则应排在通配规则之前
- 在 Cloudflare Rate Limiting Rules 中为 challenge、提交和评论入口设置边缘限流；源站仍保留 Redis 限流与 PoW 作为第二层保护

Cloudflare Tunnel 隐藏了家庭网络源站地址。不要把公开端口或管理端口映射到家庭公网；管理端口只能通过局域网直连。

## 本地运行
```bash
go mod tidy
go run ./cmd/server
```

## Docker 运行
```bash
docker build -t els-feedback-proxy .
docker run --rm -p 8080:8080 \
  -e GITHUB_TOKEN=your_token \
  -e GITHUB_OWNER=Eric-Terminal \
  -e GITHUB_REPO=ETOS-LLM-Studio \
  els-feedback-proxy
```

## Docker Compose（含 Redis）
```bash
docker compose up -d --build
```

## 自动发布与自动更新
推荐链路：

1. 本仓库 push 新 tag，例如 `v0.1.4`
2. GitHub Actions 运行测试并通过 GoReleaser 生成 Release 资产
3. GitHub `release` webhook 向生产环境发送 `published` 事件
4. 服务端校验 webhook 签名后，根据 tag 调用 GitHub Releases API，自动下载适用于当前机器的归档与 `checksums.txt`
5. 服务端校验 SHA256、备份当前二进制、原地替换并调度 `systemctl restart`

这样服务器不需要安装 Go 工具链，也不会在生产机上重新编译。

### GitHub Webhook

- Payload URL：`https://feedback.els.ericterminal.com/v1/github/webhooks`
- Content type：`application/json`
- 服务端仓库 Event：`Releases`（发布自动更新）
- 客户端反馈仓库 Event：`Pushes`（代码推送后清除反馈状态缓存）
- Secret：与服务器 `GITHUB_WEBHOOK_SECRET` 相同

反馈仓库使用 `GITHUB_OWNER/GITHUB_REPO`，发布仓库使用 `SELF_UPDATE_REPO_OWNER/SELF_UPDATE_REPO_NAME`，两者分别校验。反馈推送事件不要求开启服务端自动更新，也不会触发发布；未配置客户端仓库 Webhook 时，原有一小时状态缓存仍按 TTL 过期。

反馈状态接口独立读取 GitHub Issue 时间线中的 `referenced` 事件，并在 `timeline_events` 中返回关联 Commit 的完整信息。提交信息中的 `#133` 等引用由 GitHub 识别，无需额外评论。正文、评论和 Commit 消息按原文返回，供客户端渲染 Markdown；提交接口原有的 4000 字符校验会拒绝超长输入，不会静默截断，GitHub 开发者回复的读取不受这一输入限制。

`updated_at` 表示 Issue、评论和引用提交中的最新动态时间，避免 GitHub 仅新增引用而不更新 Issue 时间时漏掉进度。时间线或 Commit 读取失败会返回查询错误，不把不完整结果缓存成空动态。客户端按引用事件 ID 保存通知基线，在启动或刷新成功后发送本地提醒；服务端不会向 APNs 推送。

### 健康检查返回
`GET /v1/healthz` 现在会额外返回：
- `version`
- `commit`
- `build_time`
- `self_update_enabled`

## 客户端签名串
提交反馈时签名文本格式：

```text
METHOD
PATH
TIMESTAMP
SHA256(BODY)
NONCE
```

默认 `METHOD=POST`，`PATH=/v1/feedback/issues`。

## 客户端 PoW 串
提交反馈时 PoW 文本格式：

```text
METHOD
PATH
TIMESTAMP
SHA256(BODY)
CHALLENGE_ID
POW_SALT
POW_NONCE
```

评论提交时签名串与 PoW 串与创建工单一致，仅 `PATH` 改为：

```text
/v1/feedback/issues/{issue_number}/comments
```

## 审核响应说明
- 正常放行：`200`
- 隐藏内容工单：`202`
  - 额外字段：
    - `moderation_blocked: true`
    - `archive_id: string`
    - `moderation_message: string`

评论接口同样适用 `200/202` 语义：
- `200`：评论已公开发布
- `202`：评论已被隐藏并改发占位评论（附 `archive_id`）

## 令牌账号与仓库所有者分离说明
可以使用“小号 token + 主号仓库”模式：
- `GITHUB_TOKEN` 使用小号 PAT
- `GITHUB_OWNER/GITHUB_REPO` 指向主仓库
- 小号需具备目标仓库 Issues 读写权限

服务会用 `GITHUB_TOKEN_LOGIN`（或自动识别 login）与 `DEVELOPER_GITHUB_LOGINS` 标记开发者评论身份，便于客户端区分“开发者回复”。
