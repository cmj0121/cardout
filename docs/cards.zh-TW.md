# Card

[English](cards.md) | 繁體中文

本文件以英文版 cards.md 為準。

**Card** 是 CardOut 中的工作單位。人類交辦的每件事、agent 做的每件事，都記錄在 card 上。

## 鍵值

每張 card 都有一個 `CO-<REPO-HASH>-<ID>` 形式的鍵值，例如 `CO-3F9A1B2C-42`：

| 部分          | 意義                                       |
| ------------- | ------------------------------------------ |
| `CO`          | 表示這是 CardOut 的 card。                 |
| `<REPO-HASH>` | 8 個十六進位字元，識別 card 所屬的儲存庫。 |
| `<ID>`        | card 在該儲存庫中的編號。                  |

一台 CardOut 伺服器可以同時追蹤多個儲存庫的 card。儲存庫 hash 讓它們的鍵值互不衝突：
`CO-3F9A1B2C-42` 與 `CO-B71C04DE-42` 是兩張不同的 card，即使鍵值被複製到其他儲存庫的 prompt 或 commit 中，
也仍然指向正確的 card。儲存庫 hash 由伺服器在儲存庫以 git URL 註冊時產生一次，並保存在看板上，而不是儲存庫的
[規則](repo-rules.zh-TW.md)檔案中，因此儲存庫在看板上改名後仍維持不變。

無論在看板上、在 prompt 中或在 git 歷史裡，人類與 agent 都以這個鍵值指稱 card。
交付 card 的 commit 會帶上它的鍵值，CardOut 正是藉此得知工作已經進入預設分支（見[生命週期](lifecycle.zh-TW.md)）。

鍵值永不變更、也不會重複使用，因此 `CO-3F9A1B2C-42` 永遠指向同一張 card。

## 類型與階層

每張 card 屬於四種類型之一：

| 類型      | 適用於                             | 上層 card          | 子 card     |
| --------- | ---------------------------------- | ------------------ | ----------- |
| **Epic**  | 需要許多工作才能達成的大型目標。   | 無：只在 top-level | Story       |
| **Story** | epic 中一個看得到、用得到的切片。  | Epic，或無         | Task 與 bug |
| **Task**  | agent 可以獨力完成的一項具體工作。 | Story，或無        | 無          |
| **Bug**   | 行為不正確、需要修正的問題。       | Story，或無        | 無          |

Card 可以掛在上層 card 之下，讓目標一步步拆解：

```text
CO-3F9A1B2C-1   Epic   Offline mode
├── CO-3F9A1B2C-2   Story  Read cards without a connection
│   ├── CO-3F9A1B2C-3   Task   Cache the board locally
│   └── CO-3F9A1B2C-4   Bug    Stale cache after reconnect
└── CO-3F9A1B2C-5   Story  Queue changes while offline
    └── CO-3F9A1B2C-6   Task   Replay queued changes on reconnect
```

正因為有這棵樹，agent 才能處理一整個目標：讓它專注於 `CO-3F9A1B2C-1`，它就會處理底下的每一張 card。

Server 強制這個層級，所以一棵樹最深就是 epic、story、task 三層。建卡（`card_file`、`card_file_tree`、REST API 或
board）以及改 card 的 parent 或 type 時，若 card 會落在它的類型不允許的位置，就回 `invalid` 並說明原因：epic 掛在任何
card 底下、story 掛在 epic 以外的 card 底下、task 或 bug 掛在 story 以外的 card 底下，或改成的新 type 底下不能容納
它現有的子 card。`card_file_tree` 會逐一檢查每張 card 與它上一層的 card，root 則對照 `parent`。

Server 強制層級之前建立的 card 不會被搬移。掛在類型不允許的 parent 底下的 card，會在 `"hierarchyViolation"` 帶出原因
（位置正確的 card 為 `null`），board 也會把它標示為不符層級規則。修改它的 subject、summary、驗收條件或其他欄位都照常
可行；只有改 parent 或 type 時才會檢查，把它移到允許的 parent 底下或 top-level 後，標示就會消失。

## Epic 與 story 的狀態

