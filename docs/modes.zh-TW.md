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
- `private` 儲存庫不會出現在這些檔案與入口頁面中，但 `private` 不是存取控制。API 與 agent 工具不需登入，
  之所以安全，只因為它們只回應本機。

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

伺服器唯一保存的憑證，是在看板上為私有 GitHub 儲存庫輸入的 GitHub access token。
它們以 `CARDOUT_SECRET` 加密儲存；`CARDOUT_SECRET` 是至少 32 bytes 的密鑰，伺服器從環境變數或目前目錄下的
`.env` 檔案讀取它（格式見 `.env.example`）：

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

沒有 `CARDOUT_SECRET` 時伺服器仍能執行，但無法儲存任何 token。短於 32 bytes 的密鑰會讓伺服器在啟動時停止。
重新啟動時請沿用同一個密鑰：以其他密鑰加密的 token 無法讀取，看板會要求重新輸入。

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

## Probe

兩個 endpoint 讓 load balancer 或 orchestrator 得知伺服器的狀態。兩者都回應 `GET` 與 `HEAD`，
在[公開模式](#公開模式)下也都能從其他電腦存取。

| Probe      | 回應                                                                       |
| ---------- | -------------------------------------------------------------------------- |
| `/healthz` | 行程仍在服務時回應 `200 {"status":"ok"}`。從不存取資料庫。                 |
| `/readyz`  | 資料庫在 2 秒內回應時為 `200 {"status":"ready","checks":{"db":"ok"}}`。    |
|            | 未回應或版本不同時為 `503 {"status":"not_ready","checks":{"db":"fail"}}`。 |

`/readyz` 失敗的原因會以 warn 等級寫入伺服器日誌，從不放在回應中。伺服器大約每秒最多檢查一次資料庫：
同時到達的 probe 共用一次檢查，結果（無論就緒與否）會沿用約一秒，因此大量 probe 無法耗盡資料庫連線。
