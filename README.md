# x-monitor

Push new posts from X (Twitter) accounts you follow to WeCom, Feishu, or any webhook.

A single static binary. No X account, no API token, no database, no Node/Python runtime.

```
x-monitor add elonmusk
x-monitor webhook wecom "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=..."
x-monitor run
```

## Install

```bash
brew tap zhangmanman/x-monitor
brew install x-monitor
```

Or build from source (Go 1.24+):

```bash
git clone https://github.com/zhangmanman/x-monitor
cd x-monitor && make build && ./bin/x-monitor version
```

## Quick start

1. **Configure a channel** — for WeCom, open your group → Group Settings → Group Robots → Add, and copy the webhook URL:

   ```bash
   x-monitor webhook wecom "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=..."
   ```

   For Feishu: group → Settings → Bots → Custom bot → copy the webhook URL, then `x-monitor webhook feishu <url>`.

2. **Add accounts**

   ```bash
   x-monitor add elonmusk --name "Elon Musk"
   x-monitor add OpenAI
   ```

3. **Check it works**

   ```bash
   x-monitor health     # data source reachable? each account returning posts?
   x-monitor test       # send a test message to your channel
   ```

4. **Run**

   ```bash
   x-monitor run                   # foreground; first cycle records existing
                                   # posts without pushing, so no flood
   # or run it as a background service
   brew services start x-monitor
   ```

## Commands

| Command | What it does |
|---|---|
| `add <name> [--name N] [--replies] [--retweets]` | Monitor an account (case-insensitive, `@` optional) |
| `remove <name>` | Stop monitoring an account |
| `list` | Show accounts and channels (webhooks are masked) |
| `webhook <wecom\|feishu\|generic> <url>` | Configure a delivery channel |
| `test [--channel <name>]` | Send a test message; exits 1 if any channel fails |
| `once` | Run one polling cycle and exit (cron-friendly) |
| `run` | Poll continuously; reloads the config every cycle |
| `health` | Check the data source and each account |
| `version` | Print version |

Configuration changes take effect within one interval — no restart needed.

## Run on GitHub Actions (no server)

If you would rather not keep a machine running, the bundled `poll` workflow polls every
30 minutes from GitHub and needs no server, no credit card, and nothing to maintain.

1. **Set the webhook secret** — Settings → Secrets and variables → Actions → Secrets →
   New repository secret. Name it `WECOM_WEBHOOK` (or `FEISHU_WEBHOOK` / `GENERIC_WEBHOOK`),
   value is the full robot webhook URL.

