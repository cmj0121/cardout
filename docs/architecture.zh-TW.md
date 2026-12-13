# 架構

[English](architecture.md) | 繁體中文

本文件以英文版 architecture.md 為準。

CardOut 如何組合在一起：誰負責什麼，以及伺服器、agent、看板與你的儲存庫在哪裡交會。

## 運作方式

- **人類在網頁看板上建立 card。** 撰寫 subject、summary 與 acceptance criteria，排列待辦清單，並即時看著 card 推進。
- **人類將 agent 可以處理的 card 排入佇列。** 新的 card 停在 `initial`；看板上的 **Queue** 會將它，或 epic 或 story
  底下的每一個 task 與 bug 移到 `queued`，agent 只從那裡開始認領。底下還沒有 card 的 epic 或 story 排入佇列後會被規劃：
  agent 提出它的 task，待人類再次排入佇列後才建立。
- **Agent 透過 CardOut skill 與 MCP 建立並處理 card。** Skill 為 Claude Code 等 agent 提供工作流程；
  MCP 則讓它能直接存取 card。
- **在 prompt 中把想法變成 card。** 與 agent 討論一個想法，它就會替你建立 card，甚至一整組巢狀 card：
  一個 epic 與底下的 story 和 task，每張都附上 summary 與 acceptance criteria。
- **交給 agent 一個目標，它就處理每一張符合的 card。** 一張 card、一個 story 或 epic、一種類型（例如「修正所有 bug」）
  或一個主題：agent 列出符合的 card，請你確認一次，將它們排入佇列，接著把每一張都處理到底。
  `/cardout auto` 則不詢問，持續處理所有由人類排入佇列的 card，直到開始處理 20 張 card、連續兩次失敗或 3 小時為止。
