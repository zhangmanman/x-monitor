# x-monitor 开源版设计

日期：2026-11-30
状态：待批准

## 意图与原因

把本地的 x-monitor（Python + 自建 RSSHub）重写成**单 Go 二进制**的开源项目，通过 Homebrew 分发。
目标体验：`brew install` → 填 webhook → `brew services start`，即可持续把 X 博主的新推文推到
企业微信 / 飞书 / 任意 webhook。

原始版本的门槛（装 Node 24、自建 RSSHub、申请 X 小号 auth_token、手写配置）会劝退绝大多数人，
开源版要把「能装上并跑起来」压到只剩「一个 webhook URL」。

## 目标

- 零凭证：不需要 X 账号、token、任何第三方注册
- 单静态二进制：`CGO_ENABLED=0`，brew formula 只下载预编译产物
- 三渠道：企业微信机器人、飞书机器人、通用 webhook（POST JSON）
- `brew services` 常驻、开机自启
- 配置全走子命令，不需要手写文件也能用

## 非目标

- 不做 GUI / TUI
- 不做 X 登录态、私密账号、关注流以外的内容
- 不做历史归档、搜索、全文索引
- v1 不做多用户 / 服务端部署（只面向个人本机）

## 约束

- 数据源是第三方公开服务（FxTwitter），可用性不由我们控制 → 端点必须可配置
- 去重状态必须能承受长期增长而不失控（保留上限）
- brew services 以用户态 launchd 运行，无交互终端 → 配置不能用交互向导

## 反目标（做了也算失败）

- 安装后仍需用户装 Node / Python / 数据库
- 需要用户申请任何 API key 才能出第一条推送
- 二进制依赖 cgo，导致 brew 需要编译工具链
- 配置散落在多个文件或需要手动编辑才能跑

## 方案对比

### 方案 A：Go 单二进制 + FxTwitter + JSON 状态（选中）

- 取数：`GET {base_url}/2/profile/{screen_name}/statuses`，按 `author.screen_name`
  过滤本人推文，`id` 去重
- 状态：单个 `state.json`，按 feed 保留最近 N 条已推送 id
- 分发：goreleaser 出 darwin/linux × amd64/arm64 产物，brew formula 指向 release tarball

优点：无运行时依赖、安装最轻、跨平台一致、formula 极简。
缺点：去重状态非事务（进程崩溃可能丢最多一个轮询周期），但对自己的用量无害。

### 方案 B：保留 RSSHub，打包 Node

优点：复用已验证的抓取逻辑。缺点：包体数百 MB、启动慢、Node 版本冲突（本次已踩坑）、
仍要 auth_token 才有完整体验。与「零凭证」目标冲突，否决。

### 方案 C：内嵌 SQLite

优点：去重事务化。缺点：强制 cgo 或引入纯 Go SQLite 依赖，formula 复杂化；对
「每 feed 几百个 id」的量级是过度设计。否决。

**结论：A。**

---

## 设计细节（方案 A 展开）

### 数据源契约（实测）

```
GET https://api.fxtwitter.com/2/profile/{screen_name}/statuses
→ HTTP 200
{
  "code": 200,
  "results": [
    {
      "type": "status",
      "id": "2127294666638839825",
      "url": "https://x.com/elonmusk/status/2127294666638839825",
      "text": "Hire Grok @Bot",
      "created_at": "Mon, 30 Nov 2026 06:52:26 GMT",
      "created_timestamp": 1796021546,
      "author": { "screen_name": "elonmusk", "name": "Elon Musk", "avatar_url": "..." },
      "replying_to": null,
      "reposted_by": null,
      "media": { ... } | null,
      "lang": "en"
    }
  ],
  "cursor": { "top": "...", "bottom": "..." }
}
```

要点（均为实测结论）：

- `author.screen_name` 保留原始大小写 → **所有账号比较统一 `strings.ToLower`**
- `replying_to`、`reposted_by`、`media` 可能为 `null` → 一律按「非 nil 且非空」判断
- **HTTP 200 不代表成功**：须同时检查 `code == 200` 且 `results` 存在；否则视为该 feed 本轮失败
- 该端点是**混合流**：可能夹带他人内容。elonmusk 实测 20 条里只有 2 条是他本人，其余是
  相关推荐 → 必须按 `author` 过滤，不能假设全是本人
