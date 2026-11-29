# 模式

[English](modes.md) | 繁體中文

本文件以英文版 modes.md 為準。

CardOut 以 standalone（單機）模式執行：伺服器在你自己的電腦上，供你與這台電腦上的 agent 使用。
供團隊共用的 service 模式已列入規劃（見[接下來](../README.zh-TW.md#接下來)）。

## Standalone

Standalone 是最簡單的 CardOut。伺服器在你的電腦上執行，只接受來自這台電腦的連線，
因此你的看板與 card 都留在本機、保持私密。啟動它、讓 agent 連上，你就有了一份待辦清單。
由於 card 鍵值帶有儲存庫 hash，一台伺服器就能容納你所有儲存庫的 card。

## 公開模式

公開模式讓搜尋引擎找得到你標為 `public` 的儲存庫（見[搜尋引擎](repo-rules.zh-TW.md#搜尋引擎)），
看板、API 與 agent 工具則仍只留在本機。告訴伺服器它對外的 URL，它就可以監聽任何位址：

```sh
cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com
```

| 路徑           | 遠端用戶端得到的內容                                                           |
| -------------- | ------------------------------------------------------------------------------ |
| `/robots.txt`  | `Disallow: /`，每個公開儲存庫各一行 `Allow: /r/<HASH>$`，以及一行 `Sitemap:`。 |
| `/sitemap.xml` | sitemaps.org 格式的 `urlset`，每個公開儲存庫一個 `/r/<HASH>` URL。             |
| `/sitemap.txt` | 同樣的 URL，一行一個。                                                         |
| `/r/<HASH>`    | 公開儲存庫的入口頁面：名稱與各狀態的 card 數量。                               |
| `/healthz`     | Liveness probe（見 [Probe](#probe)）。                                         |
| `/readyz`      | Readiness probe（見 [Probe](#probe)）。                                        |
| 其他路徑       | `404 not found`：看板、`/api/*`、`/mcp` 與 `/skill/*`。                        |

從其他電腦、`Host` 為公開 host 的任何用戶端，或帶有轉送 header（`X-Forwarded-For`、`X-Forwarded-Host`、
`X-Forwarded-Proto`、`Forwarded` 或 `X-Real-IP`）的任何請求，只能以 `GET` 與 `HEAD` 存取上述路徑；
以 loopback `Host` 連線且不帶這些 header 的本機用戶端仍可完整存取。
檔案中的 URL 與入口頁面的 canonical 連結以 `--public-url` 開頭；未設定這個旗標時則使用請求的 `Host`。
`/r/<hash>` 中的小寫 hash 會轉址到大寫版本；未知或私有的 hash 回應 `404`。

`--public-url` 的規則：

- 必須是絕對的 `http` 或 `https` URL，有 host，且沒有路徑、query、fragment 或使用者資訊，
  例如 `https://cards.example.com`。值不合法時，伺服器啟動即失敗。
- 未設定時，`--listen` 必須是 loopback 位址。設定之後，請求的 `Host` 必須是公開 host（或 loopback 位址）。
- 伺服器只說純 HTTP，沒有內建 TLS。`https` 的公開 URL 需要在伺服器前方終結 TLS。
- 前方的 TLS 終結器或 proxy，無論是否在同一台電腦上，都必須把 `Host` 設為公開 host、應拒絕其他 host 的請求，
  並且必須加上 `X-Forwarded-For` 等轉送 header（多數預設即會加上）。
  帶有這類 header 的請求只能存取上述路徑；伺服器從不採信 header 的值。
- `private` 儲存庫不會出現在這些檔案與入口頁面中，但 `private` 不是存取控制。API 與 agent 工具之所以安全，
  只因為它們只回應本機；看板的 [GitHub 登入](#github-登入)同樣只限本機，並不改變這一點。

## 伺服器如何讀取你的程式碼

CardOut skill 在你的程式碼所在之處執行：也就是你自己的電腦上。它在你的本機 clone 中建置、commit 與 push。
伺服器則從 remote 讀取每個儲存庫，但只讀它需要的內容：預設分支上的 `.cardout.yaml`，
以及進入預設分支的 commit，供 [merge 檢查](lifecycle.zh-TW.md#merged-來自-git)使用。

| 項目       | 存放位置                                        |
| ---------- | ----------------------------------------------- |
| 你的程式碼 | 你的儲存庫，在你的電腦與 remote 上。            |
| 你的規則   | `.cardout.yaml`，在你的儲存庫中；由伺服器讀取。 |
| 你的 card  | CardOut 伺服器。                                |

| Host           | 伺服器如何讀取                                           | 私有儲存庫                        |
| -------------- | -------------------------------------------------------- | --------------------------------- |
| **github.com** | GitHub REST API。                                        | 有 GitHub access token 就能讀取。 |
| **其他 host**  | 透過 `https` 使用 `git` 執行檔，最小化 fetch，不 clone。 | 無法讀取：伺服器不送出任何憑證。  |

非 GitHub 的 host 需要伺服器所在的機器安裝 `git`。伺服器把 fetch 快取放在 `--data-dir` 指定的目錄，
預設為目前目錄下的 `cardout-data`，建立時只有擁有者能讀取。伺服器無法讀取儲存庫時，agent 會傳送它自己讀到的規則，
而在伺服器能再次讀取之前，不會計入任何 merge 檢查。

## 憑證

伺服器保存的是 GitHub access token：在看板上為私有 GitHub 儲存庫輸入的 token，以及開啟
[GitHub 登入](#github-登入)後，每個登入過的帳號的 token。它們以 `CARDOUT_SECRET` 加密儲存；
`CARDOUT_SECRET` 是至少 32 bytes 的密鑰，伺服器從環境變數或目前目錄下的 `.env` 檔案讀取它（格式見 `.env.example`）：

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

沒有 `CARDOUT_SECRET` 時伺服器仍能執行，但無法儲存任何 token，也無法開啟 GitHub 登入。
短於 32 bytes 的密鑰會讓伺服器在啟動時停止。重新啟動時請沿用同一個密鑰：以其他密鑰加密的 token 無法讀取，
看板會要求重新輸入。

## GitHub 登入

GitHub 登入讓看板有真實的身分：你以 GitHub 帳號登入，看板在帳號選單中顯示你的頭像與 login，
你在看板上的變更會記錄為你的 GitHub login 而不是 `local`，而 **From GitHub** 可以匯入你的帳號能存取的儲存庫。
沒有開啟時，看板和以前一樣不需登入，每項變更都記錄為人類 `local`。

要開啟它，先註冊一個 GitHub OAuth App（只需一次）。在 GitHub 開啟 **Settings → Developer settings → OAuth Apps →
New OAuth App**（[github.com/settings/developers](https://github.com/settings/developers)），填入：

| 欄位                           | 值                                                                            |
| ------------------------------ | ----------------------------------------------------------------------------- |
| **Homepage URL**               | 看板的位址，例如 `http://127.0.0.1:8080`。                                    |
| **Authorization callback URL** | `http://127.0.0.1:8080/auth/github/callback`，port 換成你的 `--listen` port。 |

在 app 頁面建立一個 client secret，再把兩個值與 `CARDOUT_SECRET` 一起放進 `.env`：

```sh
CARDOUT_SECRET=<64 個十六進位字元>
CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
```

| 變數                           | 值                                                               |
| ------------------------------ | ---------------------------------------------------------------- |
| `CARDOUT_GITHUB_CLIENT_ID`     | App 的 client ID。須與 secret 一起設定；只設其一會讓伺服器停止。 |
| `CARDOUT_GITHUB_CLIENT_SECRET` | App 的 client secret，讀取後即從伺服器的環境變數中移除。         |
| `CARDOUT_GITHUB_CALLBACK_URL`  | 選填：在 app 上註冊的 callback URL。預設值見下文。               |
| `CARDOUT_SECRET`               | 必要：帳號 token 以它加密。開啟登入卻沒有它，伺服器會停止。      |

Callback URL 必須與 OAuth App 上註冊的完全一致。預設為 `http://127.0.0.1:<port>/auth/github/callback`，
port 取自 `--listen`（伺服器監聽 `[::1]` 時為 `http://[::1]:<port>/…`）。伺服器啟動時會在日誌中記下它使用的 URL。
只有要註冊其他 loopback 名稱時才需設定 `CARDOUT_GITHUB_CALLBACK_URL`，例如
`http://localhost:8080/auth/github/callback`。無論哪種，這個 URL 都必須：

- 使用 `http://`：伺服器不提供 TLS，`https` 的 callback 會讓它在啟動時停止；
- 指向 loopback host（`127.0.0.1`、`localhost` 或 `[::1]`）與 `--listen` 的 port，因為登入只限本機，
  即使在[公開模式](#公開模式)下也一樣；
- 路徑為 `/auth/github/callback`，且沒有 query 或 fragment。

開啟登入時 `--listen` 需要固定的 port：port `0` 會讓伺服器在啟動時停止。登入一律在 callback 的 host 上完成，
因此在 `http://localhost:8080` 開啟的看板，登入時會被導向 `http://127.0.0.1:8080` 的登入頁；
在那裡再按一次 **Sign in with GitHub**，看板之後便停留在該 host。

按下 **Sign in with GitHub** 時，GitHub 會請你授權這個 app 使用 `repo` 與 `read:user` scope。
`read:user` 讓看板取得你的 login、名稱與頭像；`repo` 讓伺服器讀取你匯入的私有儲存庫。
一次登入維持 7 天，伺服器重新啟動後依然有效。進行到一半的登入則不然：伺服器只在記憶體中保留它 10 分鐘，
所以重新啟動後或超過 10 分鐘，看板會說登入連結已過期；請重新開始登入。

開啟登入時，看板會從 `https://avatars.githubusercontent.com` 載入你的頭像，這是它的內容安全政策唯一允許的外部位址。

### 登入是身分，不是存取控制

登入標示的是誰在使用看板，而不決定誰可以做什麼：

- 讀取仍然開放。`/api/v1` 下的每個 `GET`，包括事件串流，都不需登入；只有 **From GitHub** 的儲存庫清單需要。
- 寫入只有在帶有 `Origin` header 時才需要登入，而每個瀏覽器請求都會帶。不送 `Origin` 的 script 或 `curl`
  不需登入即可寫入，無論帶了什麼 cookie，都記錄為人類 `local`；這就是給 script 使用的途徑。
- `/mcp` 上的 agent 工具與 `/skill/` 下的 skill 安裝都不需登入。
- Session cookie `cardout_session` 會送往同一台 host 上的每個伺服器：瀏覽器不以 port 區分 cookie，
  因此 `127.0.0.1` 上的其他本機伺服器也看得到它。由其他 port 提供的網頁也能設定這個 cookie，
  讓你的瀏覽器以它選定的帳號登入看板。

讓看板保持私密的，仍然是它只回應本機。共用伺服器的存取控制會與 service 模式一起規劃
（見[接下來](../README.zh-TW.md#接下來)）。

### 從 GitHub 匯入儲存庫

註冊儲存庫的表單上（位於 **Repo setup**，以及空的看板上）有 **From GitHub**，它依最近 push 的順序列出你的帳號能存取的
儲存庫，並匯入你選取的那些。匯入的儲存庫無論公開或私有，都以登入帳號的 token 讀取 GitHub，因此讀取次數算在你的
rate limit 上。它連結的是帳號而不是複製 token：當你再次登入、GitHub 核發新的 token 時，儲存庫就會使用新的。

GitHub 觸及 rate limit 或無法連線時，選擇器會顯示原因，你可以再試一次；某個儲存庫匯入失敗不會影響其他儲存庫。

### 忘記與撤銷 token

帳號選單有兩種登出方式：

- **Sign out** 結束看板的 session。伺服器保留你的 token，匯入的儲存庫仍可繼續讀取。
- **Sign out and forget my GitHub token** 還會從伺服器刪除 token，並從每個由 GitHub 匯入的儲存庫解除連結。
  私有儲存庫在你於 **Repo setup** 為它加上 token 之前都無法讀取；再次匯入只會發現它已在看板上，不會重新連結。

在伺服器上忘記 token 並不會在 GitHub 撤銷它。要撤銷，請開啟 **Settings → Applications → Authorized OAuth Apps**
（[github.com/settings/applications](https://github.com/settings/applications)）並撤銷這個 app。
之後連結到這個帳號的儲存庫，無論公開或私有，都無法讀取，直到你再次登入，**From GitHub** 的儲存庫清單也會把你送回登入頁；
再次登入會重新授權這個 app，連結的儲存庫便會使用新的 token。

## 儲存

伺服器將 card 保存在資料庫中，由你選擇使用哪一種：

| 儲存           | 是什麼                           | 最適合                     |
| -------------- | -------------------------------- | -------------------------- |
| **SQLite**     | 伺服器旁的單一檔案，預設選項。   | 大多數情況。               |
| **PostgreSQL** | 你自行架設或既有的資料庫伺服器。 | 已有自己備份與工具的環境。 |

儲存的選擇不會改變 CardOut 的任何行為。Card、狀態、順序與活動紀錄在兩者中完全相同，
也都能將 card 匯出為 CSV。儲存方式在伺服器啟動時選定。

由兩個變數選擇，從環境變數或 `.env` 讀取（格式見 `.env.example`）：

| 變數                | 值                                                                          |
| ------------------- | --------------------------------------------------------------------------- |
| `CARDOUT_DB_DRIVER` | `sqlite`（預設）或 `postgres`。其他值會讓伺服器在啟動時停止。               |
| `CARDOUT_DB_DSN`    | `sqlite` 時為資料庫檔案，預設 `cardout.db`；`postgres` 時必填，為它的 DSN。 |

使用 SQLite 時，`cardout serve` 將 card 存放在目前目錄下的 `cardout.db`，或 `CARDOUT_DB_DSN` 指定的檔案，
並在首次啟動時建立該檔案。

要使用 PostgreSQL，請建立一個空的資料庫與可在其中建立資料表的使用者，再讓伺服器指向它：

```sh
CARDOUT_DB_DRIVER=postgres
CARDOUT_DB_DSN=postgres://cardout:change-me@localhost:5432/cardout?sslmode=disable
```

- 伺服器在啟動時建立並升級資料表。在 PostgreSQL 上升級時會持有 lock，因此對同一資料庫同時啟動的多個伺服器不會互相競爭。
- 與 `CARDOUT_SECRET` 一樣，DSN 讀取後即從伺服器的環境變數中移除，日誌中顯示的 DSN 會遮蔽密碼。
  但移除並不能隱藏你在啟動伺服器的 shell 中 export 的密碼：作業系統仍會向同一使用者與 root 顯示行程啟動時的環境變數
  （Linux 上為 `/proc/<pid>/environ`）。請將密碼放在 `.env`，或不寫進 DSN 而改放在
  [`PGPASSFILE`](https://www.postgresql.org/docs/current/libpq-pgpass.html)，不要放在 shell 環境變數中。
- 連線 10 秒後放棄，因此無法連上的資料庫會讓伺服器在啟動時停止，而不是卡住。DSN 中非零的 `connect_timeout`（秒）可覆寫此值；
  `connect_timeout=0` 視同未設定。
- 伺服器最多保持 10 個連線，其中最多 5 個閒置，閒置 5 分鐘的連線會被關閉。
- 對同一儲存庫的寫入會鎖定該儲存庫，因此會逐一進行，與 SQLite 檔案相同。對不同儲存庫的寫入則平行進行。
  等待 lock 超過 30 秒的寫入會放棄，並以 `503` 與錯誤代碼 `busy` 回應；請重試。

切換儲存方式會從空的資料庫開始：CardOut 不會把 card 從 SQLite 複製到 PostgreSQL，
也不會在升級資料表前備份資料庫。請以資料庫本身的工具備份。

每個資料庫只執行一個版本的 CardOut。內建資料表版本與資料庫不同的伺服器會回報未就緒（見 [Probe](#probe)），
因此不支援跨資料表版本的 rolling upgrade：請先停止舊的伺服器，再啟動新的伺服器。

要退回 [GitHub 登入](#github-登入)之前的版本（資料表版本 3），須先把資料庫降回去，因為舊的執行檔在版本 4 上會回報未就緒。
請停止伺服器，以 [goose](https://github.com/pressly/goose) CLI 對你所用儲存方式的 migration 執行降版，再啟動舊的執行檔：

```sh
goose -dir internal/store/migrations/sqlite sqlite3 cardout.db down-to 3
goose -dir internal/store/migrations/postgres postgres "$CARDOUT_DB_DSN" down-to 3
```

降版會刪除 GitHub 帳號、session，以及匯入的儲存庫與帳號之間的連結，因此由 GitHub 匯入的儲存庫會失去 token。
請在 **Repo setup** 為每個私有儲存庫重新加上 token。

## Probe

兩個 endpoint 讓 load balancer 或 orchestrator 得知伺服器的狀態。兩者都回應 `GET` 與 `HEAD`，
在[公開模式](#公開模式)下也都能從其他電腦存取。

| Probe      | 回應                                                                       |
| ---------- | -------------------------------------------------------------------------- |
| `/healthz` | 行程仍在服務時回應 `200 {"status":"ok"}`。從不存取資料庫。                 |
| `/readyz`  | 資料庫在 2 秒內回應時為 `200 {"status":"ready","checks":{"db":"ok"}}`。    |
|            | 未回應或版本不同時為 `503 {"status":"not_ready","checks":{"db":"fail"}}`。 |
|            | 伺服器開始[停止](#停止)後為 `503 {"status":"draining"}`。                  |

`/readyz` 失敗的原因會以 warn 等級寫入伺服器日誌，從不放在回應中。伺服器大約每秒最多檢查一次資料庫：
同時到達的 probe 共用一次檢查，結果（無論就緒與否）會沿用約一秒，因此大量 probe 無法耗盡資料庫連線。

## 停止

第一個 `SIGINT` 或 `SIGTERM` 會開始為期 5 秒的 drain，讓輪詢 `/readyz` 的 load balancer 能在伺服器離開前先將它移出輪替：

- `/readyz` 立即回應 `503 {"status":"draining"}`；`/healthz` 維持 `200`。
- 其他請求照常服務，但新的事件串流與 `GET /mcp` 串流會以 `503` 拒絕。
- Merge check 停止。在 drain 期間匯入的儲存庫會錯過它的第一次背景讀取。

5 秒後，或收到第二個訊號時立即，開啟中的事件串流與 `GET /mcp` 串流會被取消；HTTP 伺服器關閉時，
執行中的請求（包括 MCP 工具呼叫）最多有 5 秒可以完成，接著關閉資料庫。
強制終止前請預留 15 秒：`compose.yaml` 設定了 `stop_grace_period: 15s`；直接使用 `docker run` 時，
請加上 `--stop-timeout 15` 或使用 `docker stop -t 15`，因為 Docker 預設的 10 秒恰好等於 drain 加上關閉的時間。
Drain 只在輪詢 `/readyz` 的 load balancer 後方才有幫助；映像檔每 30 秒一次的 `HEALTHCHECK` 不會察覺到它。
在終端機中，Ctrl-C 會等完 drain；按兩次即可跳過。

## Metrics

`/metrics` 以文字格式向 `GET` 與 `HEAD` 提供 [Prometheus](https://prometheus.io) metrics。它一律啟用，且只回應
loopback 用戶端；其他電腦會得到 `404`，公開模式下也是如此。同一台電腦上的 scraper 必須送出伺服器 port 上的
`127.0.0.1`、`localhost` 或 `[::1]` 作為 `Host`，以 `127.0.0.1:8080` 為 target 即符合。

| Metric                                  | 衡量內容                                                             |
| --------------------------------------- | -------------------------------------------------------------------- |
| `go_*`、`process_*`                     | Go runtime 與行程。                                                  |
| `cardout_build_info`                    | 一律為 `1`；label `version` 與 `commit` 標示建置版本。               |
| `cardout_http_requests_total`           | 已服務的請求，依 `method`、`route`（route template）與 `code` 分類。 |
| `cardout_http_request_duration_seconds` | 依 `method` 與 `route` 的延遲；不含事件串流與 `GET /mcp`。           |
| `cardout_sse_streams`                   | 開啟中的事件串流。                                                   |
| `cardout_merge_checks_total`            | 儲存庫讀取與 merge check，依 `result`：`ok`、`unreadable`、`error`。 |
| `cardout_draining`                      | 伺服器開始[停止](#停止)後為 `1`，否則為 `0`。                        |

被 loopback 或 `Host` 檢查拒絕的請求不會計入，`/metrics` 本身也不計入。

## 以服務執行

[`deploy/`](../deploy/README.zh-TW.md) 提供 Linux 的 systemd unit 與 macOS 的 launchd LaunchAgent，在 `127.0.0.1:8080`
上執行 `cardout serve`、失敗時自動重啟，並預留 15 秒停止時間。安裝、升級與移除步驟請見該目錄的 README。

## Docker

映像檔只以[公開模式](#公開模式)執行 CardOut。看板、`/api` 與 `/mcp` 只回應 loopback 用戶端，
而來自容器外的請求永遠不會從 loopback 進來，因此容器無法註冊儲存庫或新增 card：它啟動時是空的，之後也一直是空的。
實際使用要等 service 模式（見[接下來](../README.zh-TW.md#接下來)）。要在自己的電腦上使用看板，請在 `127.0.0.1` 上執行執行檔。

建置並執行：

```sh
docker build -t cardout:dev .
docker run --stop-timeout 15 -p 8080:8080 -v cardout-data:/data cardout:dev \
  serve --listen 0.0.0.0:8080 --public-url http://localhost:8080
```

映像檔的預設指令是 `serve --listen 0.0.0.0:8080`，需要加上 `--public-url` 才能啟動。映像檔將 SQLite 存在
`/data/cardout.db`（`/data` 是 volume），以使用者 `cardout`（uid 10001）執行，並內含供非 GitHub host 使用的 `git`。
若以 bind mount 取代 volume，該目錄必須能讓這個使用者寫入：請先在 host 上執行 `chown 10001:10001 <dir>`，
或以 `--user` 指定該目錄的擁有者來啟動容器。

- **Port 與 `Host`。** 伺服器接受容器 port 上的 `127.0.0.1`、`localhost` 或 `[::1]` 作為 `Host`，或 `--public-url` 的 host。
  請將 host 的 8080 port 對應到容器的 8080 port，或把 `--public-url` 設為請求實際到達的外部 origin；其他 `Host` 一律拒絕。
  映像檔的 `HEALTHCHECK` 探測 `http://127.0.0.1:8080/readyz`，因此假設伺服器監聽 8080，且只有資料庫有回應時容器才算 healthy。
- **`--demo` 只是 smoke test。** 它會在空的資料庫中填入示範儲存庫與 card，但沒有一個是公開的，
  因此 sitemap 是空的，每個 `/r/<hash>` 都回應 `404`。它們的 remote 位於 `example.invalid`，
  所以 merge loop 會為每個儲存庫記錄 fetch 錯誤；這是預期中的行為。
- **`/metrics` 留在容器內。** 來自 host 的請求經由 Docker 的 NAT 而非 loopback 進入容器，因此會得到 `404`。
  請以 `docker exec` 在容器內讀取 metrics，例如 `docker compose exec cardout wget -qO- http://127.0.0.1:8080/metrics`。
- **沒有 GitHub 登入，也不需要 secret。** [登入](#github-登入)只限 loopback，無法從容器外使用，
  因此 compose 不會傳入 `CARDOUT_GITHUB_*` 變數。
  公開模式不儲存任何 token，因此 `CARDOUT_SECRET` 為選填。

### Compose

`compose.yaml` 以同一個映像檔執行，預設將 SQLite 存在 `cardout-data` volume：

```sh
docker compose up -d
```

它傳入 `--public-url ${CARDOUT_PUBLIC_URL:-http://localhost:8080}` 與 `--demo=${CARDOUT_DEMO:-false}`，
從環境變數或 `.env` 讀取（`.env.example` 列出這些變數）。設定 `CARDOUT_DEMO=true` 即可執行上述 smoke test。
容器只會從中取得 `CARDOUT_SECRET`、`CARDOUT_DB_DRIVER` 與 `CARDOUT_DB_DSN`，而非整個 `.env`。
它以唯讀的 root filesystem 執行（`/tmp` 是 tmpfs，`/data` 是 volume），移除所有 Linux capability，並設定 `no-new-privileges`。

要使用 PostgreSQL，`pg` profile 會加入一個 `postgres:17.12-alpine3.24` 服務。在 `.env` 中設定下列變數，再啟動：

```sh
CARDOUT_DB_DRIVER=postgres
CARDOUT_DB_DSN=postgres://cardout:<password>@postgres:5432/cardout?sslmode=disable
POSTGRES_PASSWORD=<password>
```

```sh
docker compose --profile pg up -d
```

`POSTGRES_PASSWORD` 預設為佔位值 `change-me`；使用這個 profile 前請改成你自己的密碼，並在 DSN 中使用同一個。

## CI 與發行

`.github/workflows/ci.yml` 在每次 push 到 `main` 與每個 pull request 時執行：

| Job           | 檢查內容                                                                         |
| ------------- | -------------------------------------------------------------------------------- |
| `test`        | `make test`：pre-commit、`gofmt`、`go vet`、`go test` 與網頁介面測試。           |
| `test-pg`     | 以 `postgres:17.12-alpine3.24` 服務執行 `make test-pg`。                         |
| `docker`      | 以 `Dockerfile` 執行 `docker build`，再執行容器並確認 `/robots.txt` 有回應。     |
| `govulncheck` | 固定版本的 [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck)。 |

Push 以 `v` 開頭的 tag 會執行 `.github/workflows/release.yml`，它先執行 `test` job（`make test`），
通過後再以 `.goreleaser.yaml` 執行 [GoReleaser](https://goreleaser.com)，發布一個 GitHub release，內含：

- 六個執行檔，涵蓋 Linux、macOS 與 Windows 的 `amd64` 與 `arm64`，打包為 `tar.gz`（Windows 為 `zip`），
  內附 README；
- `checksums.txt`，以及由 git 歷史產生的 changelog；
- 多架構（`linux/amd64`、`linux/arm64`）映像檔 `ghcr.io/cmj0121/cardout:<version>`，非 prerelease 時另加 `latest` tag。

Base image 以 tag 加 digest 固定，action 以 commit SHA 固定；Dependabot（`.github/dependabot.yml`）
每週開 pull request 更新它們與 Go module。
它不會更新 `ci.yml` 中 `postgres` service 的映像檔；請手動與 `compose.yaml` 保持一致。

新的 GHCR package 一開始是私有的。第一次發行後，請在 GitHub 上該 package 的設定中手動改為公開一次。
要在本機檢查發行流程而不實際發布，請執行：

```sh
goreleaser release --snapshot --clean
```
