# 以服務執行 CardOut

[English](README.md) | 繁體中文

本文件以英文版 README.md 為準。

本目錄的 Docker 檔案是 `make up` 與發行映像檔所使用的（見 [Docker](../docs/modes.zh-TW.md#docker)）；
本頁其餘部分說明服務設定檔。

| 檔案                                       | 說明                                                             |
| ------------------------------------------ | ---------------------------------------------------------------- |
| [`compose.yaml`](compose.yaml)             | `make up` 啟動的 stack：Caddy、CardOut 與選用的 PostgreSQL。     |
| [`Dockerfile`](Dockerfile)                 | `make up` 與 CI 從原始碼建置的映像檔，在 repository 根目錄建置。 |
| [`Dockerfile.release`](Dockerfile.release) | 發行的映像檔：`goreleaser` 把預先建置的 binary 放進去。          |
| `compose.shared.yaml`                      | 把 CardOut 放進[共用 project][shared]，疊在 `compose.yaml` 上。  |
| [`compose.sh`](compose.sh)                 | `make up`、`down`、`rollback`、`export`、`import`、`backup`、    |
|                                            | `restore` 的 script，及共用 project 的 `upgrade`、`recover`。    |
| [`backup.sh`](backup.sh)                   | [每晚備份](#compose-部署的每晚備份)。                            |
| [`upgrade.sh`](upgrade.sh)                 | [自動升級][upgrades]。                                           |
| [`lib.sh`](lib.sh)                         | `compose.sh`、`backup.sh` 與 `upgrade.sh` 共用的部分。           |
| [`compose_test.sh`](compose_test.sh)       | 以 stub 的 `docker` 測試 `compose.sh`；`make test` 會執行它。    |
| [`upgrade_test.sh`](upgrade_test.sh)       | 以 stub `compose.sh` 測試 `upgrade.sh`；`make test` 會執行它。   |
| `caddy/`                                   | `compose.yaml` 中 proxy 的設定。                                 |
| `postgres/`                                | 在新的 PostgreSQL volume 上建立 role `cardout_app`。             |
| `systemd/`                                 | Linux 的 unit：原生服務，以及這個 stack 的每晚備份與升級。       |
| `launchd/`                                 | macOS 的 LaunchAgent。                                           |

[shared]: ../docs/modes.zh-TW.md#共用的-compose-project
[upgrades]: #共用-compose-project-的自動升級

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
它在 `127.0.0.1` 上發佈，除非 `CARDOUT_HOST_BIND` 指定其他 host 位址；`::1` 這類 IPv6 literal 也可以。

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

本節適用於原生服務。Compose 部署請使用 `make backup` 與 `make restore`（見
[使用 Compose](../docs/modes.zh-TW.md#使用-compose)）以及[每晚備份](#compose-部署的每晚備份)。

使用 SQLite 時，由 `cardout` 執行檔備份與還原資料庫；請在服務的工作目錄、以服務的使用者、用相同的 `CARDOUT_DB_DSN`
執行。備份含有所有資料表，包括 token、session 與金鑰，請妥善保管。`CARDOUT_SECRET` 也要保留，放在這台 host 之外，並與備份分開。各指令會檢查什麼，見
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
(umask 077; pg_dump -Fc --enable-row-security -d "$CARDOUT_DB_DSN" -f cardout.dump)
pg_restore --clean --if-exists --no-owner -d "$CARDOUT_DB_DSN" cardout.dump   # 服務已停止
```

下方各服務段落列出符合其目錄配置的 SQLite 指令。

## Compose 部署的每晚備份

[`systemd/cardout-backup.timer`](systemd/cardout-backup.timer) 每晚 03:00 到 03:15 之間執行 `deploy/backup.sh`；當時 host
若關機，則在開機時補跑。它以 `make backup` 的 script 寫入 `CARDOUT_BACKUP_DIR`，檔名為 `cardout-<UTC time>.dump`
（PostgreSQL）或 `.db`（SQLite），並保留最新的 `CARDOUT_BACKUP_KEEP` 份（預設 14）。它不涵蓋原生服務、其他地方的
PostgreSQL，也不支援 macOS：沒有對應的 launchd 設定。這些檔案既不加密，也不會上傳。在[共用的 compose project][shared]
中，開機時補跑的那次只在 `cardout-recover.service` 之後才開始；版本切換尚未完成時，備份會拒絕：它會失敗並發出通知，
直到 `deploy/compose.sh recover` 完成或復原那次切換。

### 安裝（備份）

Unit 預期 checkout 位於 `/opt/cardout`。使用其他路徑時，請修改兩個 `.service` 檔中的 `WorkingDirectory`。

1. 在另一顆磁碟，或另一台 host 已掛載的 share 上建立目錄，並在其中建立一次空檔 `.cardout-backup`：沒有這個檔案的目錄，
   這個工作會拒絕，所以 share 沒有掛載時會被發現，而不是把備份寫進本機。

   ```sh
   sudo install -d -m 0700 /mnt/backup/cardout
   sudo touch /mnt/backup/cardout/.cardout-backup
   ```

   它必須屬於執行這個工作的使用者（沒有設定 `User=` 時為 root），且只有該使用者可以寫入。每個部署使用各自的目錄，因為這個工作依檔名刪除最舊的檔案；也不要放在 `/tmp` 或
   `/var/tmp` 之下，unit 看到的是私有的空目錄。

2. 在 `/opt/cardout/.env` 加入設定。失敗會發到每個設定了的通知管道：`CARDOUT_ALERT_SLACK_WEBHOOK`，以及
   `CARDOUT_ALERT_TELEGRAM_TOKEN` 搭配 `CARDOUT_ALERT_TELEGRAM_CHAT` 的 Telegram，與[管理員通知](../docs/modes.zh-TW.md#通知)
   的設定相同。可以設定其中之一或兩者；都沒有設定時，失敗只出現在 journal 與 `systemctl --failed`。

   ```sh
   CARDOUT_BACKUP_DIR=/mnt/backup/cardout
   CARDOUT_ALERT_SLACK_WEBHOOK=<Slack incoming webhook 的 URL>
   CARDOUT_ALERT_TELEGRAM_TOKEN=<@BotFather 給的 bot token>
   CARDOUT_ALERT_TELEGRAM_CHAT=<chat id 或 @channel>
   ```

   每個管道最多嘗試 3 次，間隔 5 秒；只要有一個管道收下，這個工作就視為已通知。Telegram 的設定只設了其中一個、token 不是
   bot token 的格式（`<數字>:<英文字母、數字、_ 或 ->`），或值含有空白、引號或反斜線時，日誌會指出是哪個設定，並略過該管道。

3. 這個工作以 root 執行 checkout 中的 script，所以能寫入 checkout 的人就等於 root。請把它與它上層的每個目錄都只交給
   root，之後以 `sudo` 執行 `make`：

   ```sh
   sudo chown -R root:root /opt/cardout
   sudo chmod -R go-w /opt/cardout
   ```

   之後 `secrets/` 中的 GitHub App 金鑰必須再交還給容器的使用者：
   `sudo chown 10001 /opt/cardout/secrets/github-app.pem`。要以其他帳號執行這個工作，請在兩個 `.service` 檔中設定
   `User=`；該帳號必須能使用 Docker、讀取 `.env` 並寫入備份。

4. 安裝三個 unit、啟用 timer，並立刻做一次備份：

   ```sh
   cd /opt/cardout
   sudo install -m 0644 deploy/systemd/cardout-backup.service deploy/systemd/cardout-backup-alert.service \
     deploy/systemd/cardout-backup.timer /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable --now cardout-backup.timer
   sudo systemctl start cardout-backup.service
   ```

`cardout-backup-alert.service` 不需啟用：工作被強制終止，或無法自行回報失敗時，systemd 會啟動它。systemd 251 之前的版本
無法分辨兩者，同一次失敗會收到兩則通知。

### 檢查（備份）

```sh
systemctl list-timers cardout-backup.timer             # 必須顯示下一次執行時間
journalctl -u cardout-backup.service -n 20             # 「backed up ...」與任何警告
sudo ls -l /mnt/backup/cardout
sudo systemctl start cardout-backup-alert.service      # 發出一則測試通知；沒有任何通知管道時會失敗
```

從未啟用的 timer 不會有任何東西告訴你，所以安裝之後，以及每次搬到另一台 host 之後，都要看一次 `list-timers`。目錄與
Docker 的資料在同一個檔案系統時，這個工作會發出警告。請不時在另一台 host 上試著還原：步驟見
[使用 Compose](../docs/modes.zh-TW.md#使用-compose)。

### 資料遺失之後

再次啟動 CardOut 之前，先停止 timer，否則新的、幾乎空白的資料庫的備份會擠掉完好的備份：

```sh
sudo systemctl disable --now cardout-backup.timer
```

還原之後（見[使用 Compose](../docs/modes.zh-TW.md#使用-compose)）再重新啟用。

## 共用 compose project 的自動升級

CardOut 在[共用的 compose project][shared] 中執行時，host 可以自行安裝新的發行版。[WUD（What's up
Docker?）](https://github.com/getwud/wud)監看兩個顏色，registry 出現[升級範圍](../docs/modes.zh-TW.md#以發行版取代建置)內
較新的 tag 時，它的 command trigger 把那個版本寫進通知檔 `/opt/cardout/cardout-data/notice/version`。它只做這件事：WUD
絕不動 CardOut 的容器。在 host 上：

| Unit                            | 作用                                                      |
| ------------------------------- | --------------------------------------------------------- |
| `cardout-upgrade.path`          | 有通知檔時啟動 `cardout-upgrade.service`。                |
| `cardout-upgrade.service`       | 執行 `deploy/upgrade.sh`，安裝通知檔指定的版本。          |
| `cardout-upgrade.timer`         | 開機 2 分鐘後，以及每次執行 10 分鐘後再執行它，以便重試。 |
| `cardout-upgrade-alert.service` | 工作被強制終止，或無法自行回報失敗時發出通知。            |
| `cardout-recover.service`       | 開機時完成或復原被重新開機或斷電中斷的切換。              |

`deploy/upgrade.sh` 在讀取通知檔之前先把它移出 WUD 能碰到的地方，只接受內容為 `X.Y.Z` 的小型一般檔案，而且絕不印出內容。
這次移動是 rename，絕不是複製：無法 rename 時，例如跨檔案系統、bind mount 或 btrfs subvolume，通知檔留在原地，工作發出
通知（coreutils 9.1 以上用 `mv --no-copy`，更早的版本用 perl 的 `rename`）。不是一般檔案的通知，例如目錄，會被丟棄並以
格式不符通知。目錄中的內容以不遞迴的方式刪除，因此剩下的東西（例如其中的目錄）會以 `notice.XXXXXX` 留在
`CARDOUT_STATE_DIR` 中，由你刪除。在刪除之前，每次執行都以狀態 79 失敗，格式不符的通知每天會再發一次，任何有效的通知之後
也會立刻再發一次。
它把待安裝的版本記在 `CARDOUT_STATE_DIR` 的 `upgrade` 檔案中，並執行 `deploy/compose.sh upgrade X.Y.Z`；不比較新、超出
範圍或被擋下的版本會被略過（見[以發行版取代建置](../docs/modes.zh-TW.md#以發行版取代建置)）：

| `compose.sh upgrade` 的結果      | 工作的處理                                             |
| -------------------------------- | ------------------------------------------------------ |
| 已安裝（0），或沒有要做的事（3） | 忘掉這個版本。                                         |
| 沒有變成 ready（5）              | 忘掉它並發出通知；先前的版本提供服務，新版本被擋下。   |
| 另一個指令持有 lock（75）        | 保留它，不計入嘗試次數；由 timer 重試。                |
| 沒有任何版本在服務（6）          | 立刻通知，並計入一次嘗試。                             |
| 其他任何錯誤                     | 計入一次嘗試；由 timer 重試，第 5 次失敗時通知並停止。 |

`compose.sh upgrade` 在取得 lock 之前就拉取發行版，所以緩慢的 registry 不會擋住備份。一次執行只試一個版本一次。執行期間
送達的通知在它之後處理；比待安裝版本舊的通知，在該版本還有嘗試次數時會被忽略。被中斷
的切換留下 journal 時，工作會先執行 `deploy/compose.sh recover`，最多等 Docker 5 分鐘。

### 安裝（升級）

先設定好[共用的 compose project][shared]，以 `make up RELEASE=X.Y.Z` 安裝一個發行版，並像[安裝（備份）](#安裝備份)
步驟 3 那樣把 checkout 交給 root。Unit 預期 checkout 位於 `/opt/cardout`。

1. 建立通知目錄。它必須與 `CARDOUT_STATE_DIR`（預設 `cardout-data/deploy`，就在它旁邊）位於同一個檔案系統，且不是另一個
   目錄的 bind mount：工作以 rename 取走通知檔，而 rename 無法跨檔案系統，否則每個通知都會留在原地並發出通知。

   ```sh
   sudo install -d -m 0700 /opt/cardout/cardout-data/notice
   ```

2. 給 WUD 一個名為 `cardout` 的 `command` trigger，並把這個目錄（只有這一個）掛載到 `/notice`。在上層檔案的 WUD 服務
   （這裡是 `whatsupdocker`）上：

   ```yaml
   services:
     whatsupdocker:
       environment:
         WUD_TRIGGER_COMMAND_CARDOUT_CMD: >-
           printf '%s\n' "$$update_kind_remote_value" > /notice/.version.$$$$
           && mv -f /notice/.version.$$$$ /notice/version
       volumes:
         - /opt/cardout/cardout-data/notice:/notice
   ```

   Compose 讀過檔案後，`$$` 就是一個 `$`，所以 `$$$$` 到 shell 時是 `$$`，也就是它的 process ID。這個指令先把新 tag
   寫進自己專屬的暫存檔，再 rename 成 `/notice/version`，所以工作絕不會讀到寫了一半的版本。WUD 對每個被監看的容器各執行
   一次這個指令，所以切換期間兩次執行可能重疊：每次各有自己的暫存檔，以最後一次 rename 為準。
   兩個顏色帶著搭配它的 label，來自 `compose.shared.yaml`：`wud.watch=true`；`wud.trigger.include=command.cardout`，同時
   讓 WUD 的其他 trigger 不作用在它們身上；以及來自 `.env.image` 中 `CARDOUT_WUD_TAGS` 的 `wud.tag.include`，在安裝發行版
   之前不符合任何 tag。以 `docker compose -f /srv/docker-compose/all-in-one.yml up -d whatsupdocker` 套用。WUD 對每個新
   tag 只執行一次這個指令，失敗也只記在日誌，所以第一個發行版出來之後請看它的日誌。

3. 在 `/opt/cardout/.env` 設定通知管道，與備份相同：`CARDOUT_ALERT_SLACK_WEBHOOK`，或 `CARDOUT_ALERT_TELEGRAM_TOKEN`
   搭配 `CARDOUT_ALERT_TELEGRAM_CHAT`，或兩者。都沒有時，失敗只出現在 journal 與 `systemctl --failed`，而且每次失敗的執行
   都會警告沒有設定任何通知管道。設定了卻無法使用的管道（例如 Telegram token 沒有搭配 chat，或 webhook 不是
   `https://`）會讓通知一直欠著，每次執行都會在日誌記下原因，直到修正為止。

4. Checkout 不在 `/opt/cardout` 時，請修改每個 unit 中的路徑：`cardout-upgrade.path` 的 `PathExists=`，以及
   `cardout-upgrade.service`、`cardout-upgrade-alert.service` 與 `cardout-recover.service` 的 `WorkingDirectory=`。
   在 `cardout-upgrade.service` 中請保留前面的 `-`，如 `WorkingDirectory=-/opt/cardout`：有它時，路徑錯誤會讓這次執行
   失敗，而不是讓 unit 在執行任何指令之前就停下，因此 `ExecStopPost=` 中 30 秒的暫停仍會執行。沒有它時，path unit 會
   立刻再次啟動工作，因為 `StartLimitIntervalSec=0` 從不讓它停下。

   已知限制：`cardout-upgrade-alert.service` 與 `cardout-recover.service` 使用沒有 `-` 的
   `WorkingDirectory=/opt/cardout` 與相對的 script 路徑。這個路徑不存在或有誤時，它們會在 script 執行之前就失敗，無法發出
   Slack 通知，失敗只出現在 `systemctl --failed` 與 journal。安裝之後，以及每次搬移 checkout 之後，請看一次
   `systemctl --failed`。

5. 安裝五個 unit，啟用 path、timer 與開機時的復原：

   ```sh
   cd /opt/cardout
   sudo install -m 0644 deploy/systemd/cardout-upgrade.path deploy/systemd/cardout-upgrade.timer \
     deploy/systemd/cardout-upgrade.service deploy/systemd/cardout-upgrade-alert.service \
     deploy/systemd/cardout-recover.service /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable cardout-recover.service
   sudo systemctl enable --now cardout-upgrade.path cardout-upgrade.timer
   ```

`cardout-upgrade.service` 與 `cardout-upgrade-alert.service` 不需啟用：由 path、timer 與 `OnFailure=` 啟動它們。`.env`
沒有 `CARDOUT_COMPOSE_FILE` 時，工作與復原都會失敗並說明原因；這時請停用這些 unit。

### 檢查（升級）

```sh
systemctl list-timers cardout-upgrade.timer              # 必須顯示下一次執行時間
systemctl is-enabled cardout-upgrade.path cardout-recover.service
sudo systemctl start cardout-upgrade.service             # 沒有通知、也沒有要試的版本時立刻結束
journalctl -u cardout-upgrade.service -n 20              # 「... is installed」與任何警告
sudo cat /opt/cardout/cardout-data/deploy/upgrade        # 還待安裝的版本（若有）
sudo systemctl start cardout-upgrade-alert.service       # 發出一則測試通知；沒有任何通知管道時會失敗
```

`deploy/upgrade.sh` 沒有剩下要做的事時以 0 結束；還有版本待試時以 75 結束（systemd 視為成功）；失敗且通知已發出或仍欠著時
以 79 結束；失敗而沒有告知任何人時以 1 結束。執行失敗後，或仍留有通知檔時，unit 會等 30 秒，path unit 才能啟動下一次執行；
一次執行最多查看 5 次新的通知。

無法取走的通知，例如 state 目錄位於另一個檔案系統或無法寫入時，會留在原地，因此 path unit 大約每 30 秒再啟動一次工作，
直到原因排除為止。它只通知一次 `a notice could not be moved`，不會每次執行都通知。請修正這個目錄，或在那之前
[暫停升級](#暫停--恢復--移除升級)。

### 放棄之後

同一個版本失敗 5 次後，工作通知一次並放下它：timer 與同一版本的通知都不會再試。排除原因後，重新給它 5 次嘗試，並立刻開始：

```sh
cd /opt/cardout
sudo bash deploy/upgrade.sh retry
```

`make up RELEASE=` 到達該版本或更新的版本，也會結束等待；其他版本的通知則會取代它。沒有變成 ready 的版本則是被擋下：
以 `sudo make up RELEASE=X.Y.Z` 再試一次。

### 暫停 / 恢復 / 移除（升級）

暫停：通知與 timer 都不再啟動這個工作。

```sh
sudo systemctl disable --now cardout-upgrade.path cardout-upgrade.timer
```

正在進行的執行會跑到結束；`sudo systemctl stop cardout-upgrade.service` 會停止它，它已開始的切換會被復原。WUD 仍會寫入
通知，最新的一則留在通知目錄中等待。請保持 `cardout-recover.service` 啟用：`make up RELEASE=` 也會留下 journal。

恢復：期間留下的通知會立刻被取走，仍待嘗試的版本則等 timer。

```sh
sudo systemctl enable --now cardout-upgrade.path cardout-upgrade.timer
```

移除：先確認沒有未完成的切換（這時 `deploy/compose.sh recover` 什麼都不印），再移除這些 unit：

```sh
cd /opt/cardout
sudo bash deploy/compose.sh recover
sudo systemctl disable --now cardout-upgrade.path cardout-upgrade.timer cardout-recover.service
sudo systemctl stop cardout-upgrade.service
sudo rm /etc/systemd/system/cardout-upgrade.path /etc/systemd/system/cardout-upgrade.timer \
  /etc/systemd/system/cardout-upgrade.service /etc/systemd/system/cardout-upgrade-alert.service \
  /etc/systemd/system/cardout-recover.service
sudo systemctl daemon-reload
```

接著從上層檔案的 WUD 服務拿掉 `WUD_TRIGGER_COMMAND_CARDOUT_CMD` 與 `/notice` volume 並套用，再刪除通知目錄，以及工作在
`CARDOUT_STATE_DIR` 中保存的東西：`upgrade`、`owed.*` 與 `told.*` 檔案，以及任何 `notice.*` 目錄。保留 `held`、
`rollback` 與 `switch`，`make up` 與 `make rollback` 會用到它們。`cardout-backup.service` 提到 `cardout-recover.service`
只是為了在它之後啟動，不需要修改。

### 升級通知

通知發到每個設定了的通知管道（Slack 與 Telegram），格式為 `CardOut upgrade failed on <host>: <reason>`，是固定文字，最多帶一個檢查過的
版本。每個問題在持續期間只通知一次，再次發生時會再通知。沒有任何管道收下的通知會欠著：以空檔 `owed.<kind>` 保留在 state 目錄中，
之後的執行（包括 timer 的）會一直嘗試發出，直到成功。升級成功時發出一次 `CardOut upgraded <old> -> <new> on <host>`：
這是消息而非告警，所以無法發出時就遺失，不會欠著。一些限制：

- `deploy/upgrade.sh` 有語法錯誤時（例如編輯出錯），無法發出通知：`cardout-upgrade-alert.service` 執行的是同一個 script。
  每次變更 checkout 之後，請看一次 `systemctl --failed`。
- `cardout-recover.service` 無法完成或復原切換時會通知。Journal 被標為 stuck 時，工作把它留給你處理並通知（見
  [中斷的切換](../docs/modes.zh-TW.md#中斷的切換)）。
- 一次嘗試失敗，而 journal 又無法復原時，可能收到兩則通知，各說一件事。
- 發行版依 tag 拉取，registry 允許其擁有者移動 tag，也不檢查 digest 或簽章。能把 tag 推到 `ghcr.io/cmj0121/cardout` 的人，
  就能讓工作在升級範圍內安裝他自己的 image。請保護該 package 的推送權限，以及 release workflow 的 token。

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