2. **Turn it on** — same screen, Variables tab → New repository variable →
   name `XMONITOR_POLL`, value `true`. (The variable exists so forks don't run a job that
   can't work without your secret.)

3. **Choose accounts** — edit `feeds.txt`, one screen name per line.

4. **Test it** — Actions → poll → Run workflow. The log shows the cycle result.

Seen-post state is committed to a separate `state` branch, so runs never re-push, and the
branch doubles as the monthly heartbeat that stops GitHub from disabling the schedule after
60 days of inactivity.

> 中文运维手册（定时器、token 轮换、排障）：[docs/OPERATIONS.zh-CN.md](docs/OPERATIONS.zh-CN.md)

### If the scheduled run never happens

GitHub's `schedule` trigger occasionally never fires for a repository, even though
`Run workflow` works. Confirm it by checking that no run has
`event = schedule`. If so, drive the workflow from an external timer instead:

1. Create a fine-grained token at **Settings → Developer settings → Personal access
   tokens → Fine-grained tokens**: repository access *only this repo*, permission
   **Actions: Read and write**, short expiry.
2. Open <https://script.google.com>, create a project, paste
   [`deploy/apps-script/Code.gs`](deploy/apps-script/Code.gs), set `REPO`, and add the
   token as a script property named `GITHUB_PAT`.
3. Run `setupTrigger` once and grant the two permissions it asks for (call an external
   URL, run when you are not present).
4. Run `triggerPoll` once — the log should say `dispatch -> HTTP 204`.

Any scheduler that can POST to the dispatch endpoint works; Apps Script is used here
because it is free and needs no card. Leave the `schedule:` block in place — if GitHub
starts honouring it, the two simply take turns, and `concurrency` keeps them serialised.

Notes:

- First run only records existing posts and pushes nothing, exactly like `x-monitor run`.
- GitHub's scheduler can be delayed by several minutes under load; expect 30–45 minute latency.
- Don't run this and a local `x-monitor run` against the same channel — you will get
  duplicate pushes, because each keeps its own seen-post state.

## Behaviour

- **First run is silent.** The first time an account is polled, existing posts are recorded
  as already-seen and nothing is pushed. Only posts that appear afterwards are delivered.
- **Messages show the author's nickname**, falling back to `@handle` when the API does not
  provide one.
- **Replies can carry the post they answer.** With replies enabled the message shows the parent
  post's author and text above the reply, so the conversation reads on its own — one extra
  request per reply, capped at 20 per cycle, and a failed lookup simply omits it.
- **Long posts are split, not cut.** WeCom caps a markdown message at 4096 bytes and Feishu
  caps a request at 30 KB, so a longer post becomes several messages marked `(1/3)`, `(2/3)`, …
  Split points prefer paragraph, then line, then sentence boundaries. A post is split into at
  most 10 messages; anything beyond that ends with a pointer to the original. The generic
  webhook always receives the full text in one request.
- **New posts are pushed oldest-first**, one message per post, spaced 4 s apart by default.
- **A failed push is retried.** A post is only marked as seen after at least one channel
  accepted it.
- **Transient source failures are retried.** The upstream API intermittently answers 404 or
  times out for accounts that exist, so each fetch is attempted up to three times.
- **One broken feed does not stop the others.** Fetch failures are logged and the cycle
  continues.
- **One instance at a time.** `run` and `once` take a lock in the state directory; starting
  a second one exits with an error instead of double-pushing.

## Configuration

Stored at `~/.config/x-monitor/config.toml` (honours `$XDG_CONFIG_HOME`); state at
`~/.local/state/x-monitor/state.json` (honours `$XDG_STATE_HOME`). Both are created by the
commands above — you normally never edit them by hand.

```toml
interval_seconds = 1800   # polling interval
push_interval_ms = 4000   # spacing between pushes (WeCom allows 20/min)

[source]
base_url = "https://api.fxtwitter.com"   # point at a mirror if you run one
max_pages = 3                            # pages fetched per account per cycle

[[feeds]]
screen_name = "elonmusk"
name = "Elon Musk"          # optional; the API's nickname is used when empty
include_retweets = false
include_replies = false     # true: also deliver replies, with the parent post shown

[notify]
wecom_webhook = ""
feishu_webhook = ""
generic_webhook = ""
```

## Generic webhook contract

With `x-monitor webhook generic <url>`, every new post is POSTed as JSON:

```json
{
  "source": "x-monitor",
  "account": "elonmusk",
  "author_name": "Elon Musk",
  "id": "2127294666638839825",
  "url": "https://x.com/elonmusk/status/2127294666638839825",
  "text": "post text, in full",
  "reply_to": {"author": "Sam Altman", "handle": "sama", "text": "the post being answered"},
  "created_at": "2026-11-30T06:52:26Z",
  "media": ["https://pbs.twimg.com/media/....jpg"]
}
```

Any 2xx response counts as delivered. This is enough to feed Discord, Slack (via a relay),
n8n, or your own service.

## Known limitations

- **Public posts only.** Protected accounts cannot be read.
- **Third-party data source.** Posts come from the public FxTwitter API. If it is unavailable
  from your network, set `source.base_url` to a self-hosted mirror.
- **Polling, not streaming.** New posts arrive within one interval (30 min by default).
- **Seen-post memory is bounded** at 500 post ids per account; older ids are forgotten, so a
  post older than the last 500 seen could in theory be delivered again.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `health` prints FAIL | FxTwitter unreachable from your network; try `curl https://api.fxtwitter.com/OpenAI` or point `base_url` at a mirror |
| Runs that were fine suddenly print `HTTP 500` for every account | The API is throttling this IP. It answers 500 rather than 429 when overloaded. Stop for ~30 minutes, set `max_pages = 1`, and avoid running `health` and `once` back to back |
| `health` prints `0 posts` | The account is empty, protected, or renamed |
| Nothing arrives | `x-monitor test` — if the test message fails, the webhook is wrong |
| WeCom `errcode 93000` | Invalid webhook key, or the bot was removed from the group |
| WeCom `errcode 45009` | Over 20 messages/min; raise `push_interval_ms` |
| First run sends nothing | Expected — first cycle only records existing posts |
| Service logs | `$(brew --prefix)/var/log/x-monitor.log` |

## License

MIT
