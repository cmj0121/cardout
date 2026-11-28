# 儲存庫規則

[English](repo-rules.md) | 繁體中文

本文件以英文版 repo-rules.md 為準。

每個與 CardOut 協作的儲存庫都有自己的規則：它的 card 如何識別、它的工作如何驗證，以及 agent 何時必須停下、
把 card 交給人類。這些規則存放在儲存庫本身的一個檔案中：`.cardout.yaml`。

## 規則與程式碼放在一起

`.cardout.yaml` 是儲存庫規則的權威來源。把它放在儲存庫中，規則就擁有程式碼本來就有的特性：

| 特性       | 意義                                              |
| ---------- | ------------------------------------------------- |
| **有版本** | 每一次規則變更都是一個 commit，記錄作者與原因。   |
| **可審查** | 規則變更可以和其他變更一樣經過審查。              |
| **可共享** | 每個 clone 儲存庫的人或 agent，都遵循同一套規則。 |
| **可攜帶** | 儲存庫搬到哪裡，規則與 card 的身分就跟到哪裡。    |

## 哪些規則生效

生效的規則，是最新預設分支上 `.cardout.yaml` 中的規則。CardOut skill 每次執行時，
都會從最新的預設分支讀取這個檔案，CardOut 伺服器再依據 skill 讀到的內容，更新自己保存的那份規則。

| 角色               | 做的事                                                        |
| ------------------ | ------------------------------------------------------------- |
| **CardOut skill**  | 從最新的預設分支讀取 `.cardout.yaml`。只有 skill 會讀取 git。 |
| **CardOut 伺服器** | 保存一份規則，並依據 skill 讀到的內容更新它。                 |

CardOut 伺服器從不接觸儲存庫。還沒進入預設分支的分支上的規則，尚未生效。

## 規則涵蓋的範圍

| 規則                         | 決定的事                                                                     |
| ---------------------------- | ---------------------------------------------------------------------------- |
| **儲存庫 hash**              | 每個 card 鍵值中的 8 個十六進位字元，例如 `CO-3F9A1B2C-42` 中的 `3F9A1B2C`。 |
| **預設分支**                 | card 的 commit 必須進入哪個分支，card 才算 `merged`。                        |
| **Commit trailer**           | commit 如何註明它交付的是哪張 card。                                         |
| **驗證**                     | card 在 `verifying` 時，除了 acceptance criteria 之外還必須通過的檢查。      |
| **重試上限**                 | 驗證可以失敗幾次，超過就將 card 設為 `blocked`。                             |
| **缺少 acceptance criteria** | 沒有 acceptance criteria 的 card 是否由第一個認領它的 agent 設為 `blocked`。 |
| **處理期限**                 | 持有者持有已認領的 card 而不採取行動，最多能持續多久，認領才會被清除。       |
| **Merge 檢查間隔**           | 對通過驗證的 card，兩次 merge 檢查之間的最短間隔，例如 15 分鐘。             |
| **Merge 檢查上限**           | 已通過的 card 最多能有幾次 merge 檢查，之後就設為 `blocked`，例如 5 次。     |
| **搜尋引擎可見度**           | 搜尋引擎是否可以索引這個儲存庫的公開入口頁面。預設為私有。                   |

儲存庫 hash 只產生一次、永不變更。缺少必要 acceptance criteria 的 card 會在開始工作前就被設為 `blocked`。
處理期限到期時，card 保持原本的狀態，任何 agent 都能再次認領它。
人類將 card 移出 `blocked` 時，merge 檢查次數會重新計算。

Card 鍵值請見 [Card](cards.zh-TW.md)；這些規則如何影響 card 的路徑，請見[生命週期](lifecycle.zh-TW.md)。

## 檔案格式

`.cardout.yaml` 是 YAML，版本 1。只有 `version` 與 `repo.hash` 是必填；其他每個鍵都有預設值：

```yaml
version: 1
repo:
  hash: 3F9A1B2C
  name: me/demo
git:
  default_branch: main
  trailer: Cardout
verify:
  - make test
blocked:
  max_retries: 3
  on_missing_ac: true
handle_time: 30m
merge_check:
  interval: 15m
  limit: 5
seo:
  visibility: private
```

