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
| `add <name> [--name N]` | Monitor an account (case-insensitive, `@` optional) |
| `remove <name>` | Stop monitoring an account |
| `list` | Show accounts and channels (webhooks are masked) |
| `webhook <wecom\|feishu\|generic> <url>` | Configure a delivery channel |
| `test [--channel <name>]` | Send a test message; exits 1 if any channel fails |
| `once` | Run one polling cycle and exit (cron-friendly) |
| `run` | Poll continuously; reloads the config every cycle |
| `health` | Check the data source and each account |
| `version` | Print version |

Configuration changes take effect within one interval — no restart needed.

## Behaviour

- **First run is silent.** The first time an account is polled, existing posts are recorded
  as already-seen and nothing is pushed. Only posts that appear afterwards are delivered.
- **New posts are pushed oldest-first**, one message per post, spaced 4 s apart by default.
- **A failed push is retried.** A post is only marked as seen after at least one channel
  accepted it.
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
max_text_len = 600        # truncate post text beyond this many runes
push_interval_ms = 4000   # spacing between pushes (WeCom allows 20/min)

[source]
base_url = "https://api.fxtwitter.com"   # point at a mirror if you run one
max_pages = 3                            # pages fetched per account per cycle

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

## Generic webhook contract

With `x-monitor webhook generic <url>`, every new post is POSTed as JSON:

```json
{
  "source": "x-monitor",
  "account": "elonmusk",
  "author_name": "Elon Musk",
  "id": "2127294666638839825",
  "url": "https://x.com/elonmusk/status/2127294666638839825",
  "text": "post text, truncated to max_text_len",
  "text_truncated": false,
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
| `health` prints `0 posts` | The account is empty, protected, or renamed |
| Nothing arrives | `x-monitor test` — if the test message fails, the webhook is wrong |
| WeCom `errcode 93000` | Invalid webhook key, or the bot was removed from the group |
| WeCom `errcode 45009` | Over 20 messages/min; raise `push_interval_ms` |
| First run sends nothing | Expected — first cycle only records existing posts |
| Service logs | `$(brew --prefix)/var/log/x-monitor.log` |

## License

MIT
