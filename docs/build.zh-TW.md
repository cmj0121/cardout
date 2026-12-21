# 從原始碼建置

[English](build.md) | 繁體中文

本文件以英文版 build.md 為準。

`cardout` CLI 仍在早期階段：目前會印出版本、提供以 SQLite 或 PostgreSQL 儲存的 card API、
透過 MCP 提供 agent 工具與可安裝的 skill、以同一批 card 提供網頁看板、匯出與匯入整面看板，
並可為較舊的版本降回資料庫。要改在容器中執行，請見 [Docker](modes.zh-TW.md#docker)。

## 建置與執行

```sh
make build              # 建置 bin/cardout
bin/cardout --version   # cardout <version> (<commit>)；version 來自 git describe，tag v0.1.0 時為 0.1.0
bin/cardout -v serve    # -v / --verbose 開啟 debug 日誌
CARDOUT_LOG_FORMAT=json bin/cardout serve   # 每行日誌一個 JSON 物件；見 modes.zh-TW.md 的日誌
bin/cardout serve       # 提供 http://127.0.0.1:8080（僅限 loopback），card 存於 ./cardout.db
bin/cardout serve --demo   # 資料庫為空時，填入示範儲存庫與 card
bin/cardout serve --listen 127.0.0.1:9000   # 任何 loopback 位址皆可，其他位址需要 --public-url
bin/cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com   # 公開模式，見下文
bin/cardout serve --mode service --public-url https://cards.example.com   # service 模式，需要 GitHub 登入或 CARDOUT_TOKEN
bin/cardout serve --data-dir /var/lib/cardout   # 非 GitHub 儲存庫的 git 快取（預設 ./cardout-data）
bin/cardout serve --standby-listen 127.0.0.1:8081   # 等待 leader lock 期間回應 /healthz
bin/cardout export --file board.json   # 一個 JSON 檔，不含 token 或 secret；--file - 寫到 stdout
bin/cardout import --file board.json   # repository 的 hash 或 URL 已存在時拒絕
bin/cardout import --file board.json --on-conflict=replace   # 取代那些 repository；它們的 token 會被丟掉
bin/cardout migrate down-to 6   # 為較舊的版本把資料表降回版本 6；請先停止 serve
bin/cardout migrate version     # 印出資料庫目前的 schema 版本，不會 migrate
```

開啟 `http://127.0.0.1:8080` 即可使用[網頁看板](board.zh-TW.md)。除非選擇其他[儲存](modes.zh-TW.md#儲存)方式，
card 都存放在 `./cardout.db`；`migrate down-to` 也在該節說明。

`GET /api/version` 以 JSON 回傳建置資訊，例如 `{"commit":"<commit>","name":"cardout","version":"0.1.0"}`。
`/healthz` 與 `/readyz` 回應 load balancer 或 orchestrator；請見 [Probe](modes.zh-TW.md#probe)。

## Make 目標

根目錄的 `Makefile` 會在 `SUBDIR` 的每一層執行 `all`、`clean`、`test` 與 `cover`，每層各有自己的 `Makefile`；
其他目標則交給擁有它的那一層：

| 層         | 內容                          | 自己的目標                                            |
| ---------- | ----------------------------- | ----------------------------------------------------- |
| `cmd`      | `cardout` binary              | `build`、`run`                                        |
| `internal` | server 的 Go package          |                                                       |
| `web`      | 看板與它的 JavaScript 測試    |                                                       |
| `skill`    | agent skill                   |                                                       |
| `tests`    | e2e 與壓力測試、Go 檢查工具   | `test-pg`、`e2e`、`stress`                            |
| `deploy`   | Docker、compose 與 service 檔 | `up`、`down`、`export`、`import`、`backup`、`restore` |

`make run` 不需建置即可執行 `cardout serve`；`make test` 會執行 pre-commit，再於每一層執行 `gofmt`、`go vet` 與
`make cover`（Go 測試與網頁介面測試，需 Node 22.8 以上），並在 `deploy` 執行
`deploy/compose.sh`、`deploy/backup.sh` 與 `deploy/upgrade.sh` 的測試；`make -C web test` 只跑單一層。
`make test-pg` 會另外以 `CARDOUT_TEST_PG_DSN` 指定的 PostgreSQL 資料庫執行 Go 測試；`make clean` 會移除 `bin/` 與每一層的
`coverage.out`。
`make stress` 會把 `cardout` 建置到暫存目錄、以 SQLite 啟動，再由 `tests/stress` 從外部做壓力測試，寫出
`bin/stress/report.json` 與 `bin/stress/summary.md`；任一場景超過門檻就以非零值結束。場景有 `card_wait`（waiter 上限）、
`sse_fanout`（repo 與 member 的事件串流上限，以及 card 變更送到串流的速度與完整度）、`concurrent_writes`（多個 agent 經 MCP 搶同一批 card，每張最後都須是一致的狀態）
、`webhook`（經 GitHub App 送出合法簽章的 `push`、`pull_request`、重送與錯誤簽章；GitHub 是 `cardout-stress` 自己起的
假 GitHub，installation 由它直接寫進資料庫連結）、`card_wait_caps`（per-token 與 per-workspace 的 waiter 上限；另起一個
service mode 的 `cardout`，它的 GitHub 登入經 `CARDOUT_GITHUB_URL` 走同一個假 GitHub，agent token 就照人建立的方式產生）
與 `sse_caps`（per-workspace 與全 server 的事件串流上限；在同一個 service mode `cardout` 上以多個登入的成員執行）；
`STRESS_ARGS=--scenario=webhook` 只跑其中一個。
`make stress DB=postgres` 會在 `CARDOUT_STRESS_PG_DSN`（或 `CARDOUT_TEST_PG_DSN`）指定的 server 上建立一個新資料庫，跑完即刪除；
`STRESS_ARGS=--set=card_wait.latency_p95_ms=8000` 可覆寫門檻。`make test` 不會執行它；見[壓力測試](#壓力測試)。
`make e2e` 會以真實的 `cardout serve` 與 headless Chrome 或 Chromium（不在常見位置時，以 `CARDOUT_E2E_CHROME` 指定執行檔）
執行 `tests/e2e/`（build tag `e2e`）的端到端測試：先對 SQLite 跑一次；設了 `CARDOUT_TEST_PG_DSN` 時，再對新建的 PostgreSQL 資料庫跑一次，
沒設時印出略過訊息。`E2E_ARGS='-run Board -v'` 會傳給 `go test`。失敗時會印出 `cardout serve` log 的路徑。`make test` 不會執行它。
agent 流程測試另外啟動假 GitHub：經 `/mcp` 把 task 從 pick 走到 `card_pass`，push 帶 trailer 的 commit、送出 push webhook，再等 card 變成 `merged`。
`E2E_DB=sqlite` 或 `E2E_DB=postgres` 只跑該資料庫。瀏覽器測試失敗時，會把它每個分頁的截圖存在 log 旁。`ci.yml` 在每次
push 與 pull request 時以 job `e2e` 執行它，每個資料庫各一次，使用 runner 內建的 Chrome；PostgreSQL 用與 `test-pg`
相同 pin 的映像檔。失敗時把 `cardout serve` log 與截圖上傳成 artifact `e2e-<db>`。
單純執行 `make` 會安裝 pre-commit hook 並設定 git commit template，`make upgrade` 會執行
`pre-commit autoupdate`，`make help` 列出所有目標。
直接 `go build` 不會注入版本資訊，因此會顯示 `dev (unknown)`。

`make up` 以 Docker 建置並啟動 CardOut；若已經在跑，則改為切換到這次的新版，並在 `/readyz` 通過後印出看板網址。
`make down` 停止並移除容器，資料 volume 保留。`make rollback` 回到上一次 `make up` 之前的版本，`make backup` 與
`make restore` 複製整個資料庫。`make export FILE=board.json` 與 `make import FILE=board.json`
複製整面 board。`ON_CONFLICT=replace` 會取代 server 上已存在的 repository。見 [Docker](modes.zh-TW.md#docker)。
設定 `CARDOUT_COMPOSE_FILE` 時，CardOut 在另一個 compose project 中執行，`make up RELEASE=X.Y.Z` 會拉取該發行版，
而不建置 checkout；見[共用的 compose project](modes.zh-TW.md#共用的-compose-project)。

`cardout serve` 在開啟資料庫之前先取得 leader lock，因此不會有兩個行程寫入同一個檔案。SQLite 以 `flock` 鎖住
`<dsn>.leader.lock`。PostgreSQL 在自己的連線上持有 `pg_advisory_lock`。在拿到 lock 之前，主要的 `--listen` port
保持關閉。`--standby-listen` 在等待期間回應 `/healthz`。PostgreSQL 持有 lock 的連線中斷時，`serve` 會記錄
`leader lock lost: stopping without a drain` 並立即以非零值結束，讓 supervisor 重新啟動它再去等 lock。server 持有
lock 時，`cardout import` 與 `cardout migrate down-to` 會拒絕執行。`cardout export` 不取 lock，因此 server 在跑時也能
匯出。

PostgreSQL 舊 leader 的 lock session 已結束、但它還沒發現時，新行程已經拿到 lock，舊行程仍可能寫入。寫入因此加上 fencing：
`serve` 與 `import` 開啟資料庫時，在單列表 `leader_fence` 取得新的 leader epoch，之後每次寫入在修改任何資料前，先以
share lock 讀這一列。讀到較新 epoch 的寫入會 rollback，回應 `503`（`busy`）與 `this process is no longer the leader`，
所以新 leader 接手後，舊行程不會再有任何寫入 commit。新 leader 遞增 epoch 時會等舊 leader 進行中的寫入結束，那些寫入
在它之前 commit。SQLite 保留這張表但從不讀它：檔案鎖不會遺失。

`cardout export` 從不 migrate 資料庫。schema 比這個 binary 舊或新（訊息會列出兩個版本）、資料庫沒有 CardOut schema，
或 SQLite 檔案不存在時，它都會拒絕，並保持資料庫原狀。請用與 schema 相符的 binary 匯出，或先以這個 binary 啟動一次
server 完成 migrate。`cardout import` 與 `cardout serve` 仍會 migrate。

## 壓力測試

`make stress`（見上）跑六個場景，每個五輪。場景的每個指標都不超過上限才算通過；上限約是筆電實測值的三倍，
可用 `--set` 覆寫。SQLite 基準是一次本機執行（Apple Silicon 筆電，共 24.5 秒；加入 `card_wait_caps` 後共 38.5 秒、
加入 `sse_caps` 後共 39.4 秒，它們的基準取自那幾次）。PostgreSQL 基準是在 GitHub Actions 上以 `db` `postgres` 跑一次
`stress.yml`（`ubuntu-latest`，同一台 runner 上的 `postgres:19.0-alpine3.24` service container；含建置共 78.8 秒；
`sse_caps` 的基準取自之後的一次執行，含建置共 92.5 秒）；每次執行的數字見
`bin/stress/summary.md`。

兩種資料庫共用同一組上限。寫入要經網路並取得 advisory lock 的地方，PostgreSQL 比較慢（延遲約為 SQLite 的：
`sse_fanout` 12 倍、`concurrent_writes` 5 倍、`webhook` 7 倍），但最高的指標 `sse_fanout` `latency_p95_ms` 仍用不到
上限的 30%，所以不需要另訂門檻。差距有一部分來自機器不同：兩組基準量自不同主機。

| 場景                | 指標                          | 上限 | SQLite | PostgreSQL |
| ------------------- | ----------------------------- | ---: | -----: | ---------: |
| `card_wait`         | `latency_p95_ms`              | 1500 |  478.4 |          - |
| `card_wait`         | `latency_p99_ms`              | 1500 |  479.3 |          - |
| `card_wait`         | `busy_p95_ms`                 |  500 |    1.9 |       15.1 |
| `card_wait`         | `overflow_accepted`           |    0 |      0 |          0 |
| `card_wait`         | `error_rate`                  |    0 |      0 |          0 |
| `sse_fanout`        | `latency_p95_ms`              | 1000 |   23.4 |      276.9 |
| `sse_fanout`        | `latency_p99_ms`              | 2000 |   34.1 |      337.1 |
| `sse_fanout`        | `refused_p95_ms`              |  500 |    1.1 |        2.8 |
| `sse_fanout`        | `missed_events`               |    0 |      0 |          0 |
| `sse_fanout`        | `leaked_events`               |    0 |      0 |          0 |
| `sse_fanout`        | `over_cap_accepted`           |    0 |      0 |          0 |
| `sse_fanout`        | `error_rate`                  |    0 |      0 |          0 |
| `concurrent_writes` | `latency_p95_ms`              | 2000 |   19.7 |      106.2 |
| `concurrent_writes` | `latency_p99_ms`              | 5000 |   40.4 |      168.3 |
| `concurrent_writes` | `inconsistent_cards`          |    0 |      0 |          0 |
| `concurrent_writes` | `error_rate`                  |    0 |      0 |          0 |
| `webhook`           | `latency_p95_ms`              | 1000 |    5.0 |       34.4 |
| `webhook`           | `latency_p99_ms`              | 2000 |    5.8 |       43.0 |
| `webhook`           | `github_calls_per_delivery`   |    4 |    1.5 |        1.5 |
| `webhook`           | `duplicates_processed`        |    0 |      0 |          0 |
| `webhook`           | `bad_signature_accepted`      |    0 |      0 |          0 |
| `webhook`           | `error_rate`                  |    0 |      0 |          0 |
| `card_wait_caps`    | `latency_p95_ms`              | 1500 |  476.3 |          - |
| `card_wait_caps`    | `latency_p99_ms`              | 1500 |  477.5 |          - |
| `card_wait_caps`    | `token_busy_p95_ms`           |  500 |    1.9 |        1.9 |
| `card_wait_caps`    | `token_overflow_accepted`     |    0 |      0 |          0 |
| `card_wait_caps`    | `workspace_busy_p95_ms`       |  500 |    1.4 |        1.9 |
| `card_wait_caps`    | `workspace_overflow_accepted` |    0 |      0 |          0 |
| `card_wait_caps`    | `other_token_refused`         |    0 |      0 |          0 |
| `card_wait_caps`    | `other_workspace_refused`     |    0 |      0 |          0 |
| `card_wait_caps`    | `error_rate`                  |    0 |      0 |          0 |
| `sse_caps`          | `latency_p95_ms`              | 1000 |    5.9 |       34.8 |
| `sse_caps`          | `latency_p99_ms`              | 2000 |    6.6 |       39.1 |
| `sse_caps`          | `workspace_refused_p95_ms`    |  500 |    0.8 |        8.2 |
| `sse_caps`          | `workspace_overflow_accepted` |    0 |      0 |          0 |
| `sse_caps`          | `other_workspace_refused`     |    0 |      - |          0 |
| `sse_caps`          | `server_refused_p95_ms`       |  500 |      - |        4.1 |
| `sse_caps`          | `server_overflow_accepted`    |    0 |      - |          0 |
| `sse_caps`          | `reopen_refused`              |    0 |      - |          0 |
| `sse_caps`          | `error_rate`                  |    0 |      0 |          0 |

card 有變動時會喚醒 `card_wait`，而它最多每 500 ms 讀一次 store。這個情境在建立 card 後立刻排入佇列，所以要等該間隔結束才讀，
延遲本來就在 500 ms 附近；沒有變動時，等待中的呼叫每 10 秒再讀一次。這次變更後，`card_wait` 的延遲尚未在 PostgreSQL 上重新量測（`-`）。

`card_wait_caps` 經假 GitHub 登入，再用看板自己的 API 在預設 workspace 建立三個 agent token。每一輪 token A 佔滿它的
4 個名額，第 5 個呼叫必須回 busy（`token_*`）；接著 token B 佔用同一 workspace 其餘 4 個，不得被拒（`other_token_refused`）；
token C 的呼叫是這個 workspace 的第 9 個，必須回 busy（`workspace_*`）。SQLite 只有一個 workspace，所以只有在 PostgreSQL
上才會由第二位成員建立另一個 workspace，它的 token 仍須拿得到名額（`other_workspace_refused`，在那裡實測也是 0）；報告的
`otherWorkspace` 參數標示這項檢查有沒有跑。它的 cardout log 寫在 `bin/stress/cardout-service.log`。

`sse_caps` 也跑在這個 service mode `cardout` 上。事件串流算在開啟它的成員頭上，不論是經 session、agent token 還是 static
bearer，所以它經假 GitHub 登入三個 login，並用看板的 API 把其中兩個加進預設 workspace。每一輪 owner 與一位 admin 各在兩個
repository 上開 32 條串流，達到 64 的上限；第三位成員的串流（他自己的數量與 repository 都還是空的）必須回 503
（`workspace_*`）。SQLite 只有一個 workspace，所以其餘部分只在 PostgreSQL 上跑（上表的 `-`）：第四個 login 建立 31 個
workspace（`serviceSetup` 把 `CARDOUT_WORKSPACES_PER_USER` 調到 64），預設 workspace 滿的時候，第一個 workspace 的串流仍須
開得起來（`other_workspace_refused`）。接著其中 30 個各開 32 條串流（一個 repository 與 `/events`），讓 server 達到 1024
條；最後一個空 workspace 的串流必須被拒（`server_*`），任一條結束後又必須接受（`reopen_refused`）。報告的 `serverCap`
參數標示這部分有沒有跑；PostgreSQL 每一輪開 1026 條串流。

在本機執行：

```sh
make stress                                    # SQLite
CARDOUT_STRESS_PG_DSN=postgres://postgres@localhost:5432/postgres?sslmode=disable make stress DB=postgres
make stress STRESS_ARGS='--scenario=webhook --set=webhook.latency_p95_ms=2000'
```

在 GitHub 上由 `.github/workflows/stress.yml` 執行 `make stress`。它不會在 push、pull request 或排程時執行，
`ci.yml` 也不跑它。從 Actions 頁面（**stress** → **Run workflow**，`db` 選 `sqlite` 或 `postgres`）或用 GitHub
CLI 手動觸發：

```sh
gh workflow run stress.yml -f db=sqlite        # 或 -f db=postgres，會起一個 PostgreSQL service
gh run watch                                   # 追蹤這次執行
```

不論成敗，run 的 summary 都會顯示 `bin/stress/summary.md`；失敗時另把 `report.json`、`cardout.log` 與 `cardout-service.log` 上傳成
artifact `stress-report-<db>`。推送 release tag 時會與 `ci.yml` 一起執行它兩次：job `stress` 用 SQLite、job
`stress-postgres` 用 PostgreSQL，三者都通過 `goreleaser` 才會發布。

`make test` 與 `make test-pg`（也就是每次 push 時的 `ci.yml`）不會對真實的 `cardout` 跑任何場景，也不判任何門檻：
在 `tests/stress` 裡只跑它的單元測試，讓各場景對測試 binary 內的 fake board 跑，確認每個場景能跑完、寫出報告，
並在該失敗時失敗。`TestRunRealCardout` 會建置 `cardout`，再以真實門檻對它跑 `sse_fanout`、`concurrent_writes` 與
`webhook`（有 `CARDOUT_TEST_PG_DSN` 時也跑 PostgreSQL），只有設了 `CARDOUT_STRESS_REAL=1` 才執行，否則跳過；它建置到
`$TMPDIR/cardout-stress-test-*` 的 binary 會在這個 package 的測試結束後刪除：

```sh
CARDOUT_STRESS_REAL=1 go test -run TestRunRealCardout -v ./tests/stress/
```

## 覆蓋率

`make cover` 執行每一層的覆蓋率 gate。有 Go 程式碼的層以 `tests/cover.sh` 檢查自己的 package，`web` 另外執行
JavaScript 測試；以下任一項低於 85% 就失敗：

- 每個有測試的 Go package，以該層 `go test -race -cover ./...` 印出的數字為準；
- 該層的 Go 整體，取自 `go tool cover -func=coverage.out`；
- `web/static/js` 的行覆蓋率，取自在 `web/` 執行的 `node --test --experimental-test-coverage
--test-coverage-lines=85 --test-coverage-include='static/js/**' tests/`。

腳本會列出每個未達標的 package，然後以非零值結束。測試以 race detector 執行，因此任何 package 的 data race 也會讓
gate 失敗，Go 測試也會跑得較久。`make test` 會執行它，因此每次 push 時 CI 都會檢查。release tag 只在整個 CI 通過後才會
發佈。
`COVER_MIN=90 make cover` 可試別的門檻；要改預設值，請連同能達到它的測試一起改。
`COVER_PROFILE` 指定 Go profile 的檔名，預設為該層目錄下的 `coverage.out`。

想知道某個 package 漏測哪裡，打開 gate 留下的 Go profile：

```bash
make -C internal cover
cd internal
go tool cover -func=coverage.out | sort -k3 -n | head   # 覆蓋率最低的函式
go tool cover -html=coverage.out                        # 在瀏覽器逐行查看
```

JS 報告在 `node --test` 輸出的最後列出每個檔案未覆蓋的行。

## 密鑰與登入

伺服器會自行讀取儲存庫。GitHub 儲存庫不需要額外設定；其他 host 需要伺服器所在的機器安裝 `git` 執行檔，
而且只能讀取其中的公開儲存庫。要為私有儲存庫儲存 GitHub access token，請在環境變數或 `.env` 中設定
至少 32 bytes 的 `CARDOUT_SECRET`（見 `.env.example`）：

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

沒有設定時伺服器仍能執行，但無法儲存任何 token。請見[憑證](modes.zh-TW.md#憑證)。

要以 GitHub 登入看板，請註冊一個 GitHub OAuth App，callback URL 設為 `http://127.0.0.1:8080/auth/github/callback`
（port 換成你的 `--listen` port），再把它的 client ID 與 secret 加在 `CARDOUT_SECRET` 旁邊；登入需要 `CARDOUT_SECRET`：

```sh
CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
# CARDOUT_GITHUB_CALLBACK_URL=http://localhost:8080/auth/github/callback   # 選填，loopback host 上的 http://
```

在 service 模式以外，登入是身分，不是存取控制：讀取、不送 `Origin` header 的 script，以及 agent 工具仍對本機開放。
`--listen` 不是 loopback 時，則會略過登入並記錄一則警告。在 service 模式下，它只讓已驗證 email `CARDOUT_OWNER`
的 GitHub 帳號進入，且 callback 位於公開 URL 上。登入會要求 `repo`、`read:user` 與 `user:email` scope
（`CARDOUT_GITHUB_SCOPE=public_repo` 可縮小第一項）。
OAuth App、`repo` scope，以及如何忘記或撤銷 token，請見 [GitHub 登入](modes.zh-TW.md#github-登入)。

## Loopback 之外

`--public-url` 會開啟公開模式：伺服器可監聽任何位址，但其他電腦只能存取 `/healthz`、`/readyz`、`/robots.txt`、
`/sitemap.xml`、`/sitemap.txt` 與 `/w/<slug>/r/<HASH>`，也就是 `.cardout.yaml` 設定 `seo.visibility: public` 的儲存庫的入口頁面
（舊的 `/r/<HASH>` 會轉址到這裡）。
伺服器沒有內建 TLS，前方的 proxy 必須把 `Host` 設為公開 host，並加上 `X-Forwarded-For` 等轉送 header。
公開 URL 不是 loopback 時，本機同樣只能存取這些路徑，除非設定 `CARDOUT_LOCAL_OWNER=1`。
使用前請先閱讀[公開模式](modes.zh-TW.md#公開模式)。

[Service 模式](modes.zh-TW.md#service-模式)把 CardOut 放到伺服器上，供它唯一的擁有者使用。看板、API 與 agent 工具回應任何送出
bearer token `CARDOUT_TOKEN`，或持有已驗證擁有者 email `CARDOUT_OWNER` 的 GitHub 帳號登入的電腦；probe、給搜尋引擎的頁面與登入保持開放，
其他一切回應 `401` 或 `404`，loopback 也不例外：

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" >> .env
echo "CARDOUT_REPO_REVIEW=0" >> .env   # 或在有 GitHub 登入時設定 CARDOUT_ADMINS=<login>
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32   # 在同一台 host 的 TLS proxy 後方
```

要讓它持續執行，[`deploy/`](../deploy/README.zh-TW.md) 提供 systemd 與 launchd 範例，也包含 service 模式。
收到第一個停止訊號時，伺服器會先 drain 5 秒（`/readyz` 回應 `503 draining`；第二個訊號可跳過）再關閉，
而 `/metrics` 向 loopback 用戶端提供 Prometheus metrics，在 service 模式下則提供給帶有 bearer token 的用戶端。
請見[停止](modes.zh-TW.md#停止)與 [Metrics](modes.zh-TW.md#metrics)。
