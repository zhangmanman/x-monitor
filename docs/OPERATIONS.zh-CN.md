# x-monitor 云端运维手册

本文对应「不依赖本机」的部署形态：Google Apps Script 定时触发 GitHub Actions，
由 Actions 跑 `x-monitor once` 并把新推文推到企微。

> 关键前提：GitHub 自带的 `schedule` 触发器在这个仓库从未生效，因此由 Apps Script 代劳。
> 工作流里的 `cron` 保留着，万一哪天 GitHub 恢复，两边会交替触发，`concurrency` 保证串行。

## 一、系统全貌

```
Google Apps Script（每 30 分钟）
        │  POST /actions/workflows/poll.yml/dispatches
        ▼
GitHub Actions  .github/workflows/poll.yml
        │
        ├─▶ 取 FxTwitter（账号列表来自 feeds.txt）
        ├─▶ 推企微群（webhook 来自仓库 Secret）
        └─▶ 读写 state 分支的 state.json（去重状态）
```

| 组件 | 位置 | 说明 |
|---|---|---|
| 定时器 | script.google.com → 项目 **x-monitor cron** | 每 30 分钟跑 `triggerPoll` |
| 执行 | 仓库 → Actions → **poll** | 也可在页面点 Run workflow 手动触发 |
| 账号清单 | 仓库根目录 `feeds.txt` | 一行一个，改完下次运行生效 |
| 推送渠道 | 仓库 → Settings → Secrets → `WECOM_WEBHOOK` | 也支持 `FEISHU_WEBHOOK`、`GENERIC_WEBHOOK` |
| 总开关 | 仓库 → Settings → Variables → `XMONITOR_POLL=true` | 删掉即停止所有运行 |
| 去重状态 | 仓库 **state** 分支的 `state.json` | **不要手动删除**，删了会重新记录但不会重复推送 |
| GitHub token | Apps Script → 项目设置 → 脚本属性 `GITHUB_PAT` | 细粒度 token，只限本仓库 Actions 读写，**2027-03-02 过期** |

## 二、日常检查（3 条命令）

```bash
# 1. 最近几次运行是否成功
gh run list --repo <owner>/x-monitor --workflow=poll.yml --limit 5

# 2. 看某次运行的详细日志
gh run view <run-id> --repo <owner>/x-monitor --log | grep -E "pushed|fetch failed|state"

# 3. 当前各账号记住了多少条
gh api "repos/<owner>/x-monitor/contents/state.json?ref=state" --jq '.content' \
  | base64 -d | python3 -c "import json,sys;[print(k, v['initialized'], len(v['last_ids'])) for k,v in json.load(sys.stdin)['feeds'].items()]"
```

没有装 `gh` 就用网页：

- 运行记录：`https://github.com/<owner>/x-monitor/actions/workflows/poll.yml`
- 状态：`https://github.com/<owner>/x-monitor/blob/state/state.json`
- 定时器：`https://script.google.com` → 项目「x-monitor cron」→ **触发器** / **执行数**

## 三、常见操作

### 加账号 / 删账号

编辑仓库根目录的 `feeds.txt`，一行一个（`@` 可省略），可在名字后面加空格分隔的开关：

```
elonmusk
kzg6886 replies
WallStreet0Name replies retweets
```

| 开关 | 作用 |
|---|---|
| `replies` | 也推送回复，消息里会带上被回复帖子的作者和正文 |
| `retweets` | 也推送转推 |

提交后下一次运行生效。**新账号首次运行只记录历史推文、不推送**，这是设计行为，避免一上线刷屏。

### 改推送渠道

```bash
# 换企微机器人
gh secret set WECOM_WEBHOOK --repo <owner>/x-monitor

# 或者同时加飞书（两个渠道都会收到）
gh secret set FEISHU_WEBHOOK --repo <owner>/x-monitor
```

### 手动跑一次（不用等 30 分钟）

```bash
gh workflow run poll.yml --repo <owner>/x-monitor
```

### 暂停 / 恢复

```bash
# 暂停
gh variable delete XMONITOR_POLL --repo <owner>/x-monitor

# 恢复
gh variable set XMONITOR_POLL --body true --repo <owner>/x-monitor
```