| 鍵                      | 預設值    | 可接受的值                                          |
| ----------------------- | --------- | --------------------------------------------------- |
| `version`               | 必填      | `1`。                                               |
| `repo.hash`             | 必填      | 已註冊儲存庫的 8 個十六進位字元；讀取時轉為大寫。   |
| `repo.name`             | 不變      | 1..200 個字元。有填寫時，會更新看板上的儲存庫名稱。 |
| `git.default_branch`    | `main`    | 1..200 個字元，不含空白。                           |
| `git.trailer`           | `Cardout` | 1..64 個 `A-Z`、`a-z`、`0-9` 與 `-`。               |
| `verify`                | 無        | 最多 20 個指令，每個 1..1000 個字元。               |
| `blocked.max_retries`   | `3`       | card 被設為 `blocked` 前允許的驗證失敗次數，1..20。 |
| `blocked.on_missing_ac` | `true`    | `true` 或 `false`。                                 |
| `handle_time`           | `30m`     | 以整數分鐘表示的時間長度，從 `5m` 到 `24h`。        |
| `merge_check.interval`  | `15m`     | 以整數分鐘表示的時間長度，從 `1m` 到 `24h`。        |
| `merge_check.limit`     | `5`       | merge 檢查次數，1..100。                            |
| `seo.visibility`        | `private` | `public` 或 `private`。                             |

交付 card 的 commit 帶有 trailer `<trailer>: <key>`，例如 `Cardout: CO-3F9A1B2C-42`。時間長度寫成 `45m` 或
`1h30m` 這樣的形式。

Skill 會把檔案內容（最多 64 KiB）傳給伺服器（[MCP](mcp.zh-TW.md) 中的 `repo_sync`）。伺服器以嚴格方式讀取：
未知的鍵、超出範圍的值，或尚未註冊的 hash，都會以 `invalid` 或 `not_found` 拒絕，生效中的規則維持不變。
從未同步過的儲存庫使用預設值。新的處理期限會立即生效，已被認領的 card 也一樣。

## 搜尋引擎

`seo.visibility: public` 讓搜尋引擎找得到這個儲存庫。伺服器會把它的入口頁面 `/r/<HASH>` 列入
`robots.txt`、`sitemap.xml` 與 `sitemap.txt`，並提供這個頁面：只有儲存庫名稱與各狀態的 card 數量。
`private`（預設值）的儲存庫不會出現在這三個檔案中，它的入口頁面回應 `404`。
沒有任何公開儲存庫時，`robots.txt` 禁止索引所有路徑。

和其他規則一樣，只有預設分支上的檔案改變、且 skill 同步之後，可見度才會改變。
`private` 不是存取控制：能連上伺服器 API 的人都看得到每個儲存庫。
要讓搜尋引擎連得到伺服器，請見[公開模式](modes.zh-TW.md#公開模式)。

## 設定儲存庫

儲存庫第一次設定 CardOut 時，skill 會建立 `.cardout.yaml`，產生一個新的儲存庫 hash 並填入合理的預設值，
然後 commit。這個設定 commit 進入預設分支之後，儲存庫 hash 與規則就開始生效。
從此以後，這個儲存庫的每張 card 都帶著這個 hash，無論在哪個 clone、哪台電腦上。

想要擁有自己 card 的 fork 會取得新的儲存庫 hash，因此它的 card 永遠不會與原儲存庫的 card 衝突。

## 從看板修改規則

目前看板的 **Repo setup** 以唯讀方式顯示已同步的規則；要修改規則，請編輯 `.cardout.yaml` 並讓它進入預設分支。
從看板修改規則之後才會推出，運作方式如下。

規則也可以在網頁看板上修改。由於預設分支上的檔案才是權威來源，在看板上做的修改不會直接生效，
而是先經過儲存庫：

```text
┌───────────┐  edit  ┌──────────────┐  read by  ┌───────────────┐  commits  ┌───────────────┐  lands  ┌────────────────┐
│ Web board │ ─────> │ Pending rule │ ────────> │ CardOut skill │ ────────> │ .cardout.yaml │ ──────> │ Default branch │
└───────────┘        └──────────────┘           └───────────────┘           └───────────────┘         └────────────────┘
```

1. **修改。** 人類在看板上修改一條規則，看板將它顯示為待套用。
2. **Commit。** Skill 下次在儲存庫中執行時，會把待套用的變更寫入 `.cardout.yaml` 並 commit。
   這條規則仍是待套用。
3. **進入預設分支。** 帶有這項變更的 commit 進入預設分支。
4. **套用。** Skill 下次執行時，會從最新的預設分支讀取這個檔案，CardOut 伺服器更新自己保存的那份規則，
   看板便將這條規則顯示為已套用。

看板與儲存庫不會長時間不一致：看板負責提議，預設分支負責決定。
