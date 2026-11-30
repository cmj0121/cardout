<!-- markdownlint-disable-next-line MD033 MD041 -->
<p align="center"><img src="web/static/logo.svg" alt="CardOut logo" width="96" /></p>

# CardOut

[English](README.md) | 繁體中文

本文件以英文版 README.md 為準。

> 人類發牌，agent 認領。

## CardOut 是什麼

CardOut 是一套可自行架設的任務追蹤工具，專為人類與 AI 程式開發 agent 協同工作而打造。
人類在即時更新的網頁看板上規劃工作、排定優先順序；agent 接手這些工作，
一路完成規劃、實作與驗證，最後將成果提交到 git。

CardOut 中的每一項工作都是一張 **card**：一個被追蹤的項目（issue），以 `CO-3F9A1B2C-42` 這類的鍵值識別（`CO-<REPO-HASH>-<ID>`），
因此一台伺服器可以同時追蹤多個儲存庫的 card。
人類在看板上或請 agent 代為建立 card，並排定順序；agent 則認領一張 card 來處理。

## 核心概念

### Card 與類型

每張 card 屬於四種類型之一，構成簡單的階層：

| 類型      | 說明                                    |
| --------- | --------------------------------------- |
| **Epic**  | 一個大型目標，將相關的 story 歸在一起。 |
| **Story** | epic 中對使用者可見的一個切片。         |
| **Task**  | 一項具體的工作。                        |
| **Bug**   | 需要修正的問題。                        |

Card 可以掛在上層 card 之下，因此 epic 可拆解為 story，story 再拆解為 task 與 bug。
看板可依類型篩選 card。

### Card 欄位

| 欄位                    | 說明                                   |
| ----------------------- | -------------------------------------- |
| **Subject**             | 一行標題。                             |
| **Type**                | epic、story、task 或 bug。             |
| **Summary**             | 這項工作是什麼、為什麼重要。           |
| **Acceptance criteria** | 讓所有人都清楚 card 何時算完成的標準。 |

每張 card 也會記錄其分支或 pull request 連結，以及完整的活動紀錄。

### 以排序決定優先順序

CardOut 沒有優先等級標籤。Card 在清單中的位置就是它的優先順序：把 card 往上拖曳，它就會更早被處理。
人類決定順序，agent 依序執行。

### 生命週期

Card 會依照一組明確的狀態推進：

```text
initial → queued → planning → processing → verifying → merged
```

| 狀態         | 說明                                                |
| ------------ | --------------------------------------------------- |
| `initial`    | 已建立，等待處理。agent 不會認領它。                |
| `queued`     | 已核准處理：agent 依優先順序認領它。                |
| `planning`   | 持有者正在規劃做法。                                |
| `processing` | 工作正在進行中。                                    |
| `verifying`  | 正在依照 acceptance criteria 與儲存庫規則檢查成果。 |
| `merged`     | 成果已進入預設分支。                                |
| `closed`     | card 未經 merge 即結束（已捨棄或不再需要）。        |
| `blocked`    | card 需要人類介入。                                 |

`closed` 與 `blocked` 位於主要流程之外。`blocked` 是唯一需要人類的狀態。
其餘的事 agent 都能做：規劃、建置、驗證與關閉。card 不再需要時，人類隨時都能關閉它，即使它正被 agent 持有；持有它的 agent 也能關閉它。
兩種情況都以 comment 說明原因。
只有人類能解除 `blocked`，因此 agent 絕不會硬闖它無法解決的問題。

