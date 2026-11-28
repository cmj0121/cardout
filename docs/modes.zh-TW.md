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
| 其他路徑       | `404 not found`：看板、`/api/*`、`/mcp` 與 `/skill/*`。                        |

從其他電腦、`Host` 為公開 host 的任何用戶端，或帶有轉送 header（`X-Forwarded-For`、`X-Forwarded-Host`、
`X-Forwarded-Proto`、`Forwarded` 或 `X-Real-IP`）的任何請求，只能以 `GET` 與 `HEAD` 存取這四種路徑；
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
  帶有這類 header 的請求只能存取上述四種路徑；伺服器從不採信 header 的值。
- `private` 儲存庫不會出現在這些檔案與入口頁面中，但 `private` 不是存取控制。API 與 agent 工具不需登入，
  之所以安全，只因為它們只回應本機。

## Git 留在你的電腦上

CardOut skill 在你的程式碼所在之處執行：也就是你自己的電腦上。
Skill 在那裡讀取 git、commit 到 git，與伺服器之間只談 card。

| 項目       | 存放位置                             |
| ---------- | ------------------------------------ |
| 你的程式碼 | 你的儲存庫，在你的電腦與 remote 上。 |
| 你的規則   | `.cardout.yaml`，在你的儲存庫中。    |
| 你的 card  | CardOut 伺服器。                     |

伺服器從不需要存取任何儲存庫，因此 CardOut 同樣適用於公開與私有儲存庫，也不保存任何儲存庫的憑證。

## 儲存

伺服器將 card 保存在資料庫中，由你選擇使用哪一種：

| 儲存           | 是什麼                           | 最適合                     |
| -------------- | -------------------------------- | -------------------------- |
| **SQLite**     | 伺服器旁的單一檔案，預設選項。   | 大多數情況。               |
| **PostgreSQL** | 你自行架設或既有的資料庫伺服器。 | 已有自己備份與工具的環境。 |

儲存的選擇不會改變 CardOut 的任何行為。Card、狀態、順序與活動紀錄在兩者中完全相同，
也都能將 card 匯出為 CSV。儲存方式在伺服器啟動時選定。

目前伺服器使用 SQLite：`cardout serve` 將 card 存放在目前目錄下的 `cardout.db`，
或以 `--db` 指定的檔案，並在首次啟動時建立該檔案。
