# x-monitor 开源版实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用 Go 重写 x-monitor 为单静态二进制：轮询 X 博主新推文并推送到企微/飞书/通用 webhook，可通过 Homebrew 安装。

**Architecture:** 分层为 source（取数）→ poller（编排+过滤+去重）→ notify（多渠道分发）。配置用 TOML，去重状态用 JSON 文件（保持 `CGO_ENABLED=0`）。配置每轮重读，热点路径无全局状态。

**Tech Stack:** Go 1.24，`github.com/BurntSushi/toml`，标准库 `net/http` / `encoding/json`，goreleaser 分发。

**Spec:** `docs/superpowers/specs/2026-11-30-x-monitor-opensource-design.md`

## Global Constraints

- module path 固定 `github.com/zhangmanman/x-monitor`，`go 1.24`
- 编译必须 `CGO_ENABLED=0`
- 版本注入变量：`internal/version.Version`，由 `-ldflags` 写入
- 所有账号比较统一 `strings.EqualFold`（X 账号大小写不敏感）
- state 键统一小写 screen_name
- state 每个 feed 的 `last_ids` 上限 500
- 单条推送间隔默认 4000ms，可配
- 配置路径遵循 `$XDG_CONFIG_HOME`，状态路径遵循 `$XDG_STATE_HOME`
- 退出码：2 = 缺配置，1 = 运行错误，0 = 成功

## Review Focus

以下是最容易在真实输入下出问题的点，对应测试已写进各任务的步骤中：

1. **混合流**：接口返回可能夹带他人推文（实测 elonmusk 一页 20 条仅 2 条本人），不过滤会推错人 → Task 6
2. **`code` 字段与 HTTP 状态分离**：HTTP 200 但 `code != 200` 时 `results` 可能缺失，直接下标访问会 panic → Task 4
3. **`null` 字段**：`replying_to`、`reposted_by`、`media`、`text` 都可能为 null/空，未判空会崩或推空消息 → Task 4、Task 8
4. **state 文件损坏**：JSON 半截或手工改坏，常驻进程不能因此死掉也不能静默清空 → Task 5
5. **配置热加载时的坏配置**：用户正在编辑时文件可能不完整，`run` 必须沿用上一份有效配置而不是崩 → Task 9

---

### Task 1: 项目骨架与版本注入

**Files:**
- Create: `go.mod`, `cmd/x-monitor/main.go`, `internal/version/version.go`, `Makefile`, `.gitignore`, `LICENSE`

**Interfaces:**
- Produces: `version.Version string`（默认 `"dev"`）、`version.Commit string`、`version.Short() string` 返回 `Version` 或 `Version-<Commit>`

- [ ] **Step 1: 初始化模块**

```bash
cd ~/x-monitor && go mod init github.com/zhangmanman/x-monitor && go mod edit -go=1.24
```

- [ ] **Step 2: 写 `internal/version/version.go`**

```go
package version

var (
	Version = "dev"
	Commit  = "none"
)

func Short() string {
	if Commit == "" || Commit == "none" {
		return Version
	}
	return Version + "-" + Commit
}
```

- [ ] **Step 3: 写测试 `internal/version/version_test.go`**

断言 `Short()` 在 Commit 为空/none 时只返回 Version；否则返回 `Version-Commit`。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/version/ -v`

- [ ] **Step 5: 写 `cmd/x-monitor/main.go` 最小入口**

只打印版本后退出，子命令在后续任务填充。要求 `x-monitor version` 输出 `Short()`。

- [ ] **Step 6: 写 `Makefile`**

目标 `build`（带 `CGO_ENABLED=0` 和 ldflags 注入）、`test`、`fmt`、`lint`、`clean`。

- [ ] **Step 7: 验证构建与版本注入**

```bash
make build && ./bin/x-monitor version
```

Expected: 输出形如 `dev` 或注入版本号。

- [ ] **Step 8: 写 `.gitignore` 和 `LICENSE`（MIT）**

`.gitignore` 至少含 `bin/`, `dist/`, `*.log`, `data/`, `runtime/`, `rsshub/`（旧的 Python 版本不纳入新仓库）。

- [ ] **Step 9: 提交**

```bash
git init && git add go.mod cmd internal Makefile .gitignore LICENSE && git commit -m "chore: bootstrap go module with version injection"
```

---

### Task 2: 配置模型与读写

**Files:**
- Create: `internal/config/config.go`, `internal/config/config_test.go`

**Interfaces:**
- Produces:
  - `type Config struct { IntervalSeconds int; MaxTextLen int; PushIntervalMS int; Source SourceConfig; Feeds []Feed; Notify NotifyConfig }`
  - `type SourceConfig struct { BaseURL string; MaxPages int }`
  - `type Feed struct { ScreenName string; Name string; IncludeRetweets bool; IncludeReplies bool }`
  - `type NotifyConfig struct { WecomWebhook string; FeishuWebhook string; GenericWebhook string }`
  - `func Default() *Config`
  - `func Path() string`
  - `func Load(path string) (*Config, error)`
  - `func (c *Config) Save(path string) error`
  - `func (c *Config) Validate() error`
  - `func (c *Config) HasFeed(name string) bool`
  - `func (c *Config) AddFeed(f Feed) error`（重复则更新，统一小写）
  - `func (c *Config) RemoveFeed(name string) bool`

- [ ] **Step 1: 写失败测试**

覆盖：默认值填充（`Load` 空文件得到 Default 的 interval 1800 / max_text_len 600 / push_interval_ms 4000 / base_url / max_pages 3）、往返读写、`AddFeed` 大小写去重、`RemoveFeed` 不存在返回 false。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/config/ -v` → 编译失败