將 card 排入佇列（queue）就是核准處理它。人類在看板上將 card 排入佇列，或請 agent 代為排入；
將 epic 或 story 排入佇列，會排入它底下所有 `initial` 的 task 與 bug，**Unqueue** 則將未被認領的 card 移回 `initial`。
見[生命週期](docs/lifecycle.zh-TW.md#將-card-排入佇列)。

### 認領 card

Agent **認領**一張 card 來持有它。認領不會改變 card 的狀態：card 留在原本的狀態，
並顯示一個標籤：「由 `<agent>` 於 `<time>` 認領」。標籤上的 agent 就是這張 card 的**持有者**。

| 狀態                                            | 認領                                         |
| ----------------------------------------------- | -------------------------------------------- |
| `queued`、`planning`、`processing`、`verifying` | 沒有人持有時，任何 agent 都能認領這張 card。 |
| `initial`                                       | agent 不會認領它：請先將它排入佇列。         |
| `blocked`、`merged`、`closed`                   | card 不帶有認領。                            |

一張 card 只有一個持有者。只有持有者能將 card 移到另一個狀態，並在上面留下工作 comment。
例外是人類關閉 card 或將它移出 `blocked`，以及 merge 檢查將它移到 `merged`，
或在已通過的 card 始終沒有落地時移到 `blocked`。
多個 agent 可以同時工作，各自持有自己的 card；認領也讓之後的 session 能接手 agent 中途留下的 card。

## 運作方式

- **人類在網頁看板上建立 card。** 撰寫 subject、summary 與 acceptance criteria，排列待辦清單，並即時看著 card 推進。
- **人類將 agent 可以處理的 card 排入佇列。** 新的 card 停在 `initial`；看板上的 **Queue** 會將它，或 epic 或 story
  底下的每一個 task 與 bug 移到 `queued`，agent 只從那裡開始認領。
- **Agent 透過 CardOut skill 與 MCP 建立並處理 card。** Skill 為 Claude Code 等 agent 提供工作流程；
  MCP 則讓它能直接存取 card。
- **在 prompt 中把想法變成 card。** 與 agent 討論一個想法，它就會替你建立 card，甚至一整組巢狀 card：
  一個 epic 與底下的 story 和 task，每張都附上 summary 與 acceptance criteria。
- **交給 agent 一個目標，它就處理每一張符合的 card。** 一張 card、一個 story 或 epic、一種類型（例如「修正所有 bug」）
  或一個主題：agent 列出符合的 card，請你確認一次，將它們排入佇列，接著把每一張都處理到底。
  `/cardout auto` 則不詢問，持續處理所有由人類排入佇列的 card，直到 20 張 card、連續兩次失敗或 3 小時為止。
- **Agent 可以 merge 通過的成果。** Pull request 預設會等你審查；在 `.cardout.yaml` 中設定 `agents.auto_merge: true`，
  card 通過後 agent 就會 merge 它的 pull request（見[儲存庫規則](docs/repo-rules.zh-TW.md#自動-merge)）。
- **每張 card 都在獨立的 sub-agent 中執行。** Skill 將每張 card 交給一個全新、context 乾淨的 sub-agent，
  讓各張 card 的工作互不干擾。最多 `agents.parallel` 個 sub-agent（預設 3 個）同時工作，各自在自己的 git worktree 中。
- **儲存庫以 git URL 註冊。** 任何 host 都可以；每個 card 鍵值所帶的儲存庫 hash 由伺服器產生。
  私有的 GitHub 儲存庫可設定 GitHub access token，以加密方式儲存。
- **Git 是 `merged` 的唯一事實來源。** Card 通過驗證後，伺服器會檢查預設分支；在 card 進入 `verifying`
  之後，若有帶有 card 鍵值作為 commit trailer 的 commit 進入預設分支，該 card 即為 merged。
  `closed` 的 card 不會再被處理，`blocked` 的 card 則等待人類。
- **`.cardout.yaml` 保存各儲存庫的規則。** 它存放在儲存庫中，生效的規則是最新預設分支上的那一份。
  伺服器自行讀取它，看板以唯讀方式顯示這些規則。
- **Card 可匯出為 CSV**，隨時放進試算表或其他工具使用。

## 架構概覽

```text
┌─────────────┐  prompts ┌───────────────┐
│    Human    │ ───────> │     Agent     │
└──────┬──────┘          │ (Claude Code) │
       │                 └───────┬───────┘
       │ files cards             │ runs
       ▼                         ▼
┌─────────────┐          ┌───────────────┐  works & commits  ┌────────────┐
│  Web board  │          │ CardOut skill │ ────────────────> │  Git repo  │
└──────┬──────┘          └───────┬───────┘                   └─────┬──────┘
       │                         │ calls                           │
       │                         ▼                                 │ reads rules
       │                 ┌───────────────┐                         │ & commits
       │                 │      MCP      │                         │
       │                 └───────┬───────┘                         │
       │                         │                                 │
       ▼                         ▼                                 │
┌─────────────────────────────────────────┐                        │
│             CardOut server              │ <──────────────────────┘
│           (single Go binary)            │
└────────────────────┬────────────────────┘
                     │ stores
                     ▼
┌─────────────────────────────────────────┐
│                Database                 │
│  (SQLite default, PostgreSQL optional)  │
└─────────────────────────────────────────┘
```

CardOut 伺服器是單一 Go 執行檔，同時提供網頁看板與 MCP 端點。
它預設將 card 儲存在 SQLite，也可依需求改用 PostgreSQL。
人類透過網頁看板連到伺服器；agent 則透過 skill 與 MCP 連到伺服器。
Skill 在你的本機 clone 中工作：在那裡建置、commit 與 push。伺服器只從儲存庫的 remote 讀取它需要的內容：
`.cardout.yaml` 與預設分支上的 commit trailer。GitHub 透過它的 REST API 讀取，其他 host 則透過 `https`
使用 `git` 執行檔，以最小化的 fetch 讀取、不 clone。請見[模式](docs/modes.zh-TW.md#伺服器如何讀取你的程式碼)。

## 模式

CardOut 預設以 standalone（單機）模式執行：在你自己的電腦上，資料留在本機、保持私密。
這是為 agent 建立待辦清單最快的方式。

Service 模式把 CardOut 放到伺服器上，供它唯一的擁有者使用。看板、API 與 agent 工具回應任何送出 bearer token
`CARDOUT_TOKEN`，或持有已驗證擁有者 email `CARDOUT_OWNER` 的 GitHub 帳號登入的電腦；probe、給搜尋引擎的頁面與登入保持開放，
其他一切回應 `401` 或 `404`，loopback 也不例外：

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" >> .env
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32   # 在同一台 host 的 TLS proxy 後方
```

設定、TLS proxy、登入與仍不支援的項目，請見 [Service 模式](docs/modes.zh-TW.md#service-模式)。
供團隊共用的 service 模式是下一步，見[接下來](#接下來)。

要讓它持續執行，[`deploy/`](deploy/README.zh-TW.md) 提供 systemd 與 launchd 範例，也包含 service 模式。
收到第一個停止訊號時，伺服器會先 drain 5 秒（`/readyz` 回應 `503 draining`；第二個訊號可跳過）再關閉，
而 `/metrics` 向 loopback 用戶端提供 Prometheus metrics，在 service 模式下則提供給帶有 bearer token 的用戶端。
請見[停止](docs/modes.zh-TW.md#停止)與 [Metrics](docs/modes.zh-TW.md#metrics)。

## 接下來

| 功能                  | 說明                                                                               |
| --------------------- | ---------------------------------------------------------------------------------- |
| **團隊 service 模式** | 供整個團隊而非單一擁有者使用的 service 模式，讓團隊與其 agent 共用同一個看板。     |
| **存取控制**          | 共用同一台伺服器的團隊可以控管誰能檢視與變更哪些內容；目前一位擁有者握有全部權限。 |

## 從原始碼建置

`cardout` CLI 仍在早期階段：目前會印出版本、提供以 SQLite 或 PostgreSQL 儲存的 card API、
透過 MCP 提供 agent 工具與可安裝的 skill，並以同一批 card 提供網頁看板。

```sh
make build              # 建置 bin/cardout
bin/cardout --version   # cardout <version> (<commit>)；version 來自 git describe，tag v0.1.0 時為 0.1.0
bin/cardout -v serve    # -v / --verbose 開啟 debug 日誌
bin/cardout serve       # 提供 http://127.0.0.1:8080（僅限 loopback），card 存於 ./cardout.db
bin/cardout serve --demo   # 資料庫為空時，填入示範儲存庫與 card
bin/cardout serve --listen 127.0.0.1:9000   # 任何 loopback 位址皆可，其他位址需要 --public-url
bin/cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com   # 公開模式，見下文
bin/cardout serve --mode service --public-url https://cards.example.com   # service 模式，需要 CARDOUT_TOKEN
bin/cardout serve --data-dir /var/lib/cardout   # 非 GitHub 儲存庫的 git 快取（預設 ./cardout-data）
```

伺服器會自行讀取儲存庫。GitHub 儲存庫不需要額外設定；其他 host 需要伺服器所在的機器安裝 `git` 執行檔，
而且只能讀取其中的公開儲存庫。要為私有儲存庫儲存 GitHub access token，請在環境變數或 `.env` 中設定
至少 32 bytes 的 `CARDOUT_SECRET`（見 `.env.example`）：

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

沒有設定時伺服器仍能執行，但無法儲存任何 token。請見[模式](docs/modes.zh-TW.md#憑證)。

要以 GitHub 登入看板，請註冊一個 GitHub OAuth App，callback URL 設為 `http://127.0.0.1:8080/auth/github/callback`
（port 換成你的 `--listen` port），再把它的 client ID 與 secret 加在 `CARDOUT_SECRET` 旁邊；登入需要 `CARDOUT_SECRET`：

```sh
CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
# CARDOUT_GITHUB_CALLBACK_URL=http://localhost:8080/auth/github/callback   # 選填，loopback host 上的 http://
```

在 service 模式以外，登入是身分，不是存取控制：讀取、不送 `Origin` header 的 script，以及 agent 工具仍對本機開放。
`--listen` 不是 loopback 時，則會略過登入並記錄一則警告。在 service 模式下，它只讓已驗證 email `CARDOUT_OWNER`
的 GitHub 帳號進入，且 callback 位於公開 URL 上。登入會要求 `repo`、`read:user` 與 `user:email` scope。
OAuth App、`repo` scope，以及如何忘記或撤銷 token，請見[模式](docs/modes.zh-TW.md#github-登入)。

`--public-url` 會開啟公開模式：伺服器可監聽任何位址，但其他電腦只能存取 `/healthz`、`/readyz`、`/robots.txt`、
`/sitemap.xml`、`/sitemap.txt` 與 `/r/<HASH>`，也就是 `.cardout.yaml` 設定 `seo.visibility: public` 的儲存庫的入口頁面。
伺服器沒有內建 TLS，前方的 proxy 必須把 `Host` 設為公開 host，並加上 `X-Forwarded-For` 等轉送 header。
使用前請先閱讀[模式](docs/modes.zh-TW.md#公開模式)。

`GET /api/version` 以 JSON 回傳建置資訊，例如 `{"commit":"<commit>","name":"cardout","version":"0.1.0"}`。

兩個 probe 以 `GET` 與 `HEAD` 回應 load balancer 或 orchestrator：

| Probe      | 回應                                                                                 |
| ---------- | ------------------------------------------------------------------------------------ |
| `/healthz` | 行程仍在服務時回應 `200 {"status":"ok"}`；從不存取資料庫。                           |
| `/readyz`  | `200 {"status":"ready","checks":{"db":"ok"}}`；未就緒時回應 `503` 與 `"db":"fail"`。 |

`/readyz` 等待資料庫至多 2 秒；失敗原因寫入日誌，不放在回應中。請見[模式](docs/modes.zh-TW.md#probe)。

`make run` 不需建置即可執行 `cardout serve`；`make test` 會執行 pre-commit、`gofmt`、`go vet`、`go test`
與網頁介面測試（`node --test`，需 Node 22.7 以上）；`make test-pg` 會另外以 `CARDOUT_TEST_PG_DSN` 指定的
PostgreSQL 資料庫執行 Go 測試；`make clean` 會移除 `bin/`。直接 `go build` 不會注入版本資訊，因此會顯示 `dev (unknown)`。

### Docker 與發行

```sh
docker compose up -d   # 在 http://localhost:8080 以公開模式執行，SQLite 存於 volume
docker compose up -d   # service 模式：先在 .env 中設定 CARDOUT_MODE=service 與 CARDOUT_TOKEN
```

映像檔預設以公開模式執行：看板、`/api` 與 `/mcp` 仍只限 loopback，因此容器無法新增儲存庫或 card，啟動時是空的。
`CARDOUT_MODE=service` 把它們開放給擁有者：API 與 MCP 只需要 `CARDOUT_TOKEN`，看板還需要 GitHub 登入。Push `v*` tag 會發布六個平台的執行檔與映像檔 `ghcr.io/cmj0121/cardout`。
以 `docker stop -t 15` 停止 `docker run` 的容器，讓 drain 與關閉得以完成。
`docker run`、port 規則、compose 中的 service 模式、`pg` profile、`--demo`、CI 與發行，請見[模式](docs/modes.zh-TW.md#docker)。

### Card API

`cardout serve` 將儲存庫與 card 存放在 SQLite 檔案中，預設為目前目錄下的 `cardout.db`，於首次啟動時建立。
可用兩個變數改用其他資料庫，從環境變數或 `.env` 讀取（見 `.env.example`）：

| 變數                | 值                                                                        |
| ------------------- | ------------------------------------------------------------------------- |
| `CARDOUT_DB_DRIVER` | `sqlite`（預設）或 `postgres`。其他值會讓伺服器在啟動時停止。             |
| `CARDOUT_DB_DSN`    | `sqlite` 時為資料庫檔案（預設 `cardout.db`）；`postgres` 時必填，為 DSN。 |

```sh
CARDOUT_DB_DSN=cards.db bin/cardout serve
CARDOUT_DB_DRIVER=postgres CARDOUT_DB_DSN='postgres://cardout:change-me@localhost:5432/cardout?sslmode=disable' \
  bin/cardout serve
```

選擇 PostgreSQL 請見[模式](docs/modes.zh-TW.md#儲存)。

`--db` 旗標已移除：`cardout serve --db cards.db` 改為 `CARDOUT_DB_DSN=cards.db cardout serve`，
或在 `.env` 中寫入 `CARDOUT_DB_DSN=cards.db`。預設檔案 `cardout.db` 不變。

伺服器在 `/api/v1` 底下以 JSON 回應。先以 git URL 註冊儲存庫，再以伺服器產生的 hash 在其中建立並處理 card：

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/repos -d '{"url":"https://github.com/me/demo"}'
# {"hash":"772154CE","name":"me/demo","nextId":1,"url":"https://github.com/me/demo","readStatus":"ok",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/repos/772154CE/cards -d '{"type":"task","subject":"Write docs"}'
# {"key":"CO-772154CE-1","type":"task","status":"initial","subject":"Write docs",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/cards/CO-772154CE-1/close -d '{"text":"done"}'
```

| Endpoint                    | 作用                                                                         |
| --------------------------- | ---------------------------------------------------------------------------- |
| `GET /repos`                | 列出儲存庫。                                                                 |
| `POST /repos`               | 以 git URL 註冊儲存庫：`url`，可選 `name`、`token`。                         |
| `PATCH /repos/:hash`        | 編輯 `name` 或 `token`（`null` 為移除），或為舊的 repo 補上 `url`。          |
| `POST /repos/:hash/refresh` | 重新讀取儲存庫：它的預設分支、規則與 merge。                                 |
| `GET /repos/:hash/cards`    | 依排序列出該 repo 的 card；可用 `?status=`、`?type=`、`?q=` 篩選。           |
| `GET /repos/:hash/counts`   | 依狀態統計該 repo 的 card 數量。                                             |
| `GET /repos/:hash/rules`    | 回傳該 repo 生效中的規則（從未讀取則為預設值）。                             |
| `GET /repos/:hash/events`   | 以 server-sent events 串流該 repo 的變更。                                   |
| `POST /repos/:hash/cards`   | 建立 card：`type`、`subject`，可選 `summary`、`ac`、`parent`、`place`。      |
| `GET /cards/:key`           | 回傳單張 card 及其活動紀錄。                                                 |
| `PATCH /cards/:key`         | 編輯 `subject`、`summary`、`type`、`ac`、`parent`、`branch`、`pr` 任一欄位。 |
| `GET /cards/:key/ancestors` | 沿樹狀結構向上列出 card 的上層。                                             |
| `GET /cards/:key/tree`      | 回傳 card 及其巢狀 card。                                                    |
| `POST /cards/:key/move`     | 將 card 移到另一張旁：`before` 或 `after` 擇一。                             |
| `POST /cards/:key/comments` | 新增留言：`text`。                                                           |
| `POST /cards/:key/close`    | 關閉 card：`text` 為原因。                                                   |
| `POST /cards/:key/unblock`  | 將 `blocked` card 移回流程：`to`（狀態）與 `text`。                          |
| `POST /cards/:key/queue`    | 將 card，或它底下每一個 `initial` 的 task 與 bug 排入佇列：可選的 `text`。   |
| `POST /cards/:key/unqueue`  | 將 card，或它底下每一個未被認領的 `queued` card 移回 `initial`。             |
| `GET /session`              | 回報 GitHub 登入是否開啟，以及目前登入的是誰。                               |
| `GET /github/repos`         | 分頁列出登入帳號的 GitHub 儲存庫：`?page=`。                                 |
| `POST /github/import`       | 匯入其中最多 50 個，並連結到該帳號：`repos`，每個為 `owner/name`。           |

路徑皆位於 `/api/v1` 底下。`?status=` 與 `?type=` 可重複。`place` 為 `top` 或 `bottom`（預設）。
在 `PATCH` 中傳入 `"parent": null` 即清除上層，
傳入 `"branch": null` 或 `"pr": null` 則清除 branch 或 pull request；`pr` 必須是 `http` 或 `https` URL。
`move` 接受一個 card 鍵值，並回傳該 repo 依新順序排列的 card。
`unblock` 接受 `merged` 與 `blocked` 以外的任一狀態。`queue` 與 `unqueue` 回傳被移動的 card；
處於其他狀態或已被 agent 持有的 task 或 bug 回傳 `forbidden`，沒有可移動 card 的 epic 或 story 回傳 `invalid`。

`url` 可以是 `https://`、`ssh://` 或 `git@host:owner/repo`；本機路徑與 `file://` 會被拒絕，
儲存庫以 `https://<host>/<path>` 的形式儲存。Hash 由伺服器產生（送出 `hash` 會被拒絕），
伺服器會先讀取儲存庫再回應，因此無法讀取的儲存庫不會被註冊。已註冊的 URL 會回應 `conflict`，並指出它的 hash。
`token` 是 GitHub access token，只接受 `github.com`，並以 `CARDOUT_SECRET` 加密儲存；回應中只會有 `hasToken`。
儲存庫的 URL 一經設定就無法變更。每個儲存庫都帶有 `url`、`hasToken`、`defaultBranch`、
`readStatus`（`unknown`、`ok`、`unreadable` 或 `no_url`）、`lastReadError`、`lastReadAt` 與
`rulesHash`（它的 `.cardout.yaml` 中舊版的 `repo.hash`，會被忽略；hash 由 git URL 產生）。

`events` 是 `text/event-stream`，開頭送出 `retry: 3000` 與 `event: ready`；之後每當該 repo 的 card 或規則變更，
不論來自 API 或 agent 透過 MCP，都會送出 `event: change`，資料例如
`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"]}`。`kind` 為 `cards`、`rules`、`repos`
（有儲存庫註冊或改名；會送到每條串流）或 `resync`（用戶端跟不上，應重新取得全部資料）。`keys` 僅供參考；
請重新取得你所顯示的內容。閒置的串流每 25 秒會收到一則 `: ping` 註解。
伺服器最多同時維持 64 條串流、每個 repo 16 條；超過時回應 `503`。

開啟 GitHub 登入時，帶有 `Origin` header 的寫入（看板的寫入都會帶）需要登入，並記錄為登入的 GitHub login。
其他請求，例如不帶 `Origin` 的 `curl`，記錄為人類 `local`。在 service 模式下，每個請求都需要 bearer token
或擁有者的 session，每個寫入都記錄為擁有者。`/github/*` 需要登入，登入未開啟時回應 `not_found`。
Body 中的未知欄位會被拒絕。錯誤以 `{"error":{"code":"…","message":"…"}}` 回傳，`code` 為 `invalid` 或
`cross_repo`（400）、`unauthorized`（401，請以 GitHub 登入，在 service 模式下也可送出 bearer token）、`not_found`（404）、
`forbidden` 或 `conflict`（409）之一；儲存庫因可能會恢復的原因（例如網路失敗、rate limit 或逾時）
而無法連線時，則為 `unavailable`（502）。

### 為 agent 安裝

啟動伺服器，向 Claude Code 註冊它的 MCP 端點，並告訴 agent 安裝 skill：

```sh
bin/cardout serve
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp
```

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

`<origin>/skill/` 是一份安裝索引：agent 從這裡用一行 `curl` 指令把 skill 檔案下載到
`~/.claude/skills/cardout/`，你只需核准一次；重新啟動 Claude Code 之後，就有了 `cardout` skill 與 `mcp__cardout__*` 工具。
請把 `127.0.0.1:8080` 換成你的 `--listen` 位址。在 service 模式下，請改用公開 URL，並在 `claude mcp add` 加上
`--header "Authorization: Bearer $CARDOUT_TOKEN"`。端點與每個工具請見 [MCP](docs/mcp.zh-TW.md)。

### 網頁看板

執行 `bin/cardout serve`（或 `make run`）後開啟 `http://127.0.0.1:8080`，即可在瀏覽器中處理伺服器上的 card。
加上 `--demo` 啟動即可用示範儲存庫試用；伺服器上還沒有儲存庫時，看板會先請你註冊一個。

- 開啟 [GitHub 登入](docs/modes.zh-TW.md#github-登入)時，看板會請你 **Sign in with GitHub**，並把你的變更記錄為你的
  GitHub login；帳號選單顯示你的頭像、**Sign out** 與 **Sign out and forget my GitHub token**。
  未開啟時不需登入，看板上的每項變更都記錄為人類 `local`。
- Repo 切換器列出伺服器上的儲存庫。看板以同一列的 kanban 欄位呈現 `initial` 到 `merged` 六個狀態；
  `merged` 欄的 card 預設摺疊（欄首顯示「N cards hidden」，點擊即可展開）。可依類型篩選，並在同一欄內拖曳 card
  調整順序。
- 看板即時更新：agent 透過 MCP 建立、認領或移動 card 時，不必重新整理就會出現。事件串流連線時，
  標頭的標記顯示「Live」，斷線時顯示「Reconnecting…」，分頁隱藏時顯示「Paused」。每個可見的看板分頁各占一條即時連線，
  而瀏覽器對同一 origin 大約只允許六條 HTTP/1.1 連線，所以同時開啟許多看板視窗時，後續的請求會等待；
  隱藏的分頁會釋出它的連線。
- 卡片顯示類型、card 鍵值與標題；agent 認領中的 card 會顯示 pick 標記（從牌堆抽出的一張 card），
  滑過可看到「picked at … by …」，並有 `⋯` 動作選單。
- 開啟 card 會以 modal 疊在看板上顯示詳細內容、branch、pull request、活動紀錄與巢狀 card。
  可建立 card，編輯 card 的 subject、summary、類型、acceptance criteria、上層、branch 與 pull request，
  也可留言與關閉。Epic 與 story 的狀態會標示為取自其巢狀 card。
- 卡片的 `⋯` 選單與 card 詳細頁中的 **Queue** 與 **Unqueue**，會將 task 或 bug 在 `initial` 與 `queued` 之間移動，
  或移動 epic 或 story 底下所有這樣的 card；詳細頁會說明每個動作將移動幾張 card。
- `blocked` 與 `closed` 是附計數的獨立檢視。blocked 檢視是給人類的工作佇列：每張 card 顯示被 block 的原因，
  並可透過 **Unblock…** 將它移回流程。
- 窄螢幕上看板一次顯示一欄，並以狀態選擇器切換。
- **Repo setup**（repo 切換器旁的齒輪圖示）顯示該 repo 各狀態的 card 數量、它的 **Source**（URL、預設分支、
  讀取狀態與最近一次的錯誤，以及可新增、替換或移除的 access token）、生效中的規則（唯讀：請在預設分支的
  `.cardout.yaml` 中修改）與 **Refresh rules**；**Export CSV** 依看板順序下載該 repo 的 card；
  **Add repository** 會開啟有兩個分頁的對話框：**From GitHub** 可挑選並匯入你的帳號能存取的儲存庫
  （未啟用 GitHub sign-in 時顯示但無法使用），**Manual** 則以 git URL 註冊儲存庫，可選填 GitHub access token；
  **Install for agents** 可一鍵複製安裝提示與依看板位址產生的 `claude mcp add` 那一行；**Search engines**
  顯示該 repo 的 `seo.visibility`，連到 `robots.txt`、sitemap，公開時還有 `/r/<hash>`，並提供可複製到
  `.cardout.yaml` 的 `seo:` 片段。版本資訊位於帳號選單中。

## 延伸閱讀

| 文件                                   | 內容                                                                |
| -------------------------------------- | ------------------------------------------------------------------- |
| [Card](docs/cards.zh-TW.md)            | Card 的鍵值、類型、欄位與排序。                                     |
| [生命週期](docs/lifecycle.zh-TW.md)    | 狀態、轉換、排入佇列、認領、處理期限與 merge。                      |
| [Agent](docs/agents.zh-TW.md)          | Agent 如何建立、認領並處理 card。                                   |
| [儲存庫規則](docs/repo-rules.zh-TW.md) | 各儲存庫的規則，以及它們如何生效。                                  |
| [MCP](docs/mcp.zh-TW.md)               | `/mcp` 端點、為 agent 安裝，以及每個工具。                          |
| [模式](docs/modes.zh-TW.md)            | Standalone、公開與 service 模式、憑證、GitHub 登入、儲存與 Docker。 |

## DDD（Dream-Driven Development）

功能由作者的夢想與需求驅動——僅此而已。

## 授權

MIT — 詳見 [LICENSE](LICENSE)。
