# Agent

[English](agents.md) | 繁體中文

本文件以英文版 agents.md 為準。

CardOut 專為 Claude Code 這類 AI 程式開發 agent 打造。Agent 建立 card、認領 card、帶著它走完
[生命週期](lifecycle.zh-TW.md)並提交到 git；人類則在看板上觀察與掌舵。

## Skill 與 MCP

Agent 透過兩個角色不同的部分與 CardOut 協作：

| 部分              | 角色                                                                         |
| ----------------- | ---------------------------------------------------------------------------- |
| **CardOut skill** | 工作流程：如何建立 card、如何處理 card、何時留 comment、何時停下並 block。   |
| **MCP**           | 存取能力：在 CardOut 伺服器上讀取、建立、認領、移動 card，以及留下 comment。 |

Skill 知道該**怎麼做**；MCP 讓它**有事可做**。Skill 也是唯一在你電腦上與 git 互動的部分，因此伺服器不需要你的程式碼。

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

## Agent 能做的事

| 動作                | 結果                                                                          |
| ------------------- | ----------------------------------------------------------------------------- |
| **建立 card**       | 寫出一張新 card，包含 subject、type、summary 與 acceptance criteria。         |
| **建立 card 樹**    | 把想法拆解成 epic 與底下的 story 和 task，建立為巢狀 card。                   |
| **列出與尋找**      | 依優先順序讀取待辦清單，可依類型或上層 card 篩選。                            |
| **認領 card**       | 在 card 上加上認領標籤，讓 agent 成為它的持有者。狀態維持不變。               |
| **移動 card**       | 以持有者身分將 card 移到下一個狀態，並且一定附上 comment。                    |
| **Block card**      | 把 card 交給人類，並留下備註說明需要什麼。                                    |
| **關閉 card**       | 以持有者身分結束一張不再需要的 card，並以 comment 說明原因。                  |
| **檢查 merge 狀態** | 將處於 `initial` 到 `verifying`、commit 已進入預設分支的 card 標記為 merged。 |