- [ ] **Step 3: 实现 config.go**

用 `github.com/BurntSushi/toml`。`Load` 先填 `Default()` 再用 `toml.DecodeFile` 覆盖（这样缺省字段自动保留默认值）。`Save` 先写 tmp 再 rename。`Path()` 读 `XDG_CONFIG_HOME`，回落 `~/.config`。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/config/ -v`

- [ ] **Step 5: 提交**

```bash
git add internal/config && git commit -m "feat(config): toml config with xdg paths and feed management"
```

---

### Task 3: 状态存储

**Files:**
- Create: `internal/state/store.go`, `internal/state/store_test.go`

**Interfaces:**
- Produces:
  - `type Store struct{ ... }`
  - `type FeedState struct { Initialized bool; LastIDs []string; UpdatedAt time.Time }`
  - `func Path() string`
  - `func Load(path string) (*Store, error)` — 损坏时备份为 `<path>.bak.<unix>`、返回空 Store 与错误
  - `func (s *Store) Save(path string) error` — tmp + rename
  - `func (s *Store) Get(feed string) (FeedState, bool)`
  - `func (s *Store) Set(feed string, st FeedState)`
  - `func (s *Store) MarkSeen(feed string, id string)` — 追加 id 并裁剪到 500
  - `func (s *Store) Seen(feed string, id string) bool`

- [ ] **Step 1: 写失败测试**

覆盖：`MarkSeen` 裁剪到 500（插入 501 个只剩最近 500）；`Seen` 命中；损坏 JSON → 返回错误且生成 `.bak.*`；`Save` 后 `Load` 往返一致；不存在文件 → 空 Store 且无错误。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/state/ -v`

- [ ] **Step 3: 实现 store.go**

`Path()` 读 `XDG_STATE_HOME`，回落 `~/.local/state`。JSON 顶层 `{"version":1,"feeds":{...}}`。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/state/ -v`

- [ ] **Step 5: 提交**

```bash
git add internal/state && git commit -m "feat(state): json state store with atomic write and corruption recovery"
```

---

### Task 4: FxTwitter 数据源

**Files:**
- Create: `internal/source/source.go`, `internal/source/fx.go`, `internal/source/fx_test.go`

**Interfaces:**
- Produces:
  - `type Tweet struct { ID, URL, Text, AuthorScreenName, AuthorName, AvatarURL string; CreatedAt time.Time; ReplyingTo, RepostedBy *string; Media []string }`
  - `type Source interface { Fetch(ctx context.Context, screenName string, maxPages int) ([]Tweet, error) }`
  - `type FxSource struct { BaseURL string; HTTPClient *http.Client }`
  - `func NewFxSource(baseURL string) *FxSource`
  - `func (f *FxSource) Fetch(ctx context.Context, screenName string, maxPages int) ([]Tweet, error)`

- [ ] **Step 1: 写失败测试（用 httptest 假服务）**

覆盖：
- 正常响应解析出 Tweet 字段（含 `created_at` 解析为 time.Time）
- HTTP 200 但 `code != 200` → 返回错误
- HTTP 200 且 `results` 缺失 → 返回错误，不 panic
- `replying_to` / `reposted_by` / `media` 为 null → 对应字段为 nil/空切片
- 翻页：第一页带 `cursor.bottom`，第二页无 cursor → 总共取两页且 `maxPages=2` 时不请求第三页
- 网络错误 → 返回错误

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/source/ -v`

- [ ] **Step 3: 实现 fx.go**

