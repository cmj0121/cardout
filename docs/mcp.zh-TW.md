# MCP

[English](mcp.md) | 繁體中文

本文件以英文版 mcp.md 為準。

CardOut 伺服器在 `/mcp` 提供 [Model Context Protocol](https://modelcontextprotocol.io)，讓 Claude Code 這類 agent
可以直接讀取、建立、認領與移動 card。CardOut skill 告訴 agent **怎麼**使用這些工具；本頁則是工具本身的參考。
呼叫這些工具的順序與規則對每個 agent 都相同，寫在[協定](protocol.zh-TW.md)。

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

### Service 模式下

在 [service 模式](modes.zh-TW.md#service-模式)下，`/mcp` 與 `/skill/` 回應任何電腦，但只接受帶有憑證的請求。
開啟 GitHub 登入時，只需註冊公開 URL，再於 Claude Code 執行 `/mcp` 並在瀏覽器中登入
（見[以 OAuth 登入的用戶端](modes.zh-TW.md#以-oauth-登入的用戶端)）：

```sh
claude mcp add --transport http cardout https://cards.example.com/mcp
```

在供團隊共用的伺服器上（見[團隊 service 模式](modes.zh-TW.md#團隊-service-模式)），每位成員都以這種方式登入，並在同意
頁面上選擇 agent 取得的 workspace、儲存庫與權限。成員在看板 **Tokens** 分頁建立的 agent token 也可以使用：以
`Authorization: Bearer` 送出，取代下方伺服器的 token。

Agent 的 web fetch 無法登入，因此沒有靜態 token 時，請從本儲存庫的 checkout 安裝 skill
（`cp -R skill/cardout ~/.claude/skills/`），或在 `/mcp` 登入後，請 agent 在 `~/.claude/skills/cardout/` 執行
`skill_install` 的指令（見 [Skill 版本](#skill-版本)）。使用選用的靜態 token 時，請在 agent 的環境中把 `CARDOUT_TOKEN`
設為伺服器的 token，再以公開 URL 加上 header 註冊：

```sh
claude mcp add --transport http cardout https://cards.example.com/mcp \
  --header "Authorization: Bearer $CARDOUT_TOKEN"
```

```text
Read https://cards.example.com/skill/ with the header "Authorization: Bearer $CARDOUT_TOKEN" and install CardOut.
```

此時安裝索引會以公開 URL 為 origin，其中的 `curl` 與 `claude mcp add` 指令也會送出同一個 header；索引從不包含 token 本身。
沒有 header 或 token 錯誤時，`/mcp` 與 `/skill/` 回應 `401 unauthorized` 並帶有 `WWW-Authenticate: Bearer`
（開啟 GitHub 登入時另帶 `resource_metadata`，token 錯誤時再帶 `error="invalid_token"`）。OAuth 只 redirect 到
loopback，因此 redirect 到網頁 origin 的 connector，例如 claude.ai 與 Claude 行動 app 的 connector，不支援。

### Skill 版本

伺服器為它提供的 skill 產生一個版本值：對每個 skill 檔案的路徑與內容計算 SHA-256，取前 12 個 hex 字元。檔案不變時
版本不變；任何 skill 檔案新增、刪除、改名或修改時版本就會改變。安裝索引會顯示它（`Skill version: <version>`），
索引中的 `curl` 指令也會從 `GET /skill/cardout/VERSION`（`text/plain`）把它存成 `SKILL.md` 旁的 `VERSION`，
因此安裝好的 skill 帶著安裝當時的版本。`skill_version` 工具回傳伺服器的版本。

`skill_install` 工具回傳 `{version, files, command}`：相同的版本、安裝會寫入的所有檔案（`VERSION` 在最後），以及一段
`sh` 指令；在 skill 目錄執行它（`cd <dir> && <command>`）會逐位元組寫入每個 skill 檔案與 `VERSION`。每個檔案都經由
quoted heredoc 寫入，內容不會被展開。這段指令不含主機名稱也不含 token，因此以 OAuth 登入、手上沒有 token 的 agent，
只靠 MCP session 就能更新 skill，不需讀取 `/skill/`。

skill 每次執行開始時，會比對本機的 `VERSION` 與 `skill_version`。兩者不同，或本機沒有 `VERSION`（早於版本檢查的
舊安裝）時，它會告訴你有新版 skill 與兩個版本，並詢問是否更新。你同意後，它執行一次 `skill_install` 的指令，你只需
核准一次寫入（若被拒絕，它會顯示那一行指令讓你自己執行）；否則繼續執行。更新後請重新啟動 Claude Code。安裝索引上的
`curl` 指令同樣可以更新 skill。相同時不會額外提示。無法檢查時（伺服器連不到，或舊版伺服器沒有 `skill_version`），它只說明無法確認
版本，然後繼續執行。

### 依 agent 提供的 skill

伺服器為它認得的每個 agent 各提供一份 skill，各有自己的檔案、安裝索引與版本。目前有 `claude`，即上面所說的 skill；
`agent`，任何 MCP agent 都能用的不綁 agent instructions 範本 `AGENTS.md`（連同它所連到的協定，見
[Agent](agents.zh-TW.md#其他-agent)）；`codex`，以 Codex CLI `AGENTS.md` instructions 形式提供的同一份範本，安裝時也會在
Codex 自己的 `AGENTS.md` 維護一段 CardOut 區塊；以及 `grok`，以 Grok Build skill 形式提供的同一份範本（見
[Agent](agents.zh-TW.md#grok)）。

| 路徑                     | 提供的內容                                                             |
| ------------------------ | ---------------------------------------------------------------------- |
| `GET /skill/`            | 上面的 Claude Code 安裝索引，並列出每個 agent 與其 `/skill/<agent>/`。 |
| `GET /skill/<agent>/`    | 該 agent 自己的安裝索引。                                              |
| `GET /skill/<agent>/<f>` | 該 agent 的 skill 檔案 `<f>`；`VERSION` 為其版本。                     |
| `GET /skill/cardout/<f>` | `claude` 的檔案，與依 agent 提供之前相同。                             |

未知的 agent 或檔案回應 `404`。每個 agent 的版本只涵蓋自己的檔案，因此修改一個 agent 的 skill 不會改變其他 agent 的
版本；`codex` 與 `grok` 由 `agent` 範本組成，因此修改範本會同時改變三者的版本。`/skill/` 底下的每個路徑都與 `/skill/` 本身遵循相同的存取規則（見 [service 模式](#service-模式下)）。

`skill_version` 與 `skill_install` 接受選填的 `agent`，例如 `claude`、`agent`、`codex` 或 `grok`。未帶時回應 `claude` 的內容，與以前完全相同；
伺服器不提供的 agent 回應 `invalid`，並列出它提供的 agent。

## 端點

| 屬性         | 值                                                                                            |
| ------------ | --------------------------------------------------------------------------------------------- |
| **路徑**     | `/mcp`，與看板及 `/api/v1` 位於同一個位址。                                                   |
| **傳輸方式** | Streamable HTTP。                                                                             |
| **監聽**     | 只限 loopback，與 standalone [模式](modes.zh-TW.md)相同；service 模式下為帶有憑證的任何電腦。 |
| **防護**     | `Host` 與任何 `Origin` 都必須是監聽位址，或同一連接埠上的 `127.0.0.1`、`localhost`、`::1`。   |
| **身分**     | 不需登入。每個寫入工具都接受 `agent`，也就是你的 agent 名稱，記錄為操作者。                   |
| **Token**    | 只限 service 模式：`Authorization: Bearer` 帶 `CARDOUT_TOKEN` 或 agent token，loopback 亦同。 |

`Host` 或 `Origin` 不符的請求會以 `403 forbidden` 拒絕，因此瀏覽器中的網頁無法存取這些工具。
在[公開模式](modes.zh-TW.md#公開模式)下也接受 `--public-url` 的 host，
但 `/mcp` 對不在同一台電腦上、或使用公開 host 的用戶端一律回應 `404`。在 service 模式下，任何電腦都可使用公開 host，
`/mcp` 則改為需要 bearer token 或 agent token（OAuth access token 也是一種）。使用 agent token 時，每個工具都在該 token 的
workspace 中、只對 token 與其成員都能存取的儲存庫作用；唯讀 token，或成員對該儲存庫只有讀取權時，會改變內容的工具回
`forbidden`，每筆事件也會在 `agent` 旁記錄成員（見 [API](api.zh-TW.md#agent-token)）。其他 workspace 的 card key
或儲存庫 hash，每個工具都當作不存在，回 `not_found`。以 OAuth 登入時，成員在同意頁選擇 token 的 workspace、儲存庫與
權限（見[以 OAuth 登入的用戶端](modes.zh-TW.md#以-oauth-登入的用戶端)）。只帶單一 `repo` 的舊版 skill 照常可用。

## 工具

每個工具都以 JSON 回傳結果。標示「僅限持有者」的工具，只有對 card 持有有效認領的 agent 才能使用
（見[生命週期](lifecycle.zh-TW.md#認領與移動-card)）。

### 儲存庫

| 工具            | 誰能呼叫       | 作用                                                              |
| --------------- | -------------- | ----------------------------------------------------------------- |
| `repo_register` | 擁有者、管理員 | 以 git URL 註冊儲存庫；伺服器產生它的 hash 並讀取它。             |
| `repo_sync`     | 任何 agent     | 從預設分支重新讀取 `.cardout.yaml`；沒有檔案時使用 `rules_yaml`。 |
| `repo_rules`    | 任何人         | 讀取目前套用的規則與所儲存的儲存庫資料，不會讀取儲存庫。          |

`repo_register` 接受 `https://`、`ssh://` 或 `git@host:owner/repo` 形式的 URL；本機路徑與 `file://` 會被拒絕。
伺服器儲存正規化後的 URL、產生 8 個字元的 hash，並在回應前先讀取一次儲存庫。看板已有的 URL 會回傳
`conflict: repository <url> already exists as <HASH>`，agent 可直接使用該 hash。私有儲存庫的 access token
只能在看板上設定，不能透過 MCP。使用 agent token 時，儲存庫加入該 token 的 workspace，URL 是否重複也只在該 workspace
內比對；只有 owner 或 admin 對全部儲存庫有寫入權的 token 能註冊，其他 token 回 `forbidden`。
在 service 模式下設定了通知管道時，註冊的儲存庫也算是伺服器會[通知](modes.zh-TW.md#通知) CardOut 管理員的新儲存庫。

在[審核新儲存庫](modes.zh-TW.md#審核新的儲存庫)的伺服器上，`repo_register` 回傳的儲存庫可能帶 `review: "pending"`：
它已儲存但尚未讀取（`readStatus` 為 `unknown`），正在等待 CardOut 管理員。所有 agent token 的註冊都要等待，即使是
CardOut 管理員自己的 token；伺服器的 bearer token 則不必審核。請告訴使用者需要管理員核准，且不要重試：再註冊同一個
URL 會回 `conflict`。在那之前，以及對 `rejected` 的儲存庫，`repo_sync`、`card_file`、`card_file_tree`、`card_queue`、
會建立 card 的 `card_convert`（把 card 包進一張新 card 的轉換）與 `card_pick` 都回 `not_approved`，`card_wait` 則不會
回傳它的 card（即使指名了它），所以協調者會閒置等待，而不是在等待與被拒絕的認領之間空轉。不建立 card 的 `card_convert`
仍然可用。`repo_rules`、`card_list` 與 `card_get` 仍可讀取它；在儲存庫關閉之前就認領 card 的
持有者仍可完成它。

`repo_sync` 回傳 `{repo, rules, source, rulesFile}`，有送 `defaults_yaml` 時另帶 `sources`。儲存庫有 URL 且伺服器讀得到時，伺服器會自己從預設分支讀取
`.cardout.yaml`。`rulesFile` 說明它讀到什麼：

- `present`：套用該檔案，忽略 `rules_yaml`，回傳 `source: "remote"`。
- `missing`：以 `rules_yaml` 作為生效規則，回傳 `source: "agent"`。沒送 `rules_yaml` 時，沿用 agent 先前送出的版本
  （`source: "agent"`），否則套用預設規則（`source: "remote"`）。
- `unknown`：讀不到儲存庫（`repo.readStatus` 為 `unreadable`，或沒有 URL）；必須提供 `rules_yaml`，回傳
  `source: "agent"`。

`rules_yaml` 最多 64 KiB。預設分支沒有檔案時 agent 送出的規則，在每次 merge check 都會沿用，直到預設分支上出現
`.cardout.yaml`；請見[只留在本機的規則](repo-rules.zh-TW.md#只留在本機的規則)，其中也說明此模式的安全影響。

規則決定每位成員的 agent 在自己電腦上執行什麼（`verify`、`skills`），因此使用 agent token 時，只有 owner 或 admin
的 token 能送 `rules_yaml` 或 `defaults_yaml`，其他 token 回 `forbidden`；成員的 sync 不會改動已存的 home 全域預設。
agent 送來的規則（`rules_yaml` 或 `defaults_yaml`）不會讓儲存庫變成公開：其中的 `seo.visibility: public` 仍為
`private`。只有預設分支的 `.cardout.yaml` 能讓它公開；伺服器讀不到儲存庫期間，`rules_yaml` 可以維持已公開的狀態。
每次規則變更都會記錄 agent 與 token 所屬的成員，並寫入 workspace 的[稽核紀錄](api.zh-TW.md#稽核紀錄)（`rules.change`，
公開狀態改變時另有 `repo.visibility`）。

`defaults_yaml`（最多 64 KiB）是 agent 機器上全域預設檔 `~/.cardout.yaml` 或 `~/.cardout.yml` 的內容。伺服器依序以
內建預設、`defaults_yaml`、儲存庫的檔案（或 `rules_yaml`）逐 key 覆寫：map 逐層合併，清單整個取代；儲存庫檔案寫
`inherit: false` 時不使用這些預設。伺服器會保存它們，供該儲存庫的 merge check 使用，直到下一次 `repo_sync`；沒帶
`defaults_yaml` 的 sync 會清除它們，因此舊版 skill 得到的回應與以前完全相同。無效的檔案會以
`invalid: defaults_yaml (...): <key> ...` 拒絕，且不改變任何東西。已存的預設若不再被新版伺服器接受，
其他會用到它們的 sync（儲存庫檔案沒有寫 `inherit: false`）都會回 `invalid`，直到 owner 或 admin 的 `repo_sync`
以新的內容取代，或不帶 `defaults_yaml` 將其清除。有送 `defaults_yaml` 時，回應另帶 `sources`：每個 key
（例如 `agents.parallel`）的值來自 `built-in`、`home` 或 `repo`。請見[Home 全域預設](repo-rules.zh-TW.md#home-全域預設)。

`rules` 帶有所有生效中的規則，其中包括 `language`：agent 撰寫 card 內容與留言所用的語言標籤（`agents.language`，
例如 `zh-TW`），儲存庫沒有設定時為 `""`。請見[儲存庫規則](repo-rules.zh-TW.md#card-語言)。`skills` 列出每個 sub-agent
處理 card 時依序呼叫的 skill（`agents.skills`，例如 `["wisdom:code", "wisdom:review"]`），儲存庫沒有設定時為 `[]`。
請見[儲存庫規則](repo-rules.zh-TW.md#必用-skill)。`steps` 是每個步驟的 agent、model 與 skill（`agents.steps`），
格式與 [card 自己的 `steps`](#步驟) 相同，儲存庫沒有設定時不帶；agent 依 card 的 `step` 工作即可，它已經把這些規則算進去了。
`autoQueuedBy` 為 `human` 或 `any`（預設 `human`）：`auto` 傳給
`card_wait` 的 `queued_by`（`agents.auto_queued_by`）。`any` 代表 agent 排入佇列的 card 在 `auto` 中不再經人確認；
手動 goal 仍會要求那一次確認。請見[儲存庫規則](repo-rules.zh-TW.md#自動佇列)。`mergeMethod` 為 `merge`、`rebase` 或
`squash`（預設 `merge`）：agent 合併 pull request 的方式（`agents.merge_method`）。請見
[儲存庫規則](repo-rules.zh-TW.md#merge-方式)。`issueSync` 為 `off`、`linked` 或 `all`（預設 `linked`）：伺服器會在儲存庫的
GitHub issue 寫入什麼（`github.issue_sync`）。`defaults_yaml` 中的 `all` 一律視為 `linked`；`rules_yaml` 中的
也是，除非 `all` 已經生效而伺服器讀不到儲存庫。
請見[儲存庫規則](repo-rules.zh-TW.md#github-issue-同步)。

`repo_rules` 回傳目前套用的規則，並多一個欄位 `repo`：看板所儲存的儲存庫資料；home 全域預設生效時另帶 `sources`
（與 `repo_sync` 相同）。它不會讀取儲存庫，因此 agent 可以在
同步之前，先確認某個 hash 屬於哪個儲存庫（看它的 `url`）。

結果中的每個儲存庫都帶有 `url`、`defaultBranch`、`readStatus`（`unknown`、`ok`、`unreadable` 或 `no_url`）、
`lastReadError`、`lastReadAt` 與 `rulesHash`，也就是最後讀到的 `.cardout.yaml` 裡舊版的 `repo.hash`（檔案或該鍵不存在時
為 null）。它僅供參考：伺服器的 `hash` 由 git URL 產生，不需要寫入檔案，agent 在 trailer 中使用的是伺服器的 hash。
`hasToken` 表示伺服器是否持有讀取它的 token，`tokenSource` 表示 token 的來源（`none`、`repo` 或 `login`），絕不包含
token 本身。`needsRelink` 為 true 表示這個儲存庫由 workspace 匯入帶進來，既沒有 token 也沒有 GitHub App
installation，直到伺服器第一次讀取成功為止：請使用者在 Repo setup 設定 token 或連結 App。`review` 為 `pending`、`approved`
或 `rejected`，是 CardOut 管理員對這個儲存庫的決定；從未審核過的為 `approved`。`rulesFile` 是最後一次讀取的 `present` 或 `missing`（尚未讀取時為 null），
`rulesSource` 是生效規則的來源 `remote` 或 `agent`（從未同步時為 null），`rulesSyncedBy` 與 `rulesSyncedAt` 則是同步者
（agent 名稱，伺服器自己讀取時為 `merge-check`）與時間。
`lastCheckAt` 是 merge checker 最後一次讀取的時間，`nextCheckAt` 是該時間加上規則中的 merge 間隔；伺服器從未檢查或
無法讀取該儲存庫時，兩者皆為 null。

### Skill

| 工具            | 誰能呼叫 | 作用                                                            |
| --------------- | -------- | --------------------------------------------------------------- |
| `skill_version` | 任何人   | 回傳 `{version}`，即此伺服器在 `/skill/` 提供的 skill 版本。    |
| `skill_install` | 任何人   | 回傳 `{version, files, command}`：寫入 skill 的指令，免 token。 |

兩者都接受選填的 `agent`（預設 `claude`）；未知的 agent 回應 `invalid`。請見 [Skill 版本](#skill-版本)與
[依 agent 提供的 skill](#依-agent-提供的-skill)。

### Run 報告

| 工具         | 誰能呼叫   | 作用                                                          |
| ------------ | ---------- | ------------------------------------------------------------- |
| `run_report` | 任何 agent | 把一次 run 的報告存到看板：結束原因、內文、每張 card 的結果。 |

coordinator 不持有 card，無法在 card 上留言；run 停下或結束時，它用 `run_report` 留下報告。這不是持有者工具，
不需要 `pick_token`。`run` 是 run 的名稱（最多 100 個字元；省略時為 agent 名稱），`reason` 說明 run 為何結束
（1..1000 個字元），`text` 是 Markdown 格式的報告（最多 20000 個字元）。`cards` 列出 run 處理過的每張 card，最多
200 張，每張為 `{key, outcome, reason?}`：`key` 必須是該儲存庫的 card 鍵值，`outcome` 為 1..40 個字元（例如
`landed`、`passed`、`blocked`、`closed`、`skipped` 或 `failed`），`reason` 最多 1000 個字元。超過任一上限回傳
`invalid`；儲存庫不存在回傳 `not_found`。

它回傳存下的報告：`{id, repo, agent, run, reason, text, cards, at}`。看板為每個儲存庫保留最新的 100 筆報告，
更舊的會被刪除，並在 Blocked 與 Closed 清單下方顯示最新的幾筆（見[看板](board.zh-TW.md#run-報告)）；
`GET /api/v1/repos/:hash/runs` 會列出它們（見 [Card API](api.zh-TW.md)）。

### 讀取 card

| 工具        | 誰能呼叫 | 作用                                              |
| ----------- | -------- | ------------------------------------------------- |
| `card_list` | 任何人   | 依排序列出儲存庫的 card，不含活動紀錄。           |
| `card_get`  | 任何人   | 讀取一張 card 及其活動紀錄。                      |
| `card_tree` | 任何人   | 讀取一張 card 與它底下所有的 card，不含活動紀錄。 |
| `card_wait` | 任何人   | 等到某個儲存庫有可供 agent 認領的 task 或 bug。   |

`parent` 只保留該 card 鍵值的直接子 card。

`card_list` 與 `card_wait` 讀取 `repo` 與 `repos` 指定的儲存庫，合併且不重複；只帶 `repo` 時與先前相同。它們回傳的
每張 card 都帶有 `repo`，即它的儲存庫 hash。

| 輸入                         | 讀取的儲存庫                                                             |
| ---------------------------- | ------------------------------------------------------------------------ |
| `repo`                       | 只有該儲存庫，與先前完全相同。                                           |
| `repos`，不論是否帶 `repo`   | 這些儲存庫，最多 100 個：先 `repo`，再依序 `repos`。                     |
| 兩者皆無，或 `repos` 為 `[]` | 你能存取的所有儲存庫：目前為 token 所屬 workspace 的全部儲存庫。         |
| 你不能存取的儲存庫           | 同未知儲存庫：`card_wait` 回傳 `not_found`，`card_list` 回傳 `invalid`。 |

`card_list` 依儲存庫逐一回傳，每個儲存庫內依排序。未指定儲存庫的 `card_wait` 也會看到等待期間新註冊的儲存庫。

`card_list` 一次回傳一頁：最多 `limit` 張 card（1 到 1000，不帶時 500；其他值回應 `invalid`），依序跨儲存庫填滿一頁。
後面可能還有 card 時，回應帶 `next_cursor`；以相同的 `repo`、`repos` 與篩選條件、把 `cursor` 設為它再呼叫 `card_list`，
直到回應不再帶它為止（最後一頁可能是空的）。cursor 是不透明的：它記著清單停在哪個儲存庫的哪裡，所以期間移動或移除的
card 不會讓其他 card 被略過或重複。不是伺服器寫出的 cursor，或指到這次呼叫不讀的儲存庫，回應 `invalid`；指到你不能存取的
儲存庫則回應 `not_found`。

這些工具回傳的每張 card 都帶有 `issue`：連結 GitHub issue 的 card 為 `{number, url}`，其他為 `null`。實作這種
card 的 agent 會在每個 commit 的 trailer 旁加上 `Refs: #<number>`，並在 pull request 中列出該 issue；見
[儲存庫規則](repo-rules.zh-TW.md#引用-issue)。等待伺服器建立 issue 的 card，`issue` 為 `null`，另帶 `issuePending`，最近一次
失敗記在它的 `sync`（見[建立 issue](api.zh-TW.md#建立-issue)）；在 `issue` 有值之前，它的做法與沒有 issue 的 card 相同。

每張 card 也帶有 `dependsOn`（它相依的 card 鍵值）、`waitingOn`（`initial` 或 `queued` 的 card 仍在等待的相依）
與 `closedDeps`（其中既沒通過也沒 merged 就被關閉的）；沒有時都是 `[]`（見[相依](#相依)）。

每張 card 也帶有 `step`，即它所處的[步驟](#步驟)、現在誰能認領它，以及要執行的 skill，不在任何步驟時為 `null`；以及
`steps`，即它自己的各步驟設定，沒有設定時不帶。

每張 card 也帶有 `routine`（routine task 為 `true`）與 `round`（已完成的輪數，第一輪結束前是 `0`）（見
[Routine task](#routine-task)）。

每張 card 也帶有 `lastQueue`，即它最新的 `queue` 事件 `{at, actor}`，從未排入佇列時不帶；`blocked` 期間還帶有
`lastBlock`，即讓它進入 blocked 的事件 `{at, actor, text}`。回傳單張 card 的工具（例如 `card_get`）也回傳它的
`activity`；回傳 card 清單或樹的工具（`card_list`、`card_wait`、`card_tree`、`card_file_tree`、`card_queue`、
`card_unqueue`）不帶 `activity`。

### 簡寫鍵值

每張 card 也帶有 `shortKey`，即去掉儲存庫 hash 的鍵值：`CO-3F9A1B2C-86` 的簡寫為 `CO-86`。每個接受 `key` 的工具
也接受簡寫，並可選擇帶上 `repo`（儲存庫 hash）：

| 輸入                      | 解析結果                                                                |
| ------------------------- | ----------------------------------------------------------------------- |
| `CO-<ID>` 與 `repo`       | `CO-<repo>-<ID>`；該儲存庫沒有 `<ID>` 時回傳 `not_found`。              |
| `CO-<ID>`，只在一個儲存庫 | 該 card 的完整鍵值。                                                    |
| `CO-<ID>`，在多個儲存庫   | `invalid`，並列出所有候選完整鍵值：請帶上 `repo` 或改用完整鍵值再呼叫。 |
| `CO-<ID>`，不在任何儲存庫 | `not_found`，與先前相同。                                               |
| 完整鍵值 `CO-<HASH>-<ID>` | 原樣使用；忽略 `repo`。                                                 |

簡寫只用於工具的 `key` 輸入：`stacked_on`、`depends_on`、`parent` 與 `exclude` 仍須使用完整鍵值；
[merge 檢查](#merge-檢查)也只認完整鍵值的 trailer，因此 `Cardout: CO-86` 絕不會讓 card 變成 merged。

`card_wait` 回傳 `{cards}`：所有未被認領、處於 `queued`、`planning`、`processing` 或 `verifying`、
鍵值不在 `exclude` 中且 `waitingOn` 為空的 task 與 bug；已有符合的 card 時立即回傳，否則一出現就回傳。
每個儲存庫內的 card 維持排序；跨儲存庫時依各 card 最後一次排入佇列（最新的 `queue` 事件）的時間交錯，最早的在前，
避免一個忙碌的儲存庫占滿清單。單一儲存庫時與先前相同，依排序回傳。它最多等待 `timeout_seconds`
（1..120，預設 60）；`exclude` 最多 500 個鍵值。沒有 card 可以開始的協調者會呼叫它閒置等待，直到人類排入更多工作。
帶 `goals` `true` 時，它也回傳每個未被認領、處於 `verifying`、等待[目標驗收](cards.zh-TW.md#目標驗收)的 epic 與 story，
與 task、bug 一起依排序；此時 `queued_by` 看的是它底下 task 與 bug 最新的 `queue` 事件。不帶 `goals` 時只回傳 task 與 bug，
與舊版 skill 預期的相同。帶 `plan` `true` 時，它也回傳每個未被認領、處於 `queued` 或 `planning`、
等待規劃的[空目標](cards.zh-TW.md#規劃空目標)，即底下沒有任何 card 的 epic 或 story，與 task、bug 一起回傳；
跨儲存庫時依它自己最新的 `queue` 事件排列，`queued_by` 看的也是這筆事件，與 task 相同。不帶 `plan` 時不回傳空目標，
與舊版 skill 預期的相同。

| 輸入或情況            | 結果                                                                                     |
| --------------------- | ---------------------------------------------------------------------------------------- |
| `queued_by` `human`   | 預設：只回傳最後一筆 `queue` 事件由人類進行的 card；沒有事件的不納入。                   |
| `queued_by` `any`     | 也包含由 agent 排入佇列的 card。                                                         |
| 設定 `agent`          | 只回傳目前[步驟](#步驟)不限 agent，或指定的 agent 是該名稱開頭的 card。                  |
| 設定 `model`          | 只回傳目前步驟不限 model，或指定的 model 與它相符（同 `card_pick` 的比對）的 card。      |
| 不帶 `agent`、`model` | 不依該項篩選，指定給任何 agent 或 model 的 card 都會回傳；`card_pick` 仍會檢查兩者。     |
| 時間到                | 空清單。                                                                                 |
| 伺服器停止            | 伺服器開始[停止](modes.zh-TW.md#停止)時，立即回傳空清單。                                |
| token 失效            | `not_found`：agent token 過期、被撤銷，或它的成員被移除或停用。                          |
| 已有 16 個等待進行中  | `busy: too many waiters`：伺服器同時最多保留 16 個。請稍候再呼叫。                       |
| agent token 的上限    | `busy: too many waiters`：每個 agent token 最多 4 個，每個工作區的 token 合計最多 8 個。 |

帶上 `agent` 與 `model` 時，由三個 agent 接力處理的 card，只會在輪到某個 agent 的步驟時回傳給它。不在任何步驟的 card
（已通過的 card）則看它自己的 `agent` 與 `model`。

等待中的呼叫每次讀取前都會檢查它的 agent token，因此失效的 token 會以 `not_found: the agent token is no longer valid`
結束等待；[停用](modes.zh-TW.md#停用使用者)使用者時則立即結束。

`auto` 會把 `rules.autoQueuedBy` 當作 `queued_by` 傳入（見[自動佇列](repo-rules.zh-TW.md#自動佇列)）。`any` 時，
agent 排入佇列的 card 在 `auto` 中不再經人確認。手動 goal 的確認流程不變。

[`/metrics`](modes.zh-TW.md#metrics) 中的 `cardout_mcp_waiters` gauge 會計算進行中的等待數量。

### 建立 card

| 工具             | 誰能呼叫   | 作用                                               |
| ---------------- | ---------- | -------------------------------------------------- |
| `card_file`      | 任何 agent | 在待辦清單最底部建立一張新 card。                  |
| `card_file_tree` | 任何 agent | 一次建立整棵 card 樹，例如一個 epic 與它的 story。 |

`root` 是 `{type, subject, summary?, ac?[], ref?, for_agent?, model?, steps?, depends_on?[], routine?, children?[]}`，
每個子 card 形狀相同，並依序建立：先 root，再依序建立它的子 card，每張都在它自己的子 card 之前。`depends_on` 列出新 task 或
bug 相依的 task 或 bug：既有 card 的鍵值，或同一次呼叫中某張 card 的 `ref`。`ref` 是只在這次呼叫有效的標籤（一個
字母開頭，後接最多 31 個字母、數字、`_` 或 `-`，區分大小寫，不能以 `CO-` 開頭，在整次呼叫中不重複），不會儲存也不會
回傳。它只解析成這次呼叫中較早建立的 card，所以被依賴的 card 要列在依賴它的 card 之前：指向較晚 card 的 `ref` 回應
`invalid`，其他不是既有 card 鍵值的內容，例如自創的 `<T1>`，回應 `not_found`。建卡仍是全有或全無。新的 card
落在 `initial`，在排入佇列之前不會有 agent 認領它。一棵樹最多 200 張 card、3 層深，一張 card 最多相依 50 張 card。
每張 card 都必須符合它在 parent 底下的層級：epic 只在 top-level、story 在 epic 底下、task 或 bug 在 story 底下，否則回 `invalid` 並說明原因（見 [Card](cards.zh-TW.md#類型與階層)）。

`for_agent` 設定 card 的 `agent`，即可以認領它的 agent 名稱前綴（`agent` 已用來指呼叫者）；`model` 設定處理它的
sub-agent 使用的 model（見 [Card](cards.zh-TW.md#agent-與-model)）；留空則不設定。工具回傳的每張 card 都帶有
`agent` 與 `model`，未設定時為 `null`。

`steps` 為這一張 card 設定各步驟由誰處理、必須執行哪些 skill，取代儲存庫的設定（見[步驟](#步驟)）：
`{plan?, process?, verify?}`，每個都是 `{agent?, model?, skills?[]}`。不合格的值回應 `invalid` 並指出是哪個鍵，例如
`steps.plan.model`；未知的鍵會被拒絕。

`routine` 為 `true` 時建立 [routine task](#routine-task)；不傳或 `false` 則是一般 card。在 epic、story 或 bug 上設
`routine` 會回應 `invalid`，這次呼叫什麼都不會建立。

### 將 card 排入佇列

| 工具           | 誰能呼叫   | 作用                                                        |
| -------------- | ---------- | ----------------------------------------------------------- |
| `card_queue`   | 任何 agent | 將未被認領的 task、bug 或空目標從 `initial` 移到 `queued`。 |
| `card_unqueue` | 任何 agent | 將未被認領的 task、bug 或空目標從 `queued` 移回 `initial`。 |

空目標，即底下沒有任何 card 的 epic 或 story，會像 task 一樣，自己被排入佇列或移出佇列，讓 agent 能認領它來規劃
（見 [Card](cards.zh-TW.md#規劃空目標)）。對底下有 card 的 epic 或 story 呼叫時，兩者都會依排序作用在它底下
任何層級中所有未被認領的 task、bug 與空 story：
`card_queue` 排入每一張 `initial` 的，`card_unqueue` 移回每一張 `queued` 的。兩者都回傳 `{cards}`，即被移動的 card，
並在每張 card 上記錄一筆 `queue` 或 `unqueue` 事件，以 `text` 作為 comment。處於其他狀態或已被持有的 task、bug
或空目標回傳 `forbidden`；沒有可移動 card 的 epic 或 story 回傳 `invalid`。對 epic 或 story 呼叫 `card_queue` 時，
會先在這批 card 自己的看板位置內依 `depends_on` 排序，並依該順序回傳；這批 card 之間有循環依賴時回傳 `invalid`，
不排入任何 card。人類可以在看板上，或透過
`POST /api/v1/cards/:key/queue` 與 `/unqueue` 做同樣的事（見[生命週期](lifecycle.zh-TW.md#將-card-排入佇列)）。

### 轉換 card

| 工具           | 誰能呼叫   | 作用                                         |
| -------------- | ---------- | -------------------------------------------- |
| `card_convert` | 任何 agent | 一次改變 card 的 type，並重整它底下的 card。 |

`card_convert` 是 [`POST /api/v1/cards/:key/convert`](api.zh-TW.md#轉換-card-的-type) 的 MCP 版本：`type` 與
`mode` 相同，`dry_run` 對應 `dryRun`；錯誤相同，回傳同樣的 `{key, repo, type, mode, dryRun, changes}`。它不是
holder 工具，不需要 `pick_token`：card 本身或它底下任何 card 已被認領，或處於 `processing`、`verifying`、`merged`
時回傳 `forbidden`。帶 `"dry_run": true` 時不改變任何東西，只回傳轉換會造成的 `changes`。它屬於寫入，所以 agent
token 即使只做 dry run，也需要該 card 所在儲存庫的寫入權限。agent 只有在使用者要求時才轉換 card，並先把 dry run 的
`changes` 給使用者看（見 skill 的 `SKILL.md`）。

### 編輯 card

| 工具        | 誰能呼叫                 | 作用                                                   |
| ----------- | ------------------------ | ------------------------------------------------------ |
| `card_edit` | 任何 agent，須使用者接受 | 修改 card 的 subject、summary 或 acceptance criteria。 |

`card_edit` 接受每個要修改的欄位的新內容；`ac` 會取代整份清單，空的 `summary` 或 `ac` 則會清除它。它不是持有者工具，不需要
`pick_token`：只有 `initial` 或 `queued` 且沒有人持有的 card 能編輯；epic 或 story 則要底下每一層的每張 card 都是
`initial`、`queued` 或 `closed`，且未被認領。其他 card 不會詢問使用者，直接回應 `forbidden`；想在上面說明什麼，請[回覆](#回覆)。

接著由伺服器（不是 agent）透過 MCP elicitation 請使用者確認。問題會指出 card 與 agent，並列出每個變更欄位修改前與修改後的
內容；subject 不變時則列出目前的 subject。問題分成一頁或多頁，逐頁詢問：使用者要在每一頁勾選 **OK** 並接受，所有頁共用同樣的
2 分鐘，最後一頁接受之前不會寫入任何東西。只要有一頁沒有被接受，問題就結束：

| 回答                   | 結果                                                                  |
| ---------------------- | --------------------------------------------------------------------- |
| 每一頁都勾選並接受     | 寫入 card，每個變更的欄位記一筆 `edit` 事件，舊內容放在程式碼區塊中。 |
| 接受某一頁但沒有勾選   | 不寫入任何東西：`forbidden`，沒有勾選 **OK**。                        |
| 拒絕                   | 不寫入任何東西：`forbidden`，使用者拒絕。                             |
| 關掉問題               | 不寫入任何東西：`forbidden`，使用者關掉了問題。                       |
| 2 分鐘內沒有完成每一頁 | 不寫入任何東西：`forbidden`，使用者沒有回答或沒有完成。               |

使用者接受最後一頁後，伺服器會再檢查一次 agent 的存取權與 card：內容在這段期間變過的 card 回應 `conflict`，已被認領或已開始的回應
`forbidden`。呼叫失敗或逾時之後，請先重新讀取 card 再重試。

引用的每一列都以記號開頭：`>` 是 card 文字的新一行，`>+` 在空格之後接續上一列，`>-` 則不經空格直接接續。不會顯示的字元，以及寬度
不可靠的罕見字元，會寫成碼位，例如 `[U+200B]`；分解形式（NFD）的韓文也是如此。

超過 8 頁的問題不會詢問使用者，直接以 `invalid` 拒絕。以單一段落來說，新舊文字合計大約是 7,800 個英文字元或 3,960 個中文字元。
舊文字也算在內，所以新舊文字都很長時，請每次呼叫只修改一個欄位。

同時等待回答的問題數量有上限：整台伺服器 64 個、每個 MCP session 4 個；使用 agent token 時，另有每個 workspace 16 個、每個
token 4 個。超過上限時 `card_edit` 回應 `busy`，不詢問任何人，也不寫入任何東西：等有問題得到回答後再試。Client 在問題未回答時
消失，它的名額最多會保留 2 分鐘。`card_wait` 的上限分開計算。

MCP client 必須支援 form elicitation。不支援時 `card_edit` 回應 `forbidden`，改由人在看板上編輯 card。Client 也必須顯示表單欄位的
description，因為文字就在那裡；終端機視窗至少要有 80x30，才能顯示完整的一頁。

這項確認無法防範的情況：

- **自行回答的 client。** 伺服器只知道 client 回報了接受，不知道是否真的由人接受。
- **REST API。** `PATCH /api/v1/cards/:key` 仍可不經確認就編輯 card，包括有人持有的 card：在 service 模式下是有寫入權限的
  agent token 或 `CARDOUT_TOKEN`，在 standalone 模式下預設是任何本機程式（見
  [登入是身分，不是存取控制](modes.zh-TW.md#登入是身分不是存取控制)）。
- **被隱藏的文字。** 不會顯示的字元會被標示，但 Markdown 與 HTML 不會跳脫：會呈現它們的 client 可能隱藏問題的一部分。

### 處理 card

| 工具           | 誰能呼叫   | 作用                                                                       |
| -------------- | ---------- | -------------------------------------------------------------------------- |
| `card_pick`    | 任何 agent | 認領處於 `queued` 或其後狀態的 task 或 bug，或要規劃或驗收的 epic、story。 |
| `card_release` | 僅限持有者 | 交還 card，不改變它的狀態。                                                |
| `card_renew`   | 僅限持有者 | 延長你仍在處理的 card 的處理期限。                                         |
| `card_status`  | 僅限持有者 | 將 card 移到下一個狀態，並附上 comment。                                   |
| `card_comment` | 任何 agent | 留下持有者的 comment；不帶 `pick_token` 時是[回覆](#回覆)。                |
| `card_link`    | 僅限持有者 | 記錄 card 的 branch、pull request URL、疊在哪張 base 和／或相依。          |
| `card_fail`    | 僅限持有者 | 記錄一次驗證失敗，並將 card 送回 `processing`。                            |
| `card_pass`    | 僅限持有者 | 記錄驗證通過；task 或 bug 留在 `verifying`，等待伺服器的 merge 檢查。      |
| `card_block`   | 僅限持有者 | Block 一張你無法完成的 card，說明原因，並放下它。                          |
| `card_close`   | 僅限持有者 | 關閉一張不會完成的 card，並說明原因。                                      |

`card_status` 的 `to` 是從 card 目前狀態往下的唯一一步：`queued` → `planning` → `processing` → `verifying`，
或 `verifying` → `processing`。只有處於 `queued`、`planning`、`processing` 或 `verifying` 的 task 或 bug 能被認領：
認領 `initial` 的 card 會回傳 `forbidden`（請先排入佇列），認領 `agent` 不是你名稱開頭的 card 也會
（`<key> is for <agent> agents`），認領目前[步驟](#步驟)指定給其他 agent 或 model 的 card 也會，
認領仍在等待相依的 `queued` card 也會（`<key> waits on <deps>`）；
儲存庫要求 acceptance criteria 時，沒有 acceptance criteria 的 `queued` card 會回傳 `blocked`。
底下有 card 的 epic 或 story，狀態由這些 card 決定（見 [Card](cards.zh-TW.md#epic-與-story-的狀態)），
且只有在 `verifying` 時才能為[目標驗收](cards.zh-TW.md#目標驗收)而認領：
其他認領會回傳 `forbidden`，沒有 acceptance criteria 的也依同一條規則回傳 `blocked`。對這樣的 epic 或 story，
帶證據的 `card_pass` 會立即讓它變成 `merged`（不經 merge 檢查），帶缺口的 `card_block` 讓它變成 `blocked`，
`card_status` 與 `card_fail` 則回應 `invalid`。當驗證失敗的次數達到儲存庫的 `blocked.max_retries`，
`card_fail` 會改將 card 移到 `blocked`。

帶 `changes_requested: true` 的 `card_status`，用於 reviewer 在 card 的 pull request 上要求修改
（`reviewDecision` 為 `CHANGES_REQUESTED`）後交還 `verifying` 的 card：`to` 必須是 `processing`，其他 `to` 或狀態
會回應 `invalid`。server 會在 card 的 `reviewRounds` 記一次退件，與 `verifyFailures` 分開計算，並像其他退回一樣清除
通過紀錄；達到儲存庫 `blocked.max_review_rounds` 的那一次會改將 card 移到 `blocked`，附上已達上限的說明，並放下
認領。人類把 card 移出 `blocked` 時，兩個次數都歸零。`merged` card 只能由看板上的人類關閉：沒有任何工具能單張或批次關閉它，
對它呼叫 `card_close` 會回應 `forbidden`（見[生命週期](lifecycle.zh-TW.md#關閉-merged-card)）。
`autoMerge` 開啟時，agent 仍會合併自己的 pull request。

空目標在 `queued` 或 `planning` 時被認領，以進行規劃（見[生命週期](lifecycle.zh-TW.md#規劃空目標)）；`agent` 與
acceptance criteria 的規則對它的適用方式與 `queued` 的 task 相同。持有者只能以 `card_status` 將它從 `queued` 移到
`planning`：`planning` → `processing` 會回應 `invalid`，因為空目標只會被規劃與建立 task，從不被建置；`card_pass` 與
`card_fail` 也會被拒絕。`card_block` 在它的 `text` 中帶著 task 提案，寫成 `card_file_tree` 可直接建卡的 JSON。人類將它
解除 block 到 `queued`，這會記下一筆由該人類發出的 `queue` 事件；或解除 block 到 `initial`。以 `card_file` 或
`card_file_tree` 並以目標為 `parent` 在它底下建立 card，會結束認領：目標回到 `initial`，此後狀態由它的 card 決定。
因此持有者先以 comment 寫下摘要，最後才建立 task；任何其他人在它底下建立 card，也同樣結束它的規劃。

#### 回覆

沒有持有 card 的 agent，以不帶 `pick_token` 的 `card_comment` 在上面回覆：除了會回應 `forbidden` 的 `closed` card，任何 card
都可以，不論是否有其他人持有。文字會記成一筆 `reply` 事件，card 的狀態、認領與處理期限都維持不變。持有者仍然需要它的
`pick_token`：沒帶時 `card_comment` 回應 `forbidden`。在連結 GitHub issue 的 card（包括 `merged` 的）上回覆，會和 comment
一樣發布到該 issue，除非儲存庫的 issue 同步為 `off`（見[同步到 issue](api.zh-TW.md#同步到-issue)）。

### 步驟

card 會處於三個步驟之一，每個步驟都可以指定不同的 agent、model 與 skill（各步驟的範圍、儲存庫如何設定，以及以哪個設定
為準，見[儲存庫規則](repo-rules.zh-TW.md#步驟)）。card 的 `step` 說明目前的情況：

| 欄位             | 內容                                                                                  |
| ---------------- | ------------------------------------------------------------------------------------- |
| `name`           | `plan`、`process` 或 `verify`。                                                       |
| `agent`、`model` | 這個步驟誰能認領 card；`null` 表示不限。                                              |
| `source`         | 這兩項來自哪裡：`step` 或 `card`（card 自己的設定）、`rules`（儲存庫的設定）或 `""`。 |
| `skills`         | 這個步驟要依序執行的 skill；沒有時為 `[]`。                                           |
| `enforced`       | `true` 表示 `skills` 全部回報之前，card 不能離開這個步驟。                            |

處於其他狀態的 card、已通過的 card，以及只因底下的 card 而顯示為 `queued` 的 epic 或 story，`step` 都是 `null`。不符合的
agent 認領時回應 `forbidden`：`<key> is for <agent> agents in its <step> step` 或
`<key> is for model <model> in its <step> step`；`source` 為 `card` 時，訊息不含 `in its <step> step`。

**回報 skill。** card 離開 `planning` 或 `processing` 時，在 `card_status` 的 `skills` 填入你執行過的 skill 名稱；通過驗證時
則填在 `card_pass`。步驟的 `enforced` 為 `true` 時，`step.skills` 的每一項都要列出，拼寫須完全相同，多列無妨。
少了任何一項，card 就不會移動，並回應 `invalid`：
`<key> cannot leave its <step> step: skills not reported: <a>, <b>; run them and name them in skills
(update the CardOut skill if yours does not report them)`。

一次最多回報 50 個名稱，並以 `link` 事件記在 card 上：`Skills run in the <step> step: <a>, <b>`。`card_fail`、`card_block`、
`card_close`、`card_release` 與 `queued` → `planning` 都不需要回報。
空的 epic 或 story 以建立 card 結束規劃，而不是移動狀態，所以即使 `enforced` 為 `true`，也不會檢查它的 skill。在
`queued` → `planning`，或不帶 `changes_requested` 的 `verifying` → `processing` 送出的 `skills` 會被忽略，也不會留下紀錄。
帶 `changes_requested` 的 `card_status` 也不接受
`skills`，一起帶會回應 `invalid`。

**轉交。** card 移入指定給其他 agent 或 model 的步驟，而你不符合時，這次移動也會結束你的認領，回傳的 card 帶有
`handedOver` `true`；其他情況不帶這個欄位。`planning` 之後的每一次 `card_status`，以及 `card_fail`，都可能轉交；
`card_pass` 則不會。請以 `handedOver` 判斷，不要看 `pick`：你讀到回應之前，下一個 agent 可能已經認領了 card。轉交後你的
`pick_token` 隨即失效，所以移動必須是你的最後一個呼叫：先 push、用 `card_link` 記錄 branch、留言寫下下一個 agent
需要知道的事，再移動 card。card 上會以你的名義記下一筆 `release` 事件：
`Handed over: the <step> step is for <agent> agents on model <model>`，步驟沒有指定的 agent 或 model 不會寫出。

下一個 agent 可能在另一台電腦上，所以沒有記錄 `branch` 的 card 不能轉交到 `verifying`，[routine task](#routine-task)
除外。這時會回應 `invalid`，什麼都不會改變：
`<key> has no branch to hand over: push it and record it with card_link first`。

### 認領 token

`card_pick` 成功時，回傳的 card 會多一個欄位 `pick_token`：持有者認領這張 card 的憑證。伺服器只在這一次顯示 token；
它不會出現在 `card_get`、`card_list`、REST API、看板的事件或伺服器 log 中，伺服器也只保存它的 hash。每個「僅限持有者」
的工具都要求必填的 `pick_token` 輸入；`card_comment` 由持有者呼叫時需要它，沒帶則是
[回覆](#回覆)。沒帶它而呼叫「僅限持有者」的工具，會被當成錯誤的輸入拒絕，帶錯的會回應 `forbidden`，即使用的是持有者的
agent 名稱也一樣，因此另一個沿用同一 agent 名稱的 session 無法操作這張 card。回傳 `blocked` 的認領不帶 token。

認領的 agent 只把 token 留在自己的 context 裡：絕不寫進 card comment、commit、pull request、檔案或給其他 agent 的訊息。
每次認領都會發出新的 token，結束認領（交還、[轉交](#步驟)、block、關閉、`merged`，或處理期限過去）就會讓它失效。CardOut skill 的
coordinator 從不認領，也從不轉交 token：每個 sub-agent 認領自己的 card，拿到自己的 token。

**升級。** 認領 token 之前的伺服器與 skill 必須一起升級：舊的 skill 不會送 `pick_token`，它呼叫的每個持有者工具都會被拒。
升級前就被認領的 card 沒有 token，它的持有者無法操作它：等它的處理期限過去，再重新認領並使用新的 token。看板上的人類不需要
token。

### Merge 檢查

沒有可用的 merge 工具：merge 檢查由伺服器自己執行。card 第一次移到 `verifying` 時，伺服器會記錄預設分支當下的 head，只有之後
才進入預設分支的 commit 才算數；再回到 `verifying` 的 card 沿用它。對每張已通過的 card，伺服器最多每隔 `merge_check.interval` 讀取一次預設分支，尋找帶有
`<trailer>: CO-<HASH>-<ID>` 的 commit；找到就把 card 標記為 `merged`，檢查 `merge_check.limit` 次仍找不到就設為
blocked。因此，在 card 進入 `verifying` 之前就合併的 pull request 不會被算到。伺服器讀不到儲存庫而無法進行的檢查不計次。
這些變更記錄的操作者是 kind 為 `system` 的 `merge-check`。

| 工具           | 誰能呼叫 | 作用                                                    |
| -------------- | -------- | ------------------------------------------------------- |
| `merge_due`    | 任何人   | 已移除：只為讓舊版 skill 得到明確的錯誤而保留；見下方。 |
| `merge_report` | 任何人   | 已移除：只為讓舊版 skill 得到明確的錯誤而保留；見下方。 |

兩者接受任何輸入，並一律回應
`invalid: the merge check now runs on the server; add this repository's URL on the board (Repo setup)`。

### 疊著的 card

branch 建在另一張 card 尚未進入預設分支的 branch 上的 card，就是疊在那張 card 上。以 `card_link` 把 `stacked_on`
設為 base card 的 key 來記錄；`stacked_on` 為空字串會清除它，不傳則保持不變。base 必須是同一儲存庫的另一張 task 或
bug、不是 `closed` 也不是 [routine task](#routine-task)，而且不能形成環：不合格的 base 會回傳 `invalid`、
`not_found` 或 `cross_repo`。`card_get` 與
`card_list` 以 `stackedOn` 回傳 base（沒有時為 `null`）。base 還不是 `merged` 時，merge 檢查會略過疊著的 card、
不計次；base 變成 `merged` 後，疊著的 card 的檢查次數從頭計算。對 base 呼叫 `card_close` 時，伺服器會先在預設分支上找它的
鍵值：工作已落地時，疊在它上面的 card 照常進行，已通過的重新開始檢查；否則它們會變成 `blocked`（見
[生命週期](lifecycle.zh-TW.md#疊著的-card)）。

### 相依

需要另一張 card 先完成的 task 或 bug 就相依於它。`card_file` 與 `card_file_tree` 的每個節點都接受 `depends_on`
（card 鍵值清單；`card_file_tree` 的節點也可以指名同一次呼叫中較早建立的 card 的 `ref`，見[上文](#建立-card)）；
`card_link` 的 `depends_on` 會取代持有者這張 card 的清單，空清單會清除，不傳則保持不變。
人類在看板上或以 `PATCH /api/v1/cards/:key` 的 `dependsOn` 設定。每個鍵值都必須是同一儲存庫中另一張既不是 `closed`
也不是 [routine task](#routine-task) 的 task 或 bug，相依關係也不能形成環：不合格時回傳 `invalid`、`not_found` 或 `cross_repo`。鍵值會轉成大寫並去除重複。

相依的 card 通過驗證（`verifying` 且有 `passedAt`）或 `merged` 就算滿足。在那之前，`initial` 或 `queued` 的 card
會在 `waitingOn` 列出它：不論 card 的 rank 為何，`card_wait` 都不回傳它，`card_pick` 會回應 `forbidden`。
既沒通過也沒 merged 就被關閉的相依永遠不會通過，所以 card 會一直等待，並在 `closedDeps` 列出它，直到人類修改
相依；通過或 merged 之後才被關閉的相依算作完成（見[生命週期](lifecycle.zh-TW.md#相依)）。

### Routine task

Routine task 是在同一張 card 上一輪一輪反覆處理的 task（見[生命週期](lifecycle.zh-TW.md#routine-task)）。`card_file`
或 `card_file_tree` 的節點帶 `routine` `true` 就會建立一張；人類在看板上或以 `PATCH /api/v1/cards/:key` 的 `routine`
標記或取消。

- **一輪**和一般 task 一樣處理：`card_pick`、`card_status`、`card_pass`。Merge 檢查找到它的 trailer 時（照常記
  `merge` event 之後）結束；card 沒有 branch 也沒有 pull request 時，則在 `card_pass` 時結束，這時 `card_pass` 回傳的
  card 已回到 `initial`。
- **重設**把 card 移回 `initial`，清掉 `branch`、`pr`、`passedAt`、`reviewRounds`、`verifyFailures`、
  `mergeChecks`、`mergeDueAt`、`verifyBase`、`stackedOn` 與認領，把 `round` 加一，並記一筆 `reinit`
  event。認領 token 隨之失效；下一輪需要人類，或應使用者要求的 agent，把 card 排入佇列，再重新認領。
- **沒有 card 等它。** `depends_on` 或 `stacked_on` 指向 routine card 會回應 `invalid`，所以協調者絕不把 card 疊在
  routine card 的 branch 上：同一 group 的下一張 card 從 `origin/<default>` 開始。

### 輸入

`?` 表示可選的輸入，`[]` 表示清單。`agent` 是你的 agent 名稱，1..100 個字元。
名稱含有隱藏字元、雙向文字控制字元、控制字元，或一般空格以外的空白時，會以 `invalid` 拒絕，並以碼位指出該字元，例如 `U+200B`。
以 joiner 或 variation selector 組成的 emoji 也包括在內。

| 工具             | 輸入                                                                                             |
| ---------------- | ------------------------------------------------------------------------------------------------ |
| `repo_register`  | `agent`, `url`, `name?`                                                                          |
| `repo_sync`      | `agent`, `repo`, `rules_yaml?`, `defaults_yaml?`                                                 |
| `repo_rules`     | `repo`                                                                                           |
| `skill_version`  | 無                                                                                               |
| `skill_install`  | 無                                                                                               |
| `run_report`     | `agent`, `repo`, `run?`, `reason`, `text?`, `cards?[]`                                           |
| `card_list`      | `repo?`, `repos?[]`, `status?[]`, `type?[]`, `parent?`, `q?`, `limit?`, `cursor?`                |
| `card_get`       | `key`                                                                                            |
| `card_tree`      | `key`                                                                                            |
| `card_wait`      | `repo?`, `repos?[]`, `exclude?[]`, `timeout_seconds?`, `queued_by?`, `agent?`, `goals?`, `plan?` |
| `card_file`      | `agent`, `repo`, `type`, `subject`, `summary?`, `ac?[]`, `parent?`                               |
| `card_file_tree` | `agent`, `repo`, `parent?`, `root`                                                               |
| `card_queue`     | `agent`, `key`, `text?`                                                                          |
| `card_unqueue`   | `agent`, `key`, `text?`                                                                          |
| `card_convert`   | `agent`, `key`, `type`, `mode?`, `dry_run?`                                                      |
| `card_edit`      | `agent`, `key`, `subject?`, `summary?`, `ac?[]`                                                  |
| `card_pick`      | `agent`, `key`, `model?`                                                                         |
| `card_release`   | `agent`, `key`, `pick_token`, `text?`                                                            |
| `card_renew`     | `agent`, `key`, `pick_token`                                                                     |
| `card_status`    | `agent`, `key`, `pick_token`, `to`, `text`, `changes_requested?`, `skills?[]`                    |
| `card_comment`   | `agent`, `key`, `pick_token?`, `text`                                                            |
| `card_link`      | `agent`, `key`, `pick_token`, `branch?`, `pr?`, `stacked_on?`, `depends_on?[]`                   |
| `card_fail`      | `agent`, `key`, `pick_token`, `text`                                                             |
| `card_pass`      | `agent`, `key`, `pick_token`, `text`, `skills?[]`                                                |
| `card_block`     | `agent`, `key`, `pick_token`, `text`, `cause?`                                                   |
| `card_close`     | `agent`, `key`, `pick_token`, `text`                                                             |
| `merge_due`      | 任意，忽略                                                                                       |
| `merge_report`   | 任意，忽略                                                                                       |

`card_file` 也接受 `for_agent?`、`model?`、`steps?`、`depends_on?[]` 與 `routine?`，`card_file_tree` 的每個節點亦同。

`card_wait` 也接受 `model?`，即呼叫者執行的 model（見上方 `card_wait` 表格）。

`card_block` 的 `cause` 為 `question`、`proposal`、`gaps`、`agent_failed` 或 `rules_change` 之一，成為 card 的
`blockCause`；省略時記錄 `unknown`。server 專用的原因與其他值回傳 `invalid`，card 維持原狀。以 `rules_change`
block 的 card（PR 改到 `.cardout.yaml`，等人 review）仍在 merge check 之內：帶它 trailer 的 commit 在 `verifyBase`
之後落地到 default branch 時，card 標成 `merged` 並清除 `blockCause`。其他原因 block 的 card 不受 merge check 檢查。

`card_pick` 回傳 card 以及 `pick_token`，上面每個持有者工具都要帶上它（見[認領 token](#認領-token)）。
它的 `model?` 是 agent 實際執行的 model：伺服器以檢查 card `model` 的同一規則檢查它，在認領結束前存於 card 的
`pick.model`，並寫進 `pick` 事件，文字為 `Picked (model <model>)`。card 目前的[步驟](#步驟)或 card 本身指定了 `model`
時，沒帶 `model?` 或帶了不相符的值，認領會回 `forbidden`，訊息寫出要求的 model。
比對方式：兩邊轉小寫，以 `- _ : / @ [ ]` 切成 token（`.` 留在
token 內），card 的 token 必須連續出現在回報值的 token 中：`opus` 對得上 `claude-opus-5-5`，`opus-5` 對得上
`claude-opus-5-5[1m]`；`gpt-5` 對不上 `gpt-5.1`，回報 `gpt-5` 也對不上要求 `gpt-5-mini` 的 card。
`card_wait` 的 `model?` 以同一規則比對。`model?` 不是合法的 model（字母或數字開頭，其後只含字母、數字與
`. _ : / @ [ ] -`，最多 100 個字元）時，兩個工具都回 `invalid`。

| card 的 `model` | 回報的 `model?`        | 相符 | 原因                                            |
| --------------- | ---------------------- | ---- | ----------------------------------------------- |
| 未設定          | 任何值，或沒帶         | 是   | 沒有 `model` 的 card 給所有 model。             |
| `opus`          | `claude-opus-5-5`      | 是   | `opus` 是回報值的一個 token。                   |
| `Opus`          | `CLAUDE-OPUS-5-5`      | 是   | 兩邊都轉小寫後比對。                            |
| `opus-5`        | `claude-opus-5-5[1m]`  | 是   | `opus`、`5` 連續出現；`[1m]` 只是多一個 token。 |
| `gpt-5`         | `gpt-5-mini`           | 是   | `gpt`、`5` 連續出現在 `mini` 之前。             |
| `o3`            | `o3-mini`              | 是   | `o3` 是回報值的一個 token。                     |
| `gpt-5.1`       | `openai/gpt-5.1-codex` | 是   | `gpt`、`5.1` 連續出現在 `openai` 之後。         |
| `grok-4`        | `xai:grok-4@latest`    | 是   | `:` 與 `@` 也會切開 token。                     |
| `opus`          | 沒帶                   | 否   | 設了 `model` 的 card 需要回報 model。           |
| `gpt-5-mini`    | `gpt-5`                | 否   | 回報值的 token 中沒有 `mini`。                  |
| `o3-mini`       | `o3`                   | 否   | 回報值的 token 中沒有 `mini`。                  |
| `gpt-5`         | `gpt-5.1`              | 否   | `.` 留在 token 內：`5` 不等於 `5.1`。           |
| `grok-4`        | `grok-40`              | 否   | token 要整個相等：`4` 不等於 `40`。             |
| `opus-5`        | `claude-5-opus`        | 否   | token 必須依 card 的順序出現。                  |
| `sonnet`        | `claude-opus-5-5`      | 否   | 回報值的 token 中沒有 `sonnet`。                |

`model?` 是 agent 對自己的說法：伺服器看不到 agent 實際執行哪個 model，只照收到的值處理。card 的 `model` 用來把工作
交給對的 sub-agent，不是安全邊界：執行其他 model 的 agent 只要回報相符的值，一樣可以認領。要限制誰能認領，請用
agent token 與儲存庫授權（見 [API](api.zh-TW.md#agent-token)）。

上面每個接受 `key` 的工具也接受 `repo?`，即簡寫鍵值 `CO-<ID>` 所在的儲存庫（見[簡寫鍵值](#簡寫鍵值)）。

`card_list` 的 `q` 比對 subject 或 summary 含有該文字的 card，不分大小寫，最多 200 個字元。

沒有用來重排或解除 block 的工具：兩者都由人類在看板上或透過 `/api/v1` REST API 進行。`card_edit` 只能修改 card 的文字，且要
使用者接受才會寫入（見[編輯 card](#編輯-card)）。

## 錯誤

工具失敗時會回傳一個 tool error，內容為 `<code>: <message>`，例如
`forbidden: agent-1 does not hold CO-3F9A1B2C-7`。

| 代碼           | 意義                                                                                            |
| -------------- | ----------------------------------------------------------------------------------------------- |
| `invalid`      | 輸入、移動或規則有誤、沒有回報 skill，或轉交時沒有 branch。                                     |
| `not_found`    | 找不到該儲存庫或 card。                                                                         |
| `forbidden`    | 你沒有持有這張 card、`pick_token` 錯誤、card 或步驟不是給你的、還不能處理，或上層 card 已關閉。 |
| `forbidden`    | `card_edit`：使用者沒有接受，或 client 無法詢問。                                               |
| `conflict`     | 已有其他人持有這張 card，或儲存庫已經存在。                                                     |
| `conflict`     | `card_edit`：card 的文字在詢問使用者期間變過。                                                  |
| `busy`         | 進行中的 `card_wait` 呼叫太多，或儲存庫正忙於另一筆寫入；請稍後再呼叫。                         |
| `busy`         | `card_edit`：等待回答的問題太多；等有問題得到回答後再試。                                       |
| `cross_repo`   | 這些 card 屬於不同的儲存庫。                                                                    |
| `not_approved` | 儲存庫正在等待 CardOut 管理員核准，或已被拒絕。                                                 |
| `internal`     | 非預期的伺服器錯誤；細節記錄在伺服器 log 中。                                                   |