- **必须翻页**：`cursor.bottom` 用于翻下一页。高产账号 30 分钟可能超过一页

### 过滤规则（字段 → 布尔）

| 条件 | 判据 |
|---|---|
| 是本账号 | `strings.EqualFold(item.Author.ScreenName, feed.ScreenName)` |
| 是回复 | `item.ReplyingTo != nil` |
| 是转推 | `item.RepostedBy != nil`（他人转推，`author` 是原推作者） |
| 引用推文 | 视为**普通推文**，不受转推开关影响 |
| 默认 | `include_retweets = false`、`include_replies = false` → 只要原创 |

`include_retweets = true` 时同时接受「本人转推他人」与「他人转推本人」两类记录。

### 目录结构

```
cmd/x-monitor/main.go
internal/config/config.go       # TOML 读写
internal/source/source.go       # Source 接口
internal/source/fx.go           # FxTwitter 实现
internal/state/store.go         # JSON 状态
internal/notify/notify.go       # Notifier 接口 + 多路分发
internal/notify/wecom.go
internal/notify/feishu.go
internal/notify/webhook.go
internal/poller/poller.go       # 轮询编排
internal/version/version.go     # ldflags 注入版本
.goreleaser.yml
Formula/x-monitor.rb            # tap 仓库里的 formula
README.md  LICENSE
```

### 文件路径（遵循 XDG）

| 用途 | 路径 |
|---|---|
| 配置 | `$XDG_CONFIG_HOME/x-monitor/config.toml`，回落 `~/.config/x-monitor/config.toml` |
| 状态 | `$XDG_STATE_HOME/x-monitor/state.json`，回落 `~/.local/state/x-monitor/state.json` |
| 日志 | 不自己写文件；brew services 的 stdout/stderr 由 launchd 落到 `$(brew --prefix)/var/log/x-monitor.log` |

### 配置

```toml
interval_seconds = 1800
max_text_len = 600
push_interval_ms = 4000

[source]
base_url = "https://api.fxtwitter.com"
max_pages = 3              # 每轮最多翻几页，防高产账号拖慢整轮
# bearer_token = ""        # 预留：官方 X API，可选，v1 不实现

[[feeds]]
screen_name = "elonmusk"
name = "Elon Musk"
include_retweets = false
include_replies = false

[notify]
wecom_webhook = ""
feishu_webhook = ""
generic_webhook = ""
```

### 命令与契约

| 命令 | 行为 | 退出码 |
|---|---|---|
| `x-monitor add <name> [--name N]` | 追加/更新 feed，写配置 | 0 / 1 参数错 |
| `x-monitor remove <name>` | 删除 feed | 0 / 1 不存在 |
| `x-monitor list` | 打印 feed 列表 + 各渠道是否已配（**不打印 webhook 全文**，只显示末 6 位） | 0 |
| `x-monitor webhook <wecom\|feishu\|generic> <url>` | 配渠道 | 0 / 1 |
| `x-monitor test [--channel wecom]` | 发固定测试文案到全部已配渠道（或指定一个） | 0 全成功 / 1 有失败 |
| `x-monitor run` | 常驻轮询 | 2 缺配置 |
| `x-monitor once` | 跑一轮退出 | 0 / 2 |
| `x-monitor health` | 自检数据源 + 每个 feed 取数 | 0 全通 / 1 有异常 |
| `x-monitor version` | 版本 + commit | 0 |

**配置热加载**：`run` 每轮重新读 `config.toml`。用户 `x-monitor add` 后最多等一个
`interval_seconds` 生效，无需 `brew services restart`。配置解析失败时沿用上一份有效配置并打
WARN（保证常驻进程不会因手误挂掉）。

### 空配置 / 异常配置行为

| 情况 | 行为 |
|---|---|
| 配置文件不存在 | `run`/`once`：打印引导三行（webhook / add / run），退出码 2 |
| 有 webhook 无 feeds | 同上，提示「还没有监控账号」 |
| 有 feeds 无 webhook | 同上，提示「还没配置推送渠道」 |
| TOML 语法错 | 退出码 2，打印出错行号；`run` 模式下沿用上次有效配置 |

### state.json 与首次运行

```json
{
  "version": 1,
  "feeds": {
    "elonmusk": {
      "initialized": true,
      "last_ids": ["21279...", "21271..."],
      "updated_at": "2026-11-30T21:00:00Z"
    }
  }
}
```