只有 task 與 bug 會被直接處理。Epic 或 story 的狀態來自它的子 card，每次讀取 card 時重新計算；還沒有子 card 的
是空目標，保留它自己的狀態（見[規劃空目標](#規劃空目標)）：

| 子 card                                          | Epic 或 story 顯示為 |
| ------------------------------------------------ | -------------------- |
| 全部是 `initial`                                 | `initial`            |
| 有子 card 已越過 `initial`，但尚未全部結束       | `queued`             |
| 全部是 `merged` 或 `closed`，且至少一張 `merged` | `verifying`          |
| 全部是 `closed`                                  | `closed`             |

本身是 story 的子 card 以它自己推導出的狀態計算，因此 epic 跟隨它的 story，story 則跟隨它的 task 與 bug。
狀態由推導而來的 card，在 API 中會顯示 `"derived": true`。

### 目標驗收

Epic 或 story 自己的驗收條件就是它的目標，子 card 做完不代表目標已達成。因此當所有子 card 都結束、且至少一張
`merged` 時，它顯示為 `verifying`，由 agent 驗收目標：agent 認領這張 epic 或 story（只有 `verifying` 的能被認領，
待規劃的空目標除外；其他狀態認領會得到 `forbidden`），對照已 merge 的工作、程式碼與文件逐條檢查它的驗收條件，不寫程式。

- **全部符合：** agent 以每一條的證據讓它通過，它變成 `merged`。
- **有缺口：** agent 將它 block。block 的說明逐條列出未達成的驗收條件與缺口，並為每個缺口提出要補的 card
  （epic 底下提 story，story 底下提 task；subject、summary、驗收條件、`depends_on`），寫成 `card_file_tree` 可直接建卡的 JSON。
  `depends_on` 指名既有 card 的鍵值，或提案中列在前面的 card 的 `ref`，絕不用 `<T1>` 這類自創的佔位符。不會自動幫你建卡：由你決定。
  在它底下建卡會讓它重新進行，新的 card 都結束後再次成為 `verifying`。你也可以在 board 上 unblock 它：改回
  `verifying` 重新驗收，或改成 `merged` 直接接受；也可以關閉它。

Story 先驗收，epic 後驗收：只有底下每個 story 都是 `merged` 或 `closed` 時，epic 才會成為 `verifying`。
在目標驗收推出前就已經 `merged` 的 epic 或 story 維持 `merged`。

Epic 或 story 不會像 task 一樣被處理：除了目標驗收，以及空目標的規劃（見下文），沒有 agent 會移動它的狀態。
它仍可在同層 card 之間調整順序，人類也仍可關閉不再需要的 epic 或 story。
已關閉的 epic 或 story 無論子 card 如何都維持 `closed`，也不能在它底下建立或移入 card；已關閉的 task 或 bug 也一樣。

### 規劃空目標

空目標是底下完全沒有 card 的 epic 或 story；底下已關閉的 card 仍然算數，所以 card 全都關閉的目標不是空目標。
它的狀態是它被設定的狀態，而非推導而來：`initial`、`queued`、`planning`、`blocked` 或 `closed`。你可以像 task
一樣將它排入佇列，agent 會認領它並依層級規劃：空的 epic 規劃成 story（各自帶著底下的 task 與 bug），空的 story 才規劃成
task 與 bug。它只會被規劃與建立 card，從不被建置，分成兩輪，中間是你的討論：

1. **agent 提案。** 它將目標移到 `planning`，閱讀它的完整活動紀錄，並一定先將它 block，附上它會建立的 card
   （subject、summary、驗收條件、`depends_on`），寫成 `card_file_tree` 可直接建卡的 JSON。被另一張提議 card 依賴的 card 列在它之前，
   並在它的 `depends_on` 中以 `ref` 指稱，絕不用 `<T1>` 這類自創的佔位符。
2. **你討論後再次排入佇列。** 在 comment 中討論提案，然後將它解除 block 到 `queued`，或到 `initial` 之後再排入佇列。
3. **agent 建立 card。** 看到你在它最近一次 block 之後排入佇列，agent 先以 comment 寫下摘要，再為每個 root
   各呼叫一次 `card_file_tree`，一個接一個，在目標底下建立討論定案的 card。若 comment 仍留有未解決的問題，它改為以修訂後的提案
   再次 block。

在空目標底下建立 card 會結束認領：目標回到 `initial`，此後就像其他 epic 或 story 一樣跟隨它的 card，直到目標驗收。
完整規則，例如 agent 如何分辨兩輪，見[生命週期](lifecycle.zh-TW.md#規劃空目標)。

## 欄位

| 欄位                    | 內容                         | 寫得好的標準                       |
| ----------------------- | ---------------------------- | ---------------------------------- |
| **Subject**             | 一行標題。                   | 在清單中不必點開就能看懂。         |
| **Type**                | epic、story、task 或 bug。   | 與工作的規模相符。                 |
| **Summary**             | 這項工作是什麼、為什麼重要。 | 第一次看到的人也能理解用意。       |
| **Acceptance criteria** | 讓 card 算完成的條件。       | 每一條都能以「是」或「否」來檢查。 |

Subject 最多 200 個字元，summary 最多 20,000 個字元；一張 card 最多有 100 條 acceptance criteria，每條最多
1,000 個字元。

Acceptance criteria 是 card 在 `verifying` 時檢驗工作成果的依據，由持有者檢驗，人類則透過 card 上的審查 comment 參與。
這項檢驗是工作成果進入預設分支前的正常流程。儲存庫可以要求必須填寫 acceptance criteria，
讓缺少它的 card 在開始工作前先交給人類處理（見[儲存庫規則](repo-rules.zh-TW.md)）。

除了欄位之外，每張 card 還會保存：

| 紀錄             | 顯示內容                                                       |
| ---------------- | -------------------------------------------------------------- |
| **分支或 PR**    | card 在建置期間，工作成果所在的位置。                          |
| **GitHub issue** | card 連結的 issue：從它匯入，或為 card 建立的。                |
| **相依**         | agent 認領它之前，它要[等待](lifecycle.zh-TW.md#相依)的 card。 |
| **活動紀錄**     | card 的每一次變更：誰建立的、每個狀態、每則留下的備註。        |

持有者在工作時記錄分支與 pull request，人類也可以在看板上設定或清除它們。

## Agent 與 model

兩個選填欄位說明 task 或 bug 由誰處理、使用哪個 model。新 card 除非有設定，兩者皆為空；空欄位不改變任何行為：
任何 agent 都能認領這張 card，model 由它的 coordinator 決定；儲存庫或 card 設定了[步驟](#步驟)時除外。

- **Agent**：可以認領這張 card 的 agent 類型，即其名稱的前綴，例如 `claude`、`codex`。以字母開頭，之後為字母、
  數字與 `-`，最多 40 個字元，以小寫儲存。
- **Model**：處理這張 card 的 sub-agent 使用的 model，例如 `opus`、`sonnet` 或完整 model ID。以字母或數字開頭，
  之後為字母、數字與 `. _ : / @ [ ] -`，最多 100 個字元。

人類在看板的新 card 表單與 card 的編輯表單中設定或清除它們；agent 可以在建立 card 時設定
（見 [MCP](mcp.zh-TW.md#建立-card)）。有設定時，card 詳細頁與看板上的小卡會顯示它們。不合法的值會被拒絕，
原因顯示在欄位旁。

設定了 **Agent** 時，名稱開頭不符（不分大小寫）的 agent 認領會被伺服器拒絕：指定 `codex` 的 card 可由 `codex-1`
認領，`claude-a1b2-3` 則不行。Coordinator 會把這種 card 留給對應類型的 agent，並在報告中說明。設定了 **Model** 時，
認領時沒回報相符 model 的會被伺服器拒絕（比對規則見 [MCP](mcp.zh-TW.md#輸入)）：指定 `opus` 的 card 可在
`claude-opus-5-5` 上認領，`claude-sonnet-4-5` 則不行。Coordinator 會讓處理這張 card 的 sub-agent 使用該 model。

活動紀錄就是 card 的來龍去脈。任何人打開 card，都能看到它如何走到現在。

## 步驟

一張 card 會經過三個步驟：**規劃**（`plan`：`queued`、`planning`）、**實作**（`process`：`processing`）與**驗證**
（`verify`：`verifying`，直到通過為止）。每個步驟都能有自己的 agent、model 與 skill，所以可以由一個 agent 規劃、另一個實作、
第三個檢查。[Agent](agents.zh-TW.md#由多個-agent-接力處理的-card) 以一張 card 為例，說明它如何經過三個 agent。

儲存庫以 `agents.steps` 為所有 card 設定步驟（見[儲存庫規則](repo-rules.zh-TW.md#步驟)）。Card 也可以為任何步驟設定自己的值：
人類在看板的**各步驟的 agent、模型與 skill** 中設定，agent 則在建立 card 時以 `steps` 設定（見
[MCP](mcp.zh-TW.md#建立-card)）。

每個步驟都依序看下列設定，以第一個寫了 agent 或 model 的為準，並由它同時決定兩者；它沒寫的那一項就是不限：

1. Card 自己對這個步驟的設定。
2. Card 自己的 **Agent** 與 **Model**。
3. 儲存庫對這個步驟的設定。

假設儲存庫以 `opus` 規劃、以 `sonnet` 實作，並由 `codex` 驗證：

| Card 的設定                              | 規劃                | 實作                 | 驗證                |
| ---------------------------------------- | ------------------- | -------------------- | ------------------- |
| 沒有設定                                 | 任何 agent，`opus`  | 任何 agent，`sonnet` | `codex`             |
| **Model** 為 `haiku`                     | 任何 agent，`haiku` | 任何 agent，`haiku`  | 任何 agent，`haiku` |
| 實作步驟的 agent 為 `grok`               | 任何 agent，`opus`  | `grok`，不限 model   | `codex`             |
| **Model** 為 `haiku`，驗證步驟為 `codex` | 任何 agent，`haiku` | 任何 agent，`haiku`  | `codex`             |

Skill 另外決定。以 card 為這個步驟列的清單優先，空清單也算，其次是儲存庫的清單。Epic 與 story 不套用儲存庫的清單；由 card 自己
指定 agent 或 model，而它的 agent 與儲存庫指定的不同時，也不套用。這時改用 `agents.skills`，伺服器不會強制執行。強制執行的 skill
必須在 card 離開步驟前回報。

Card 因為沒有人執行它的 agent 而停在某個步驟時，見
[Card 等待的 agent 沒有在執行時](agents.zh-TW.md#card-等待的-agent-沒有在執行時)。

## Routine task

Task 可以標成 **routine**：例行工作，例如處理每週的 Dependabot pull request，在同一張 card 上一輪一輪地處理，不必每次
開新卡。

| 欄位      | 內容                                             |
| --------- | ------------------------------------------------ |
| `routine` | routine task 為 `true`。只有 task 能是 routine。 |
| `round`   | 已完成的輪數，第一輪結束前是 `0`。               |

人類在新 card 表單或 card 的編輯表單勾選 **例行任務**，表單只在 task 上允許勾選；agent 在建立 card 時設定 `routine`
（見 [MCP](mcp.zh-TW.md#建立-card)）。看板上的小卡顯示 `↻ N`，即目前進行到第幾輪，card 詳細頁則顯示已完成幾輪。

每一輪結束時（它的 commit 進入預設分支，或它在沒有 branch 也沒有 pull request 的情況下通過驗證），card 回到
`initial`，等人類把下一輪排入佇列，並記一筆 `reinit` event。關閉 card 就是停止這項例行工作。沒有 card 能相依或疊在
routine task 上。詳細規則見[生命週期](lifecycle.zh-TW.md#routine-task)。

## 建立 card

Card 有三種建立方式，產生的 card 完全相同：

| 方式             | 運作方式                                                            |
| ---------------- | ------------------------------------------------------------------- |
| **網頁看板**     | 人類直接撰寫 card，選擇類型、上層 card 與它在清單中的位置。         |
| **在 prompt 中** | 人類與 agent 討論一個想法，由 agent 建立 card，甚至一整棵 card 樹。 |
| **從 GitHub**    | 已登入的人在 **Repo setup** 匯入儲存庫的 open GitHub issue。        |

Agent 從 prompt 建立 card 時，會為每一張寫好 summary 與 acceptance criteria，讓每張 card 都能直接開工。

匯入的 issue 會成為一張連結到它的 `initial` card：標題是 subject，內文是 summary，有 `bug` label 的是 bug，
其餘是 task。它還沒有 acceptance criteria，排入佇列前請先補上。再匯入一次會跳過已有 card 連結的 issue。
之後 card 的留言與回覆，以及它移到 `merged` 或 `closed`，都會寫回該 issue，除非儲存庫關閉了這項同步。見
[Card API](api.zh-TW.md#github-issue)。

反過來，儲存庫也可以設定 `github.issue_sync: all`，讓 CardOut 為每張新 card 建立 GitHub issue。在公開儲存庫中，這會公開
card 的內容；見 [GitHub issue 同步](repo-rules.zh-TW.md#github-issue-同步)。

## 以排序決定優先順序

CardOut 沒有優先等級標籤。清單的順序就是優先順序：排在上面的 card 會比下面的先處理。

- **同層的 card 彼此排序。** 一個 epic 底下的 story 有自己的順序，一個 story 底下的 task 也是。
- **人類決定順序。** 在看板上把 card 往上拖曳，它就會排到下方 card 的前面。
- **Agent 依序執行。** Agent 處理一棵 card 樹時，會依照人類排定的順序逐一處理。

單一的排序清單不會出現兩張都是「最高優先」的 card，永遠有一張排在第一。

## 尋找 card

看板可依類型篩選 card：只看 epic 掌握全貌，或只看 bug 了解待修的問題。篩選後，card 仍維持原本的順序。

## 匯出 card

Card 隨時可匯出為 CSV，包含欄位、狀態與上層 card。檔案可用任何試算表開啟，也能匯入其他工具。
