# 变更日志

本文件记录 OneSSH 的重要变更，格式参考 [Keep a Changelog](https://keepachangelog.com/)。

## [未发布]

### 修复

- 在线编辑与 MCP `file_write` / `file_edit` 改为原地覆盖已有文件：不再换成新 inode，符号链接保持为链接并改写其目标，硬链接、属主属组与以单文件 bind mount 挂进容器的文件保持一致；`file_edit` 与未传 `mode` 的 `file_write` 保留原权限（此前固定写成 `0644`）。新文件仍先写临时文件再 rename。路径策略启用时，`file_write` / `file_edit` 放行后直接写已校验的真实路径（[#47](https://github.com/Lynricsy/OneSSH/issues/47)）。
- 终端：关闭会话后新开的会话不再显示上一个会话残留的乱码，每个终端使用独立的 Ghostty WASM 实例（上游 ghostty-web 0.4.0 复用未清零的 WASM 内存，[coder/ghostty-web#142](https://github.com/coder/ghostty-web/pull/142)）；粘贴时换行统一转为回车（`\r`），与 xterm.js、iTerm2 等终端一致，浏览器原生粘贴、Ctrl+Shift+V 与右键粘贴都按程序开启的括号粘贴模式包裹，并去掉内容里会提前结束括号粘贴的 `ESC[201~`（[#48](https://github.com/Lynricsy/OneSSH/issues/48)）。
- **exec 超时路径的输出竞争**：`execx` 在超时或取消分支调用 `terminateSession` 后没有等待 `session.Wait()` 就去读取输出缓冲，而 x/crypto/ssh 为 stdout / stderr 起的拷贝 goroutine 此时可能仍在写入。现在会等待 Wait 返回（3 秒宽限兜底），并且 `limitedWriter` 的所有字段访问都加锁——两者共同保证不会读到撕裂的输出。
- **浏览器终端丢弃远端 stderr**：`session.Stderr = session.Stdout` 是无效赋值——`StdoutPipe()` 并不会给 `session.Stdout` 赋值，实际赋的是 `nil`，随后被换成 `io.Discard`。改用 `StderrPipe()` 独立转发，并给两个读取 goroutine 之间的 WebSocket 写入加互斥（`coder/websocket` 不允许并发 Write）。
- **终端输出提前中断**：stdout 或 stderr 单独结束时不再取消共享上下文；两个流都结束后才关闭终端，并在 handler 退出前收完转发与心跳 goroutine。
- 停机时主动关闭 WebSocket 终端与 SSE 活动流，并等待会话退出。
- 后台任务查询在同一数据库快照中读取运行中和已结束的任务。控制台刷新时保留分页边界上的记录，MCP 卡片按页统计并支持查看更早任务。
- **内存指标在部分内核上恒显 100%**：`fmt.Sscanf` 的返回值被忽略，主机不导出 `MemAvailable` 时可用内存被当作 0。现在检查解析结果，缺失时回退到 `MemFree + Buffers + Cached`。
- **没有优雅停机**：`ListenAndServe` 一旦被信号终止，所有 `defer` 都不执行，SQLite 来不及 checkpoint、SSH 连接被粗暴断开。改为 `signal.NotifyContext` + `Shutdown`（15 秒宽限，超时强制关监听），并按「后台轮询 → 连接池 → 数据库」的顺序收尾。
- **`journal_mode=WAL` 不再静默降级**：改为读回实际值校验，文件系统不支持时打印告警，而不是让后续 `wal_checkpoint` 一直失败。
- **静态资源的 Content-Type 不再受宿主环境影响**：此前一律走 `mime.TypeByExtension`，而它在 Windows 上会读注册表 `HKEY_CLASSES_ROOT\<ext>\Content Type`，很多机器上 `.js` 缺失或被编辑器/脚本宿主改成 `text/plain`。浏览器对 `<script type="module">` 强制严格 MIME 检查，收到错误类型会拒绝执行模块脚本并整页白屏。现在 js / mjs / css / html / json / svg / wasm 及常见图片字体类型写死，其余才回退到系统表。
- **Range 与 gzip 不再叠加**：`http.ServeContent` 会对已压缩的字节流做范围切片，切出来的片段缺少完整的 gzip 头与尾部 CRC，客户端解压会报流损坏。带 `Range` 的请求现在直接返回未压缩的原始字节。
- gzip 协商按 `Accept-Encoding` 的编码项和 `q` 权重判断；明确禁用 gzip 或仅包含 `notgzip` 等子串时，不再误发压缩响应。
- **SFTP 客户端重建失败时清理旧条目**：旧客户端关闭后未从池中摘除，`NewClient` 失败会让池里留着一个已关闭的条目，导致后续请求反复重建。
- **数据库缺列不再永久不可用**：迁移只按 `schema_migrations` 中的版本号跳过，一旦某条 DDL 被记为已应用却没真正生效（脚本为空、WAL 丢失、旧库文件回滚等），那个库就再也不会被补回来，运行时所有引用该列的查询都会以 `no such column` 失败——令牌列表与新增令牌都会报错。现在启动时按实际表结构对账，缺失则补建 `tokens` / `oauth_authorization_codes` / `oauth_refresh_tokens` 的 `disabled_tools_json`（及 `0016` 命令策略相关列）；迁移 13 本身也改为逐表判列后再 `ALTER`，不会因重复执行而让启动失败。

- 数据库启动自检：按实际表结构对账运行时强依赖的列，缺失则补建并记录日志。只做加法，且容忍多实例同时启动时的 `duplicate column name` 竞争。

### 新增

- 数据库迁移 `0018_performance_indexes.sql`：补齐 `audit(token_id|host)`、`jobs(host_id)`、`oauth_refresh_tokens(access_token_id)` 以及 `command_runs` 的两个部分索引。前两项让审计页的筛选不必逐条倒扫主键，后两项缩短删除主机时写事务的持锁时间。
- 审计记录默认永久保留。设置 `ONESSH_AUDIT_RETENTION_DAYS` 为正整数后，服务在启动时及每小时清理超过保留天数的记录。
- 前端增加路由级错误边界：懒加载 chunk 失败或渲染抛错时提供重新加载入口；懒加载失败时整页刷新以重新拉取 React 缓存的失败资源。

### 优化

- 连接池拨号不再占用 entry 锁：主机信息查询与最长 15 秒的 SSH 握手移到锁外，`IsOnline` / `Invalidate` 不再被慢主机阻塞；拨号完成后比对 generation，避免把握手期间已被作废的连接登记进池。`IsOnline` 改为只读查找，不再为任意主机名凭空创建 entry。
- keepalive 应答加 10 秒期限：`SendRequest(wantReply=true)` 在网络被静默丢弃时会永久挂住，导致僵尸连接既不被判死也无人回收。超时后主动关闭连接，既立即判定失效，也让阻塞的 goroutine 带错误退出。
- SFTP 客户端改为按主机加锁：建立 SFTP 客户端要跨网络握手，此前一把全局锁会让一台慢主机串行走完整个网关的文件操作。
- SSH 拨号与 SFTP 创建的按主机锁等待支持上下文取消；静态资源并发首次请求复用同一次 gzip 压缩结果。
- exec 输出缓冲的重复拷贝：tail 达到上限后改为原地丢弃头部，不再每次 Write 重新分配并整体拷贝 128 KiB；合并 stdout / stderr 时一次分配到位。
- 记忆召回的 N+1：混合召回对 FTS 未覆盖的候选原本逐个 `GetMemory`，现在用一条 `WHERE id IN (...)` 批量取回。
- MCP `job_list` 改为游标分页，保留全部运行中任务并按需读取已结束任务历史；新增 `token_id, started_at, id` 索引支持分页查询，已排序的运行中与历史列表在线性时间内合并。

### 变更

- **Dockerfile 以非 root 运行**（uid/gid 10001）并新增 `HEALTHCHECK`。入口会在首次启动时迁移旧 `/data` 卷的所有权，再降权运行；bind mount 的宿主机文件所有者也会随之更改。
- 静态资源支持 gzip（结果按路径缓存在内存中，图片与 woff2 等已压缩格式跳过）与带内容哈希产物的长效缓存；`index.html` 仍为 `no-cache`，保证发版后浏览器不会停在旧入口。
- CI 各 job 增加 30 分钟超时，避免异常时无限占用 runner。
- `.gitignore` 补充 `/onessh.exe` 与 `/dist/`，以及 `.idea/`、`.vscode/`、`.workbuddy/` 等本地目录（注意 `web/dist/` 是 `go:embed` 的组成部分，仍然入库）。

## [0.2.1] - 2026-12-15

### 新增

- 系统设置新增「运行配置」：主机自动定位、监控轮询间隔与 embedding 服务（地址、模型、密钥）可在控制台修改并立即生效，无需重启；对应环境变量非空时以环境变量为准、控制台只读，已用 compose 管理的部署行为不变。embedding 密钥经主密钥加密保存，接口只报告是否已设置。同页只读展示公开地址、MCP 卡片、搜索 helper、禁用工具组、命令策略与路径策略的生效值。新增 `GET` / `PUT /api/v1/settings/runtime`；`GET /api/v1/system` 移除 `geoip` 字段（改由运行配置提供）（[#43](https://github.com/Lynricsy/OneSSH/issues/43)）。
- 侧边栏 Logo 旁显示当前版本；有更新的正式发布时提示「可更新」，「系统设置 → 关于」给出发布说明与升级方法的链接。检查由浏览器直接查询 GitHub 最新发布，结果缓存 12 小时，网关服务器不发起对外请求，`dev` 等非发布构建不检查，可在「偏好」中关闭；README 新增「升级」一节（[#43](https://github.com/Lynricsy/OneSSH/issues/43)）。
- 令牌页顶部新增「接入 MCP 客户端」：显示本实例的 MCP 地址（优先取 `ONESSH_PUBLIC_URL`，未设置时用当前访问地址），并给出通用 JSON、Claude Code、Codex 的 OAuth 接入写法；创建令牌后的弹窗附带已填好令牌的同款配置。`GET /api/v1/system` 新增 `public_url` 字段。非 HTTPS 部署下复制按钮回退到 `execCommand`（[#43](https://github.com/Lynricsy/OneSSH/issues/43)）。

### 变更

- Web 控制台视觉统一重做为「平面仪表」风格：全站一套设计令牌与共享组件。顶栏取消，搜索、网关状态、账户菜单与主题切换移入侧边栏，窄屏为顶条加抽屉；主机、密钥、令牌、任务、记忆等列表页统一为页头、统计行、工具栏与满幅表格（窄屏为行卡），密钥页由卡片改为表格；概览改为仪表网格，「主机脉搏」改为可横向比较的表格；文件、终端页占满一屏。浅色主题强调色加深为 `#0f766e`（白字对比度 3.74:1 → 5.47:1），终端窗格头部随终端配色派生。设置页 `?tab=` 为非法值时回落到「账户与密码」。路由、查询参数、本地偏好、快捷键与 API 均不变（[#46](https://github.com/Lynricsy/OneSSH/pull/46)）。

### 修复

- OAuth 刷新不再每次新增一条访问令牌记录：刷新改为原地续期该授权签发时的令牌行（旧访问令牌立即失效），令牌页每个授权只占一行；令牌 ID 不再每小时变化，Agent 在刷新前启动的后台任务（`job_status` / `job_logs` / `job_kill`）和会话目录/环境变量在刷新后仍归属同一令牌。每小时的定期清理会删除已无可用刷新令牌的过期 OAuth 访问令牌（连同主机授权与会话）以及过期的刷新令牌和授权码，升级后历史堆积的记录在首次清理时移除（[#42](https://github.com/Lynricsy/OneSSH/issues/42)）。

## [0.2.0] - 2026-12-03

### 新增

- 文件写入路径策略：`ONESSH_PATH_POLICY=off|deny` 配合 `ONESSH_PATH_DENY`（一行一条绝对路径或 `~/` 路径，按路径分量匹配；未配置时使用内置的提权/持久化落点列表，配置后整体替换），默认 `off` 保持现有行为。`file_write` / `file_edit` 的目标路径与 `file_transfer` 的 `dst_path` 在写入前判定；启用后经 SFTP 逐级 `lstat` / `readlink` 在远端解析，字面路径、真实路径与实际改写的目录项（真实父目录 + 未解引用的末级名，对应 rename 的真实替换对象）任一命中即拒绝，放行后写入直接使用这个已校验的目录项；符号链接与 `..` 穿越不能绕过，解析失败按拒绝处理。拒绝审计为 `outcome=denied`，服务器 `instructions` 同步说明拒绝语义（[#40](https://github.com/Lynricsy/OneSSH/issues/40)）。
- Web 控制台改版（[#41](https://github.com/Lynricsy/OneSSH/pull/41)，作者 @yunwuee）：多服务器文件管理（多标签、单栏/左右/上下双栏、跨主机流式复制与移动、后台传输与冲突处理、CodeMirror 在线编辑与 SHA-256 冲突检测、压缩/解压、图片/音视频/PDF 预览、拖拽上传）；会话常驻的多标签终端（分屏、同步输入、输出搜索、从文件管理器「在终端中打开」）；服务器档案 `GET /api/v1/hosts/{id}/sysinfo`；用户名 + 密码登录、控制台改密码（bcrypt）、服务端会话表与登录记录、空闲自动退出、`ONESSH_ADMIN_RESET`；SSH 私钥拖拽上传与 MCP `keys_list` / `key_generate` / `key_import`；主机分布地图与 SSH 握手延迟；命令面板。
- Web 控制台主机分布地图的自动定位默认关闭：设置 `ONESSH_GEOIP=on`（兼容 `1` / `true`）才会经 HTTPS 把主机公网 IP 发给 ipwho.is 定位；未开启时只显示手动标注的位置，不发起任何对外查询，也不返回此前缓存的自动结果。`GET /api/v1/geo` 响应以顶层 `auto_lookup` 字段表示是否启用自动定位（[#41](https://github.com/Lynricsy/OneSSH/pull/41)）。

### 变更

- 管理员会话 Cookie 格式升级为 `v2`，升级后所有已登录的浏览器需要重新登录一次（[#41](https://github.com/Lynricsy/OneSSH/pull/41)）。
- 文件写入的「目标不支持覆盖 rename」回退改为先把原文件改名为同目录备份、替换成功后再删除，替换失败时恢复原文件，不再出现先删原文件、再改名失败而丢文件的情况；覆盖写入优先使用 `posix-rename@openssh.com`。

## [0.1.22] - 2026-11-26

### 新增

- 命令级策略：`ONESSH_COMMAND_POLICY=off|deny|allow` 配合 `ONESSH_COMMAND_DENY` / `ONESSH_COMMAND_ALLOW`（一行一条 Go 正则，非法正则与超限规则启动即报错，单列表上限 100 条、单条 512 字节，默认 `off` 保持现有行为）。拒绝规则同时覆盖命令原文、去首尾空白、NUL 截断前缀及其叠加形式，`^` 锚定的规则不会被前导换行或 NUL 填充绕过；白名单规则自动按整条命令锚定并直接拒绝含 NUL 字节的命令（`.` 不跨行，多行命令写 `(?s)`），`^git fetch` 只放行 `git fetch` 本身。`exec`、`exec_many`、`job_start` 在创建执行记录、取连接和 fan-out 之前判定，`exec_many` 整次调用全拒，`host_test` 固定执行的 `uptime` 同样判定；`session_env.set` 与 `job_start.env` 的敏感环境变量名一并限制（内置名单覆盖动态库劫持、解释器启动、git/Java/sudo 配置注入等 36 键，`ONESSH_COMMAND_ENV_KEYS` 可追加且启动时校验键名合法性），`exec` 每次执行前还会复查已有会话环境。令牌级策略在 WebUI 令牌页、OAuth 同意页与 REST 令牌接口中配置，只能收紧实例级策略，按逻辑 AND 组合，随请求编译一次缓存复用；`PUT /api/v1/tokens/{id}` 省略或 `null` 时保留原策略，显式提交规范化后为 `off` 的策略（`{"mode":"off"}`、`{}` 等）才清除。被拒调用不创建执行记录/后台任务，审计新增 `outcome=denied` 与 `deny_reason`，WebUI 活动页可单独筛选并展示拒绝原因，`instructions` 同步说明「被拒绝不是连接失败」。命令策略是误操作与明文 prompt injection 的护栏，不是沙箱；`file_write` 写环境文件劫持 `PATH` 的链路已在 README「命令策略」一节点明（[#32](https://github.com/Lynricsy/OneSSH/issues/32)）。

### 修复

- 补全全部 15 个只读 MCP 工具的显式注解（`readOnlyHint: true`、`destructiveHint: false`），让同时检查 `destructiveHint` 的客户端可以正常自动放行：`hosts_list`、`hosts_manage_list`、`host_status`、`file_read`、`file_list`、`grep`、`find`、`image_view`、`output_read`、`job_list`、`job_status`、`job_logs`、`memory_recall`、`memory_list`、`memory_stats`。其中 `grep`/`find` 的临时搜索 helper 启动即自删、不留常驻改动（如需彻底禁用可在部署侧设置 `ONESSH_SEARCH_HELPER=off`），故恢复标注为只读；同时在 `TestToolCatalogGivesAgentsEnoughContext` 固化 32 个工具的 `destructiveHint` 显式声明、15 个只读工具名单以及与 MCP Apps 只读回调白名单的一致性断言。

### 安全

- 审计结果新增持久化分类 `ok` / `failed` / `denied` 与拒绝原因：不再依赖错误文案区分「被网关策略拦下」与「真正执行失败」；迁移前历史记录保持 `outcome` 为空，筛选 `failed` 时仍会包含旧的 `ok=0` 记录。迁移 0016 对五列逐一幂等判存，手工补过列的库升级不会因 duplicate column 启动失败。
- 管理员会话与登录加固：`AdminAuth` 会话签名密钥改为绑定管理员密码摘要（轮换 `ONESSH_ADMIN_PASSWORD` 重启后既有 cookie 立即失效）；`/api/v1/login` 新增按对端 IP 的失败限流（15 分钟内连续失败 10 次锁定 15 分钟并返回 `429` + `Retry-After`，[#35](https://github.com/Lynricsy/OneSSH/issues/35)）。
- 消除主机名枚举 oracle 并补齐 artifact 令牌归属校验：`AuthorizedHost` 仅对本令牌已授权的归档主机返回 `host archived`，其余不存在或未授权主机统一返回 `host not authorized`；`exec` 截断生成的 artifact 同步写入 `.owner` 令牌归属，`output_read` 读取时强制校验归属并由定时清理同步回收过期 `.owner`（[#38](https://github.com/Lynricsy/OneSSH/issues/38)）。
- 审计与命令策略边界打磨：审计写入失败改为记录服务端日志不再静默丢弃；`GET /api/v1/audit` 拒绝同时传入 `ok` 与 `outcome`；`DecodeTokenPolicy` 对字段级显式 `null`（如 `{"mode":"deny","deny":null}`）按损坏走 fail-closed；`docker-compose.yml` 补充命令策略环境变量注释示例（[#37](https://github.com/Lynricsy/OneSSH/issues/37)）。

## [0.1.21] - 2026-11-01

### 新增

- 支持导入受口令保护的私钥（OpenSSH 新格式与传统 PEM 加密格式）：WebUI 导入表单新增可选的「私钥口令」，`POST /api/v1/keys` 新增只写字段 `passphrase`。网关在导入时解密并重新编码为无口令 OpenSSH 私钥，再由主密钥 AES-256-GCM 加密保存；口令只在本次请求内存中使用，不落库、不进日志。缺少口令或口令错误时分别给出明确提示；OpenSSH 格式无法表示的 DSA 等密钥类型会拒绝导入（[#29](https://github.com/Lynricsy/OneSSH/issues/29)）。

### 修复

- WebUI 编辑已配置跳板的主机时，选择“直连（不使用跳板）”后不再回弹原跳板；保存时继续省略 `jump_host` 以清除跳板配置。新增 Playwright WebUI 回归测试并接入 CI（[#28](https://github.com/Lynricsy/OneSSH/pull/28)）。

## [0.1.20] - 2026-10-25

### 新增

- 后台任务自动清理：启动约 1 分钟后及此后每小时逐台主机探测全部运行中任务（每台独立预算，慢主机不会挤掉排队的主机），本轮确实探测失败且连续 7 天无法确认的任务标为 `lost` 并同步命令记录为失联；结束超过 30 天的任务记录自动删除，读取其日志时返回 410 并说明原因。升级时存量运行中任务从迁移时刻起算 7 天宽限期。
- 主机归档：WebUI 主机「⋯」菜单新增「归档 / 取消归档」，列表默认隐藏已归档主机并提供筛选。归档主机保留配置与历史，但断开连接、停止监控与任务刷新，并对所有 MCP 令牌隐藏；终端、文件、指标与概览不再列出它。仍被活跃主机用作跳板的主机不能归档。
- 新增 `ONESSH_MASTER_KEY_FILE`：从文件读取主密钥，便于配合 Docker secrets、systemd credential，避免主密钥明文出现在环境变量；与 `ONESSH_MASTER_KEY` 互斥，同时设置时启动报错。`docker-compose.yml` 允许把 `ONESSH_MASTER_KEY` 置空以改用文件，变量未定义时仍在 Compose 阶段直接报错；README 补充 Docker secrets 叠加示例（[#27](https://github.com/Lynricsy/OneSSH/pull/27)）。

### 修复

- WebUI「后台任务」页在存在离线主机上的运行中任务时一直停在骨架屏：任务列表（`GET /api/v1/jobs` 与 MCP `job_list`）原先逐个登录主机刷新，连接池对同一主机串行拨号，每个失联任务都要等满建连与握手超时。现在按主机分组、每台只连一次、主机间并发，整批硬性截止 8 秒：即使连接池主机锁被占用或已有连接不回应 session 请求，也会到点直接返回；仍挂着上一次刷新的主机不会重复叠加刷新。未能确认的任务保留在列表中并带 `refresh_error`，界面显示为「状态未知」，不再静默消失。

### 安全

- 构建工具链 Go 升级至 1.26.10（`go.mod`，CI 与发布构建据此安装），修复 govulncheck 报告的 16 个静态可达标准库告警，涉及 `net/http`（HTTP/1 与 HTTP/2 服务端/客户端、Range 头解析）、`net/textproto`/`mime/multipart`、`crypto/tls`、`crypto/x509`、`net/url`、`encoding/asn1`（GO-2026-6809、6617、6613、6612、6611、6610、6609、6608、6607、6605、6603、6218、6090、6089、5972、5026）。
- 前端构建依赖 `vite` 升级至 6.4.5，修复开发服务器相关的 GHSA-587h-7wmj-h5pm、GHSA-698v-4r3x-3vcv、GHSA-r825-w8mm-5pxw、GHSA-rq7h-c2jc-7f22、GHSA-9jrq-w75r-8gcw；只影响 `npm run dev`，不影响嵌入发布产物的静态资源。

## [0.1.19] - 2026-10-14

### 新增

- 正式发布的镜像同时推送到 Docker Hub（`lynricsy/onessh`）与 GHCR，两边标签相同、摘要一致，并各自附带构建 provenance。

### 安全

- 升级 `golang.org/x/crypto` 至 v0.56.0，修复 SSH 通道死锁导致的拒绝服务问题（GO-2026-6354、GO-2026-6355）。
- 升级 `golang.org/x/image` 至 v0.45.0，修复 WebP（VP8L）解码时的过量内存分配（GO-2026-6222），影响 `image_view`。
- 前端构建依赖 `source-map-js` 升级，修复 GHSA-68fv-2mgg-jv7q。

### 优化

- `host_status` 实时采样不再完整解析一遍随即丢弃的首轮输出，只提取计算 CPU 差值所需的计数。

## [0.1.18] - 2026-09-17

### 新增

- 令牌级 MCP 工具组 denylist：手动创建/更新令牌与 OAuth 同意页可选择与 `ONESSH_DISABLED_TOOLS` 相同的工具组；对该 Bearer 主体，`tools/list` 隐藏、`tools/call` 拒绝并记审计，MCP Apps 卡片同步不可见；有效禁用 = 进程级 ∪ 令牌级。WebUI / REST 管理面不受影响。新增 `GET /api/v1/tool-groups`、`PUT /api/v1/tokens/{id}`（名称与权限全量替换）。

## [0.1.17] - 2026-09-11

### 新增

- 新增 `ONESSH_DISABLED_TOOLS`：按工具组（`hosts`、`exec`、`fanout`、`jobs`、`files`、`search`、`monitor`、`image`、`memory`）关闭 MCP 暴露面，常用于 Agent 自带记忆系统时设置 `memory`。被关闭的组不注册为工具，服务器 `instructions` 中对应段落与该组的 MCP Apps 卡片资源同步移除；未知组名在启动时直接报错。WebUI 与 REST 管理接口不受影响（[#20](https://github.com/Lynricsy/OneSSH/issues/20)）。

## [0.1.16] - 2026-09-03

### 修复

- 修复长期在线的 MCP 客户端（如 ChatGPT connector）在 access token 到期刷新时可能被永久踢下线的问题（[#18](https://github.com/Lynricsy/OneSSH/issues/18)）：
  - 将 OAuth refresh token 消费、新 access token 与替代 refresh token 的签发合并为单个立即写事务；任何一步失败都整体回滚，旧 refresh token 保持可用，客户端重试即可自愈，不再出现凭据被烧毁却没有替代品的情况。
  - 所有数据库写事务改用 `BEGIN IMMEDIATE`（`_txlock=immediate`）：先取写锁再读取，消除 WAL 下「先读后写」事务因读快照过期立即失败的 `SQLITE_BUSY_SNAPSHOT`，该错误不受 `busy_timeout` 保护。此前监控采样等并发写入随时可能撞上刷新流程。
  - `/oauth/token` 的服务端内部错误改以 5xx 返回，与 `invalid_grant` 等协议级 4xx 区分开，客户端据此退避重试而不是判定凭据永久失效。
- `/oauth/token` 的服务端内部错误现在写入日志（含 grant_type 与底层错误），此前这类故障在服务端不留任何痕迹；OAuth 动态注册失败同样补上日志。

## [0.1.15] - 2026-09-03

### 新增

- MCP Apps 交互卡片：全部 32 个工具各带一张自包含 HTML 卡片，在 ChatGPT 网页版、Claude 等支持该扩展的客户端里把工具结果直接渲染成界面，而不是一段 JSON。
  - 工具描述符带 `_meta.ui.resourceUri`，资源以 `text/html;profile=mcp-app` 返回，走 `postMessage` 上的 `ui/*` JSON-RPC 与宿主通信。
  - 另附旧版 `openai/outputTemplate` 别名，指向同一份正文的 `text/html+skybridge` 版本；该资源走 URI 模板发布，不会把 `resources/list` 刷成两倍长。
  - 资源 URI 按内容哈希版本化，卡片内容变更后宿主缓存自动失效。
  - 卡片跟随宿主主题与设计令牌切换深浅色，交互限于翻页、进目录、预览、刷新等只读导航；有副作用的工具不允许由卡片发起调用。
  - 新增 `ONESSH_MCP_APPS` 开关（默认 `on`），`off` 时不发布任何卡片资源与 `_meta`。
  - 新增预览画廊 `internal/mcpserver/apps/preview/`，用静态服务器即可离线验收全部卡片。
  - 新增卡片运行时一致性测试并接入 CI：在 Node 里执行 `runtime.js`，覆盖 `ui/*` 协议报文、只读回调白名单与 32 张卡片对真实样例的渲染。

## [0.1.14] - 2026-08-27

### 修复

- 修复大量主机同时采样时的 SQLite 写锁竞争：
  - 串行化指标写入、指标清理与审计写入，保留数据库多连接读取能力。
  - 每轮监控固定使用最多 5 个采样 worker；上一轮未结束时跳过新的轮询，避免跨轮次突破并发上限或累积 goroutine。
  - 轮询取消后停止派发新任务，并等待活动 worker 退出。
- 每 10 分钟尝试执行 `PRAGMA wal_checkpoint(TRUNCATE)` 回收 WAL 文件；检查点被活动连接阻塞时记录 `busy=1` 并在下一周期重试。
- 为 SSH 协议握手增加 15 秒期限并接入调用上下文取消，避免目标接受 TCP 后不发送 SSH banner 时无限等待。
