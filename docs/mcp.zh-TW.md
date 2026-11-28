# MCP

[English](mcp.md) | 繁體中文

本文件以英文版 mcp.md 為準。

CardOut 伺服器在 `/mcp` 提供 [Model Context Protocol](https://modelcontextprotocol.io)，讓 Claude Code 這類 agent
可以直接讀取、建立、認領與移動 card。CardOut skill 告訴 agent **怎麼**使用這些工具；本頁則是工具本身的參考。

## 安裝

啟動伺服器，再把 skill 與 MCP 端點交給 agent：

```sh
bin/cardout serve                                                   # http://127.0.0.1:8080
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp   # register the MCP server
```

接著告訴 agent：

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

`GET /skill/` 會回傳一份 Markdown 格式的安裝索引。它提供一行 `curl --create-dirs` 指令，把 `/skill/cardout/`
底下的每個 skill 檔案下載到 `~/.claude/skills/cardout/`（所有專案）或 `.claude/skills/cardout/`（單一專案），接著是
`claude mcp add` 那一行，最後請你重新啟動 Claude Code。Claude Code 在寫入 `.claude/` 前會先詢問，所以你只需核准這一行
指令一次；若 agent 無法執行，它會把指令交給你用 `! <command>` 執行。重新啟動之後，agent 就有了 `cardout` skill 與
`mcp__cardout__*` 工具。

若在其他位址提供服務，例如 `--listen 127.0.0.1:9000`，請換成你自己的連接埠。看板的 **Repo setup**
會依你開啟看板的位址列出這兩行，可直接複製。

## 端點

| 屬性         | 值                                                                                          |
| ------------ | ------------------------------------------------------------------------------------------- |
| **路徑**     | `/mcp`，與看板及 `/api/v1` 位於同一個位址。                                                 |
| **傳輸方式** | Streamable HTTP。                                                                           |
| **監聽**     | 只限 loopback，與 standalone [模式](modes.zh-TW.md)相同。                                   |
| **防護**     | `Host` 與任何 `Origin` 都必須是監聽位址，或同一連接埠上的 `127.0.0.1`、`localhost`、`::1`。 |
| **身分**     | 不需登入。每個寫入工具都接受 `agent`，也就是你的 agent 名稱，記錄為操作者。                 |

`Host` 或 `Origin` 不符的請求會以 `403 forbidden` 拒絕，因此瀏覽器中的網頁無法存取這些工具。
在[公開模式](modes.zh-TW.md#公開模式)下也接受 `--public-url` 的 host，
但 `/mcp` 對不在同一台電腦上、或使用公開 host 的用戶端一律回應 `404`。

## 工具

每個工具都以 JSON 回傳結果。標示「僅限持有者」的工具，只有對 card 持有有效認領的 agent 才能使用
（見[生命週期](lifecycle.zh-TW.md#認領與移動-card)）。

### 儲存庫

| 工具            | 誰能呼叫   | 作用                                                               |
| --------------- | ---------- | ------------------------------------------------------------------ |
| `repo_register` | 任何 agent | 註冊儲存庫。傳入 `hash` 可沿用既有 `.cardout.yaml` 的 hash。       |
| `repo_sync`     | 任何 agent | 傳送 `.cardout.yaml` 的內容（最多 64 KiB），讓看板套用其中的規則。 |
| `repo_rules`    | 任何人     | 讀取看板對某個儲存庫套用的規則。                                   |

### 讀取 card

| 工具        | 誰能呼叫 | 作用                                    |
| ----------- | -------- | --------------------------------------- |
| `card_list` | 任何人   | 依排序列出儲存庫的 card，不含活動紀錄。 |
| `card_get`  | 任何人   | 讀取一張 card 及其活動紀錄。            |
| `card_tree` | 任何人   | 讀取一張 card 與它底下所有的 card。     |

`parent` 只保留該 card 鍵值的直接子 card。

### 建立 card

| 工具             | 誰能呼叫   | 作用                                               |
| ---------------- | ---------- | -------------------------------------------------- |
| `card_file`      | 任何 agent | 在待辦清單最底部建立一張新 card。                  |
| `card_file_tree` | 任何 agent | 一次建立整棵 card 樹，例如一個 epic 與它的 story。 |

`root` 是 `{type, subject, summary?, ac?[], children?[]}`，每個子 card 形狀相同，並依序建立。

### 處理 card

| 工具           | 誰能呼叫   | 作用                                                           |
| -------------- | ---------- | -------------------------------------------------------------- |
| `card_pick`    | 任何 agent | 認領一個 task 或 bug。請檢查回傳的狀態：它可能回傳 `blocked`。 |
| `card_release` | 僅限持有者 | 交還 card，不改變它的狀態。                                    |
| `card_renew`   | 僅限持有者 | 延長你仍在處理的 card 的處理期限。                             |
| `card_status`  | 僅限持有者 | 將 card 移到下一個狀態，並附上 comment。                       |
| `card_comment` | 僅限持有者 | 在 card 上留下 comment。                                       |
| `card_link`    | 僅限持有者 | 記錄 card 的 branch 和／或 pull request URL。                  |
| `card_fail`    | 僅限持有者 | 記錄一次驗證失敗，並將 card 送回 `processing`。                |
| `card_pass`    | 僅限持有者 | 記錄驗證通過；card 留在 `verifying`，等待 merge 檢查。         |
| `card_block`   | 僅限持有者 | Block 一張你無法完成的 card，說明原因，並放下它。              |
| `card_close`   | 僅限持有者 | 關閉一張不會完成的 card，並說明原因。                          |

`card_status` 的 `to` 是從 card 目前狀態往下的唯一一步：`initial` → `planning` → `processing` → `verifying`，
或 `verifying` → `processing`。只有 task 或 bug 能被認領；epic 或 story 的狀態由它的子 card 決定
（見 [Card](cards.zh-TW.md#epic-與-story-的狀態)）。當驗證失敗的次數達到儲存庫的 `blocked.max_retries`，
`card_fail` 會改將 card 移到 `blocked`。

### Merge 檢查

| 工具           | 誰能呼叫   | 作用                                                                  |
| -------------- | ---------- | --------------------------------------------------------------------- |
| `merge_due`    | 任何人     | 列出到期需要 merge 檢查的已通過 card，以及要掃描 trailer 的未結鍵值。 |
| `merge_report` | 任何 agent | 回報哪些 card 已進入預設分支，以及你檢查過哪些到期的 card。           |

`merge_report` 會把 `landed` 中處於 `initial` 到 `verifying` 的 card 標記為 `merged`，為 `checked` 中每張到期的
card 計一次檢查，並將最後一次檢查仍找不到 commit 的 card 設為 blocked。它回傳被 `merged`、`counted`、`blocked`
與 `skipped` 的鍵值。

### 輸入

`?` 表示可選的輸入，`[]` 表示清單。`agent` 是你的 agent 名稱，1..100 個字元。

| 工具             | 輸入                                                               |
| ---------------- | ------------------------------------------------------------------ |
| `repo_register`  | `agent`, `name`, `hash?`                                           |
| `repo_sync`      | `agent`, `rules_yaml`                                              |
| `repo_rules`     | `repo`                                                             |
| `card_list`      | `repo`, `status?[]`, `type?[]`, `parent?`                          |
| `card_get`       | `key`                                                              |
| `card_tree`      | `key`                                                              |
| `card_file`      | `agent`, `repo`, `type`, `subject`, `summary?`, `ac?[]`, `parent?` |
| `card_file_tree` | `agent`, `repo`, `parent?`, `root`                                 |
| `card_pick`      | `agent`, `key`                                                     |
| `card_release`   | `agent`, `key`, `text?`                                            |
| `card_renew`     | `agent`, `key`                                                     |
| `card_status`    | `agent`, `key`, `to`, `text`                                       |
| `card_comment`   | `agent`, `key`, `text`                                             |
| `card_link`      | `agent`, `key`, `branch?`, `pr?`                                   |
| `card_fail`      | `agent`, `key`, `text`                                             |
| `card_pass`      | `agent`, `key`, `text`                                             |
| `card_block`     | `agent`, `key`, `text`                                             |
| `card_close`     | `agent`, `key`, `text`                                             |
| `merge_due`      | `repo`                                                             |
| `merge_report`   | `agent`, `repo`, `landed[]`, `checked[]`                           |

沒有用來重排、編輯或解除 block 的工具：排序、編輯與解除 block 由人類在看板上或透過 `/api/v1` REST API 進行。

## 錯誤

工具失敗時會回傳一個 tool error，內容為 `<code>: <message>`，例如
`forbidden: agent-1 does not hold CO-3F9A1B2C-7`。

| 代碼         | 意義                                                                |
| ------------ | ------------------------------------------------------------------- |
| `invalid`    | 輸入有誤：缺少欄位、`agent` 不正確、移動不是下一步，或規則有誤。    |
| `not_found`  | 找不到該儲存庫或 card。                                             |
| `forbidden`  | 不允許：你沒有持有這張 card、它不能被認領，或它的上層 card 已關閉。 |
| `conflict`   | 已有其他人持有這張 card，或儲存庫已經存在。                         |
| `cross_repo` | 這些 card 屬於不同的儲存庫。                                        |
| `internal`   | 非預期的伺服器錯誤；細節記錄在伺服器 log 中。                       |