### 改轮询间隔

**间隔由 Apps Script 决定，不是配置文件。** 位置：

script.google.com → 项目「x-monitor cron」→ **触发器** → 点铅笔图标 → 把「每 30 分钟」改成别的。

可选值只有 1/5/10/15/30 分钟、每小时、每天等固定档位。建议 **≥15 分钟**：
太频繁会加大 FxTwitter 被限流的概率，而它本来就有约 1/3 的请求会随机 404/超时。

### 升级 x-monitor 版本

1. 仓库有哪些版本：`gh release list --repo <owner>/x-monitor`
2. 改 `.github/workflows/poll.yml` 里的 `XMONITOR_VERSION: "0.1.2"` 为新版本号
3. 提交即可，下一次运行自动下载新版

## 四、Token 轮换（2027-03-02 前必做）

到了过期日，Apps Script 会报 `GitHub returned HTTP 401`，推送停止。

1. 打开 <https://github.com/settings/personal-access-tokens/new>
2. Token name 随意；**Expiration 选 90 天或更久**
3. Repository access → **Only select repositories** → 只勾 `x-monitor`
4. Permissions → **Actions: Read and write**（Metadata 会自动带上只读）
5. Generate token，**复制一次（页面关了就拿不到）**
6. 回到 script.google.com → 项目「x-monitor cron」→ **项目设置** → 脚本属性 →
   把 `GITHUB_PAT` 的值改成新 token → 保存
7. 回到编辑器，运行一次 `triggerPoll`，日志应显示 `dispatch -> HTTP 204`

代码不用改。

## 五、故障排查

| 现象 | 原因 | 处理 |
|---|---|---|
| 群里长时间没消息，Actions 也没有新运行 | Apps Script 触发器挂了 | script.google.com → 项目 → **执行数** 看有没有红色错误；**触发器** 看是否还在；重跑 `setupTrigger` |
| Apps Script 日志 `HTTP 401` | token 过期或被撤销 | 按第四节轮换 |
| Apps Script 日志 `HTTP 404` | 仓库改名、`poll.yml` 改名、`REPO` 常量写错 | 检查 `Code.gs` 顶部的 `REPO`/`WORKFLOW` |
| Actions 运行失败，日志 `No webhook secret set` | Secret 被删 | 重设 `WECOM_WEBHOOK` |
| Actions 运行成功但 `pushed 0, skipped N` | 没有新推文，或全部已在 state 里 | 正常 |
| 日志里大量 `fetch failed ... HTTP 404` | FxTwitter 常态抖动（同一秒内 200/404 交替） | 正常，会自动重试；持续数小时才需要排查 |
| 突然所有账号都 `HTTP 500` | 这个出口 IP 被 FxTwitter 限流了（它用 500 而不是 429 表示过载） | 停 30 分钟别请求，把 `source.max_pages` 降到 1，不要再连着手动 `health` + `once` |
| 一条推文收到多条 `(1/3)` `(2/3)` 消息 | 正常：长推文超过渠道单条上限被拆分 | 无需处理，正文完整；超过 10 条的部分会指向原文 |
| 回复消息里没有「原帖」内容 | 取被回复帖子的请求失败（每轮最多 20 次） | 正常降级，下一次会带上；持续发生看 Actions 日志里的 `reply parent ... unavailable` |
| 推送重复 | 本机和云端同时在跑 | 只保留一个：`brew services stop xmonitor` 或删 `XMONITOR_POLL` |
| 新加减的账号一直没消息 | 该账号首次运行只记录不推送 | 等它发下一条；或临时删 state 里对应条目 |
| 想看某次具体推了什么 | — | `gh run view <id> --log \| grep pushed` |

## 六、配额与成本

| 资源 | 用量 | 上限 |
|---|---|---|
| GitHub Actions（公有仓库） | 每天约 48 次 × 20 秒 | 无限 |
| Apps Script 触发器 | 每天 48 次 | 免费版每天 90 分钟执行时间 |
| Apps Script UrlFetchApp | 每天 48 次 | 免费版每天 20,000 次 |
| FxTwitter 请求 | 每天约 144 次（3 账号 × 3 页） | 无公开限额，注意别调太频繁 |

