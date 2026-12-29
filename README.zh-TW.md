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
功能由作者的夢想與需求驅動，僅此而已：DDD，Dream-Driven Development。

## 特色

- **Epic、story、task 與 bug**，可巢狀排列並附上 acceptance criteria；清單的順序就是優先順序。
- **即時更新的 kanban 看板**，agent 建立、認領或移動的每張 card 都不必重新整理就會出現。
- **Agent 透過 skill 與 MCP 工作**：Claude Code 從 prompt 建立 card，再讓每張 card 在各自的 sub-agent 與
  git worktree 中完成規劃、建置、驗證與落地。
- **每個步驟都能有自己的 agent**：規劃、實作與驗證可以各自指定 agent、model 與必須執行的 skill，card 會
  [從一個 agent 轉交給下一個](docs/agents.zh-TW.md#由多個-agent-接力處理的-card)。
- **人類掌握主導權**：agent 只處理人類排入佇列的 card，`blocked` 的 card 一定等待人類。
- **由 git 決定 `merged`**：帶有 card 鍵值的 commit 進入預設分支時，card 即為 merged。
- **規則與程式碼放在一起**，寫在 `.cardout.yaml`，從預設分支讀取。
- **English 與繁體中文**：看板依瀏覽器語言顯示，在帳號選單或儲存庫設定切換後立即生效
  （[新增語系](docs/board.zh-TW.md#新增語系)）。
- **團隊共用一台伺服器**：[團隊 service 模式](docs/modes.zh-TW.md#團隊-service-模式)讓每個團隊有自己的
  workspace，成員各有角色、可只授權單一儲存庫，並有自己的 agent token 與方案；一次 agent 執行可處理其中多個儲存庫的 card。
- **伺服器管理員的控制面板**：[CardOut 管理員](docs/modes.zh-TW.md#cardout-管理員)在看板的
  [管理面板](docs/board.zh-TW.md#cardout-管理面板)查看所有使用者、儲存庫與 workspace，一次在所有地方停用某位使用者，
  並透過 Slack 或 Telegram 收到[通知](docs/modes.zh-TW.md#通知)。
- **單一 Go 執行檔**，預設使用 SQLite，也可用 PostgreSQL；預設只在本機，也可用
  [service 模式](docs/modes.zh-TW.md#service-模式)讓擁有者或團隊從任何地方使用。

## 快速開始

使用 Docker 時，`deploy/compose.yaml` 在 Caddy proxy 後方以 `http://localhost:8080` 執行 CardOut，SQLite 存於 volume；
下方的 `.env` 讓它以 service 模式執行。

1. 註冊一個 [GitHub OAuth App](https://github.com/settings/developers)，**Homepage URL** 設為
   `http://localhost:8080`，**Authorization callback URL** 設為 `http://localhost:8080/auth/github/callback`，
   並建立一個 client secret。看板以它登入；瀏覽器無法送出 token。
2. Clone 儲存庫，並以你的值寫入 `.env`：

   ```sh
   git clone https://github.com/cmj0121/cardout.git && cd cardout
   install -m 600 /dev/null .env
   cat > .env <<EOF
   CARDOUT_MODE=service
   CARDOUT_SECRET=$(openssl rand -hex 32)
   CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
   CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
   CARDOUT_OWNER=<你在 GitHub 上已驗證的 email>
   CARDOUT_ADMINS=<你的 GitHub login>
   EOF
   ```

3. 啟動它。`make up` 會建置映像檔、啟動 CardOut，等到就緒後才印出看板網址。
   預設只在 `127.0.0.1` 上發佈（以 `CARDOUT_HOST_BIND` 更改）。
   開啟該網址（未設定 `CARDOUT_PUBLIC_URL` 時為 `http://localhost:8080`）並 **Sign in with GitHub**：

   ```sh
   make up
   ```

4. 從這份 checkout 安裝 skill 並連接 Claude Code，接著在 Claude Code 執行 `/mcp`、選 `cardout` 並登入：
   瀏覽器會開啟，需要時以 GitHub 登入，再按 **Allow** 核准存取：

   ```sh
   cp -R skill/cardout ~/.claude/skills/
   claude mcp add --transport http cardout http://localhost:8080/mcp
   ```

   Script 這類無法以 OAuth 登入的用戶端，使用選用的靜態 token：在 `.env` 加入
   `CARDOUT_TOKEN=$(openssl rand -hex 32)`，並送出 `Authorization: Bearer $CARDOUT_TOKEN`
   （見 [Service 模式](docs/modes.zh-TW.md#使用-bearer-token-的用戶端)）。

5. 要共用看板，請在 **Repo setup → Members** 把成員加入 `default` workspace，並在 **Repo setup → Access** 授權儲存庫給他們。
   為多個團隊分開 workspace 需要 PostgreSQL（`pg` profile）；見[團隊 service 模式](docs/modes.zh-TW.md#團隊-service-模式)，
   其中也說明如何升級單一擁有者的伺服器。

Host 的 8080 port 必須未被占用。`make down` 會停止並移除容器，並保留 `cardout-data` volume，因此之後再執行
`make up` 時 card 仍在。`make export FILE=board.json` 把整面 board 寫成一個 JSON 檔，不含 token 或 secret；
`make import FILE=board.json` 讀回該檔。若 server 上已有相同的 repository，匯入會拒絕；
`make import FILE=board.json ON_CONFLICT=replace` 才會取代那些 repository。若想改在自己的電腦上直接執行執行檔、
不需登入也不需 token，`make build && bin/cardout serve` 會在 `http://127.0.0.1:8080` 提供看板
（見[從原始碼建置](docs/build.zh-TW.md)）。`docker run`、PostgreSQL、TLS proxy 與發行，請見
[Docker](docs/modes.zh-TW.md#docker)；自行安裝新發行版的共用部署，請見
[共用的 compose project](docs/modes.zh-TW.md#共用的-compose-project)。把伺服器開放給其他人之前，請逐項確認
[上線 production 前檢查清單](docs/modes.zh-TW.md#上線-production-前檢查清單)。

要在本機執行端到端測試，請安裝 Chrome 或 Chromium（不在常見位置時，以 `CARDOUT_E2E_CHROME` 指定執行檔），再執行
`make e2e`：它會建置 `cardout`、以 SQLite 啟動真實的 `cardout serve`，並用 headless 瀏覽器操作看板、經 `/mcp` 扮演 agent。
設了 `CARDOUT_TEST_PG_DSN=postgres://postgres@localhost:5432/postgres?sslmode=disable` 時，會再對新建的 PostgreSQL
資料庫跑一次，跑完即刪除。`ci.yml` 在每次 push 與 pull request 時兩者都會跑；見[Make 目標](docs/build.zh-TW.md#make-目標)。

## 文件

| 文件                                   | 內容                                                        |
| -------------------------------------- | ----------------------------------------------------------- |
| [架構](docs/architecture.zh-TW.md)     | 運作方式：看板、agent、伺服器與 git。                       |
| [Card](docs/cards.zh-TW.md)            | Card 的鍵值、類型、欄位與排序。                             |
| [生命週期](docs/lifecycle.zh-TW.md)    | 狀態、轉換、排入佇列、認領、處理期限與 merge。              |
| [網頁看板](docs/board.zh-TW.md)        | 在瀏覽器中處理 card。                                       |
| [Agent](docs/agents.zh-TW.md)          | Agent 如何建立、認領並處理 card。                           |
| [協定](docs/protocol.zh-TW.md)         | 每個 agent 在看板上都遵守、不綁特定 agent 的規則。          |
| [儲存庫規則](docs/repo-rules.zh-TW.md) | 各儲存庫的規則，以及它們如何生效。                          |
| [MCP](docs/mcp.zh-TW.md)               | `/mcp` 端點、為 agent 安裝，以及每個工具。                  |
| [Card API](docs/api.zh-TW.md)          | `/api/v1` 底下的 JSON API 與它的即時事件。                  |
| [模式](docs/modes.zh-TW.md)            | Standalone、公開、service 與團隊模式、憑證、儲存與 Docker。 |
| [從原始碼建置](docs/build.zh-TW.md)    | 建置與執行執行檔，以及 make 目標。                          |

## 授權

MIT — 詳見 [LICENSE](LICENSE)。
