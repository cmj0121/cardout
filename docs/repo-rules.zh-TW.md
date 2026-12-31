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

生效的規則，是最新預設分支上 `.cardout.yaml` 中的規則。CardOut 伺服器以 git URL 認識每個儲存庫，
並自行讀取這個檔案：

| 時機                 | 發生的事                                                                       |
| -------------------- | ------------------------------------------------------------------------------ |
| **註冊時**           | 伺服器先讀取儲存庫，再回應註冊。                                               |
| **每次 skill 執行**  | Skill 請伺服器同步（[MCP](mcp.zh-TW.md) 中的 `repo_sync`）。                   |
| **每次 merge 檢查**  | 伺服器依 merge 檢查的排程重新讀取規則。                                        |
| **在看板上重新整理** | **Repo setup** 中的 **Refresh rules**，或 `POST /api/v1/repos/:hash/refresh`。 |

伺服器讀取儲存庫的方式取決於它的 host：

| Host           | 伺服器如何讀取                                                                      |
| -------------- | ----------------------------------------------------------------------------------- |
| **github.com** | GitHub REST API。私有儲存庫需要在看板上設定 GitHub access token。                   |
| **其他 host**  | 透過 `https` 使用 `git` 執行檔，只 fetch 需要的內容到快取：不 clone、不帶任何憑證。 |