- 键为 **小写 screen_name**
- **首次判定是 per-feed**：该 feed 在 `feeds` 里没有条目即首次 → 只登记 id、不推送，
  并在输出里明确打印 `@xxx 首次运行，已记录 N 条历史推文（不推送）`。
  `once` 同样适用此规则，但会打印同样的提示，避免用户误以为坏了。
- 用户 `add` 一个新账号 = 该账号首次，不影响其他 feed
- 每个 feed 的 `last_ids` 裁剪到最近 **500** 条
- 写入：**tmp 文件 + `os.Rename` 原子替换**
- 读取失败（JSON 损坏）：把原文件改名为 `state.json.bak.<时间戳>`，打 WARN，按首次重建

### 推送与状态推进

- **逐条推送、逐条持久化**：第 N 条推送成功后立刻写 state，再推第 N+1 条。
  这样中途失败只重试未成功的那些，不会重复推成功过的，也不会丢。
- 多渠道路由：任一渠道返回成功即视为该条推送成功（记录哪些渠道失败供排查）。
- 全部失败 → 不写 state，下轮重试。
- 每条之间 `push_interval_ms`（默认 4000，可配）等待，避免企微 20 条/分限流。

### 渠道 payload 契约

**企业微信**（`msgtype: markdown`，比 template_card 简单且不易被字段校验拒绝）

```json
{"msgtype":"markdown","markdown":{"content":"**@elonmusk** 发布了新推文\n\n正文…\n\n[查看原文](https://x.com/...)"}}
```

**飞书**（`msg_type: interactive` 卡片，带跳转按钮）

```json
{"msg_type":"interactive","card":{"header":{"title":{"tag":"plain_text","content":"@elonmusk 新推文"},"template":"blue"},
 "elements":[{"tag":"div","text":{"tag":"lark_md","content":"正文…"}},
             {"tag":"action","actions":[{"tag":"button","text":{"tag":"plain_text","content":"查看原文"},"url":"https://x.com/...","type":"default"}]}]}}
```

**通用 webhook**（POST `application/json`，这是对外契约，会写进 README）

```json
{
  "source": "x-monitor",
  "account": "elonmusk",
  "author_name": "Elon Musk",
  "id": "2127294666638839825",
  "url": "https://x.com/elonmusk/status/2127294666638839825",
  "text": "推文正文（已按 max_text_len 截断）",
  "text_truncated": false,
  "created_at": "2026-11-30T06:52:26Z",
  "media": ["https://pbs.twimg.com/..."]
}
```

**文本截断**：超过 `max_text_len` 时截断并在末尾追加 `…`，卡片里始终带原文链接。
纯媒体无 `text` 的推文：正文用 `[图片]` / `[视频]` 占位，并用 media 首图作为卡片配图（飞书）。

### brew 分发（现实细节）

- module path：`github.com/zhangmanman/x-monitor`，`go 1.24`
- 版本注入：`-ldflags "-X github.com/zhangmanman/x-monitor/internal/version.Version={{.Version}}"`
- goreleaser 输出**按平台拆分**的 tarball：
  `x-monitor_{version}_{darwin,linux}_{amd64,arm64}.tar.gz`
- formula 的 `on_arm` / `on_intel` 各自独立 `url`（含版本号）与**独立 `sha256`**
- formula 必须含 `service do ... run [...] end` + `keep_alive true`，`brew services` 才有东西可跑
- 二进制名与 formula 同名 `x-monitor`
- 发布方式：goreleaser 在打 `v*` tag 时触发 GitHub Actions，产物挂到 Release；
  tap 仓库（`homebrew-x-monitor`）里维护 `Formula/x-monitor.rb`，由 goreleaser 的
  `brews:` 段自动写入，用户执行 `brew tap zhangmanman/x-monitor && brew install x-monitor`

### 测试

- 单元：过滤规则、state 读写/裁剪/损坏恢复、配置读写、三种 payload 构造
- 集成：`httptest` 起假数据源（含翻页、混合流、null 字段）+ 假 webhook，跑完整一轮
- 不依赖真实网络

### v1 明确不做（写进 README 的已知限制）

- 只取公开推文，私密账号不支持
- 依赖第三方 FxTwitter 服务，可能临时不可用；可通过 `source.base_url` 指向自建镜像
- 每条推文只保留最近 500 个 id 用于去重，超出后极旧推文可能重复推送（实际不会发生）