全部为 0 成本。唯一需要关注的是 token 的有效期。

## 七、部署到自己的服务器（当前采用）

GitHub Actions 那套已弃用，现在跑在 Oracle 免费机器上。对方的限流是按**出口 IP** 算的，
所以一台机器不要同时开多个实例。

### 机器

| 角色 | 规格 | 系统 |
|---|---|---|
| 主 | 2 核 / 1GB / x86_64 | Ubuntu 24.04 |
| 备用 | 同上 | 同上 |

登录：`ssh -i <你的私钥> ubuntu@<服务器公网 IP>`（用户名是 `ubuntu`，不是 `opc`）

> 具体 IP 与密钥路径不写进仓库。

### 部署步骤（换机器时重做）

```bash
# 1. 装二进制
curl -fsSL -o /tmp/xm.tgz https://github.com/zhangmanman/x-monitor/releases/download/v0.1.5/x-monitor_0.1.5_linux_amd64.tar.gz
tar xzf /tmp/xm.tgz -C /tmp && sudo install -m755 /tmp/x-monitor /usr/local/bin/

# 2. 配置（必须用 ubuntu 用户执行，配置写在它的 home 下）
x-monitor webhook wecom "https://qyapi.weixin.qq.com/..."
for a in elonmusk kzg6886 iiiinvest WallStreet0Name; do x-monitor add "$a" --replies; done

# 3. 关键参数：每轮每账号只取 1 页，间隔 15 分钟
sed -i 's/^interval_seconds = .*/interval_seconds = 900/' ~/.config/x-monitor/config.toml
sed -i 's/^  max_pages = .*/  max_pages = 1/' ~/.config/x-monitor/config.toml

# 4. 首次运行（只记录不推送）
x-monitor once

# 5. 常驻
sudo tee /etc/systemd/system/x-monitor.service >/dev/null <<'UNIT'
[Unit]
Description=x-monitor - push new X posts to WeCom
After=network-online.target
Wants=network-online.target
[Service]
Type=simple
User=ubuntu
Environment=HOME=/home/ubuntu
ExecStart=/usr/local/bin/x-monitor run
Restart=always
RestartSec=30
StandardOutput=journal
StandardError=journal
[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl daemon-reload && sudo systemctl enable --now x-monitor
```

### 日常运维

```bash
systemctl status x-monitor                    # 是否在跑
sudo journalctl -u x-monitor -n 30 --no-pager # 最近日志
sudo journalctl -u x-monitor -f               # 实时
sudo systemctl restart x-monitor              # 重启（改配置后）
```

改配置后必须重启：`sudo systemctl restart x-monitor`。

### 关于限流（重要）

FxTwitter 对单个出口 IP 的限制很紧，**超限时它返回 500 而不是 429**。
表现：先是零星几个账号 500，继续请求就全部 500，并且会持续一段时间。

应对：
- 每轮 4 个账号 × 1 页 = 4 次请求，间隔 15 分钟，是最保守的配置，别再加 `max_pages`
- **不要**手动连跑 `health` + `once` + `test`，很容易把 IP 打进限流
- 代码已改为 **500 不重试**（只重试 404 / 502 / 503 / 504），避免火上浇油
- 某个账号这轮失败了，下一轮自动补上，不需要干预
- 如果真的被限了：停 30–60 分钟别请求，会自然恢复

### 备用机切换

主机器挂了或长期被限，把配置拷到备用机并同样装 systemd 即可：

```bash
rsync -a ~/.config/x-monitor/ ubuntu@<备用机IP>:.config/x-monitor/
rsync -a ~/.local/state/x-monitor/ ubuntu@<备用机IP>:.local/state/x-monitor/
```

**两台不要同时跑**，否则同一账号会推两遍（各自的去重状态互不相通）。

## 八、如果要换回本机运行

```bash
brew services start zhangmanman/x-monitor/x-monitor   # 本机常驻
gh variable delete XMONITOR_POLL --repo <owner>/x-monitor   # 同时关掉云端
```

两者**不能同时开**，会重复推送（各自的去重状态互不相通）。