非 GitHub 的 host 需要伺服器所在的機器安裝 `git`，而且只有其中的公開儲存庫能被讀取。
每次讀取前伺服器都會解析該 host：只要它的任一位址是伺服器本機（loopback 或 unspecified）、link-local 或雲端
metadata 服務（`169.254.169.254`、`fd00:ec2::254`），或在未設定 `CARDOUT_GIT_PRIVATE=1` 時位於私有網路（見
[伺服器如何讀取你的程式碼](modes.zh-TW.md#伺服器如何讀取你的程式碼)），就以 `unsupported` 拒絕；無法解析的 host 為 `network`。
之後 `git` 只會連到檢查過的位址。
伺服器無法讀取儲存庫時，看板會將它顯示為無法讀取並附上原因，skill 則改為傳送它從預設分支讀到的
`.cardout.yaml` 內容。還沒進入預設分支的分支上的規則，尚未生效。

### 只留在本機的規則

儲存庫可以不把 `.cardout.yaml` 放上 remote，例如列在 `.gitignore` 裡。預設分支沒有 `.cardout.yaml` 時，伺服器會記錄
下來（`rulesFile: missing`），agent 可以改送它工作目錄中的那份：

| 預設分支           | 生效的規則                                                                    |
| ------------------ | ----------------------------------------------------------------------------- |
| **有檔案**         | 照舊以該檔案為準，agent 送來的內容會被忽略。                                  |
| **沒有檔案**       | 最後一個 agent 以 `repo_sync` 送出的版本（`source: agent`）；之前用預設規則。 |
| **之後 push 檔案** | 下一次讀取時改以 push 的檔案為準，不再使用 agent 的版本。                     |

merge check 讀到沒有檔案時，會沿用 agent 的規則：儲存庫仍是可讀取，規則也不會退回預設值。**Repo setup** 會顯示
生效規則的來源（`remote` 或 `agent`），若是 agent 的版本，也會顯示是哪個 agent 在何時送出。

**安全。** 在這個模式下，規則不經過 git 審查：任何能連到伺服器 MCP 端點的 agent（在 service mode 下，即持有有效
bearer token 的人）都能替換規則，包括 `verify` 指令與 `skills`，之後每一次執行都會照著做。規則必須經過審查時，
請把檔案留在儲存庫中，並讓 `/mcp` 維持在 token 保護之後。

### Home 全域預設

每個儲存庫都相同的規則，例如 `agents.parallel`、`agents.skills`、`agents.language` 或 `verify`，可以只寫一次，放在
agent 所在機器（不是 CardOut 伺服器）home 目錄的全域預設檔：`~/.cardout.yaml`，沒有時用 `~/.cardout.yml`。兩個都存在時，
skill 使用 `~/.cardout.yaml` 並說明 `.yml` 那份被忽略。skill 每次 `repo_sync` 都會送出該檔案的內容（`defaults_yaml`），
各儲存庫的 `.cardout.yaml` 只需寫不同的地方：

| 層級                                       | 覆寫     |
| ------------------------------------------ | -------- |
| **內建預設**                               | 無。     |
| **Home 全域預設**（`~/.cardout.yaml`）     | 內建預設 |
| **儲存庫**（`.cardout.yaml` 或本機的版本） | 兩者     |

- **逐 key 合併。** `agents`、`merge_check` 等 map 逐層合併；`verify`、`agents.skills` 等清單整個取代，不會串接。
  [`agents.steps`](#步驟) 的每個步驟也是一個整體：儲存庫檔案設定了某個步驟，就取代 home 檔案中的整個步驟。
- **整份取代。** 儲存庫檔案的頂層寫 `inherit: false` 時，完全不使用 home 全域預設：只套用內建預設與該檔案。
- **格式。** Home 檔案是不含 `repo` 與 `inherit` 的 `.cardout.yaml` v1。無效時回 `invalid`，指出檔案（`defaults_yaml`）
  與 key，規則不會改變。
- **每個儲存庫一份。** 看板保存最後一次 `repo_sync` 送來的預設，merge check 時也會套用。沒帶 `defaults_yaml` 的
  sync（沒有 home 檔案，或舊版 skill）會清除它們，規則就回到只有儲存庫的版本。
- **來源。** `repo_sync`（有送 `defaults_yaml` 時）與 **Repo setup** 會顯示每個生效 key 的來源：`built-in`、`home` 或
  `repo`。**Repo setup** 也會顯示送出 home 全域預設的 agent。

Home 全域預設與[只留在本機的規則](#只留在本機的規則)有相同的安全考量：任何能連到伺服器 MCP 端點的 agent 都能送出，
只有寫了 `inherit: false` 的儲存庫不受影響。

## 規則涵蓋的範圍

| 規則                         | 決定的事                                                                            |
| ---------------------------- | ----------------------------------------------------------------------------------- |
| **儲存庫 hash**              | 每個 card 鍵值中的 8 個十六進位字元，例如 `CO-3F9A1B2C-42` 中的 `3F9A1B2C`。        |
| **預設分支**                 | card 的 commit 必須進入哪個分支，card 才算 `merged`。                               |
| **Commit trailer**           | commit 如何註明它交付的是哪張 card。                                                |
| **驗證**                     | card 在 `verifying` 時，除了 acceptance criteria 之外還必須通過的檢查。             |
| **重試上限**                 | 驗證可以失敗幾次，超過就將 card 設為 `blocked`。                                    |
| **缺少 acceptance criteria** | 沒有 acceptance criteria 的 card 是否由第一個認領它的 agent 設為 `blocked`。        |
| **處理期限**                 | 持有者持有已認領的 card 而不採取行動，最多能持續多久，認領才會被清除。              |
| **Merge 檢查間隔**           | 對通過驗證的 card，伺服器兩次 merge 檢查之間的最短間隔，例如 15 分鐘。              |
| **Merge 檢查上限**           | 已通過的 card 最多能有幾次 merge 檢查，之後就設為 `blocked`，例如 5 次。            |
| **搜尋引擎可見度**           | 搜尋引擎是否可以索引這個儲存庫的公開入口頁面。預設為私有。                          |
| **平行 agent**               | 最多能有幾個 sub-agent 同時處理 card，例如 3 個。一次執行可以用得更少。             |
| **自動 merge**               | card 通過驗證後，agent 是自行 merge 它的 pull request，還是留著等人。               |
| **自動佇列**                 | `auto` 接手哪些已排入佇列的 card：只有人的（`human`），或也包含 agent 的（`any`）。 |
| **Card 語言**                | agent 撰寫 card 內容與留言所用的語言，例如 `zh-TW`。預設不設定。                    |
| **必用 skill**               | 每個 sub-agent 處理 card 時依序呼叫的 skill。預設沒有。                             |
| **步驟**                     | 由哪個 agent、哪個 model 規劃、實作與驗證 card，以及各自必須執行的 skill。          |
| **GitHub issue 同步**        | CardOut 會在儲存庫的 GitHub issue 寫入什麼。預設只寫入已連結的 issue。              |

儲存庫 hash 由伺服器在儲存庫註冊時產生，永不變更。缺少必要 acceptance criteria 的 card 會在開始工作前就被設為 `blocked`。
處理期限到期時，card 保持原本的狀態，它適用的任何 agent 都能再次認領它。
人類將 card 移出 `blocked` 時，merge 檢查次數會重新計算。

Card 鍵值請見 [Card](cards.zh-TW.md)；這些規則如何影響 card 的路徑，請見[生命週期](lifecycle.zh-TW.md)。

## 檔案格式

`.cardout.yaml` 是 YAML，版本 1。只有 `version` 是必填；其他每個鍵都有預設值：

```yaml
version: 1
inherit: true
repo:
  name: me/demo
git:
  default_branch: main
  trailer: Cardout
verify:
  - make test
blocked:
  max_retries: 3
  max_review_rounds: 3
  on_missing_ac: true
handle_time: 30m
merge_check:
  interval: 15m
  limit: 5
seo:
  visibility: private
agents:
  parallel: 3
  auto_merge: false
  merge_method: merge
  auto_queued_by: human
github:
  issue_sync: linked
```

| 鍵                           | 預設值    | 可接受的值                                                              |
| ---------------------------- | --------- | ----------------------------------------------------------------------- |
| `version`                    | 必填      | `1`。                                                                   |
| `inherit`                    | `true`    | `false`：完全不套用 home 全域預設。                                     |
| `repo.hash`                  | 無        | 舊版鍵，會被忽略：hash 由看板依 git URL 產生。                          |
| `repo.name`                  | 不變      | 1..200 個字元。有填寫時，會更新看板上的儲存庫名稱。                     |
| `git.default_branch`         | `main`    | git 分支名稱：1..200 個 `A-Za-z0-9._/-`，不含 `..`。                    |
| `git.trailer`                | `Cardout` | 1..64 個 `A-Z`、`a-z`、`0-9` 與 `-`。                                   |
| `verify`                     | 無        | 最多 20 個指令，每個 1..1000 個字元。                                   |
| `blocked.max_retries`        | `3`       | card 被設為 `blocked` 前允許的驗證失敗次數，1..20。                     |
| `blocked.max_review_rounds`  | `3`       | card 被設為 `blocked` 前允許的 PR 退件（Request changes）次數，1..20。  |
| `blocked.on_missing_ac`      | `true`    | `true` 或 `false`。                                                     |
| `handle_time`                | `30m`     | 以整數分鐘表示的時間長度，從 `5m` 到 `24h`。                            |
| `merge_check.interval`       | `15m`     | 以整數分鐘表示的時間長度，從 `1m` 到 `24h`。                            |
| `merge_check.limit`          | `5`       | merge 檢查次數，1..100。                                                |
| `seo.visibility`             | `private` | `public` 或 `private`。                                                 |
| `agents.parallel`            | `3`       | 同時處理 card 的 sub-agent 數量，1..8。                                 |
| `agents.auto_merge`          | `false`   | `true` 或 `false`。                                                     |
| `agents.merge_method`        | `merge`   | `merge`、`rebase` 或 `squash`。                                         |
| `agents.auto_queued_by`      | `human`   | `human` 或 `any`。                                                      |
| `agents.language`            | 無        | BCP 47 語言標籤，例如 `en`、`ja` 或 `zh-TW`。                           |
| `agents.skills`              | 無        | 最多 20 個 skill 名稱，例如 `wisdom:code`。                             |
| `agents.steps.<step>`        | 無        | `<step>` 為 `plan`、`process` 或 `verify`；見[步驟](#步驟)。            |
| `agents.steps.<step>.agent`  | 不限      | agent 名稱的前綴：字母開頭，其後為字母、數字與 `-`，最多 40 個字元。    |
| `agents.steps.<step>.model`  | 不限      | 字母或數字開頭，其後為字母、數字與 `. _ : / @ [ ] -`，最多 100 個字元。 |
| `agents.steps.<step>.skills` | 無        | 與 `agents.skills` 相同；`[]` 表示不需要任何 skill。                    |
| `github.issue_sync`          | `linked`  | `off`、`linked` 或 `all`；見 [GitHub issue 同步](#github-issue-同步)。  |

交付 card 的 commit 帶有 trailer `<trailer>: <key>`，例如 `Cardout: CO-3F9A1B2C-42`。時間長度寫成 `45m` 或
`1h30m` 這樣的形式。

儲存庫 hash 存在看板上，而不是儲存庫裡：伺服器在儲存庫註冊時依 git URL 產生它，而這個檔案屬於哪個儲存庫，
只由 URL 決定。沒有人需要把 hash 寫入 `.cardout.yaml`。仍帶有 `repo.hash` 的舊檔案照常讀取，該鍵會被忽略。

伺服器以嚴格方式讀取這個檔案（最多 64 KiB）：未知的鍵或超出範圍的值都會以 `invalid` 拒絕，
生效中的規則維持不變。沒有 `.cardout.yaml` 的儲存庫使用預設值。新的處理期限會立即生效，已被認領的 card 也一樣。

不是有效 UTF-8 的檔案同樣以 `invalid` 拒絕，解析代價過高的檔案也是：超過 500 個 YAML token（每個鍵、值、括號、
`-`、冒號與逗號各算一個，註解不計）、超過 10 個 alias（`*name`）、連續超過 100 行空白行，或很長的行中有數千個 tab 或 `<`。
設定了所有鍵的檔案仍遠低於這些上限；過深的巢狀結構則會超過。

## 引用 issue

連結 GitHub issue 的 card（`issue` 有值），不論是從 issue 匯入，或 issue 是[為 card 建立的](#github-issue-同步)，都會從兩邊
互相引用。它的每個 commit 在同一個 trailer 區塊另帶
`Refs: #<number>`；issue 在其他儲存庫時寫成 `Refs: <owner>/<repo>#<number>`。它的 pull request 內文列出 card
鍵值並連結 issue，讓 GitHub 在 issue 上顯示這些 commit 與 pull request。冒號不能省略：區塊中一行沒有冒號的
`Refs #12` 不是 trailer，git 便完全讀不到該區塊的 trailer。merge check 仍只找 `<trailer>: <key>`；`Refs:` 不影響
card 何時成為 `merged`。沒有 issue 或仍在等待建立 issue（`issuePending`）的 card 只帶
原本的 trailer。

```text
feat(api): retry failed webhooks

Retry a failed delivery three times before giving up.

Refs: #12
Cardout: CO-3F9A1B2C-42
```

## GitHub issue 同步

`github.issue_sync` 決定 CardOut 會在 `github.com` 儲存庫的 GitHub issue 寫入什麼：

```yaml
github:
  issue_sync: all
```

| 值               | 伺服器寫入 GitHub 的內容                                                         |
| ---------------- | -------------------------------------------------------------------------------- |
| `off`            | 不寫入任何東西。                                                                 |
| `linked`（預設） | 已連結 issue 的 card，把留言、回覆與結束（`merged` 或 `closed`）寫入它的 issue。 |
| `all`            | 與 `linked` 相同，另外為每張新建立的 card 建立一個 issue，並把 card 連結到它。   |

其他值會以 `invalid` 拒絕。沒有這個鍵的儲存庫維持 `linked`，因此升級不會改變任何事。同步是單向的：issue 上的任何變更都不會
改變 card。不論哪個模式，都可以[匯入 issue](api.zh-TW.md#github-issue)。

**開啟 `all` 之前：**

- **它會公開 card 的內容。** Issue 會包含 card 的 subject、summary 與 acceptance criteria，以及它的鍵值與類型，之後的留言
  也會寫上去。在公開儲存庫中任何人都讀得到，所以請不要把不能公開的內容寫進它的 card。
- **Token 需要 issue 的寫入權限**：不論用的是儲存庫自己的 token、借用的登入，還是 GitHub App。
- **先升級每一台會讀這個檔案的伺服器。** 較舊的版本會拒絕帶有這個鍵的檔案（見
  [退回版本 43 之前的版本](modes.zh-TW.md#儲存)）。

**哪些 card 會有 issue。** `all` 生效期間，在看板上、以 API 或由 agent 建立的每張 card，包括 epic 與 story。既有的 card 不會
補建；轉換時用來包住其他 card 的新 card、從 issue 匯入的 card（它已經有 issue），以及由看板或 workspace 匯入帶進來的 card，
也都不會建立 issue。

**Issue 只建立一次。** 它在背景依 card 當時的內容寫成，之後再編輯 card 也不會改變它。過長的內容會被截斷，issue 會註明
全文在 card 上。Issue 建立之前，card 的 **GitHub issue** 欄位顯示「等待建立」。建立的速度、失敗與重試見
[建立 issue](api.zh-TW.md#建立-issue)。

**變更模式。** 模式為 `off` 期間 card 上發生的事永遠不會送出，離開 `off` 之後也不會補送。離開 `all` 會放棄仍在等待 issue 的
card：它們不會有 issue，之後再開啟 `all` 也一樣。已經建立的 issue 仍保持連結。

**誰能開啟 `all`。** 只有預設分支上的 `.cardout.yaml`，並在伺服器讀取之後生效。從預設分支移除這個鍵或整個檔案，下一次讀取時
`all` 就會結束。來自其他地方的 `all` 一律視為 `linked`：

- **Home 全域預設。** [Home 全域預設](#home-全域預設)中的 `all` 永遠不會生效。
- **Agent 的版本。** 因預設分支上沒有檔案（[只留在本機](#只留在本機的規則)），或伺服器讀不到儲存庫，而由 agent 送出的內容，都
  不能開啟 `all`。伺服器讀不到儲存庫期間，它可以維持已生效的 `all`；一旦讀取後確認預設分支上沒有檔案，模式就會退回 `linked`。
- **匯入的看板。** 看板或 workspace 匯入會把 `all` 存成 `linked`，直到伺服器下一次讀取預設分支上的檔案。

## 自動 merge

`agents.auto_merge: false`（預設值）時，agent 會讓通過的 pull request 保持開啟，交由人類審查並 merge。
開啟它，就能讓 agent 自行讓成果落地：

```yaml
agents:
  auto_merge: true
```

之後 card 在以預設分支為基底的分支上通過驗證時，agent 會自行 merge 它的 pull request，merge 檢查再將 card 標記為
`merged`。疊在另一張 card 尚未落地的分支上的 card，仍會等它的基底先落地。改到 `.cardout.yaml` 或 `.cardout.yml`
的 pull request 一律等人處理（見[規則變更等人審](lifecycle.zh-TW.md#規則變更等人審)）。沒有這個鍵的儲存庫維持預設值，
因此在你主動開啟之前，升級不會改變任何事。

## Merge 方式

`agents.merge_method` 決定 agent 用哪種方式把 pull request 合併進預設分支。伺服器以 `mergeMethod` 回傳它，agent 依此
選擇對應的 `gh pr merge` 參數：

| 值              | 落在預設分支上的結果                            | 指令                       |
| --------------- | ----------------------------------------------- | -------------------------- |
| `merge`（預設） | 一個 merge commit（不 fast-forward）            | `gh pr merge <n> --merge`  |
| `rebase`        | 把 branch 的 commit 重放上去，不留 merge commit | `gh pr merge <n> --rebase` |
| `squash`        | 整個 pull request 壓成一個 commit               | `gh pr merge <n> --squash` |

```yaml
agents:
  merge_method: squash
```

它只決定 pull request 怎麼合併。Agent 仍可為了解決衝突或 restack，把 card 自己的 branch rebase 到它的基底上；絕不改寫
預設分支。Merge commit 與 rebase 會保留每個 commit 原本寫的 trailer。Squash 會寫出新的 commit 訊息，GitHub 預設以
pull request 標題與 commit 清單填入，因此 agent 自己設定訊息（`--subject` 與 `--body`），讓它以 `<trailer>: <key>`
那一行結尾，連結 issue 時再加上 `Refs:` 那一行。之後 merge 檢查就像其他合併方式一樣找得到 trailer。沒有這個鍵的
儲存庫維持 `merge`。

## 自動佇列

`agents.auto_queued_by` 決定 `/cardout auto` 接手哪些已排入佇列的 card。伺服器以 `autoQueuedBy` 回傳它，
`auto` 把這個值當作 `queued_by` 傳給 `card_wait`。

- `human`（預設）：只接手最後一筆 `queue` 事件由人進行的 card。agent 排入佇列的 card 只會在手動 goal 經一次確認後執行。
- `any`：也接手 agent 排入佇列的 card。這些 card 在 `auto` 中不再經人確認。手動 goal 仍會要求那一次確認。

```yaml
agents:
  auto_queued_by: any
```

其他值會以 `invalid` 拒絕。沒有這個鍵的儲存庫維持 `human`，因此在你主動改為 `any` 之前，升級不會改變任何事。

## Card 語言

agent 會用它們當下使用的任何語言撰寫 card 內容，因此同一個看板可能混雜多種語言。設定一個語言，就能統一：

```yaml
agents:
  language: zh-TW
```

值是 BCP 47 語言標籤，例如 `en`、`ja`、`pt-BR` 或 `zh-TW`；伺服器儲存它的標準形式，所以 `zh-tw` 會讀成 `zh-TW`，
其他寫法（例如 `zh_TW` 或 `Chinese`）都會以 `invalid` 拒絕。之後 skill 會讓每個 agent（coordinator 與每個
sub-agent）都用這個語言撰寫 card 的 subject、summary、acceptance criteria 與留言。程式碼、識別字、檔案路徑、指令、
card 鍵值與 commit trailer 保持原樣。看板上的 **Repo setup** 會在 **Card language** 下顯示這個語言。沒有這個鍵時，
agent 照舊使用對話的語言。

## 必用 skill

每個 agent 處理 card 的方式各不相同。列出 skill，就能讓每張 card 都經過同樣的 skill：

```yaml
agents:
  skills: [wisdom:code, wisdom:review, wisdom:commit]
```

每一項是一個 skill 名稱，由 1..100 個英文字母、數字、`-`、`_`、`:` 與 `/` 組成，例如 `wisdom:code`；最多 20 個，
每個只能列一次。不是清單的值、不合格的名稱或重複的名稱，都會以 `invalid` 拒絕。沒有自己清單的[步驟](#步驟)都套用這份清單。
coordinator 會把它放進每個 sub-agent 的 brief，每個 sub-agent 在處理 card 時依列出的順序呼叫這些 skill，讓每個 skill 負責
它適合的部分，例如實作、審查或 commit，並在 card 留言中記錄它執行了哪些 skill；伺服器不檢查這些 skill。找不到某個列出的
skill 時，sub-agent 不會略過它，而是將 card 設為 blocked 並寫明缺少的 skill。
看板上的 **Repo setup** 會在 **Required skills** 下顯示這份清單。
沒有這個鍵時，agent 照舊處理 card。想為規劃、實作與驗證指定不同的 skill，或要伺服器強制執行，請用[步驟](#步驟)。

## 步驟

一張 card 會經過三個步驟，每個步驟都能指定由哪個 agent、哪個 model 處理，以及要執行哪些 skill。三個步驟可以交給
三個不同的 agent，也可以在不同的電腦上：

| 步驟      | card 處於                                                                         |
| --------- | --------------------------------------------------------------------------------- |
| `plan`    | `queued` 或 `planning`，包括[空目標](cards.zh-TW.md#規劃空目標)。                 |
| `process` | `processing`。                                                                    |
| `verify`  | `verifying`，直到通過為止；epic 與 story 的目標驗收也算。合併成果不屬於任何步驟。 |

```yaml
agents:
  steps:
    plan:
      model: opus
      skills: [wisdom:architecture]
    process:
      model: sonnet
      skills: [wisdom:code, wisdom:commit]
    verify:
      agent: codex
      skills: [wisdom:review, wisdom:test]
```

**設定之前。** 請先把每台會讀這個檔案的伺服器升級到認得這個鍵的版本，較舊的版本會拒絕整個檔案（見
[退回版本 42 之前的版本](modes.zh-TW.md#儲存)）。接著更新每個 agent 的 CardOut skill。較舊的 skill 不會回報它執行了哪些
skill，card 就離不開列有 skill 的步驟；它也不會料到 card 會轉交給別人。請只指定你有在執行的 agent：指定的 agent 沒有在執行
時，card 會一直等待（見[處理方式](agents.zh-TW.md#card-等待的-agent-沒有在執行時)）。

每個鍵都可以省略。card 處於某個步驟時，只有名稱以 `agent` 開頭（不分大小寫）、`model` 也[相符](mcp.zh-TW.md#輸入)的
agent 會收到它，也才能認領它。card 進入由別人負責的步驟時，持有者的認領就此結束，下一個 agent 會透過 `card_wait`
找到它。`skills` 依序列出 card 離開這個步驟前要執行的 skill；agent 沒有全部回報之前，伺服器不讓 card 離開。回報只是
agent 的說法，不能證明 skill 真的執行過。呼叫方式與錯誤訊息見 [MCP](mcp.zh-TW.md#步驟)。

card 也可以有自己的步驟設定（[MCP](mcp.zh-TW.md#建立-card) 與 [API](api.zh-TW.md#card) 的 `steps`）。每個步驟由誰認領，
取決於下列設定中第一個寫了 agent 或 model 的；兩者都以它為準，它沒寫的那一項就是不限：

1. card 自己對這個步驟的設定。
2. card 自己的 [agent 與 model](cards.zh-TW.md#agent-與-model)，適用於所有步驟。
3. 儲存庫對這個步驟的設定。

skill 則另外決定：

1. card 自己對這個步驟列出的清單，`[]` 也算。
2. 儲存庫對這個步驟列出的清單，`[]` 也算。這份清單是為寫程式挑選的，所以不套用於 epic 與 story；它也是為儲存庫指定的
   agent 所在的電腦挑選的，所以由 card 自己決定誰來處理、而 agent 與儲存庫指定的不同時，也不套用。
3. `agents.skills`，伺服器不會強制執行。

撰寫檔案時請注意：

- **步驟要寫成區塊形式**，如上例。在大括號裡，沒加引號又帶冒號的名稱會被當成 map 而遭拒：
  `verify: {skills: [wisdom:review]}` 會回 `invalid`，`verify: {skills: ["wisdom:review"]}` 則沒問題。
- **[Home 檔案](#home-全域預設)**也能設定步驟。儲存庫檔案裡的空步驟 `verify: {}` 視為有設定：它會取消 home 檔案的
  這個步驟，而且不以其他設定取代。只寫 `verify:` 則等於沒有設定。
- **不合格的值**會以 `invalid` 拒絕，並指出是哪個鍵，例如
  `agents.steps.plan.skills lists wisdom:code twice`。

沒有 `agents.steps` 的儲存庫，以及沒有 `steps` 的 card，運作方式都和以前一樣。

## 搜尋引擎

`seo.visibility: public` 讓搜尋引擎找得到這個儲存庫。伺服器會把它的入口頁面 `/w/<slug>/r/<HASH>`
（`<slug>` 是儲存庫所屬 workspace 的 slug，預設 workspace 為 `default`）列入 `robots.txt`、`sitemap.xml` 與
`sitemap.txt`，並提供這個頁面：只有儲存庫名稱與各狀態的 card 數量。舊的 `/r/<HASH>` 以 `301` 轉址到新網址。
`private`（預設值）的儲存庫不會出現在這三個檔案中，兩個路徑都回應 `404`。
沒有任何公開儲存庫時，`robots.txt` 禁止索引所有路徑。

只有預設分支上的 `.cardout.yaml` 能讓儲存庫公開，並在伺服器讀取之後生效。從預設分支移除這個鍵或整個檔案，下一次讀取時
儲存庫就會變回 `private`。[Home 全域預設](#home-全域預設)中的 `public` 永遠不會生效；agent 送出的內容（[只留在本機](#只留在本機的規則)）
中的 `public`，只能在伺服器讀不到儲存庫期間維持已公開的狀態。

`private` 不是存取控制：能連上伺服器 API 的人都看得到每個儲存庫。
要讓搜尋引擎連得到伺服器，請見[公開模式](modes.zh-TW.md#公開模式)。

## 設定儲存庫

設定儲存庫的方式是註冊它的 git URL：在看板上（**Repo setup** → **Add repository** → **Manual**），
或請 agent 為這個儲存庫設定 CardOut：

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/repos -d '{"url":"https://github.com/me/demo"}'
```

URL 可以是 `https://`、`ssh://` 或 `git@host:owner/repo`；本機路徑與 `file://` 會被拒絕，
伺服器會以 `https://<host>/<path>` 的形式儲存它。看板上已有的 URL 會回應 `conflict`，並指出它的 hash。
伺服器產生儲存庫 hash 並讀取儲存庫，從此以後，這個儲存庫的每張 card 都帶著這個 hash，無論在哪個 clone、哪台電腦上。

私有的 GitHub 儲存庫需要 GitHub access token（能讀取儲存庫內容的 personal access token；要用
[issue 同步](#github-issue-同步)時還要能寫入 issue）。
可以在註冊時輸入，或之後在 **Repo setup** 中設定。伺服器以 `CARDOUT_SECRET` 加密儲存它
（見[模式](modes.zh-TW.md#憑證)），看板只顯示是否已設定。只有 `github.com` 接受 token。

想要擁有自己 card 的 fork 會註冊自己的 URL、取得自己的儲存庫 hash，因此它的 card 永遠不會與原儲存庫的 card 衝突。

## 規劃中：從看板修改規則

目前看板的 **Repo setup** 以唯讀方式顯示生效中的規則；要修改規則，請編輯 `.cardout.yaml` 並讓它進入預設分支。
從看板修改規則仍在規劃中，尚未實作。由於預設分支上的檔案才是權威來源，在看板上修改的規則不會直接生效：
它會被 commit 到 `.cardout.yaml`，等該 commit 進入預設分支後才套用。