请求 `<base>/2/profile/<name>/statuses`；翻页参数按 `cursor.bottom` 传 `?cursor=<bottom>`（若实测需别的参数名，以真实服务为准并在测试里固定）。`created_at` 用 `time.RFC1123Z` 之类格式解析，解析失败用零值不报错。`media` 提取 `url` 字段列表。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/source/ -v`

- [ ] **Step 5: 用真实接口做一次手工验证**

```bash
go run ./cmd/x-monitor ...  # 或临时 main 打印
```
Expected: 能拿到 OpenAI 的推文且作者全为 OpenAI。

- [ ] **Step 6: 提交**

```bash
git add internal/source && git commit -m "feat(source): fxtwitter source with pagination and defensive parsing"
```

---

### Task 5: 通知渠道

**Files:**
- Create: `internal/notify/notify.go`, `internal/notify/wecom.go`, `internal/notify/feishu.go`, `internal/notify/webhook.go`, `internal/notify/notify_test.go`

**Interfaces:**
- Produces:
  - `type Message struct { Account, AuthorName, ID, URL, Text string; TextTruncated bool; CreatedAt time.Time; Media []string }`
  - `type Notifier interface { Name() string; Send(ctx context.Context, m Message) error }`
  - `func NewWecom(url string) *WecomNotifier`
  - `func NewFeishu(url string) *FeishuNotifier`
  - `func NewGeneric(url string) *GenericNotifier`
  - `func Build(cfg config.NotifyConfig) []Notifier` — 只返回已配置渠道
  - `func SendAll(ctx context.Context, ns []Notifier, m Message) (ok bool, errs map[string]error)`
  - `func Truncate(s string, limit int) (string, bool)`

- [ ] **Step 1: 写失败测试**

覆盖：
- `Truncate` 短文本不变、长文本截断到 limit 且末尾 `…`、返回值第二项表示是否截断
- 三个 Notifier 各自 POST 到假服务，断言 payload 关键字段（企微 `msgtype=markdown`；飞书 `msg_type=interactive`；通用 webhook 的 JSON 字段符合 spec 契约）
- 纯媒体推文（Text 空、Media 非空）→ 正文用 `[图片]` 占位
- `SendAll`：一个渠道失败一个成功 → ok=true 且 errs 含失败渠道
- 全部失败 → ok=false
- 企微返回 `errcode != 0` → 返回错误

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/notify/ -v`

- [ ] **Step 3: 实现三个 notifier**

payload 严格按 spec「渠道 payload 契约」一节。企微检查响应 `errcode`；飞书检查 `code`；通用 webhook 只检查 2xx。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/notify/ -v`

- [ ] **Step 5: 提交**

```bash
git add internal/notify && git commit -m "feat(notify): wecom, feishu, and generic webhook channels"
```

---

### Task 6: 轮询编排

**Files:**
- Create: `internal/poller/poller.go`, `internal/poller/poller_test.go`

**Interfaces:**
- Consumes: `source.Source`, `state.Store`, `notify.Notifier`, `config.Config`
- Produces:
  - `type Poller struct { Cfg *config.Config; Src source.Source; State *state.Store; Notifiers []notify.Notifier; Logger *log.Logger }`
  - `func (p *Poller) RunOnce(ctx context.Context) (Stats, error)`
  - `type Stats struct { Pushed, Skipped, Failed int }`
  - `func FilterTweets(tweets []source.Tweet, feed config.Feed) []source.Tweet` — 纯函数，导出便于测试

- [ ] **Step 1: 写失败测试**

覆盖：
- `FilterTweets`：混合流里只留本人（大小写不同也匹配）；`include_retweets=false` 剔除 `reposted_by != nil`；`include_replies=false` 剔除 `replying_to != nil`；两个开关为 true 时保留
- 首次 feed（state 无记录）→ 推送 0 条，state 里 `Initialized=true` 且记录了 id
- 已初始化 feed + 新 id → 推送 1 条，state 记录该 id
- 推送失败 → state 不记录，下轮会重试
- 全渠道失败 → 该条计 Failed

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/poller/ -v`

- [ ] **Step 3: 实现 poller.go**

`RunOnce` 遍历 feeds：Fetch → FilterTweets → 逐条判重 → 首次只登记不推送 → 推送成功后 `MarkSeen` 并 `Save` → 间隔 `PushIntervalMS`。构造 `notify.Message` 时用 `cfg.MaxTextLen` 调 `notify.Truncate`，把 `TextTruncated` 一并填进 Message。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/poller/ -v`

- [ ] **Step 5: 提交**

```bash
git add internal/poller && git commit -m "feat(poller): orchestrate fetch, filter, dedupe, push"
```

---

### Task 7: CLI 命令

**Files:**
- Create: `internal/cli/cli.go`, `internal/cli/cli_test.go`
- Modify: `cmd/x-monitor/main.go`

**Interfaces:**
- Consumes: 前述所有包
- Produces: `func Run(args []string, stdout, stderr io.Writer) int` — 返回退出码，便于测试

- [ ] **Step 1: 写失败测试**

覆盖每个子命令的退出码与关键输出：
- 无参数 / `help` → 0，打印用法
- `version` → 0
- `add elonmusk` → 0，配置里出现小写 `elonmusk`；重复 add 不产生重复条目
- `add` 无参数 → 1
- `remove` 不存在的 feed → 1
- `list` → 0，输出含账号名，webhook 只显示末 6 位
- `webhook wecom <url>` → 0；`webhook bad <url>` → 1
- `test` → 已配渠道全部成功 0，任一失败 1；无渠道配置 → 2 并提示先 `x-monitor webhook`
- `test --channel wecom` → 只发企微
- `run` / `once` 配置缺失 → 2
- `health` 数据源不可达 → 1

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/cli/ -v`