- **Agent 可以 merge 通過的成果。** Pull request 預設會等你審查；在 `.cardout.yaml` 中設定 `agents.auto_merge: true`，
  card 通過後 agent 就會 merge 它的 pull request（見[儲存庫規則](repo-rules.zh-TW.md#自動-merge)）。
- **每張 card 都在獨立的 sub-agent 中執行。** Skill 將每張 card 交給一個全新、context 乾淨的 sub-agent，
  讓各張 card 的工作互不干擾。最多 `agents.parallel` 個 sub-agent（預設 3 個）同時工作，各自在自己的 git worktree 中。
- **多個團隊以 workspace 共用一台伺服器。** 在 [service 模式](modes.zh-TW.md#團隊-service-模式)下，每個團隊在自己的
  workspace 中工作：成員各有角色、可只授權單一儲存庫，agent token 由每位成員自行建立；一個 workspace 只看得到自己的
  儲存庫與 card（見 [Workspace](#workspace)）。
- **儲存庫以 git URL 註冊。** 任何 host 都可以；每個 card 鍵值所帶的儲存庫 hash 由伺服器產生。
  私有的 GitHub 儲存庫以 GitHub access token（加密儲存）讀取，或使用你 GitHub 登入的 token。
- **Git 是 `merged` 的唯一事實來源。** Card 通過驗證後，伺服器會檢查預設分支；在 card 進入 `verifying`
  之後，若有帶有 card 鍵值作為 commit trailer 的 commit 進入預設分支，該 card 即為 merged。
  `closed` 的 card 不會再被處理，`blocked` 的 card 則等待人類。
- **`.cardout.yaml` 保存各儲存庫的規則。** 它存放在儲存庫中，生效的規則是最新預設分支上的那一份。
  伺服器自行讀取它，看板以唯讀方式顯示這些規則。
- **同一時間只有一個行程提供服務。** 同一個資料庫上的第二個 `cardout serve` 會以 standby 等待 leader lock，
  部分狀態只存在於服務中行程的記憶體（見[單一服務行程](modes.zh-TW.md#單一服務行程)）。
- **Card 可匯出為 CSV**，隨時放進試算表或其他工具使用。

## 概覽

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
使用 `git` 執行檔，以最小化的 fetch 讀取、不 clone。請見[模式](modes.zh-TW.md#伺服器如何讀取你的程式碼)。

## Workspace

Workspace 收納儲存庫與它們的 card。每台伺服器都有 `default`，從未建立其他 workspace 的伺服器的一切都在其中，所以單一
擁有者的伺服器照舊運作。在[團隊 service 模式](modes.zh-TW.md#團隊-service-模式)下，以 PostgreSQL 建立更多 workspace，
讓多個團隊共用伺服器：

```text
 Browser (board session)              Agent (agent token, OAuth)
            │                                     │
            │ one workspace                       │ token's workspace
            ▼                                     ▼
┌───────────────────────────────────────────────────────────────────┐
│                          CardOut server                           │
│        row-level security keeps each request in its workspace     │
└─────────────────┬─────────────────────────────────┬───────────────┘
                  ▼                                 ▼
┌───────────────────────────────────┐   ┌───────────────────────────┐
│ workspace "default", plan         │   │ workspace "acme", plan    │
└─────────────────┬─────────────────┘   └───────────────────────────┘
                  │                       (same shape as "default")
                  ├── Members: owner, admin, member, viewer
                  │     ├── Grants ──read or write──> Repositories
                  │     └── Agent tokens ──reach──> Repositories
                  ├── Repositories ──hold──> Cards
                  └── GitHub App installation ──reads──> Repositories
```

- **成員**以 `owner`、`admin`、`member` 或 `viewer` 的身分屬於某個 workspace。Owner 與 admin 可存取每個儲存庫；member 與
  viewer 只能存取授權給他們的儲存庫，`read` 或 `write`（見[成員](modes.zh-TW.md#成員)與[授權](modes.zh-TW.md#授權)）。
- **Agent token** 屬於一位成員與一個 workspace，每次請求最多只能存取該成員能存取的範圍。以 OAuth 登入的 agent 會取得一個，
  範圍是在同意頁面選擇的 workspace、儲存庫與權限（見 [Agent token](modes.zh-TW.md#agent-token)）。
- **每個請求只在一個 workspace 中運作**：看板的請求由網址決定，agent token 的在它自己的 workspace，bearer token 的在
  `default`。在 PostgreSQL 上，row-level security 也會隱藏其他 workspace 的資料列。
- **GitHub App**：連結到 workspace 的 installation 以短效的 installation token 讀取它的儲存庫，不需要任何成員的個人
  token（見[以 GitHub App 取代個人 token](modes.zh-TW.md#以-github-app-取代個人-token)）。
- **方案**限制每個 workspace 的儲存庫、成員與 card 數量，rate limit 限制請求數（見
  [方案與 rate limit](modes.zh-TW.md#方案與-rate-limit)）。
- **一次 agent 執行可處理**其 token 所屬 workspace 的多個儲存庫，各自在 `cardout clone` 記錄的本機 clone 中進行（見
  [多個儲存庫](agents.zh-TW.md#多個儲存庫)）。

## 程式碼結構

| 路徑                        | 內容                                                                      |
| --------------------------- | ------------------------------------------------------------------------- |
| `cmd/cardout`               | 執行檔：`serve`、`export`、`import`、`migrate` 與 `clone`。               |
| `internal/server`           | HTTP 伺服器：看板的 JSON API、MCP、登入、merge 檢查與 metrics。           |
| `internal/store`            | Workspace、成員、token、card、儲存庫與規則，存放在 SQLite 或 PostgreSQL。 |
| `internal/store/migrations` | 資料庫 schema 的 migration，每種資料庫一個資料夾；`serve` 啟動時執行。    |
| `internal/gitsrc`           | 讀取儲存庫的 remote：GitHub REST API，其他 host 則用 `git` 執行檔。       |
| `internal/secret`           | 以 workspace 的 data key 加密 token，key 由 `CARDOUT_SECRET` 封裝。       |
| `internal/version`          | 建置版本，於 link 時設定。                                                |
| `internal/e2ekit`           | 測試 harness：跑真實的 `serve`，及以本機 bare repo 為後端的 fake GitHub。 |
| `e2e`                       | 端到端測試（build tag `e2e`）：以 headless Chrome 與 MCP 測真實 `serve`。 |
| `web`                       | 看板：`web/static` 中的純 JavaScript 與 CSS，嵌入執行檔。                 |
| `skill`                     | 給 agent 的 CardOut skill，嵌入執行檔並在 `/skill/` 下提供。              |
| `scripts`、`deploy`         | `make up` 與 coverage 的 script；Caddy、systemd 與 launchd 的設定檔。     |
