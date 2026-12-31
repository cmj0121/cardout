# Agent

[English](agents.md) | 繁體中文

本文件以英文版 agents.md 為準。

CardOut 專為 Claude Code 這類 AI 程式開發 agent 打造。Agent 建立 card、認領 card、帶著它走完
[生命週期](lifecycle.zh-TW.md)並提交到 git；人類則在看板上觀察與掌舵。不論 agent 跑在哪個平台上，
它在看板上都遵守同一套規則，也就是[協定](protocol.zh-TW.md)；
本頁說明如何設定 agent，以及 CardOut skill 如何套用這些規則。

## Skill 與 MCP

Agent 透過兩個角色不同的部分與 CardOut 協作：

| 部分              | 角色                                                                         |
| ----------------- | ---------------------------------------------------------------------------- |
| **CardOut skill** | 工作流程：如何建立 card、如何處理 card、何時留 comment、何時停下並 block。   |
| **MCP**           | 存取能力：在 CardOut 伺服器上讀取、建立、認領、移動 card，以及留下 comment。 |

Skill 知道該**怎麼做**；MCP 讓它**有事可做**。Skill 在你電腦上的本機 clone 中工作：在那裡建置、commit 與 push。
伺服器只從儲存庫的 remote 讀取它需要的內容：`.cardout.yaml` 與預設分支上的 commit
（見[儲存庫規則](repo-rules.zh-TW.md#哪些規則生效)）。

## 安裝

伺服器執行中（`bin/cardout serve`）時，註冊它的 MCP 端點，並告訴 agent skill 在哪裡：

```sh
claude mcp add --transport http cardout http://127.0.0.1:8080/mcp
```

```text
Read http://127.0.0.1:8080/skill/ and install CardOut.
```

Agent 會把 skill 檔案下載到 `~/.claude/skills/cardout/`，若只用於單一專案則是 `.claude/skills/cardout/`。
重新啟動 Claude Code 之後，在儲存庫中請它為儲存庫設定 CardOut，或建立一張 card。
看板的 **Repo setup** 會依你自己的位址列出這兩行。端點與 agent 能呼叫的每個工具，請見 [MCP](mcp.zh-TW.md)。

### 更新 skill

安裝時會把 skill 的版本存成 `SKILL.md` 旁的 `VERSION`。skill 每次執行開始時會與伺服器的版本（`skill_version`）比對。
兩者不同，或本機沒有 `VERSION` 時，agent 會告訴你兩個版本，並詢問要更新還是繼續。你同意後，它透過不需 token 的
`skill_install` MCP 工具取得安裝指令，在 skill 目錄執行一次；更新在你重新啟動 Claude Code 後生效，這次 run 則以已載入的
skill 繼續。安裝索引上的 `curl` 指令仍然可用。無法檢查時，它只用一行說明，然後繼續執行。請見
[MCP](mcp.zh-TW.md#skill-版本)。

### 只留在本機的規則

儲存庫可以不把 `.cardout.yaml` 放進 git，例如列在 `.gitignore` 裡。skill 每次執行開始時會同步規則（`repo_sync`）；
伺服器回報預設分支沒有檔案（`rulesFile: missing`）、而儲存庫根目錄有本機的 `.cardout.yaml` 時，agent 會送出該檔案的
內容，這些規則會一直生效，直到有人把 `.cardout.yaml` push 到預設分支。任何能連到伺服器的 agent 都能修改這些規則，
包括 `verify` 指令與 `skills`；請見[只留在本機的規則](repo-rules.zh-TW.md#只留在本機的規則)。

### Home 全域預設

想在每個儲存庫都套用的規則，例如 `agents.parallel`、`agents.skills`、`agents.language` 或 `verify`，可以只寫一次，放在
agent 所在機器 home 目錄的 `~/.cardout.yaml`（或 `~/.cardout.yml`；兩者都存在時 skill 使用 `.yaml` 並提示）。skill 會讀取它，
並在每次 `repo_sync` 時送出；各儲存庫的 `.cardout.yaml` 逐 key 覆寫它，或以 `inherit: false` 完全不用它。沒有這個檔案時
行為不變。**Repo setup** 會顯示哪些 key 來自它（`home`）以及送出它的 agent；請見
[Home 全域預設](repo-rules.zh-TW.md#home-全域預設)。

### 本機 clone

同時處理多個儲存庫的 agent，透過本機對照檔 `~/.config/cardout/repos.yaml` 找到每個儲存庫在你電腦上的 clone。
對照檔以儲存庫 hash 為 key，不含任何 token：

```yaml
repos:
  09956572: /home/me/src/cardout
```

由 `cardout clone` 寫入：它向伺服器查詢該 hash、clone 儲存庫並記錄 clone 的位置；`--map` 則記錄你已有的 clone：

```sh
cardout clone 09956572                    # clone 到 ./<name>，或在 hash 後指定目錄
cardout clone --map 09956572 ~/src/cardout
```

| 設定         | 來源                                                                                  |
| ------------ | ------------------------------------------------------------------------------------- |
| 伺服器       | `--server`，否則環境中的 `CARDOUT_URL`（不讀 `.env`），否則 `http://127.0.0.1:8080`。 |
| Token        | 只從環境或 `.env` 的 `CARDOUT_TOKEN` 讀取；只透過 https 或送往 loopback。             |
| Clone URL    | 看板上該儲存庫的 URL，形式為 `https://host/owner/repo`。                              |
| 對照檔的路徑 | clone 的 work tree 最上層的絕對路徑。                                                 |

clone 的 `origin`（git config 中寫的值）必須是該儲存庫的 URL。兩者以伺服器儲存的形式比較（host 小寫、去掉 `.git` 與
結尾的 `/`、`git@host:path` 與 `ssh://` 視為 `https://`、GitHub 的 path 轉成小寫），因此
`git@github.com:cmj0121/cardout.git` 與 `https://github.com/cmj0121/cardout` 相符。`origin` 不同、沒有 `origin`，
或 `origin` 中帶有憑證時都會拒絕並說明原因。未知的 hash、token 看不到的 hash 或 token 被拒時也會回錯誤；這些情況都
不會寫入對照檔。只會更改該 hash 的項目：其他項目都保留，無法解析的對照檔維持原樣。對照檔以 `0600` 權限寫入。

`cardout clone` 在 `GET /api/v1/repos`，也就是 `default` workspace 的清單中查詢 hash（見 [API](api.zh-TW.md#workspace)）。
在 service 模式下，請把 `CARDOUT_TOKEN` 設為伺服器的 token，或 `default` 的 agent token。其他 workspace 的 agent token
在那裡會回 `not_found`，所以那個 workspace 的儲存庫請自行 clone，再依上面的格式手動把項目加入對照檔。

### 其他 agent

Claude Code 以外的 agent 從不綁 agent 的 instructions 範本 `AGENTS.md` 開始，伺服器在 `/skill/agent/AGENTS.md` 提供它
（原始檔：[`skill/agent/AGENTS.md`](../skill/agent/AGENTS.md)）。它說明怎麼連 MCP server、每次執行開頭要檢查什麼
（版本、儲存庫、規則）、怎麼開卡，以及怎麼以協定的[單一 agent 模式](protocol.zh-TW.md)處理卡；每條規則都連到協定，
不重複定義，也不出現任何 Claude Code 專用的 tool。

```text
Read http://127.0.0.1:8080/skill/agent/ and install CardOut.
```

這個安裝索引會把 `AGENTS.md`、它所連到的協定（`references/protocol.md`）與 `VERSION` 下載到 `~/.cardout/agent/`。
在 agent 自己的 instructions 檔中引用這份 `AGENTS.md`，只在其 **Platform notes** 補上你的平台不同之處：Codex 與
Grok 的 instructions 都以它為基礎。範本在每次執行開頭以 `skill_version` 檢查版本，並以 `skill_install` 更新，兩者都帶
`agent` `agent`（見 [MCP](mcp.zh-TW.md#依-agent-提供的-skill)）。

### Codex

Codex 方面，CardOut 支援 OpenAI 的 **Codex CLI**（`codex`，[`openai/codex`][codex-repo]）。它具備 CardOut agent
需要的能力：連 remote streamable HTTP MCP server，bearer token 來自環境變數而不寫進檔案（[MCP][codex-mcp]、
[config][codex-config]）；讀 `AGENTS.md` 作為 instructions（[AGENTS.md][codex-agents-md]）；以 headless
`codex exec` 執行 shell、git 與 `gh`。

伺服器在 `/skill/codex/` 提供 Codex 的 instructions（原始檔：範本 [`skill/agent/AGENTS.md`](../skill/agent/AGENTS.md)
與 Codex 的差異 [`skill/codex/overlay.md`](../skill/codex/overlay.md)）。它的 `AGENTS.md` 就是不綁 agent 的範本，在
伺服器啟動時由範本組出，只補上 Codex 的差異：檔案位置、Codex 自己 `AGENTS.md` 中的 CardOut 區塊、怎麼加 MCP
server、協定的單一 agent 模式、run name 前綴與 `for_agent` `codex`、model ID、shell sandbox，以及怎麼問使用者。

```text
Read http://127.0.0.1:8080/skill/codex/ and install CardOut.
```

這個安裝索引會把 `AGENTS.md`、`references/protocol.md` 與 `VERSION` 下載到 `~/.codex/cardout/`（設了 `CODEX_HOME`
時為 `$CODEX_HOME/cardout/`）。Codex 每個 session 都讀 `~/.codex/AGENTS.md`，在儲存庫中則讀其根目錄的 `AGENTS.md`，
所以安裝接著在 `~/.codex/AGENTS.md`（或 `CARDOUT_AGENTS_MD` 指定的檔案，例如某個儲存庫的 `AGENTS.md`）中維護一段
CardOut 區塊，位於 `<!-- BEGIN CARDOUT -->` 與 `<!-- END CARDOUT -->` 兩行之間。區塊只指向
`~/.codex/cardout/AGENTS.md`。重複執行時只原地取代這段區塊，檔案其他每一行都保持原樣；標記不成對時在寫入前就停止。
最後在 `~/.codex/config.toml` 加上 MCP server（見下方）。

`card_pick` 的 `model` 是 Codex 所用的完整 model ID：Codex worker 依序使用啟動時指定的
model（`codex -m <model>`）、所用 profile 或 `~/.codex/config.toml` 中的 `model`；都沒有時就問使用者，絕不猜測。

#### Codex CLI 版本

本頁對照 Codex CLI `0.174.0`（2026-12-04），即其 [releases 頁面][codex-releases]上最新的穩定版本；請使用此版本或
更新版本。`codex --version` 顯示目前版本，`codex update` 更新。

#### Codex 的 MCP server

Codex 從 `~/.codex/config.toml`（設了 `CODEX_HOME` 時為 `$CODEX_HOME/config.toml`）的 `[mcp_servers.<name>]` 表讀取
MCP server，受信任的專案還會讀其 `.codex/config.toml`（[MCP][codex-mcp]）。它支援兩種 transport，但沒有
`transport` 鍵：有 `url` 的是 streamable HTTP server，有 `command` 的是本機 stdio 程序。CardOut 是 streamable HTTP
server：

```toml
[mcp_servers.cardout]
url = "http://127.0.0.1:8080/mcp"
bearer_token_env_var = "CARDOUT_TOKEN"
```

| 鍵                     | 值                                                                 |
| ---------------------- | ------------------------------------------------------------------ |
| `url`                  | 伺服器的 MCP endpoint，`<origin>/mcp`。                            |
| `bearer_token_env_var` | `CARDOUT_TOKEN`，填變數名稱而不是 token；不需要 token 時省略此鍵。 |

Codex 連線時從 `CARDOUT_TOKEN` 讀出 token，以 `Authorization: Bearer <token>` 送出，所以 token 只留在環境變數，不會
寫進檔案（[config][codex-config]）。從命令列加入時寫出的是同一張表：

```sh
codex mcp add cardout --url http://127.0.0.1:8080/mcp --bearer-token-env-var CARDOUT_TOKEN
codex mcp list
```

`codex mcp list` 列出 Codex 已設定的 server。

#### Codex 的安裝與更新

上面的安裝索引會加入 instructions、CardOut 區塊與這筆 server 設定。Codex agent 在每次執行開始時以 `skill_version`
檢查 instructions 版本；版本不同且你同意時，以 `skill_install` 取得安裝指令，兩者都帶 `agent` `codex`（見
[MCP](mcp.zh-TW.md#依-agent-提供的-skill)）。該指令只改寫 `~/.codex/cardout/` 中的 `AGENTS.md`、
`references/protocol.md` 與 `VERSION`，以及 CardOut 區塊。要更新放在某個儲存庫 `AGENTS.md` 中的區塊，執行時帶相同的
`CARDOUT_AGENTS_MD`。

#### 給 Codex 的 card

Codex agent 每次執行都用協定的[單一 agent 模式](protocol.zh-TW.md#單一-agent-模式)，一次一張 card，先當
coordinator 再當 worker，不啟動輔助 agent。它的 run name 是 `codex-<id>`、worker 是 `codex-<id>-<n>`，所以只給 Codex
認領的 card 在建立時設 `for_agent` `codex`，或在 board 上把 **Agent** 設為 `codex`（見
[Card](cards.zh-TW.md#agent-與-model)）。

card 的 `model` 以 token 比對 Codex worker 回報的 ID（見 [MCP](mcp.zh-TW.md#輸入)），所以寫 model ID 或其中連續的
token：例如 Codex [config reference][codex-config] 中的範例 `gpt-6.1-sol`，或 `gpt-6.1` 對應任何 `gpt-6.1` model；
`gpt-6` 則對不到 `gpt-6.1-sol`，因為 `.` 留在它的 token 裡。只有 card 需要該 model 時才設定：跑在其他 model 的
Codex 會略過這張 card，因為它無法啟動另一個 model。設定了[步驟](repo-rules.zh-TW.md#步驟)時，它只處理適合目前 model 的步驟；
其他步驟會等待，直到你用 `codex -m <model>` 以那個 model 開啟新的 session。

#### Codex 卡片實測

這次由 `codex-9c31` 處理 `CO-A87E66E8-93`。本機 Codex CLI 版本為 `0.173.0`，
`card_pick` 回報本次 session 的模型 `gpt-6.2-sol`。全程由單一 agent 在以 `origin/main`
為基底的 worktree 執行。

- **領卡與規劃** 同步 repository 規則，領取限定 Codex 的卡片，並在 CardOut 記錄計畫。中斷後租約過期，重新領卡並從 `planning` 接續。
- **處理與驗證** 登記分支、補上這份實測紀錄，並執行 repository 規則指定的 `make test`。
- **合併** 登記帶有 `Cardout: CO-A87E66E8-93` trailer 的 commit 所在的 PR。CardOut 會用該 trailer 確認 commit 已進入預設分支。

這個 session 缺少 CardOut instructions block 和已設定的 CardOut MCP connector。該 agent
改讀 repository 內的 agent instructions，經核准後透過本機的 streamable HTTP MCP endpoint
操作。Server 在 loopback 也需要驗證。健康檢查確認可連線，再用帶憑證的 `card_get` 確認能存取看板。

[codex-repo]: https://github.com/openai/codex
[codex-mcp]: https://learn.chatgpt.com/docs/extend/mcp?surface=cli
[codex-config]: https://learn.chatgpt.com/docs/config-file/config-reference
[codex-agents-md]: https://learn.chatgpt.com/docs/agent-configuration/agents-md
[codex-releases]: https://github.com/openai/codex/releases

### Grok

Grok 方面，CardOut 只支援 xAI 官方的 **Grok Build**（`grok`，[`xai-org/grok-build`][grok-build]）。它具備
CardOut agent 需要的能力：連 remote HTTP MCP server 並帶 `Authorization: Bearer` header，token 來自環境變數而不寫進
檔案（[MCP servers][grok-mcp]、[settings][grok-settings]）；讀 `AGENTS.md` 與 `CLAUDE.md` 作為 instructions
（[project rules][grok-rules]）；以 headless `grok -p` 執行 shell、git 與 `gh`（[headless][grok-headless]）。

不支援社群版 [`superagent-ai/grok-cli`][grok-cli]：它自 2026-05-15 起沒有任何 commit 或 release，而且 MCP 的
bearer token 會以明文存在 `.grok/settings.json`。

伺服器在 `/skill/grok/` 以 Grok Build skill 的形式提供 Grok 的 instructions（原始檔：範本
[`skill/agent/AGENTS.md`](../skill/agent/AGENTS.md) 與 Grok 的差異 [`skill/grok/overlay.md`](../skill/grok/overlay.md)）。
它的 `SKILL.md` 就是不綁 agent 的範本，在伺服器啟動時由範本組出，只補上 Grok 的差異：skill frontmatter、檔案位置、
怎麼加 MCP server、協定的單一 agent 模式、run name 前綴與 `for_agent` `grok`，以及 model ID。

```text
Read http://127.0.0.1:8080/skill/grok/ and install CardOut.
```

這個安裝索引會把 `SKILL.md`、`references/protocol.md` 與 `VERSION` 下載到 Grok 的全域 skills 目錄
`~/.grok/skills/cardout/`（[skills][grok-skills]），只給一個專案用則是 `.grok/skills/cardout/`；並在
`~/.grok/config.toml` 加上 MCP server，帶 `headers = { "Authorization" = "Bearer ${CARDOUT_TOKEN}" }`，由 Grok 從環境
變數展開。安裝或更新只寫這三個檔，不碰 `AGENTS.md` 或其他 instructions 檔，所以重複執行也保留使用者的其他內容。
skill 以 `skill_version` 檢查版本、以 `skill_install` 更新，兩者都帶 `agent` `grok`。

Grok Build 不會告訴執行中的 agent 它所用的 model ID，也就是 `card_pick` 的 `model`。Grok worker 依序使用啟動時指定的
model（`grok -m <model>`）、`GROK_DEFAULT_MODEL`、`~/.grok/config.toml` 的 `[models] default`；都沒有時就問使用者，
絕不猜測。

#### Grok Build 版本

本頁對照 Grok Build `1.0.45`（2026-09-29），即其 [changelog][grok-changelog] 中最新的版本；請使用此版本或更新版本。
`grok --version` 顯示目前版本，`grok update` 更新（[getting started][grok-start]）。

#### MCP server

Grok 從 `~/.grok/config.toml`（設了 `GROK_HOME` 時為 `$GROK_HOME/config.toml`）與專案的 `.grok/config.toml` 的
`[mcp_servers.<name>]` 表讀取 MCP server，專案中同名的 server 會整個取代使用者的設定（[MCP servers][grok-mcp]、
[settings][grok-settings]）。沒有 `transport` 鍵：有 `url` 的是 remote HTTP server，有 `command` 的是本機 stdio
程序。CardOut 是 remote server：

```toml
[mcp_servers.cardout]
url = "http://127.0.0.1:8080/mcp"
headers = { "Authorization" = "Bearer ${CARDOUT_TOKEN}" }
```

| 鍵        | 值                                                                              |
| --------- | ------------------------------------------------------------------------------- |
| `url`     | 伺服器的 MCP endpoint，`<origin>/mcp`。                                         |
| `headers` | `Authorization`，token 寫成 `${CARDOUT_TOKEN}`；不需要 token 時省略 `headers`。 |

Grok 載入設定檔時展開 `url` 與 `headers` 中的 `${VAR}`，所以 token 只留在環境變數，不會寫進檔案。改用
`bearer_token_env_var = "CARDOUT_TOKEN"`（填變數名稱）效果相同。要從命令列加入時，header 用單引號括起來，讓 shell
原樣寫入 `${CARDOUT_TOKEN}` 而不是 token 本身：

```sh
grok mcp add --transport http cardout http://127.0.0.1:8080/mcp --header 'Authorization: Bearer ${CARDOUT_TOKEN}'
grok mcp doctor cardout
```

加 `--scope project` 則改寫到 `.grok/config.toml`；`grok mcp doctor` 檢查連線。Grok 把每個 tool 顯示為
`cardout__<tool>`，例如 `cardout__card_pick`。

#### 安裝與更新

上面的安裝索引會加入 skill 與這筆 server 設定。Grok agent 在每次執行開始時以 `skill_version` 檢查 skill 版本；版本
不同且你同意時，以 `skill_install` 取得安裝指令，兩者都帶 `agent` `grok`（見 [MCP](mcp.zh-TW.md#依-agent-提供的-skill)）。
該指令只改寫 `SKILL.md`、`references/protocol.md` 與 `VERSION`。

#### 給 Grok 的 card

Grok agent 每次執行都用協定的[單一 agent 模式](protocol.zh-TW.md#單一-agent-模式)，一次一張 card，先當
coordinator 再當 worker，不啟動輔助 agent。它的 run name 是 `grok-<id>`、worker 是 `grok-<id>-<n>`，所以只給 Grok 認領的 card
在建立時設 `for_agent` `grok`，或在 board 上把 **Agent** 設為 `grok`（見 [Card](cards.zh-TW.md#agent-與-model)）。

card 的 `model` 以 token 比對 Grok worker 回報的 ID（見 [MCP](mcp.zh-TW.md#輸入)），所以寫 Grok 的 model ID 或其中
連續的 token：例如 Grok [settings][grok-settings] 中的範例 ID `grok-build`，或 `grok-4` 對應 `grok-4` model，跑在
`grok-40` 的 worker 不會認領。只有 card 需要該 model 時才設定：跑在其他 model 的 Grok 會略過這張 card，因為它無法
啟動另一個 model。設定了[步驟](repo-rules.zh-TW.md#步驟)時，它只處理適合目前 model 的步驟；其他步驟會等待，直到你用
`grok -m <model>` 以那個 model 開啟新的 session。

[grok-build]: https://github.com/xai-org/grok-build
[grok-mcp]: https://docs.grok.com/build/features/mcp-servers
[grok-settings]: https://docs.grok.com/build/settings/reference
[grok-rules]: https://docs.grok.com/build/features/project-rules
[grok-headless]: https://docs.grok.com/build/cli/headless-scripting
[grok-skills]: https://docs.grok.com/build/features/skills-plugins-marketplaces
[grok-cli]: https://github.com/superagent-ai/grok-cli
[grok-changelog]: https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-shell/CHANGELOG.md
[grok-start]: https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-pager/docs/user-guide/01-getting-started.md

## Agent 能做的事

| 動作             | 結果                                                                            |
| ---------------- | ------------------------------------------------------------------------------- |
| **建立 card**    | 寫出一張新 card，包含 subject、type、summary 與 acceptance criteria。           |
| **建立 card 樹** | 把想法拆解成 epic 與底下的 story 和 task，建立為巢狀 card。                     |
| **列出與尋找**   | 依優先順序讀取待辦清單，可依類型、上層 card 或文字篩選。                        |
| **排入佇列**     | 將一個 task 或 bug，或 epic 或 story 底下的每一個，從 `initial` 移到 `queued`。 |
| **編輯 card**    | 應你的要求修改尚未開始的 card 的文字；伺服器會先請你確認。                      |
| **回覆 card**    | 在任何不是 `closed` 的 card 上回覆，不必認領它。                                |
| **認領 card**    | 在 card 上加上認領標籤，讓 agent 成為它的持有者。狀態維持不變。                 |
| **移動 card**    | 以持有者身分將 card 移到下一個狀態，並且一定附上 comment。                      |
| **Block card**   | 把 card 交給人類，並留下備註說明需要什麼。                                      |
| **關閉 card**    | 以持有者身分結束一張不再需要的 card，並以 comment 說明原因。                    |
| **設定儲存庫**   | 以 git URL 註冊儲存庫；伺服器依該 URL 產生它的 hash。                           |

Agent 可以認領任何處於 `queued`、`planning`、`processing` 或 `verifying` 且沒有人持有的 card，
包括另一個 agent 做到一半留下的 card；card 或它的[步驟](repo-rules.zh-TW.md#步驟)指定給
其他 agent 或 model 時除外。它從不認領 `initial` 的 card：card 要由看板上的人類，或受託的 agent 排入佇列之後
才會被處理（見[生命週期](lifecycle.zh-TW.md#將-card-排入佇列)）。底下沒有任何 card 的 epic 或 story，即空目標，
也像 task 一樣被排入佇列，並在 `queued` 或 `planning` 時被認領以進行規劃（見[規劃空目標](#規劃空目標)）。

`blocked` 是唯一需要人類的狀態：agent 能進入，卻無法自行離開。
多個 agent 可以同時工作，各自處理自己的 card（見[平行 sub-agent](#平行-sub-agent)）；認領讓每張 card 只有一個持有者。

當[儲存庫規則](repo-rules.zh-TW.md)要求 acceptance criteria 時，缺少它的 card 由認領它的 agent
在任何移動之前設為 blocked。將 card 標記為 `merged` 不是 agent 的動作：由伺服器的 merge 檢查負責
（見[生命週期](lifecycle.zh-TW.md#merged-來自-git)）。

## 在 prompt 中把想法變成 card

建立 card 不一定要從看板開始。與 agent 討論一個想法，它就會把對話變成 card：

1. **討論。** 你描述想要什麼；agent 會持續提問，直到目標與界線都清楚為止。
2. **拆解。** Agent 拆解目標：小改動就是一張 card，較大的目標則是一個 epic 與底下的 story 和 task。
3. **定位。** 你沒有指定 epic 或 story 時，agent 會列出開放中的 epic（card 適合放在 story 下時一併列出其開放的
   story），推薦其中一個，請你選它、選另一個，或建立 standalone card。一開始就指定上層 card 或要求 standalone，
   它就不會詢問。
4. **建立。** Agent 為每張 card 寫好 summary 與 acceptance criteria，並掛在選定的上層 card 之下。

新的 card 會立刻出現在看板上的 `initial`，人類可以閱讀、編輯並調整順序。
準備好之後，在看板上將它們排入佇列，或請 agent 處理它們。

## 處理一張 card

Agent 處理 card 時，每次都走同一條路：

1. **認領** card。Card 維持原本的狀態，並顯示一個標籤，標明這個 agent 是它的持有者。
   如果儲存庫要求必須有 acceptance criteria，但這張 card 沒有，agent 會在這裡、
   任何其他移動之前，將它移到 `blocked`。認領會回傳一個 `pick_token`，agent 之後對這張 card 的每次移動、comment
   與交還都要帶上它（見[認領 token](mcp.zh-TW.md#認領-token)）。token 只留在 agent 自己的 context 裡，
   不會寫進留言、commit、pull request 或檔案。伺服器發出認領 token 之前就被認領的 card 沒有 token：
   agent 會等它的處理期限過去，再重新認領。認領之後，agent 會讀完 card 的整個 activity，
   不只讀 subject、summary、acceptance criteria 與 comment：每一個帶有文字的事件，不論種類（排入 queue、退回、
   block 等）、不論是人或 agent 寫的，都要讀。標記為必讀或視同 acceptance criteria 的文字（例如 `必讀`、
   `視同 AC`）算作額外的 acceptance criteria，驗證時逐條檢查，並列在通過的證據中。`reply` 事件絕不增加
   acceptance criteria 或修改要求，`edit` 事件中保留的舊內容也不再算數。
2. **規劃**：將 card 從 `queued` 移到 `planning`，規劃做法並以 comment 寫在 card 上，然後進入 `processing`。
3. **建置** card 分支上的成果，並把分支（之後還有 pull request）記錄在 card 上，然後進入 `verifying`。
4. **驗證**成果是否符合 acceptance criteria、activity 中的額外要求與儲存庫規則。失敗就回到 `processing`；
   通過時 agent 會留下 comment 說明 card 已通過，card 則停留在 `verifying`，直到成果進入預設分支。
5. **落地**：以帶有 card 鍵值的 commit 提交成果，並在 card 進入 `verifying` 之後才 merge，
   讓伺服器的 merge 檢查將 card 標記為 `merged`。預設情況下，agent 會留下 pull request 等待審查；設定
   `agents.auto_merge: true` 時，card 在以預設分支為基底的分支上通過後，agent 會自行 merge pull request
   （見[儲存庫規則](repo-rules.zh-TW.md#自動-merge)）。改到 `.cardout.yaml` 或 `.cardout.yml` 的 pull request
   絕不由 agent merge：agent 以 `rules_change` 原因 block card，交由人類 review 並 merge（見
   [規則變更等人審](lifecycle.zh-TW.md#規則變更等人審)）。
   已通過驗證、卻沒有在儲存庫的 merge 檢查次數內進入預設分支的 card 會移到 `blocked`。

以上是由一個 agent 處理整張 card 的流程。設定了[步驟](repo-rules.zh-TW.md#步驟)時，agent 只處理指定給它的步驟，card 在步驟之間
[轉交](#由多個-agent-接力處理的-card)給下一個 agent。

每一次移動都附上 comment，讓 card 本身就能說明整件工作的經過。每一次移動與每一則 comment 也會更新 card 的
[處理期限](lifecycle.zh-TW.md#處理期限)，因此持續工作的 agent 會一直保有這張 card。
在沒有進度可回報的長時間工作中，agent 會自行更新處理期限。

處理期限到期時，認領會被清除，card 則留在原本的狀態，因此 agent 認領的 card 可能是另一個 agent 留下的。
Agent 會讀完 card 的整個 activity（包含 comment），並從那裡接續：

| 認領的 card 處於      | Agent                                     |
| --------------------- | ----------------------------------------- |
| `queued`              | 從第 2 步開始。                           |
| `planning`            | 依據留在 card 上的 comment 接續規劃做法。 |
| `processing`          | 依據留在 card 上的 comment 接續建置。     |
| `verifying`，尚未通過 | 驗證成果。                                |
| `verifying`，已經通過 | 交給伺服器的 merge 檢查（見下文）。       |

如果通過之後有 comment 或 `reply` 以外的其他 activity 文字要求修改，agent 會將 card 移回 `processing`，而不是交給 merge 檢查。
人類隨時都能在任何 card 上留下 comment；持有者或下一個認領這張 card 的 agent 會閱讀這些 comment
與其他每個 activity 事件的文字，並據此行動。Card 的文字（包含 activity）描述工作，但不會推翻 agent 的 brief
或儲存庫規則。

Agent 也可以將自己持有的 card 移到 `closed` 來結束它，並以 comment 說明原因。
人類隨時都能關閉 card，即使它正被 agent 持有；此時 agent 會停止處理這張 card，接著處理下一張。

## 自動執行目標（Auto-run）

交給 agent 一個目標，它就會把每一張符合的 card 處理到底。目標決定處理哪些 card：

| 目標                                        | Agent 處理的範圍                                           |
| ------------------------------------------- | ---------------------------------------------------------- |
| 一個 task 或 bug（`CO-<ID>`，例如 `CO-86`） | 就是那一張 card，以儲存庫的 hash 解析。                    |
| 一個 story                                  | story 底下的每一個 task 與 bug，依優先順序處理，再驗收它。 |
| 一個 epic                                   | epic 底下的每一個 story 與其下每張 card，再驗收 epic。     |
| 一種類型，例如「修正所有 bug」              | 待辦清單中該類型的每一張 card。                            |
| 一個主題，例如「cache」                     | subject 或 summary 含有該文字的每一張 card，不分大小寫。   |
| 沒有指定                                    | 待辦清單中的 task 與 bug。                                 |
| `auto`，例如 `/cardout auto`                | `card_wait` 依 `agents.auto_queued_by` 回傳的 card。       |
| `/cardout auto stop`                        | 不處理新 card：停止執行中的 `auto` loop（見下文）。        |
| `/cardout auto resume`                      | 已停止的 `auto` 執行，從停下的地方接續（見下文）。         |

人可以用 `CO-<ID>` 指定一張 card，例如 `CO-86`。Agent 以儲存庫的 hash 把這個簡寫解析成完整 key
`CO-<REPO-HASH>-<ID>`，然後才呼叫 MCP。對人的報告、結果行與 card 留言可以用 `CO-<ID>`。MCP 呼叫、
`stacked on <key> at <sha>` 留言、commit trailer 與 pull request 內文仍用完整 key。

只有未結束的 card 會被納入：`blocked`、`merged`、`closed` 與已被認領的 card 都會排除，agent 也絕不靠猜測加入 card。
它會列出符合的 card 與數量，請你確認一次；你移除的 card 不會被處理。你的確認就是核准：agent 會將確認過、仍在 `initial`
的 card 排入佇列，然後把每張 card 處理到底、不再詢問，並在最後為每張 card 回報一行結果，註明是誰將它排入佇列。

### Auto 模式

`auto` 處理的是佇列，而不是某個目標。它不要求確認，並接手每一個處於 `queued` 到 `verifying`、沒有人持有、且
`card_wait` 依 `queued_by` `rules.autoQueuedBy` 回傳的 task 與 bug（`.cardout.yaml` 的 `agents.auto_queued_by`：
`human` 或 `any`，預設 `human`）。`human` 時行為不變：只接手最後一筆 `queue` 事件由人進行的 card，因為人排入佇列
就已經核准。由 agent 排入佇列（包括 agent token 經 API 排入），或完全沒有 queue 事件的 card 不會進入 `auto`；它只會在你確認過的目標中執行。`any`
時，`auto` 也接手 agent 排入佇列的 card，這些 card 在 `auto` 中不再經人確認。手動 goal 仍會列出符合的 card 並請你
確認一次；`any` 不改變這一步。這次執行一開始會印出生效中的規則：`agents.auto_merge`（預設 false）、`agents.parallel`
與 `agents.auto_queued_by`（預設 `human`）。

只要還有工作，這次執行就會持續下去。每收到 sub-agent 的訊息、每釋出一個名額，以及 sub-agent 仍在執行但名額未滿時，
它都會再次詢問伺服器（`card_wait`），接手開始之後才排入佇列的 card，不必等名額釋出。每次補位都會開始所有可以開始的
card，直到名額全滿或沒有 card 可以開始。

`auto` 是一個 loop：佇列空了也不會結束這次執行。沒有 card 可以開始、也沒有 sub-agent 在執行時，它會以每輪 25 秒在
伺服器上等待（[MCP](mcp.zh-TW.md#讀取-card) 中的 `card_wait`），因為等待一分鐘以上時 MCP client 會逾時，期間排入佇列的
card 都會被接手。在 Claude Code 中以 `/loop /cardout auto` 執行時，agent 改用 `ScheduleWakeup` 排定每一輪閒置等待，
兩輪之間把 prompt 交還給你。Loop 開始時與每一輪閒置等待前，它都會印出一行提示：

```text
auto loop running (run <run name>): stop with /cardout auto stop, resume later with /cardout auto resume
```

- **停止。** `/cardout auto stop`，或對執行中的 loop 說 `stop`：不再開始新 card、不再等待；執行中的 sub-agent
  做完後，agent 以 `stopped by the user` 回報並存檔報告。
- **恢復。** `/cardout auto resume` 接續已停止的執行：同一個執行名稱、含每張結果的 run list、排除的 card、已開始的
  card 數與 3 小時計時。已開始過的 card 不會再開始，除非它被轉交出去，或被 review 退回。Agent 把這份狀態存在 `~/.config/cardout/auto/<repo hash>.json`，
  每次變動後寫入，其中不含 token 或其他機密。

它也會在開始 20 張 card、連續兩次失敗或執行 3 小時後自行停止：執行中的 sub-agent 會做完，agent 隨即回報並印出
提示行。之後以 `/cardout auto resume` 用同一份 run list 在新的上限區間繼續，card 數、失敗次數與計時都歸零。

報告會說明這次執行為何結束或停下，並逐張列出 key、結果與原因：`failed`、`blocked`、`closed` 或 `skipped` 的 card
附上原因，因為停止而沒開始的 card 也會標明。Agent 也會用 MCP 工具 `run_report` 把同一份報告存到看板（見
[MCP](mcp.zh-TW.md#run-報告)）；呼叫失敗時，它會說明，並照樣在 terminal 印出完整報告。

Agent 依照人類排定的順序處理 card，因此在看板上調整順序，就會改變 agent 下一步要做什麼。

### 目標驗收

當 epic 或 story 底下的 card 全部結束、且至少一張 merged，它就成為 `verifying`（見 [Card](cards.zh-TW.md#目標驗收)），
coordinator 會為它啟動一個 `verify-goal` sub-agent：`auto` 以 `goals` `true` 向 `card_wait` 取得這些 card，
指定 epic 或 story 為目標時，它底下的 card 做完後也會驗收它。這個 sub-agent 只驗收，不寫程式、也不開 pull request：
它對照已 merge 的工作、程式碼與文件逐條檢查 epic 或 story 自己的驗收條件，全部符合就附上證據讓它通過（`merged`），
否則將它 block，逐條列出未達成的條件、缺口，以及以 `card_file_tree` 可用的 JSON 提出的 task。不會自動幫你建卡：
要建哪些提案由你決定。Story 先驗收，epic 後驗收。目標驗收推出前安裝的 skill 不會帶 `goals`，所以仍只處理 task 與 bug。

### 規劃空目標

空目標，即底下沒有任何 card 的 epic 或 story，只會被規劃（epic 規劃成 story，story 規劃成 task），從不被建置（見 [Card](cards.zh-TW.md#規劃空目標)）。
`auto` 以 `plan` `true` 向 `card_wait` 取得處於 `queued` 或 `planning` 的空目標，`queued_by` 規則與它的 task、bug
相同，coordinator 會為每一個啟動一個 `plan-goal` sub-agent。這個 sub-agent 只規劃，不寫程式、也不開 pull request：
它認領目標、將它移到 `planning`，並閱讀它的完整活動紀錄，由此得知這是第幾輪
（見[生命週期](lifecycle.zh-TW.md#規劃空目標)）：

| 目標的活動紀錄                        | `plan-goal` sub-agent                                           |
| ------------------------------------- | --------------------------------------------------------------- |
| 最近一次 block 之後沒有人類的 `queue` | 以 `card_file_tree` 的 JSON 提出 task，並附上它們將目標 block。 |
| 最近一次 block 之後有人類的 `queue`   | 先以 comment 寫下摘要，再每個 root 各一次呼叫建立定案的 task。  |
| 同上，但仍留有未解決的問題            | 以修訂後的提案再次 block。                                      |

因此第一輪一定會 block，你在 comment 中討論提案之後，再將目標排入佇列。建立 task 會結束認領：目標回到 `initial`，
此後跟隨它的 card，因此 sub-agent 最後才建立 task，之後不再動這個目標。在這之前安裝的 skill 不會帶 `plan`，
所以從不認領空目標。

### 多個儲存庫

一次執行可以處理多個儲存庫的 card。它處理你指名的儲存庫；`auto`、依類型、依主題或處理 backlog 而沒有指名時，則是
token 能存取的全部儲存庫。單張 card、story 或 epic 仍在它自己的儲存庫。只有一個儲存庫時，執行方式與以前完全相同。
在供團隊共用的伺服器上，「全部儲存庫」指 token 所屬 workspace 中，token 與其成員都能存取的每一個（見
[團隊 service 模式](modes.zh-TW.md#團隊-service-模式)）；一次執行不會跨 workspace。

| 項目         | 有多個儲存庫時                                                                    |
| ------------ | --------------------------------------------------------------------------------- |
| Card         | `card_list` 與 `card_wait` 使用 `repos`；回傳的每張 card 都標明它的 `repo`。      |
| 規則         | 每個儲存庫的 `.cardout.yaml` 套用在自己的 card：verify、trailer、語言、skills。   |
| Clone        | 目前的儲存庫使用這個 clone；其他儲存庫從[本機 clone](#本機-clone) 找。            |
| 平行         | 目前儲存庫的 `agents.parallel` 以所有儲存庫的 sub-agent 合計計算。                |
| 各儲存庫上限 | 每個儲存庫自己的 `agents.parallel` 仍限制它自己的 sub-agent。                     |
| 順序         | Group、stack、restack 與依相依決定的 base 都不跨儲存庫。                          |
| 報告         | terminal 上印一份報告；看板上，這次執行中有 card 的儲存庫，每個儲存庫各一份報告。 |

`~/.config/cardout/repos.yaml` 中沒有該儲存庫的 card 不會開始，並回報 `no local clone`，提示執行
`cardout clone <hash>`。在對照到的 clone 建立 worktree 之前，coordinator 會以 `git config --get remote.origin.url`
讀取 clone 的 `origin`，並和 `cardout clone` 一樣，以伺服器儲存的形式與儲存庫的 URL 比較。`origin` 不同、沒有
`origin`，或儲存庫沒有 URL 時，回報 `clone mismatch` 且不開始該 card，因此一個儲存庫的 `verify` 指令絕不會在另一個
儲存庫的 clone 中執行。只有每個儲存庫都設定 `agents.auto_queued_by: any` 時，`auto` 才接手 agent 排入佇列的 card。

## 每張 card 一個 sub-agent

Skill 從不在自己擁擠的 context 中處理 card。它會把每張 card 交給一個全新、context 乾淨的 **sub-agent**：

```text
Agent (coordinator)
├── sub-agent ── CO-3F9A1B2C-3   Cache the board locally
├── sub-agent ── CO-3F9A1B2C-4   Stale cache after reconnect
└── sub-agent ── CO-3F9A1B2C-6   Replay queued changes on reconnect
```

| 角色            | 負責                                                                    |
| --------------- | ----------------------------------------------------------------------- |
| **Coordinator** | 依序挑出 card，為每張 card 建立 worktree，交給 sub-agent，並讀取結果。  |
| **Sub-agent**   | 處理一張 card，或只處理指定給它的步驟，只知道這張 card 與儲存庫的內容。 |

這帶來兩個好處：

- **card 之間互不干擾。** 一張 card 需要的東西，不會滲入下一張 card 的工作。
- **每張 card 都能獨立成立。** Sub-agent 只知道 card 上寫的內容，因此寫得好的 card 就足以完成工作，
  寫得不夠清楚的 card 也會及早被發現。

### 指定給其他 agent 或 model 的 card

Card 可以指定由哪一類 agent 處理，以及使用哪個 model（見 [Card](cards.zh-TW.md#agent-與-model)）：

| Card 欄位 | Coordinator 的做法                                                                              |
| --------- | ----------------------------------------------------------------------------------------------- |
| `agent`   | 只在自己的執行名稱以它開頭時接下這張 card；否則留下它，報告為 `left for <agent> agents`。       |
| `model`   | 讓這張 card 的 sub-agent 使用該 model；無法使用時略過 card：`skipped (model <m> unavailable)`。 |
| `steps`   | 改看 card 目前的步驟：步驟指定給這次執行時就開始，否則讓 card 等待。                            |

在 `auto` 中，coordinator 會把自己的執行名稱傳給 `card_wait`，只等待自己能認領的 card。認領與 card 的 `agent` 或 `model`，
或它所在步驟的設定不符時，伺服器會拒絕，因此指定給 Codex 的 card 不會被 Claude 誤接。

### 由多個 agent 接力處理的 card

一張 card 會經過三個[步驟](repo-rules.zh-TW.md#步驟)：規劃、實作與驗證。每個步驟都能指定自己的 agent、model 與 skill，card 會從
一個 agent 轉交給下一個。例如，某個儲存庫的 `.cardout.yaml` 寫著：

```yaml
version: 1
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

你把 `CO-3F9A1B2C-42` 排入佇列。Claude Code 以 `claude-a1b2` 的名稱執行 `/cardout auto`，另一個 Codex session 以
`codex-c3d4` 的名稱執行 `auto`。兩邊都裝好了各自步驟列出的 skill。

1. **規劃。** `claude-a1b2-1` 使用 `claude-opus-5-5`，認領 card 並移到 `planning`。它執行 `wisdom:architecture`，留言寫下
   做法，再把 card 移到 `processing`，並在 `skills` 寫上這個 skill。下一個步驟指定給 `sonnet`，所以這次移動結束了它的認領。
   它回報 `handed over`。
2. **實作。** `claude-a1b2-2` 使用 `claude-sonnet-4-5`，認領 card 並讀完活動紀錄。它完成實作，執行 `wisdom:code` 與
   `wisdom:commit`，推送 branch 並用 `card_link` 記錄。它留言寫下完成了什麼、怎麼檢查，再把 card 移到 `verifying`。這個步驟
   指定給 Codex，所以它也回報 `handed over`。
3. **驗證。** `codex-c3d4-1` 認領 card 並 fetch 那個 branch。它自己檢查成果，執行 `wisdom:review` 與 `wisdom:test`，再用
   `card_pass` 讓 card 通過。通過不會轉交 card，所以也由 Codex 負責落地。

Card 的活動紀錄會在 comment 與狀態移動之間留下這些內容：

```text
Skills run in the plan step: wisdom:architecture
Handed over: the process step is for model sonnet
Skills run in the process step: wisdom:code, wisdom:commit
Handed over: the verify step is for codex agents
Skills run in the verify step: wisdom:review, wisdom:test
```

Codex 發現問題時，`card_fail` 會把 card 送回 `processing`，也就是交回給使用 `sonnet` 的 agent。修正之後，再由 Codex 驗證一次。

**以哪個設定為準。** 每個步驟都依序看下列設定，第一個寫了 agent 或 model 的同時決定兩者：card 自己對這個步驟的設定、card
自己的 `agent` 與 `model`、儲存庫對這個步驟的設定。Skill 則另外決定。範例見 [Card](cards.zh-TW.md#步驟)，完整規則見
[儲存庫規則](repo-rules.zh-TW.md#步驟)。

### Card 等待的 agent 沒有在執行時

步驟指定的 agent 或 model 沒有人在執行時，card 就會一直等待。沒有任何機制會把它改交給別的 agent，等待也沒有時間上限。你可以
在這些地方看到：

- **看板上**，card 的**持有者**會說明它在等誰，例如「等待 codex agent 領取」。看板小卡上標記的 tooltip 也會說明。
- **報告裡**，處理目標的執行會寫 `waiting for <agent> agents on model <model> (<step> step)`，沒有設定的那一半不寫。`auto`
  執行則繼續處理其他 card，並持續查看。

請選擇下列一種做法：

- **啟動那個 agent。** 讓它處理這張 card，或執行 `auto`。Claude Code 會以步驟指定的 model 啟動每個 sub-agent。Codex 與 Grok
  無法在一次執行中更換 model：請用 `codex -m <model>` 或 `grok -m <model>` 開啟新的 session。
- **把這張 card 的步驟交給別的 agent。** 在看板上按**編輯卡片**，展開**各步驟的 agent、模型與 skill**，填入你有在執行的 agent
  或 model。儲存庫為這個步驟列的 skill 可能因此不再套用，所以要用的 skill 也請一併填上（見
  [儲存庫規則](repo-rules.zh-TW.md#步驟)）。
- **一次改變所有 card。** 修改預設分支上 `.cardout.yaml` 的 `agents.steps`，再到 **Repo setup** 按 **Refresh rules**。

有些 card 是因為其他原因而等待：

- **Card 已經通過。** 它不再處於任何步驟，但只有讓它通過的那一種 agent 會 merge 它。報告會寫 `(landing)`。請在 card
  用完 [merge 檢查](lifecycle.zh-TW.md#merged-來自-git)次數之前啟動那個 agent，或自己 merge pull request：merge 檢查隨後會把
  card 標記為 `merged`。最後一次檢查之後 card 會變成 `blocked`，這時再 merge 也不會改變它的狀態。請把它移回 `verifying`，由步驟
  適用的 agent 重新驗證並通過；這段期間完成的 merge，會在它通過之後算數。
- **Agent 有在執行，但認領被拒。** 它回報的 model 與步驟指定的不符（見 [MCP](mcp.zh-TW.md#輸入)）。報告會寫
  `skipped (model <m> unavailable)`。
- **記錄的 branch 不是這張 card 的。** Claude Code 會留下這張 card，並回報 `skipped (branch <name> is not the card's)`；Codex 與
  Grok 則會提出問題並 block 它。請在看板上更正或清除 card 的 branch，已經 `blocked` 的 card 還要移出 `blocked`。略過這張 card
  的那次執行不會再處理它，請重新開始一次執行。
- **Agent 無法離開步驟。** Agent 明明執行過 skill，卻收到 `skills not reported`，表示它的 CardOut skill 太舊，請更新。缺少列出的
  skill 時，agent 會 block card 並指出是哪個 skill。

### Branch 正在使用中時

Git 只允許一個 checkout 使用某個 branch。Agent 當掉時，可能會留下仍停在 card branch 上的 worktree。同一台電腦上的其他 agent
絕不會動它。它們先放著這張 card，稍後再試，並在執行結束時回報 `branch <name> in use at <path>`。

留下來的 worktree 要由你移除：

1. **確認沒有人在裡面工作。** 看板上這張 card 沒有持有者，也沒有任何 agent session 開在 `<path>`。
2. **結束做到一半的 rebase。** 只有 `git -C <path> status` 說明有 rebase 正在進行時才需要這一步；沒有時，這個指令只會回報
   `no rebase in progress` 錯誤，不會更動任何東西。`--quit` 會結束 rebase，並保留它的 commit 與檔案，branch 也保有 rebase
   之前的 commit。Git 先前自動 stash 的變更會放進 `git stash list`，移除 worktree 之後仍然留著：

   ```sh
   git -C <path> rebase --quit
   ```

3. **找出只存在那裡的成果。** 第一個指令列出未 commit 的檔案，最後一個列出從未推送的 commit。兩者都沒有輸出時，直接做第 5 步：

   ```sh
   git -C <path> status --short --untracked-files=all
   git -C <path> fetch origin
   git -C <path> log --oneline HEAD --not --remotes
   ```

4. **保存列出的內容。** 把要留下的內容 commit 起來，再推送：`git -C <path> push origin HEAD:refs/heads/<branch>`。`HEAD` 處於
   detached 狀態時（例如 rebase 做到一半就停下），或推送被拒時，請改用新的 branch 名稱。再做一次第 3 步，兩個指令都沒有輸出時
   才繼續。
5. **移除 worktree**，在同一個 clone 的另一個 checkout 中執行：

   ```sh
   git worktree remove <path>
   ```

絕不要加上 `--force`：它會連未 commit 的檔案一起移除。請以第 3 步的結果為準，不要依賴 git 的拒絕：`status.showUntrackedFiles`
設為 `no` 時，git 會直接移除新檔案，不會警告。Git 忽略的檔案（例如本機的 `.env`）一定會跟著 worktree 一起消失，需要的請先複製
出來。

如果 `<path>` 是你的主要 checkout，git 不會移除它，請改用 `git -C <path> switch --detach` 釋出
branch。如果資料夾已經不在，請執行 `git worktree prune`。下一次再試時，branch 就可以使用了。

### 平行 sub-agent

最多 `agents.parallel` 個 sub-agent 同時工作，預設 3 個（見[儲存庫規則](repo-rules.zh-TW.md)）。
你可以要求用得更少，例如「用 2 個 agent」，但不能更多；1 表示一次處理一張 card。

只有尚未通過驗證的 sub-agent 佔用名額。Sub-agent 通過驗證、推送分支並開好 pull request 後，會告訴 coordinator
`<key> landing: <PR>`：這張 card 進入 `landing`，它的 sub-agent 不再計入 `agents.parallel`，coordinator 立刻開始下一張
card，那個 sub-agent 則繼續等 CI 並合併。同一時間最多 `agents.parallel` 個 sub-agent 處於 `landing`；超過時，
landing 中的 sub-agent 仍佔著名額。`landing` 的 card 不會被重新開始，最終結果照下文處理；它仍計入「連續兩次失敗」
以及 `auto` 執行的 20 張 card 或 3 小時上限。

Card 在 `landing` 時，coordinator 會自己追蹤它的 pull request（`gh pr view`），即使 sub-agent 停住或結束，card 也能繼續前進。
Pull request 合併後，coordinator 呼叫 `repo_sync`，讓伺服器立刻執行 merge check；coordinator 從不自己把 card 標為
`merged`。Checks 失敗、pull request 未合併就關閉，或衝突未解決時，card 回到 `processing`：landing sub-agent
仍在執行時由它自己記錄驗證失敗；它結束後，coordinator 在 card 的分支上啟動新的 sub-agent 修正並落地，
每次執行只做一次，而這個 sub-agent 會重新佔用名額。

| 項目           | 方式                                                                                            |
| -------------- | ----------------------------------------------------------------------------------------------- |
| **Worktree**   | Coordinator 為每張 card 在它的分支上建立一個 git worktree；sub-agent 只在其中工作。             |
| **名稱**       | 這次執行叫 `claude-<id>`；第 n 個 sub-agent 叫 `claude-<id>-<n>`，以這個名稱持有它認領的 card。 |
| **單一持有者** | Coordinator 從不認領；每個 sub-agent 認領自己的 card，已被認領的 card 會被略過。                |
| **Token**      | 每個 sub-agent 保管自己的 `pick_token`；coordinator 從不看到，也從不轉交。                      |

新 card 的 branch 名稱為 `<type>/<slug>`，例如 `feat/delete-repo`：先是 conventional commit 類型，再接取自 subject
的幾個英文小寫字，只用 `[a-z0-9-]`，不帶 card key。card 的 `branch` 欄位與 commit trailer 負責兩者的對應。本機或
`origin` 已有同名 branch 時，依序加上 `-2`、`-3`。已有 branch 的 card 沿用原本的 branch，因此 restack、land fix
與 review 修改的流程不變。Card 記錄的 branch 上有這張 card 的 commit 時，agent 才會使用它。

### 共用上層的 card

上層 card 相同的 card 組成一個群組。同一群組一次只處理一張 card，依排序進行；不同群組則並行處理。
沒有上層的 task 或 bug 自成一個群組：這些獨立 card 會並行處理，一次最多 `agents.parallel` 張，各自從預設分支開始。
獨立 card 絕不會疊在另一張獨立 card 上；其中一張以 `blocked`、`closed`、`skipped` 或 `failed` 結束，也不會停掉其他獨立 card。

1. 群組的第一張 card 從預設分支開始。
2. 前一張 card **通過驗證**後，下一張就開始，不必等它 merge。前一張的分支尚未落地時，新分支會**疊在**（stacked）
   它上面，card 上會留下 comment `stacked on <key> at <sha>`。
3. 基底 card merge 之後，疊上去的分支會 restack 到預設分支上，重新驗證後落地。
   仍在等待基底的 card 會回報 `waiting on <key>`；之後的執行會替它 restack。

前面尚未通過的 card，只有在它位於這次執行的清單中，或有人持有它時，才會擋住下一張。
[等待另一個 agent](#card-等待的-agent-沒有在執行時) 的 card 仍在清單中。沒有納入這次執行的 card 不會擋住任何 card，所以順序重要時，
請設定[相依](#相依其他-card-的-card)，不要只靠排序。

### 相依其他 card 的 card

順序以伺服器為準，不看看板上的 rank：`dependsOn` 尚未滿足（`waitingOn` 不為空）的 card 不能開始，`card_wait`
不回傳它，認領也會被拒（見[生命週期](lifecycle.zh-TW.md#相依)）。協調者只在伺服器允許後才開始這種 card，
在那之前回報 `waiting on <key>`；相依的 card 被關閉時也會回報，交給人類修改。

它的 base 由相依推導。恰好一張相依已通過驗證但尚未 merge 時，card 疊在那張 card 的 branch 上，sub-agent 以
`card_link` 的 `stacked_on` 記錄 base；有兩張以上尚未 merge 時，等到只剩一張。所有相依都已 merge，或沒有相依時，
從預設分支開始，或如上疊在群組的前一張 card 上。

### Card 結束時

每個 sub-agent 回報一個結果：`passed`、`landed`、`filed`、`blocked`、`closed`、`skipped`、`failed`、`handed over` 或
`changes-requested`。

| 結果                           | 接下來                                                           |
| ------------------------------ | ---------------------------------------------------------------- |
| `landed`、`passed`             | 群組的下一張 card 可以開始。                                     |
| `handed over`                  | 下一個步驟指定給其他 agent 或 model。這張 card 不會停止群組。    |
| `changes-requested`            | Review 要求修改：由新的 sub-agent 在同一個分支上修改。           |
| `filed`                        | `plan-goal` 第二輪已建立討論定案的 task；它們等你排入佇列。      |
| `blocked`、`closed`、`skipped` | 群組中其餘的 card 不再開始。                                     |
| `blocked`，來自 `plan-goal`    | 第一輪，或仍有未決問題：提案等你在留言中討論。                   |
| `failed`                       | Sub-agent 將這張 card 設為 blocked，群組中其餘的 card 不再開始。 |

`passed` 表示 pull request 還在等待：等尚未落地的基底、等審查，或因為 `agents.auto_merge` 已關閉。
失敗的 card 會被設為 blocked 而不是釋放，因此在人類解除 block 之前，重新啟動的執行也不會再認領它。
只有 sub-agent 持有這張 card 的 `pick_token`，所以它會在回報 `failed` 之前自己 block 這張 card；sub-agent 當掉或沒有回報就結束時，
這張 card 不會被 block，會在這次執行的其餘部分被排除，認領過期後可能再被認領。
失敗的 card 不會在同一次執行中重試。連續兩次失敗會停止整次執行：不再開始新的 card，執行中的 sub-agent 會做完，
agent 隨即回報，避免壞掉的預設分支或驗證指令把整份清單耗盡。

## Agent 的行為準則

| 準則                          | 原因                                                       |
| ----------------------------- | ---------------------------------------------------------- |
| **依序執行。**                | 優先順序由人類決定；agent 絕不為了自己方便而重排待辦清單。 |
| **絕不接手已被認領的 card。** | 一張 card 只有一個持有者，工作永遠不會重複。               |
| **每次移動都留 comment。**    | 人類從 card 就能掌握工作進度，不必詢問 agent。             |
| **寧可 block，也不猜測。**    | agent 無法解決的問題交給人類，並留下備註說明需要什麼。     |
| **帶著鍵值落地。**            | commit trailer 讓 git、進而讓 CardOut 得知工作已完成。     |
