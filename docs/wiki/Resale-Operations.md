# Resale Operations, Backup & Recovery

[中文](转卖运维与备份.zh-CN) | English

This page is for operators who already use the resale workbench and the daily brief. It covers service names, paths, start/stop commands, data-key handling, database backup and recovery on the three installation platforms (Linux package, macOS package, Docker Compose), and troubleshooting the daily brief. For feature behavior see [Resale Workbench & Models](Resale-Workbench); for general deployment see [Deployment and Database](Deployment-and-Database).

## Quick reference by platform

| Item | Linux package | macOS package | Docker Compose |
| --- | --- | --- | --- |
| Service / process | `ydisks-xianyu-helper.service` | Two LaunchAgents: `com.ydisks.xianyu-helper.server` and `com.ydisks.xianyu-helper.tray` | Container service `app` (depends on `postgres`) |
| Listen address | `127.0.0.1:59188` | `127.0.0.1:59188` | `:59188` inside the container, mapped to host `${XIANYU_HTTP_PORT:-59188}` |
| Program directory | `/opt/ydisks-xianyu-helper` | `/Applications/Ydisks闲鱼助手/Ydisks闲鱼助手.app` | `/app/xianyu-server` inside the image |
| Data directory | `/var/lib/ydisks-xianyu-helper` | `~/Library/Application Support/YdisksXianyuHelper` | Volume `app_data` mounted at `/app/data`, volume `browser_data` mounted at `/app/browser_data` |
| Log directory | `/var/log/ydisks-xianyu-helper` | `~/Library/Logs/YdisksXianyuHelper` | `docker compose logs` |
| Data key | `XIANYU_DATA_KEY` in `/etc/ydisks-xianyu-helper/config.env` (takes precedence), or `/var/lib/ydisks-xianyu-helper/data-key` pointed to by `-data-key-file` | Generated and persisted automatically on first launch | `XIANYU_DATA_KEY` in `.env` |

The default management port is `59188` on every platform. Desktop packages bind explicitly to `127.0.0.1` so only the local machine can connect; Docker binds to `0.0.0.0` by default and can be narrowed with `XIANYU_BIND_ADDRESS`.

## Linux package

### Installation facts

`install.sh` must run as root on a native matching architecture. The script creates the system user and group `ydisks-xianyu-helper`, copies the server and browser installer to `/opt/ydisks-xianyu-helper`, creates the data directory `/var/lib/ydisks-xianyu-helper` (owned by the service user, mode 0750) and the log directory `/var/log/ydisks-xianyu-helper`, and installs the systemd unit `/etc/systemd/system/ydisks-xianyu-helper.service`.

On first installation the script writes a randomly generated `XIANYU_DATA_KEY` and `LOG_FORMAT=json` into `/etc/ydisks-xianyu-helper/config.env` (mode 0600); an existing file is not overwritten. The unit reads the file through `EnvironmentFile`, and the key inside it takes precedence over `-data-key-file`.

### Start, stop, and status

```bash
sudo systemctl status ydisks-xianyu-helper.service
sudo systemctl stop ydisks-xianyu-helper.service
sudo systemctl start ydisks-xianyu-helper.service
sudo systemctl restart ydisks-xianyu-helper.service
```

The service shuts down gracefully on `SIGTERM` and waits up to 30 seconds. The uninstall script stops and removes the service and program directory but keeps the data under `/var/lib/ydisks-xianyu-helper`.

## macOS package

### Installation facts

The package places the app at `/Applications/Ydisks闲鱼助手/Ydisks闲鱼助手.app` and installs two plists in the current user's `~/Library/LaunchAgents`: `com.ydisks.xianyu-helper.server` (the server, relaunched by KeepAlive after an abnormal exit) and `com.ydisks.xianyu-helper.tray` (the tray, which the user may quit). The server starts with `-addr 127.0.0.1:59188`, its working directory is `~/Library/Application Support/YdisksXianyuHelper`, and logs go to `~/Library/Logs/YdisksXianyuHelper/server.log`.

### Load, unload, and restart

The installer loads agents with `launchctl bootstrap gui/<UID> <plist>` and unloads them with `launchctl bootout gui/<UID>/<Label>`. The simplest way to restart the server is the Restart item in the tray menu; you can also unload and load it by hand:

```bash
launchctl bootout "gui/$(id -u)/com.ydisks.xianyu-helper.server"
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/com.ydisks.xianyu-helper.server.plist"
```

The tray stops the server before it exits. To remove the app, use the uninstaller bundled with the package; it unloads both LaunchAgents as well.

## Docker Compose

### Image and runtime

`compose.yml` only pulls the image `ghcr.io/christ9038/ydisks-xianyu-helper:latest` by default and never builds from source on the server. The runtime stage of the image is based on `node:24-trixie-slim`; the bundled Playwright driver installs the Chromium system libraries and clears apt caches in the same layer. The container ships a matching Chromium and headless shell, so no browser should be installed from the Debian repository.

### Required environment variables

| Variable | Description |
| --- | --- |
| `DATABASE_URL` | Database connection string; the default stack uses PostgreSQL, and MySQL is also supported. |
| `XIANYU_DATA_KEY` | Data encryption key; it must be stable and long enough. Losing it makes encrypted data unrecoverable. |
| `XIANYU_ADMIN_PASSWORD` | Creates the administrator on first start; later restarts never reset the password. |
| `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD` | Used by the `postgres` service; a password with special characters must be URL-encoded in `DATABASE_URL`. |

### Start and stop

```bash
docker compose up -d
docker compose stop app
docker compose logs -f app
```

