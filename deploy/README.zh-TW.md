# 以服務執行 CardOut

[English](README.md) | 繁體中文

本文件以英文版 README.md 為準。

本目錄的 Docker 檔案是 `make up` 與發行映像檔所使用的（見 [Docker](../docs/modes.zh-TW.md#docker)）；
本頁其餘部分說明服務設定檔。

| 檔案                                       | 說明                                                                   |
| ------------------------------------------ | ---------------------------------------------------------------------- |
| [`compose.yaml`](compose.yaml)             | `make up` 啟動的 stack：Caddy、CardOut 與選用的 PostgreSQL。           |
| [`Dockerfile`](Dockerfile)                 | `make up` 與 CI 從原始碼建置的映像檔，在 repository 根目錄建置。       |
| [`Dockerfile.release`](Dockerfile.release) | 發行的映像檔：`goreleaser` 把預先建置的 binary 放進去。                |
| [`compose.sh`](compose.sh)                 | `make up`、`down`、`export`、`import`、`backup`、`restore` 的 script。 |
| [`compose_test.sh`](compose_test.sh)       | 以 stub 的 `docker` 測試 `compose.sh`；`make test` 會執行它。          |
| `caddy/`                                   | `compose.yaml` 中 proxy 的設定。                                       |
| `systemd/`                                 | Linux 的 service unit。                                                |
| `launchd/`                                 | macOS 的 LaunchAgent。                                                 |

`compose.yaml` 以 repository 根目錄作為 project directory 執行，因此請用 `make up` 啟動，不要在本目錄直接執行
`docker compose`；其他 compose 指令可用 `deploy/compose.sh dc <args>` 對它執行。

兩個範例都以 standalone 模式（只限 loopback，`127.0.0.1:8080`）執行 `cardout serve`，並在失敗時重新啟動：

- [`systemd/cardout.service`](systemd/cardout.service) — 以專屬 `cardout` 使用者執行的 Linux 系統服務。
- [`launchd/com.cardout.server.plist`](launchd/com.cardout.server.plist) — 為你的使用者執行的 macOS LaunchAgent。

[`caddy/Caddyfile`](caddy/Caddyfile) 不是服務：它設定 `compose.yaml` 在 CardOut 前方執行的 Caddy proxy
（見 [Compose](../docs/modes.zh-TW.md#compose)）。未設定時它不信任任何 peer，自行設定 `X-Forwarded-For` 與
`X-Forwarded-Proto`；設定 `CARDOUT_PROXY_TRUSTED`（以空白分隔的位址範圍）時，Caddy 從受信任 proxy 的 header 取得
client 位址與 scheme。Caddy 前方還有 TLS 終端時，請把它列入 `CARDOUT_PROXY_TRUSTED`：未設定時 Caddy 回報
`X-Forwarded-Proto: http`，CardOut 因此不送 HSTS，也無法開始登入。公開 URL 為 `https` 時，CardOut 的 cookie 無論如何都
帶有 `Secure`，並在第一個看起來是純 http 的請求時記錄一則指出 `CARDOUT_PROXY_TRUSTED` 的警告。
`CARDOUT_HOST_BIND` 只在一個 host 位址上發佈：`127.0.0.1`（loopback）適合筆電，`::1` 這類 IPv6 literal 也可以。

兩者都從環境變數讀取設定，從不使用 flag，因此 secret 不會出現在行程列表中：
`CARDOUT_SECRET`（至少 32 bytes，例如 `openssl rand -hex 32`）、`CARDOUT_DB_DRIVER`（`sqlite` 為預設值，
或 `postgres`）、`CARDOUT_DB_DSN`（預設為 `cardout.db`）、選用的 `CARDOUT_GITHUB_*` 登入設定，
以及 [service 模式](#service-模式)下的 `CARDOUT_TOKEN`、`CARDOUT_OWNER` 與選用的管理員通知
`CARDOUT_ALERT_SLACK_WEBHOOK`、`CARDOUT_ALERT_TELEGRAM_TOKEN` 搭配 `CARDOUT_ALERT_TELEGRAM_CHAT`
（[通知](../docs/modes.zh-TW.md#通知)），`compose.yaml` 也會把它們從 `.env` 傳入。
相對路徑的 `CARDOUT_DB_DSN` 與 `--data-dir` 以服務的工作目錄為基準解析。

有預設值的設定也一樣：`CARDOUT_WORKSPACES_PER_USER` 與 `CARDOUT_GIT_HOSTS`
（[Workspace](../docs/modes.zh-TW.md#workspace)）、`CARDOUT_ADMINS`、`CARDOUT_GRACE_DAYS` 與三個
`CARDOUT_RATE_LIMIT_*`（[方案與 rate limit](../docs/modes.zh-TW.md#方案與-rate-limit)）、`CARDOUT_REPO_REVIEW`
（[審核新的儲存庫](../docs/modes.zh-TW.md#審核新的儲存庫)）、GitHub Enterprise Server 用的
`CARDOUT_GITHUB_URL` 與 `CARDOUT_GITHUB_API_URL`、`CARDOUT_GITHUB_SCOPE`
（[GitHub 登入](../docs/modes.zh-TW.md#github-登入)）、`CARDOUT_GIT_PRIVATE`
（[伺服器如何讀取你的程式碼](../docs/modes.zh-TW.md#伺服器如何讀取你的程式碼)）、`CARDOUT_LOCAL_OWNER`
（[公開模式](../docs/modes.zh-TW.md#公開模式)）、PostgreSQL 連線池的 `CARDOUT_DB_MAX_OPEN`、`CARDOUT_DB_MAX_IDLE` 與
`CARDOUT_DB_CONN_LIFETIME`（[儲存](../docs/modes.zh-TW.md#儲存)），以及 `CARDOUT_LOG_FORMAT`
（[日誌](../docs/modes.zh-TW.md#日誌)）。`compose.yaml` 會把它們從 `.env` 逐一傳入 container，未設定或留空的維持預設值；
[`.env.example`](../.env.example) 列出全部。Compose 部署本身的設定，例如資源上限與目錄，見
[Host 設定](../docs/modes.zh-TW.md#host-設定)。

## 停止最多需要 14 秒

收到 SIGTERM 時，cardout 會先 drain 5 秒（`/readyz` 回應 503 `draining`，新的事件串流會被拒絕，
其他請求照常服務），接著最多花 5 秒優雅關閉；設定了管理員通知時，仍在佇列中的通知再有最多 4 秒。第二個訊號會跳過剩下的
drain。兩個範例都在強制終止前預留
15 秒（`TimeoutStopSec=15`、`ExitTimeOut 15`），`compose.yaml` 也設定了 `stop_grace_period: 15s`。
直接使用 `docker run` 時，請加上 `--stop-timeout 15`（或使用 `docker stop -t 15`）：Docker 預設的 10 秒
恰好等於 drain 加上關閉的時間，沒有任何餘裕，也不留時間給通知。Drain 只在輪詢 `/readyz` 的 load balancer 後方才有幫助。

## 備份與還原

使用 SQLite 時，由 `cardout` 執行檔備份與還原資料庫；請在服務的工作目錄、以服務的使用者、用相同的 `CARDOUT_DB_DSN`
執行。備份含有所有資料表，包括 token、session 與金鑰，請妥善保管，並一併保留 `CARDOUT_SECRET`。各指令會檢查什麼，見
[備份與還原](../docs/modes.zh-TW.md#備份與還原)。

- `cardout backup --file <path>` 可在服務運作中執行；`--file -` 寫到 stdout。
- `cardout snapshot --keep 5` 在 `snapshots/` 寫入一份帶時間戳記的副本，只保留最新五份。每次升級前都先做一份：
  服務啟動時會升級資料表，自己不會先備份。
- `cardout restore --file <path>` 需要先停止服務；`--file -` 從 stdin 讀取。被取代的資料庫會留在旁邊，名為
  `cardout.db.pre-restore-<time>`。
- `cardout restore --file <path> --replace-damaged` 只用於已損壞、一般 `restore` 拒絕取代的資料庫：它不讀取舊檔案，直接
  移到 `cardout.db.pre-restore-<time>.damaged`。資料庫正常時請不要加這個旗標。若中途被強制終止，資料庫可能不在原位，或少了
  `-wal`：啟動服務前請先重新執行同一個指令，否則服務會建立一個空的資料庫，或在不完整的資料庫上執行。

使用 PostgreSQL 時，服務運作中用 `pg_dump`，停止服務後用 `pg_restore`：

```sh
(umask 077; pg_dump -Fc -d "$CARDOUT_DB_DSN" -f cardout.dump)
pg_restore --clean --if-exists --no-owner -d "$CARDOUT_DB_DSN" cardout.dump   # 服務已停止
```

下方各服務段落列出符合其目錄配置的 SQLite 指令。

## systemd（Linux）

### 安裝（systemd）

```sh
sudo install -m 0755 cardout /usr/local/bin/cardout
sudo useradd --system --home-dir /var/lib/cardout --no-create-home --shell /usr/sbin/nologin cardout
sudo install -d -m 0750 /etc/cardout
sudo install -m 0600 /dev/null /etc/cardout/cardout.env
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" | sudo tee /etc/cardout/cardout.env >/dev/null
sudo install -m 0644 deploy/systemd/cardout.service /etc/systemd/system/cardout.service
```

`/etc/cardout/cardout.env` 由 systemd 以 root 身分讀取，之後才切換為 `cardout`，因此它可以維持 `root:root`
與 mode 0600。若使用 PostgreSQL，請在其中加上 `CARDOUT_DB_DRIVER=postgres` 與 `CARDOUT_DB_DSN=postgres://...`。
`StateDirectory=cardout` 會建立 `/var/lib/cardout`（擁有者 `cardout`，mode 0700）；它是工作目錄，
也是唯一可寫入的路徑，存放 `cardout.db` 與 `cardout-data/`。

### 啟用（systemd）

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now cardout
systemctl status cardout
curl -s http://127.0.0.1:8080/readyz
```

### 日誌（systemd）

```sh
journalctl -u cardout -f
```

### 升級（systemd）

```sh
sudo install -m 0755 cardout /usr/local/bin/cardout
sudo -u cardout sh -c 'cd /var/lib/cardout && /usr/local/bin/cardout snapshot --keep 5'
sudo systemctl restart cardout
```

Migration 會在啟動時執行，因此 `/var/lib/cardout/snapshots/` 中的 snapshot 就是 migrate 之前的副本。snapshot 不會
migrate，所以舊版仍在服務時就能用新執行檔做。編輯 unit 後，請先執行 `sudo systemctl daemon-reload` 再重新啟動。

### 備份與還原（systemd）

`sudo -u cardout` 不會讀取 `/etc/cardout/cardout.env`：若其中設定了 `CARDOUT_DB_DSN`，請在 `sh -c` 那行傳入相同的值。
透過 stdout 與 stdin，檔案不必放進服務的目錄：

```sh
(umask 077; sudo -u cardout sh -c 'cd /var/lib/cardout && cardout backup --file -' > cardout-backup.db)
sudo systemctl stop cardout
sudo -u cardout sh -c 'cd /var/lib/cardout && cardout restore --file -' < cardout-backup.db
sudo systemctl start cardout
```

### 移除（systemd）

```sh
sudo systemctl disable --now cardout
sudo rm /etc/systemd/system/cardout.service /usr/local/bin/cardout
sudo systemctl daemon-reload
# Data and settings, only if you no longer need them:
sudo rm -r /var/lib/cardout /etc/cardout
sudo userdel cardout
```

### 強化說明

此 unit 不具任何 capability，`/var/lib/cardout` 以外的檔案系統皆為唯讀，`/tmp` 與 `/dev` 為私有，
只允許 IPv4/IPv6/Unix socket，並使用排除 `@privileged` 的 `@system-service` system-call 集合。`ProtectHome=yes` 會隱藏
`/home`、`/root` 與 `/run/user`；cardout 只透過 https 擷取 git 儲存庫，且它的 `HOME` 是
`/var/lib/cardout`，因此不需要那些路徑。若你的環境需要（例如使用 ssh git URL，金鑰放在某使用者的
`~/.ssh`），請移除那一行。可用 `systemd-analyze security cardout` 檢查結果。

若要改以公開模式服務，請將 `ExecStart` 改為 `--listen 0.0.0.0:8080 --public-url https://...`
（見[公開模式](../docs/modes.zh-TW.md#公開模式)）。GitHub 登入在公開模式下只限本機，因此使用這個 `--listen` 時，
伺服器會略過登入並記錄一則警告。

## Service 模式

[Service 模式](../docs/modes.zh-TW.md#service-模式)讓唯一的擁有者能從任何電腦使用看板、API 與 agent 工具。
這份設定以 service 模式在 loopback 上執行 systemd unit，前方是同一台 host 上的 TLS proxy，例如 Caddy 或 nginx
（見[在 TLS proxy 後方](../docs/modes.zh-TW.md#在-tls-proxy-後方)）。依上述步驟安裝 unit，再把 token，
以及看板所需的 GitHub 登入設定，加進 `/etc/cardout/cardout.env`：

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" | sudo tee -a /etc/cardout/cardout.env >/dev/null
sudo tee -a /etc/cardout/cardout.env >/dev/null <<'ENV'
CARDOUT_OWNER=<你在 GitHub 帳號上已驗證的 email>
CARDOUT_ADMINS=<你的 GitHub login>
CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
ENV
```

在公開 URL 上以 callback `https://cards.example.com/auth/github/callback` 註冊 OAuth App。
`CARDOUT_OWNER` 是 email 而不是 login：只有把它列為已驗證 email 的 GitHub 帳號才能登入。
`CARDOUT_ADMINS` 負責核准新的儲存庫；沒有它時伺服器拒絕啟動，除非設定 `CARDOUT_REPO_REVIEW=0`。
開啟 GitHub 登入時 token 可省略：agent 會以 OAuth 登入 `/mcp`。沒有 GitHub 變數時，API 與 MCP 只能憑 token 使用，
看板無法登入，也沒有人能核准儲存庫，所以請設定 `CARDOUT_REPO_REVIEW=0`。使用 PostgreSQL 時，請以
[非 superuser 的 role](../docs/modes.zh-TW.md#非-superuser-的-role) 連線。

接著以 `sudo systemctl edit cardout` 覆寫 `ExecStart`：

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/cardout serve --mode service --listen 127.0.0.1:8080 \
  --public-url https://cards.example.com --trusted-proxy 127.0.0.1/32 --data-dir cardout-data
```

空白的 `ExecStart=` 會清除 unit 原本的設定。`--trusted-proxy 127.0.0.1/32` 採信 proxy 送來的
`X-Forwarded-Proto: https`，讓 cookie 帶有 `Secure`、回應帶有 `Strict-Transport-Security`，並讓登入在 `https`
origin 上進行；開啟登入時，`https` 的公開 URL 沒有它會讓伺服器在啟動時停止。proxy 在其他電腦上時，
請改用它的位址範圍，並讓 `--listen` 使用它連得到的位址。`http://` 的公開 URL 除非 host 是 loopback，否則會被拒絕。重新啟動並檢查：

```sh
sudo systemctl restart cardout
journalctl -u cardout -n 20   # "service mode configured", with the public URL and the callback
curl -s http://127.0.0.1:8080/readyz
sudo sh -c '. /etc/cardout/cardout.env && printf "Authorization: Bearer %s\n" "$CARDOUT_TOKEN" |
  curl -s -H @- http://127.0.0.1:8080/api/v1/repos'
```

`curl -H @-` 從 stdin 讀取 header，因此 token 不會出現在行程列表中。

`/readyz` 不需要 token，但 API 需要，從 loopback 存取也一樣。要輪替 token，請修改 `/etc/cardout/cardout.env`
中的 `CARDOUT_TOKEN` 並重新啟動服務，再更新每個用戶端。

## launchd（macOS）

### 安裝（launchd）

launchd 不會展開 `~` 或 `$HOME`，因此 plist 使用預留位置。請將 `/Users/USERNAME` 換成你的家目錄，
並將 `/opt/homebrew/bin/cardout` 換成執行檔的絕對路徑（`command -v cardout`）：

```sh
mkdir -p ~/Library/LaunchAgents
install -d -m 0700 ~/Library/Logs/cardout
install -d -m 0700 ~/Library/Application\ Support/cardout
bin=$(command -v cardout) || echo "cardout is not on PATH; set bin=/absolute/path/to/cardout" >&2
sed -e "s|/Users/USERNAME|$HOME|g" -e "s|/opt/homebrew/bin/cardout|${bin:?}|" \
  deploy/launchd/com.cardout.server.plist > ~/Library/LaunchAgents/com.cardout.server.plist
plutil -lint ~/Library/LaunchAgents/com.cardout.server.plist
```

將 secret 放在工作目錄的 `.env` 中；cardout 啟動時會從目前目錄載入 `.env`，且從不覆寫已設定的變數：

```sh
cd ~/Library/Application\ Support/cardout
install -m 0600 /dev/null .env
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

plist 將 `PATH` 設為 `/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin`，讓 cardout 找得到 `git`；
`/usr/bin/git` 是 Xcode shim，需要先安裝 Command Line Tools。`Umask` 63（八進位 `077`）讓日誌與 cardout
建立的檔案只有你的使用者可讀寫；請求日誌的路徑中可能含有 repository hash。

### 啟用（launchd）

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.cardout.server.plist
launchctl print gui/$(id -u)/com.cardout.server | head -20
curl -s http://127.0.0.1:8080/readyz
```

`RunAtLoad` 會在登入時啟動它；`KeepAlive` 搭配 `SuccessfulExit` 為 false，只在它以錯誤結束時才重新啟動。

### 日誌（launchd）

```sh
tail -f ~/Library/Logs/cardout/cardout.log
```

### 升級（launchd）

替換執行檔、做一份 snapshot，再重新啟動 agent：

```sh
(cd ~/Library/Application\ Support/cardout && cardout snapshot --keep 5)
launchctl kickstart -k gui/$(id -u)/com.cardout.server
```

編輯 plist 後，請先 `bootout` 再重新 `bootstrap`。

### 備份與還原（launchd）

cardout 會讀取工作目錄中的 `.env`，所以請在那裡執行：

```sh
cd ~/Library/Application\ Support/cardout
cardout backup --file ~/cardout-backup.db
launchctl bootout gui/$(id -u)/com.cardout.server
cardout restore --file ~/cardout-backup.db
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.cardout.server.plist
```

### 移除（launchd）

```sh
launchctl bootout gui/$(id -u)/com.cardout.server
rm ~/Library/LaunchAgents/com.cardout.server.plist
# Data, settings and logs, only if you no longer need them:
rm -r ~/Library/Application\ Support/cardout ~/Library/Logs/cardout
```