- [ ] **Step 3: 实现 cli.go**

手写子命令分发（不引第三方 CLI 框架，降低依赖）。测试通过注入临时 `XDG_CONFIG_HOME` / `XDG_STATE_HOME` 隔离文件系统。

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/cli/ -v`

- [ ] **Step 5: 端到端手工验证**

```bash
export XDG_CONFIG_HOME=/tmp/xm-cfg XDG_STATE_HOME=/tmp/xm-state
./bin/x-monitor add elonmusk && ./bin/x-monitor list && ./bin/x-monitor health
```

- [ ] **Step 6: 提交**

```bash
git add internal/cli cmd && git commit -m "feat(cli): subcommands for add, remove, list, webhook, test, run, once, health"
```

---

### Task 8: run 循环与配置热加载

**Files:**
- Modify: `internal/cli/cli.go`, `internal/cli/cli_test.go`

- [ ] **Step 1: 写失败测试**

覆盖：
- `run` 在配置解析失败时沿用上一份有效配置（注入第一次有效、第二次损坏的文件，断言不返回、仍用旧的 feeds）
- `interval_seconds` 被用于两次轮询之间的等待（用极小的 interval 和可取消 context 验证至少跑了两轮）

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/cli/ -run TestRun -v`

- [ ] **Step 3: 实现**

`run` 每轮 `config.Load`；失败打 WARN 并沿用内存中上一份。用 `time.Ticker` 或循环 + `select` 支持 context 取消。

- [ ] **Step 4: 跑测试确认通过**

- [ ] **Step 5: 提交**

```bash
git commit -am "feat(cli): run loop with hot config reload"
```

---

### Task 9: 打包与 Homebrew 发布配置

**Files:**
- Create: `.goreleaser.yml`, `.github/workflows/release.yml`, `README.md`, `Formula/x-monitor.rb`（tap 仓库内容，此处作为模板）

- [ ] **Step 1: 写 `.goreleaser.yml`**

四平台（darwin/linux × amd64/arm64），`CGO_ENABLED=0`，ldflags 注入 Version/Commit，产出 tar.gz + checksums，`brews:` 段指向 `zhangmanman/homebrew-x-monitor`。

- [ ] **Step 2: 写 release workflow**

`on: push: tags: ['v*']`，用 `goreleaser/goreleaser-action`。

- [ ] **Step 3: 本地验证 goreleaser 配置（不发布）**

```bash
goreleaser release --snapshot --clean --skip=publish
```

Expected: `dist/` 下出现 4 个 tarball，且 `./dist/x-monitor_darwin_arm64/x-monitor version` 可跑。

- [ ] **Step 4: 写 README**

安装（tap → install → `brew services start` 或前台跑）、三步配置（webhook / add / run）、渠道配置说明（含企微和飞书机器人的获取步骤）、通用 webhook JSON 契约、已知限制、排障表。

- [ ] **Step 5: 写 `Formula/x-monitor.rb` 模板**

含 `on_arm`/`on_intel` 独立 url+sha256、`service do` 块、`keep_alive`。

- [ ] **Step 6: 提交**

```bash
git add .goreleaser.yml .github README.md Formula && git commit -m "build: goreleaser, release workflow, formula template, readme"
```

---

### Task 10: 全量校验与首次真实发布

- [ ] **Step 1: 全量测试与静态检查**

```bash
gofmt -l . && go vet ./... && go test ./... -race
```

Expected: 无输出（gofmt）、无告警、全部 PASS。

- [ ] **Step 2: 装 `gh` 并登录（需用户交互）**

```bash
brew install gh && gh auth login
```

> 需要用户本人完成浏览器授权。

- [ ] **Step 3: 建仓库并推送**

```bash
gh repo create zhangmanman/x-monitor --public --source=. --push
gh repo create zhangmanman/homebrew-x-monitor --public
```

- [ ] **Step 4: 打 tag 触发发布**

```bash
git tag v0.1.0 && git push --tags
```

- [ ] **Step 5: 验证安装**

```bash
brew tap zhangmanman/x-monitor && brew install x-monitor && x-monitor version
```

- [ ] **Step 6: 用真实 webhook 做一次端到端验证**

`x-monitor webhook wecom <真实url>` → `x-monitor test` → 群里收到消息。