Agent 可以認領任何處於 `initial`、`planning`、`processing` 或 `verifying` 且沒有人持有的 card，
包括另一個 agent 做到一半留下的 card。`blocked` 是唯一需要人類的狀態：agent 能進入，卻無法自行離開。
目前一次只有一個 agent 工作；多個 agent 同時處理待辦清單已列入規劃（見[接下來](../README.zh-TW.md#接下來)）。

Block 與檢查 merge 狀態各自還涵蓋一種情況，由[儲存庫規則](repo-rules.zh-TW.md)決定：

| 動作                | 額外的情況                                                                          |
| ------------------- | ----------------------------------------------------------------------------------- |
| **Block card**      | 缺少必要 acceptance criteria 的 card，由認領它的 agent 在任何移動之前設為 blocked。 |
| **檢查 merge 狀態** | 已通過驗證、卻沒有在儲存庫的 merge 檢查次數內進入預設分支的 card 會被設為 blocked。 |

## 在 prompt 中把想法變成 card

建立 card 不一定要從看板開始。與 agent 討論一個想法，它就會把對話變成 card：

1. **討論。** 你描述想要什麼；agent 會持續提問，直到目標與界線都清楚為止。
2. **拆解。** Agent 拆解目標：小改動就是一張 card，較大的目標則是一個 epic 與底下的 story 和 task。
3. **建立。** Agent 為每張 card 寫好 summary 與 acceptance criteria，並掛在正確的上層 card 之下。

新的 card 會立刻出現在看板上，人類可以閱讀、編輯並調整順序。

## 處理一張 card

Agent 處理 card 時，每次都走同一條路：

1. **認領** card。Card 維持原本的狀態，並顯示一個標籤，標明這個 agent 是它的持有者。
   如果儲存庫要求必須有 acceptance criteria，但這張 card 沒有，agent 會在這裡、
   任何其他移動之前，將它移到 `blocked`。
2. **規劃**：將 card 移到 `planning`，規劃做法並以 comment 寫在 card 上，然後進入 `processing`。
3. **建置** card 分支上的成果，並把分支（之後還有 pull request）記錄在 card 上，然後進入 `verifying`。
4. **驗證**成果是否符合 acceptance criteria 與儲存庫規則。失敗就回到 `processing`；
   通過時 agent 會留下 comment 說明 card 已通過，card 則停留在 `verifying`，直到成果進入預設分支。
5. **落地**：以帶有 card 鍵值的 commit 提交成果，讓 merge 檢查將 card 標記為 `merged`。
   已通過驗證、卻沒有在儲存庫的 merge 檢查次數內進入預設分支的 card 會移到 `blocked`。

每一次移動都附上 comment，讓 card 本身就能說明整件工作的經過。每一次移動與每一則 comment 也會更新 card 的
[處理期限](lifecycle.zh-TW.md#處理期限)，因此持續工作的 agent 會一直保有這張 card。
在沒有進度可回報的長時間工作中，agent 會自行更新處理期限。

處理期限到期時，認領會被清除，card 則留在原本的狀態，因此 agent 認領的 card 可能是另一個 agent 留下的。
Agent 會閱讀 card 上的 comment，並從那裡接續：

| 認領的 card 處於      | Agent                                        |
| --------------------- | -------------------------------------------- |
| `initial`             | 從第 2 步開始。                              |
| `planning`            | 依據留在 card 上的 comment 接續規劃做法。    |
| `processing`          | 依據留在 card 上的 comment 接續建置。        |
| `verifying`，尚未通過 | 驗證成果。                                   |
| `verifying`，已經通過 | 只檢查 commit 是否已進入預設分支（見下文）。 |

如果通過之後有 comment 要求修改，agent 會將 card 移回 `processing`，而不是只檢查 commit。
人類隨時都能在任何 card 上留下 comment；持有者或下一個認領這張 card 的 agent 會閱讀並據此行動。

Agent 也可以將自己持有的 card 移到 `closed` 來結束它，並以 comment 說明原因。
人類隨時都能關閉 card，即使它正被 agent 持有；此時 agent 會停止處理這張 card，接著處理下一張。

## 專注範圍

你可以讓 agent 專注於單一張 card，或一棵樹的頂端：

| 專注於           | Agent 處理的範圍                                          |
| ---------------- | --------------------------------------------------------- |
| 一個 task 或 bug | 就是那一張 card。                                         |
| 一個 story       | story 底下的每一個 task 與 bug，依優先順序處理。          |
| 一個 epic        | epic 底下的每一個 story，以及這些 story 底下的每張 card。 |

Agent 依照人類排定的順序一次處理一張 card，因此在看板上調整順序，就會改變 agent 下一步要做什麼。

## 每張 card 一個 sub-agent

Skill 從不在自己擁擠的 context 中處理 card。它會把每張 card 交給一個全新、context 乾淨的 **sub-agent**：

```text
Agent (coordinator)
├── sub-agent ── CO-3F9A1B2C-3   Cache the board locally
├── sub-agent ── CO-3F9A1B2C-4   Stale cache after reconnect
└── sub-agent ── CO-3F9A1B2C-6   Replay queued changes on reconnect
```

| 角色            | 負責                                                        |
| --------------- | ----------------------------------------------------------- |
| **Coordinator** | 依序挑出下一張 card，交給 sub-agent，並讀取結果。           |
| **Sub-agent**   | 從認領到落地處理一張 card，只知道這張 card 與儲存庫的內容。 |

這帶來兩個好處：

- **card 之間互不干擾。** 一張 card 需要的東西，不會滲入下一張 card 的工作。
- **每張 card 都能獨立成立。** Sub-agent 只知道 card 上寫的內容，因此寫得好的 card 就足以完成工作，
  寫得不夠清楚的 card 也會及早被發現。

## Agent 的行為準則

| 準則                          | 原因                                                       |
| ----------------------------- | ---------------------------------------------------------- |
| **依序執行。**                | 優先順序由人類決定；agent 絕不為了自己方便而重排待辦清單。 |
| **絕不接手已被認領的 card。** | 一張 card 只有一個持有者，工作永遠不會重複。               |
| **每次移動都留 comment。**    | 人類從 card 就能掌握工作進度，不必詢問 agent。             |
| **寧可 block，也不猜測。**    | agent 無法解決的問題交給人類，並留下備註說明需要什麼。     |
| **帶著鍵值落地。**            | commit trailer 讓 git、進而讓 CardOut 得知工作已完成。     |