Upgrade order: back up the database and `.env` → pull the new image → `docker compose up -d` → check the logs to confirm the migration succeeded → sign in and verify accounts and automation tasks. If the migration fails, stop and restore from backup.

## Backup and recovery

### Why the data key must be backed up with the database

`XIANYU_DATA_KEY` encrypts sensitive fields such as Cookies, login credentials, AI settings, and notification channel configurations. These fields are stored as ciphertext, and ciphertext cannot be decrypted with a different key; the service reports that sensitive fields failed to decrypt. A database backup without the key is therefore not a usable backup.

### Linux

The database file lives at `/var/lib/ydisks-xianyu-helper/data/xianyu_data.db` by default. The recommended approach is to stop the service and copy the directory, or use the SQLite online backup command for a consistent copy while running:

```bash
sudo systemctl stop ydisks-xianyu-helper.service
sudo cp -a /var/lib/ydisks-xianyu-helper /backup/ydisks-xianyu-helper-$(date +%F)
sudo cp -a /etc/ydisks-xianyu-helper/config.env /backup/config.env-$(date +%F)
sudo systemctl start ydisks-xianyu-helper.service
```

Online backup without stopping:

```bash
sqlite3 /var/lib/ydisks-xianyu-helper/data/xianyu_data.db ".backup '/backup/xianyu_data.db'"
```

Do not just copy the main file of a WAL database that is being written.

### macOS

The database file lives at `~/Library/Application Support/YdisksXianyuHelper/data/xianyu_data.db`, and the data key is persisted in the same data directory. Before backing up, stop the server from the tray or unload the server LaunchAgent with `launchctl bootout`, then copy the whole data directory.

### Docker Compose

The default stack uses PostgreSQL; back it up with the database's own tool and copy `.env` at the same time:

```bash
docker compose exec -T postgres pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" > ydisks-backup.sql
cp .env /backup/ydisks.env
```

With MySQL, export with `mysqldump`; if SQLite inside the container is used via `-db`, run the `.backup` command against the database file in the `/app/data` volume.

### Recovery steps

1. Stop the service: `systemctl stop` on Linux, `launchctl bootout` on macOS, `docker compose stop app` on Docker.
2. Confirm you hold both the database backup and the original `XIANYU_DATA_KEY` (`config.env` on Linux, the key file inside the data directory on macOS, `.env` on Docker).
3. Replace the database file, or import the SQL backup into the same kind of database.
4. Confirm file ownership and permissions are correct (on Linux the data directory must be owned by `ydisks-xianyu-helper`).
5. Start the service, confirm `/health` returns 200, then open the home page, sign in, and verify accounts, inventory, and automation tasks.

## Daily brief operations and troubleshooting

### Where to look at runs

The run history on the Daily Brief page reads the `resale_daily_brief_runs` table. Watch three fields: `status` (`running`, `succeeded`, `failed`), `error_kind`, and `attempt_count`.

| Symptom | Likely cause | Action |
| --- | --- | --- |
| Nothing is generated at the scheduled time | `resale_daily_brief_enabled` is not `"true"`, or `resale_daily_brief_time` has not been reached yet | Confirm the switch and time on the page (format `HH:MM`, default `09:00`). |
| Stuck in `running` | The process exited mid-generation and left a lease that has not expired | The next scan takes over after the 10-minute lease expires; once the daily 3 attempts are used up it is not retried automatically, so send manually. |
| `error_kind` is `store_error` | A local database read or write failed | Check the database connection and disk space, then send manually. |
| `error_kind` is `timeout` or `canceled` | Generation for one user exceeded 45 seconds, or the process was shutting down | Check the logs for data volume; send manually if needed. |
| `error_kind` is `render_error` | Metric serialization failed or an unknown internal error occurred | Check the runtime log; this state is not retried automatically. |
| `error_kind` is `ai_timeout` | Registered only for closed-set completeness; an AI failure falls back to rule-based commentary and never fails the whole brief | It should not normally appear; if it does, report it together with the runtime log. |
| `status` is `succeeded` but `notified=false` | No channel subscribes to `resale_daily_brief`, or enqueueing to the notification queue failed | Tick "转卖每日简报" for the channel in notification settings; see [Notification Events](Notification-Events). |
| Manual send returns HTTP 409 | Another preview, send, or scheduled generation is in progress | Try again later; only one brief task runs at a time per instance. |

### Idempotency and duplicate notifications

- The scheduled `run_key` is `daily:` plus the date; a manual send uses `manual:` plus 32 random hex characters.
- The notification idempotency key has the prefix `daily_brief:` followed by the `run_key`. Enqueuing the same key again does not add a new `notification_outbox` row, so lease takeovers and retries never cause duplicate pushes.
- The brief is persisted as `succeeded` before the notification is submitted; a notification failure only logs a warning, never marks the brief as failed, and never regenerates the body.

### Relation to other notifications

- Real-time offline alerts remain the responsibility of the `account_offline` event; the account online counts in the brief are only a snapshot and do not replace them.
- The "manual intervention required" notification targets a single automation run; the needs-review and dead-letter counts in the brief are only summaries, and neither replaces the other.
- AI commentary uses `ai_api_url` and `ai_api_key` from system settings; the model prefers a non-empty `ai_light_model` and falls back to `ai_model` when it is empty. When no model name is configured no HTTP request is made and the brief uses rule-based commentary. See [AI, Notifications and Operations](AI-Notifications-and-Operations) for the settings.

## Security reminders

- Never commit `.env`, `config.env`, database backups, or `XIANYU_DATA_KEY` to version control.
- Backup files contain encrypted credentials and should be stored separately from the key.
- After a recovery, always check `/health` and the home page before resuming automation tasks.
