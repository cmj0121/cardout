# 生命週期

[English](lifecycle.md) | 繁體中文

本文件以英文版 lifecycle.md 為準。

每張 card 從建立的那一刻起，都會依照一組固定的狀態推進，直到成果進入 git，或不再需要為止。
狀態讓所有人一眼就能看出 card 走到哪裡、正在等誰。

## 生命週期與協定

本頁與[協定](protocol.zh-TW.md)從兩個角度描述同一批 card：

| 頁面                      | 說明什麼                                                             |
| ------------------------- | -------------------------------------------------------------------- |
| 本頁                      | 有哪些狀態、伺服器允許哪些移動，以及看板與 merge 檢查如何處理 card。 |
| [協定](protocol.zh-TW.md) | agent 每一步必須做什麼：認領、規劃、實作、驗證、合併、規劃目標。     |

下面各節描述 agent 步驟的地方，是給看板旁的人看的摘要，並連到 agent 遵守的協定段落。
兩者不一致時，agent 以協定為準。

## 主要流程

```text
┌─────────┐  queue   ┌────────┐  starts  ┌──────────┐  approach set  ┌────────────┐
│ initial │ <──────> │ queued │ ───────> │ planning │ ─────────────> │ processing │
└─────────┘ unqueue  └────────┘          └──────────┘                └────────────┘
                                                                        │     ^
                                                             work built │     │ fails, or a review
                                                                        │     │ asks for changes
                                                                        v     │
                                                  ┌────────┐  lands  ┌───────────┐
                                                  │ merged │ <────── │ verifying │
                                                  └────────┘         └───────────┘
```

| 狀態         | 正在發生的事                                    | 等待對象                       |
| ------------ | ----------------------------------------------- | ------------------------------ |
| `initial`    | card 已建立，待在待辦清單中。agent 不會認領它。 | 由人類或 agent 將它排入佇列    |
| `queued`     | 已核准處理，依優先順序等待。                    | 持有者，或下一個認領它的 agent |
| `planning`   | 持有者正在規劃做法。                            | 持有者，或下一個認領它的 agent |
| `processing` | 持有者正在 card 的分支上建置成果。              | 持有者，或下一個認領它的 agent |
| `verifying`  | 依照 acceptance criteria 與儲存庫規則檢查成果。 | 持有者，或下一個認領它的 agent |
| `merged`     | 帶有 card 鍵值的 commit 已進入預設分支。        | 無                             |

處於 `queued`、`planning`、`processing` 或 `verifying` 的 card 最多只由一個 agent 持有。
它等待的是持有者；沒有人持有時，等待的是下一個認領它的 agent。

## 將 card 排入佇列

將 card 排入佇列（queue）就是核准處理它：agent 只認領 `queued` 及其後狀態的 card，從不認領 `initial` 的 card。
新的 card 會落在 `initial`，因此由你決定 agent 要接手什麼、何時接手。

| 由誰       | 排入或移出佇列                                                                        |
| ---------- | ------------------------------------------------------------------------------------- |
| 人類       | 在看板上，透過卡片的 `⋯` 選單或 card 詳細頁中的 **Queue** 或 **Unqueue**。            |
| agent      | 透過 [MCP](mcp.zh-TW.md#將-card-排入佇列) 的 `card_queue` 或 `card_unqueue`。         |
| 任何客戶端 | `POST /api/v1/cards/:key/queue` 或 `POST /api/v1/cards/:key/unqueue`，可附上 `text`。 |

Queue 將 task 或 bug 從 `initial` 移到 `queued`；unqueue 則將它移回。底下沒有任何 card（已關閉的也算）的 epic 或
story 是**空目標**（empty goal）：它也以相同方式排入或移出佇列，以便規劃成 story 或 task（見[規劃空目標](#規劃空目標)）。
只有沒有人持有的 card 會移動。對底下有 card 的 epic 或 story 執行 queue，它底下任何層級中所有 `initial` 的 task、bug
與空 story 都會依看板順序排入佇列；執行 unqueue，它們之中所有未被認領的 `queued` card 都會回到 `initial`。
持有者將 card 移到 `planning` 之後，就無法再移出佇列：請改為關閉它。

對 epic 或 story 執行 queue 時，還會依 `depends_on` 排序這次排入的 card，讓佇列順序與實際能做的順序一致：

- 每張 card 排在它在同一批中所依賴的 card 之後，同一個 epic 底下跨 story 的依賴也一樣。彼此沒有依賴關係的 card
  維持原本的看板順序；依賴到這批以外的 card（已 merged、在其他 story、或這次沒有排入）不影響順序。
- 這批 card 只互換自己原本的看板位置：看板上其他 card 都不會移動。每張被移動的 card 會記錄一筆 `reorder` 事件
  `Ordered by depends_on when queuing <key>`，看板也會立即顯示新順序。
- 這批 card 之間有循環依賴時回傳 `invalid`，並指出循環中的 key（`dependency cycle: <a> -> <b> -> <a>`），
  不會排入任何 card。

單獨排入一張 task 或 bug 時不會改變任何順序。

每一次移動都會以 `queue` 或 `unqueue` 事件寫入 card 的活動紀錄，並記下由誰排入佇列。由誰排入佇列很重要：
[`auto` 執行](agents.zh-TW.md#auto-模式)只接手最後由人類排入佇列的 card，由 agent 排入佇列的 card
只會在人類確認過的目標中執行。

從沒有 `queued` 的版本升級時，原本處於 `initial` 且未被認領的 card 都會留在那裡，agent 也就不再認領它們：
請將要交給 agent 處理的 card 排入佇列。在 `initial` 時已被 agent 持有的 card 會移到 `queued`，
已在 `planning` 或之後狀態的 card 照常進行。

## 主要流程之外

另有兩個狀態位於主要流程之外：

| 狀態      | 意義                                         | 由誰設定              | 如何離開         |
| --------- | -------------------------------------------- | --------------------- | ---------------- |
| `blocked` | 沒有人類介入，card 就無法繼續推進。          | 持有者，或 merge 檢查 | 由人類移出       |
| `closed`  | card 結束：已不再需要，或在 merge 後被收起。 | 人類，或持有者        | 無：這是最終狀態 |

`blocked` 是唯一需要人類的狀態。其餘的事 agent 都能做：規劃、建置、驗證與關閉。
`verifying` 中的檢查由持有者進行。人類則透過審查 comment 參與：任何人隨時都能在 card 上留下 comment，
由持有者或下一個認領這張 card 的 agent 讀取後移動 card。

`closed` 是最終狀態：card 到達後就停在那裡。`merged` 對 agent 與 merge 檢查而言是最終狀態：只有看板上的人類能把
merged card 再移到 `closed`，把已完成的工作從看板上收起（見[關閉 merged card](#關閉-merged-card)）。不論哪一種，
活動紀錄都完整保留 card 一路走來的經過，包括它的 `merge` 事件，因此 `closed` 不再一定代表未經 merge 即結束。

## 狀態轉換

| 從                         | 到           | 時機                                                          |
| -------------------------- | ------------ | ------------------------------------------------------------- |
| `initial`                  | `queued`     | 人類或 agent 將這張 card，或它上層的 epic 或 story 排入佇列。 |
| `queued`                   | `initial`    | 沒有人持有時，人類或 agent 將它移出佇列。                     |
| `queued`                   | `planning`   | 持有者開始規劃做法，或開始規劃空目標。                        |
| `planning`                 | `processing` | task 或 bug 的持有者已決定做法。                              |
| `processing`               | `verifying`  | 持有者已完成建置。                                            |
| `verifying`                | `processing` | 驗證失敗，成果退回修正。                                      |
| `verifying`                | `processing` | pull request 的 review 要求修改，持有者交還 card。            |
| `verifying`，已通過        | `merged`     | Merge 檢查找到帶有 card 鍵值的 commit。                       |
| `merged`，routine task     | `initial`    | 緊接在 `merge` event 之後：這一輪結束，記一筆 `reinit`。      |
| `verifying`，routine task  | `initial`    | 它在沒有 branch 也沒有 pull request 的情況下通過驗證。        |
| `queued`                   | `blocked`    | 儲存庫要求必須有 acceptance criteria，但這張 card 沒有。      |
| `queued` 到 `verifying`    | `blocked`    | 持有者無法獨力繼續，依循儲存庫規則。                          |
| `verifying`                | `blocked`    | 驗證失敗的次數達到儲存庫允許的上限。                          |
| `verifying`                | `blocked`    | review 要求修改的次數達到儲存庫允許的上限。                   |
| `verifying`                | `blocked`    | card 已通過驗證，但最後一次 merge 檢查仍找不到 commit。       |
| `initial` 到 `verifying`   | `blocked`    | 它疊著的 card 在 merge 檢查看到它落地之前就被關閉。           |
| `planning`，空目標         | `blocked`    | 持有者提出目標的 task 提案，或修訂提案。                      |
| `blocked`                  | 任何狀態     | 人類解決問題、移動 card 並留下 comment；不能移到 `merged`。   |
| `blocked`，`rules_change`  | `merged`     | 人類 merge 了它的 pull request，merge 檢查找到它。            |
| `blocked`，空目標          | `queued`     | 人類將它解除 block，這會記下一筆由該人類發出的 `queue` 事件。 |
| `blocked`，空目標          | `initial`    | 人類將它解除 block，之後再排入佇列。                          |
| 非 `closed` 的空目標       | `initial`    | 有 card 建立在它底下；此後它的狀態由它的 card 推導。          |
| 非 `closed` 的 epic、story | `initial`    | 它最後一張 card 被移走，成為空目標。                          |
| `merged` 以外的任何狀態    | `closed`     | 人類或持有者結束它，並以 comment 說明原因。                   |
| `merged`                   | `closed`     | 看板上的人類關閉它，單張或連同所有 merged card 一起。         |

缺少必要 acceptance criteria 的 card，會由第一個認領它的 agent 在任何工作開始之前設為 blocked。

card 不再需要時，人類隨時都能從任何狀態關閉它，包括正被 agent 持有的 card：
認領會被清除，原本的持有者也會停止處理這張 card。只有人類能關閉 `merged` card。

## 關閉 merged card

Merged 欄會逐漸堆滿已完成的 card。人類可以用兩種方式把它們從看板上收起：

| 方式             | 作用                                                                                |
| ---------------- | ----------------------------------------------------------------------------------- |
| 單張 card        | 在 merged card 的 `⋯` 選單或詳細頁按 **Close** 並填寫原因，或拖放到 Closed 連結上。 |
| 所有 merged card | Merged 欄標題中的封存按鈕（欄中有 card 時才顯示），確認後執行。                     |

確認框會說明將關閉幾張 card；按 **Cancel** 或 `Esc` 不會有任何變更。按 **Close** 會關閉該儲存庫所有
merged card，包括狀態為 `merged` 的 epic 與 story，不受看板類型篩選影響，變更送達後該欄隨即清空。
透過 API 的批次關閉為 `POST /api/v1/repos/:hash/merged/close`（見 [API](api.zh-TW.md)）。

每張被關閉的 card 都保留它的 `merge` 事件，並新增一筆記名該人類的 `close` 事件。兩種方式都只有人類能做：

- 沒有任何 MCP 工具能關閉 merged card 或執行批次關閉，對 merged card 呼叫 `card_close` 會回應 `forbidden`。
- 不論走哪條路徑，伺服器都會拒絕來自 agent、MCP 呼叫端或 merge 檢查的這兩種操作。

這項限制只涵蓋關閉 merged card。儲存庫的 `autoMerge` 開啟時，agent 仍會合併自己的 pull request，
merge 檢查也仍會像以往一樣把這些 card 標記為 `merged`。

每一次狀態轉換都會寫入 card 的活動紀錄，包含由誰轉換、為什麼轉換。

## 認領與移動 card

Agent **認領**一張 card 來持有它。認領不會改變 card 的狀態：card 留在原本的狀態，
並顯示一個標籤：「由 `<agent>` 於 `<time>` 認領」。標籤上的 agent 就是這張 card 的**持有者**。

| 狀態                                            | 認領                                           |
| ----------------------------------------------- | ---------------------------------------------- |
| `queued`、`planning`、`processing`、`verifying` | 沒有人持有時，card 適用的任何 agent 都能認領。 |
| `queued`、`planning`，空目標                    | 同上，用來規劃它。                             |
| `queued`，相依尚未滿足                          | 相依通過驗證之前，agent 不會認領它。           |
| `initial`                                       | agent 不會認領它：請先將它排入佇列。           |
| `blocked`、`merged`、`closed`                   | card 不帶有認領。                              |

Card 與它的[步驟](#步驟與轉交)都沒有指定 agent 或 model 時，才適用於任何 agent。

Task 與 bug 被認領來處理。底下有 card 的 epic 或 story 只有在 `verifying` 時才能被認領，用來驗收它的目標，
也就是它自己的驗收條件；除此之外，除非人類關閉了它，它的狀態會在每次讀取時由子 card 推導而來
（見 [Card](cards.zh-TW.md#目標驗收)）。agent 讓它通過（`merged`），或將它 block 並列出缺口與建議的 task；
不會用其他方式移動它。空目標沒有子 card 可供推導狀態，因此保留它被設定的狀態，並在 `queued` 或 `planning`
時被認領來規劃，如下所述。

### 規劃空目標

空目標只會被規劃與建立 task，從不被建置：它的狀態只會是 `initial`、`queued`、`planning`、`blocked` 或 `closed`。
認領它的 agent 將它從 `queued` 移到 `planning`，並閱讀它的完整活動紀錄。要提案還是要建立 task，
由活動紀錄決定，而不是由 agent 判斷：

- **上次 block 之後沒有人類排入佇列。** 第一輪，或目標從未被 block 時，agent 提出它會建立的 task，
  並將目標 block，提案寫在 block 的 comment 中。它在建立任何 card 之前一定先以提案 block。
- **人類在最近一次 block 之後排入佇列。** 目標最近一次的 `block` 事件之後，跟著一筆由人類發出的 `queue` 事件。
  agent 先以 comment 寫下摘要，再為定案提案中的每個 root 各呼叫一次 `card_file_tree`、以目標為 `parent`，
  一個接一個、中間不做其他事，建立 comment 中討論定案的 task；第一次呼叫就結束它的認領。
  若 comment 仍留有未解決的問題，它改為以修訂後的提案再次 block。

兩輪之間，人類在 comment 中討論提案，並再次將目標排入佇列：將它解除 block 到 `queued`，這會記下一筆由該人類發出的
`queue` 事件；或將它解除 block 到 `initial`，之後再排入佇列。空目標離開 `blocked` 時只能到 `queued` 或 `initial`。

在空目標底下建立 card 會結束它的認領：它儲存的狀態回到 `initial`，此後它的狀態就像其他 epic 或 story 一樣，
由它的 card 推導。因此持有者最後才建立 task，之後不再動這個目標。任何其他人（人類或另一個 agent）在它底下建立
card，也同樣結束它的規劃。agent 的步驟見協定的[目標規劃](protocol.zh-TW.md#目標規劃)。

反過來說，最後一張 card 被移到其他上層的 epic 或 story 會成為空目標：除非它是 `closed`，否則它的狀態重設為
`initial`，要再次排入佇列才會被規劃。

一張 card 只有一個持有者。只有持有者能將 card 移到另一個狀態，並在上面留下工作 comment，
因此將 card 從 `queued` 移到 `planning` 的，是開始規劃做法的持有者。有五種移動不需要持有者：

| 移動                                                                    | 由誰進行         |
| ----------------------------------------------------------------------- | ---------------- |
| 將沒有人持有的 card 排入或移出佇列                                      | 人類或 agent     |
| 隨時關閉 card                                                           | 人類             |
| 將 card 移出 `blocked`                                                  | 人類             |
| 在空目標底下建立 card，使它回到 `initial` 並清除認領                    | 人類或任何 agent |
| 將 card 標記為 `merged`，或在已通過的 card 始終沒有落地時設為 `blocked` | merge 檢查       |

還有兩種寫入不移動 card，也不需要持有者。任何 agent 都能在不是 `closed` 的 card 上[回覆](mcp.zh-TW.md#回覆)，認領與處理期限
不受影響。使用者接受修改後，agent 也能修改沒有人持有的 `initial` 或 `queued` card 的 subject、summary 或 acceptance criteria
（見[編輯 card](mcp.zh-TW.md#編輯-card)）。

將 card 移到 `blocked`，以及到達 `merged` 或 `closed`，都會清除認領。[轉交](#步驟與轉交)也會。

認領也會交給 agent 一個 `pick_token`，只顯示這一次。持有者對這張 card 的每次移動、comment、延長與交還都要出示它；
沒帶或帶錯都會被拒，因此沿用同一 agent 名稱的另一個 session 無法以持有者身分操作。清除認領會讓 token 失效，下一次認領會發出新的。
伺服器發出認領 token 之前就被認領的 card 沒有 token，因此升級後它的持有者無法操作它：等它的處理期限過去，再重新認領
（見[認領 token](mcp.zh-TW.md#認領-token)）。看板上的人類不需要 token。agent 如何認領、持有與延長 card，見協定的
[認領與持有](protocol.zh-TW.md#認領與持有)。

持有者每次將 card 移到新的狀態時，都會在 card 上**留下一則 comment**：說明它做了什麼、接下來要做什麼。
這些 comment 讓活動紀錄讀起來就像一段完整的經過，人類不必詢問 agent 就能掌握工作進度，
下一個認領這張 card 的 agent 也能從上一個 agent 停下的地方接續。

### 步驟與轉交

儲存庫或 card 可以指定每個[步驟](cards.zh-TW.md#步驟)由哪個 agent、哪個 model 處理。狀態與移動方式都不變，改變的是誰能認領
card，以及移動之後由誰持有：

| 移動                          | 檢查的 skill | 之後由誰持有                       |
| ----------------------------- | ------------ | ---------------------------------- |
| `queued` 到 `planning`        | 無           | 同一個 agent：兩者都屬於規劃步驟。 |
| `planning` 到 `processing`    | 規劃步驟的   | 同一個 agent；轉交時則沒有人持有。 |
| `processing` 到 `verifying`   | 實作步驟的   | 同一個 agent；轉交時則沒有人持有。 |
| `verifying` 回到 `processing` | 無           | 同一個 agent；轉交時則沒有人持有。 |
| `verifying`，card 通過        | 驗證步驟的   | 同一個 agent，由它負責落地。       |

- **轉交**發生在 card 移入指定給其他 agent 或 model 的步驟，而持有者不符合時。這次移動會結束持有者的認領，活動紀錄也會寫明，
  例如 `Handed over: the verify step is for codex agents`。下一個 agent 會在自己的佇列中找到這張 card 並認領它。
- **Branch 跟著 card 走。** 下一個 agent 可能在另一台電腦上，所以沒有記錄 branch 的 card 不能轉交到 `verifying`，
  [routine task](#routine-task) 除外：在持有者推送並記錄 branch 之前，伺服器會拒絕這次移動。
- **離開步驟時檢查 skill。** 步驟列有 skill 時，agent 沒有全部回報之前，伺服器不讓 card 離開。驗證失敗、block、關閉與交還 card
  都不需要 skill。
- **已通過的 card 不在任何步驟中。** 由讓它通過的 agent 負責落地。
- **不會改派給別人。** 步驟指定的 agent 沒有在執行時，card 會留在原處，沒有持有者，也沒有時間上限。處理方式見
  [Card 等待的 agent 沒有在執行時](agents.zh-TW.md#card-等待的-agent-沒有在執行時)。

完整範例見 [Agent](agents.zh-TW.md#由多個-agent-接力處理的-card)，呼叫方式與錯誤訊息見 [MCP](mcp.zh-TW.md#步驟)。Agent 在轉交時
要做的事，見協定的[處理一張 card](protocol.zh-TW.md#處理一張-card)。

## 相依

task 或 bug 可以**相依**同一儲存庫的其他 task 或 bug：它的 `dependsOn` 列出這些 card 的 key。伺服器依相依關係派卡，
不看 rank，所以人在看板上把 card 拖到它需要的 card 之前，它仍會等那張 card。

- **相依何時算完成。** 相依的 card **通過驗證**（`verifying` 且有 `passedAt`）或 `merged` 就算滿足。接受通過驗證，
  是因為下一張 card 可以疊在它尚未落地的 branch 上（見[疊著的 card](#疊著的-card)），merge 檢查會等 base。
- **誰會等待。** 相依尚未滿足的 `initial` 或 `queued` card 會在 `waitingOn` 列出它。`card_wait` 不回傳這種 card，
  認領它會回應 `forbidden`（`<key> waits on <deps>`）。已經開始（`planning` 或之後）的 card 不受影響。
  看板的[相依檢視](board.zh-TW.md#相依檢視)會畫出哪張 card 在等哪張 card。
- **相依的 card 被關閉。** 既沒通過也沒 merged 就被關閉時，它永遠不會通過，所以 card 留在 `queued` 等待，不會
  被派出；card 會在 `closedDeps` 列出它，看板顯示原因。由人類移除或替換這個相依。通過或 merged 之後才被關閉的
  相依（例如看板的「關閉所有已合併的卡片」）算作完成，不再擋住 card。
- **設定方式。** 建立時（`card_file`、`card_file_tree` 的每個節點）、持有者以 `card_link` 的 `depends_on`，
  或人類在看板的 card 編輯表單、`PATCH` 的 `dependsOn`。每個相依都必須存在、在同一儲存庫、是另一張 task 或 bug、
  不是 `closed` 也不是 [routine task](#routine-task)，而且相依關係不能形成環。一張 card 最多 50 個相依，`merged` 或 `closed` card 的相依不能再變更。

`dependsOn` 決定 card **何時**派出；`stackedOn` 記錄它的 branch 建在**哪個 git base** 上。協調者從相依推導 base：
唯一尚未 merge 的相依已通過驗證時，card 就疊在它上面，持有者再以 `card_link` 的 `stacked_on` 記錄（見協定的
[依賴決定 base](protocol.zh-TW.md#依賴決定-base)）。

## Routine task

**Routine task** 是例行工作，例如處理每週的 Dependabot pull request：同一張 card 一輪一輪地反覆處理，不必每週開新卡。
它的 `routine` 是 `true`，`round` 記錄目前已完成的輪數。

```text
initial ──> queued ──> ... ──> verifying ──card_pass──> passed ──merge check──> merged
   ^                                                      │                       │
   │                                            no branch, no PR                  │
   └───────────────── reinit, round + 1 <─────────────────┴───────────────────────┘
```

- **只限 task。** 建立時標記（看板的新增表單、`POST /api/v1/repos/:hash/cards` 的 `routine`、`card_file` 或
  `card_file_tree` 的節點），或之後再標記（card 編輯表單、`PATCH /api/v1/cards/:key`）。在 epic、story 或 bug 上設
  `routine`，或把 routine card 改成其他類型，會回應 `invalid`。不新增任何狀態或看板欄位。
- **一輪**和一般 task 一樣走主要流程：排入佇列、認領、規劃、實作、驗證、通過。Merge 檢查找到它的 commit 時（照常記
  `merge` event 之後）結束；card 沒有 branch 也沒有 pull request（這一輪沒有改動 git）時，則在 `card_pass` 時結束。
- **重新開始。** 一輪結束時，伺服器把 card 移回 `initial`，清掉這一輪留下的 `branch`、`pr`、`passedAt`、
  `reviewRounds`、`verifyFailures`、`mergeChecks`、`verifyBase`、`stackedOn` 與認領，記一筆 `reinit` event，並把
  `round` 加一。Activity 留在同一張 card 上，每一輪的紀錄都在一起。
- **下一輪**由人類再次把 card 排入佇列開始；沒有 re-init 按鈕。要停止這項例行工作，就關閉 card。
- **沒有 card 等它。** Routine card 永遠不會停在 `merged`，等它的 card 會永遠等下去：`depends_on` 或 `stacked_on`
  指向 routine card 會回應 `invalid`，被其他 card 依賴或疊著的 card 也不能設成 routine。因此協調者絕不把 group 中的
  下一張 card 疊在 routine card 的 branch 上：那張 card 在 routine card 通過後，從新的 `origin/<default>` 開始。
- **它的 parent。** Epic 或 story 的狀態把 routine card 當一般 task 計算：一輪進行中是 `queued`；兩輪之間、底下其他
  card 都 `merged` 或 `closed` 時是 `initial`。只要有 routine card 沒關閉，parent 就不會進入 `verifying` 或
  `merged`；底下所有 card 都關閉時，parent 是 `closed`。

Agent 如何處理一輪，見協定的 [Routine task](protocol.zh-TW.md#routine-task)。

## 處理期限

被認領的 card 有一段**處理期限**（handle time）：持有者在不對 card 採取行動的情況下可以持有它多久。
持有者的每一次移動與每一則 comment 都會更新處理期限，因此持續工作的 agent 會一直保有這張 card。
每個儲存庫在自己的[儲存庫規則](repo-rules.zh-TW.md)中設定處理期限，預設為 30 分鐘。

較長的工作，例如緩慢的建置或測試，可能有一段時間沒有移動也沒有 comment。此時持有者會自行更新處理期限
（[MCP](mcp.zh-TW.md) 中的 `card_renew`），不改變 card 的狀態。想提早停手的持有者會交還 card（`card_release`），
card 則留在原本的狀態，等待下一個 agent。

處理期限到期時，CardOut 會清除認領標籤：

| 項目             | 處理期限到期之後                                           |
| ---------------- | ---------------------------------------------------------- |
| **狀態**         | 不變：card 留在原本的狀態。                                |
| **認領標籤**     | 被清除，活動紀錄中不會留下事件。                           |
| **原本的 agent** | 不再是持有者：無法再以持有者身分移動 card 或留下 comment。 |
| **下一個 agent** | card 適用的任何 agent 都能認領它，並依據 comment 接續。    |

不會有 card 因為 agent 停止、當掉或斷線而卡住，待辦清單中的工作也就不會被餓死（starvation）。
多個 agent 可以同時工作，各自處理自己的 card；認領讓每張 card 只有一個持有者，認領與處理期限也讓之後的 session 能接手 agent 中途留下的 card。

## Merged 來自 git

Git 是 `merged` 的唯一事實來源，由 CardOut 伺服器負責檢查。Card 在 `verifying` 通過驗證之後，
若有帶有其鍵值作為 commit trailer（例如 `Cardout: CO-3F9A1B2C-42`）的 commit 進入儲存庫的預設分支，
card 就變成 `merged`。

- **由伺服器檢查，而不是 agent。** 伺服器自行讀取預設分支，方式與讀取
  [儲存庫規則](repo-rules.zh-TW.md#哪些規則生效)相同，並標記 card。沒有 agent 需要回報 merge。
- **只有進入 `verifying` 之後的 commit 才算數。** Card 第一次移到 `verifying` 時，伺服器會記錄預設分支當下的 head。
  只有在那之後才進入的 commit 會算在這張 card 上，同一張 card 先前的 pull request 不算。
  請先把 card 移到 `verifying` 再 merge；在那之前就 merge 的 pull request 會被錯過，card 最後會變成 `blocked`。
  驗證失敗、review 要求修改或人類解除阻擋之後再回到 `verifying` 的 card 沿用那個 head，期間進入的 commit 仍然算數；
  routine task 的下一輪才會記錄新的 head。
- **任何 merge 方式都可以。** 直接 push、merge pull request 或 squash 都算數，只要預設分支上的 commit 帶有鍵值即可。
- **只檢查已通過的 card。** 處於 `initial`、`queued`、`planning`、`processing`，或在 `verifying` 但尚未通過的 card，
  即使 commit 已經進入預設分支，也不會被標記為 `merged`。已關閉（`closed`）的 card 不會再被處理，
  `blocked` 的 card 則等待人類，但以 `rules_change` 原因 block 的 card 例外（見[規則變更等人審](#規則變更等人審)）。

通過驗證並不代表 card 已 merged。持有者會留下 comment 說明 card 已通過，card 則停留在 `verifying`，
直到它的 commit 進入預設分支，讓人類或另一個 agent 有機會在成果落地前先行審查。
審查者若要求修改，會以 comment 說明，持有者再將 card 移回 `processing`。
如果認領在這段期間到期，下一個認領這張 card 的 agent 會閱讀上面的 comment：通過之後若沒有人要求修改，
它就把 card 交給 merge 檢查，不會重做已經通過的工作。

通過驗證的 card 不會無止境地等下去。伺服器檢查它的次數有限，每個間隔內最多一次，
兩者都來自[儲存庫規則](repo-rules.zh-TW.md)：例如最多每 15 分鐘一次，共 5 次。
伺服器因為讀不到儲存庫而無法進行的檢查不會計入次數，因此 card 不會在無法檢查的期間被設為 blocked；
看板會改為將該儲存庫顯示為無法讀取。人類將 card 移出 `blocked` 時，它的通過紀錄、檢查次數、驗證失敗次數與退件次數都會清除，
因此回到 `verifying` 的 card 要重新驗證、通過之後，才會重新擁有完整的檢查次數。

| merge 檢查的結果       | card 會如何                                                              |
| ---------------------- | ------------------------------------------------------------------------ |
| commit 已進入預設分支  | card 變成 `merged`。                                                     |
| 最後一次檢查仍然找不到 | card 移到 `blocked`，並附上 comment 說明它已通過但始終沒有進入預設分支。 |

Merge 檢查所做的變更會以系統 actor `merge-check` 寫入活動紀錄。
始終沒有進入預設分支的 card 會交給人類，方式與驗證一再失敗的 card 相同。agent 在 merge 檢查前後該做什麼，
見協定的 [Merge check](protocol.zh-TW.md#merge-check)。

### 疊著的 card

card 的 branch 建在同一儲存庫另一張 task 或 bug 尚未進入預設分支的 branch 上時，可以疊在那張 card 上，但絕不疊在
[routine task](#routine-task) 上。持有者以
`card_link` 的 `stacked_on` 記錄 base，card 以 `stackedOn` 顯示它；看板的 card 檢視會連到 base。

- **Merge 檢查等待 base。** base 還不是 `merged` 時，疊著的 card 不檢查、不計次，下一次檢查的時間也不前進，
  不論 base 多久才進入預設分支。看板會標示 merge 檢查已暫停。
- **次數從頭計算。** base 變成 `merged` 時，疊在它上面且已通過的 card 會重新擁有完整的檢查次數，並立即開始檢查。
- **已落地的 base 不會 block。** base 被關閉，或被解除阻擋到 `closed` 時，伺服器會先從 base 建立時起讀取預設分支，
  尋找帶有 base 鍵值的 commit，不看它的 `verifyBase`。找到時，base 的工作已經落地：疊在它上面、尚未結束的 card
  照常進行，已通過的 card 立即重新開始 merge 檢查，就像 base merge 時一樣。
- **base 在落地前被關閉會 block。** 否則，或讀不到預設分支時，疊在它上面、尚未結束的 card 會以 `base_closed` 原因
  移到 `blocked`，並附上指出 base、說明看板沒看到它進入預設分支的 comment；不會替它們 rebase。人在 Blocked 頁以
  一則回覆清除它的堆疊並解除阻擋，或關閉它。

rebase 需要的 base branch 舊 tip 仍留在疊著的 card 的 `stacked on <key> at <sha>` comment 中：
`stackedOn` 指的是 base card，不是 commit。agent 如何疊上與 restack card，見協定的
[Stack 與 restack](protocol.zh-TW.md#stack-與-restack)。

### 規則變更等人審

改到 `.cardout.yaml` 或 `.cardout.yml` 的 pull request 絕不由 agent land，即使開啟了 `agents.auto_merge` 也一樣。
agent 在 merge 之前會執行 skill 的規則檔防線；防線找到規則檔（或無法讀到完整的檔案清單）時，agent 讓 pull request
保持開啟，並以 `rules_change` 原因 block card。有 GitHub App 時，該 pull request 的 `cardout/guard` commit status
也會是失敗（見[規則檔防線](modes.zh-TW.md#規則檔防線)）。agent 的防線見協定的
[Rules file guard](protocol.zh-TW.md#rules-file-guard)。

1. card 出現在 Blocked 頁的 **需要人決定** 區，標示為 **規則變更待審**，並附上 agent 的說明，列出 pull request
   改到的每個規則檔。
2. 人類在 GitHub 上 review 該 pull request，需要這項變更時就在 GitHub 上 merge；`cardout/guard` 設為 required 時，
   這需要 bypass。
3. merge 檢查在每次檢查時都會檢查以 `rules_change` block 的 card，且不計次數。帶有其鍵值的 commit 在它的
   `verifyBase` 之後進入預設分支時，merge 檢查就把 card 標記為 `merged` 並清除 `blockCause`。不需要任何人手動移動
   card。

不要這項變更的人類會關閉 pull request 並關閉 card，或把 card 移出 `blocked` 讓它重做。以其他原因 block 的 card
不受 merge 檢查檢查。

## Review 要求修改

reviewer（人或 pull request checker）可能在已通過的 card 的 pull request 上要求修改（「Request changes」，
`reviewDecision` 為 `CHANGES_REQUESTED`）。agent 不在原地修改，而是交還 card：在 card 上留言，以帶
`changes_requested` 的 `card_status` 把它從 `verifying` 移回 `processing`（見 [MCP](mcp.zh-TW.md)），再放下認領（這次移動已經[轉交](#步驟與轉交)時則不必）。
下一個認領它的 agent 會讀 review，在同一個分支與 pull request 上修改，然後重新驗證並通過。agent 的步驟見協定的
[Review 修改](protocol.zh-TW.md#review-修改)。

伺服器把這些交還記在 card 的 `reviewRounds`，與驗證失敗次數分開計算。達到儲存庫 `blocked.max_review_rounds`
（預設 3，見[儲存庫規則](repo-rules.zh-TW.md)）的那一次會改將 card 移到 `blocked`，並留言說明已達上限，交由人類
決定下一步。偵測 review 由 agent 負責；伺服器不讀 review。

## Blocked 一定需要人類

`blocked` 是 agent 唯一能進入、卻永遠無法自行離開的狀態。只有人類能讓 card 離開它：
人類將 card 移到 `merged` 以外的任何狀態，並留下 comment。底下有 card 的 blocked epic 或 story 是目標驗收沒有通過：
人類將它移回 `verifying` 重新驗收、移到 `merged` 直接接受、在它底下建立補缺口的 task（它會重新進行，
這些 task 結束後再次成為 `verifying`），或關閉它。Blocked 的空目標在等待它的 task 提案被討論：人類將它移到
`queued` 或 `initial`（見[規劃空目標](#規劃空目標)），或關閉它。

持有 card 的 agent 可以從 `queued`、`planning`、`processing` 或 `verifying` 將它移到 `blocked`；
已通過的 card 始終沒有落地時，merge 檢查也會將它移到 `blocked`。兩種情況都會清除認領。
Card 會在下列情況變成 blocked：

| 原因                    | 例子                                                         |
| ----------------------- | ------------------------------------------------------------ |
| **驗證一再失敗**        | 成果驗證失敗的次數達到儲存庫允許的上限。                     |
| **成果始終沒有落地**    | card 已通過驗證，但最後一次 merge 檢查仍找不到 commit。      |
| **review 一再要求修改** | pull request 被 Request changes 的次數達到儲存庫允許的上限。 |
| **card 內容不完整**     | 儲存庫要求必須有 acceptance criteria，但這張 card 沒有。     |
| **agent 需要決策**      | 工作取決於只有人類能做的選擇，或需要 agent 沒有的存取權限。  |
| **規則檔有變更**        | pull request 改到規則檔，因此要由人類 review。               |

哪些規則適用、嚴格到什麼程度，由儲存庫決定（見[儲存庫規則](repo-rules.zh-TW.md)）。
Agent 依循這些規則，自行將 card 設為 `blocked`，並在活動紀錄中留下備註，說明它需要什麼，
讓接手的人類知道從哪裡開始。每種 block 送出的原因見協定的 [Block 原因](protocol.zh-TW.md#block-原因)。

沒有其他離開的方式。即使帶有其鍵值的 commit 進入預設分支，blocked 的 card 仍然停留在 `blocked`；唯一的例外是以
`rules_change` 原因 block 的 card，人類 land 它的 pull request 後，merge 檢查會將它標記為 `merged`（見
[規則變更等人審](#規則變更等人審)）。
人類將它移回 `verifying` 時，它會在那裡重新開始：伺服器沿用 card 第一次進入 `verifying` 時記錄的預設分支 head，
card 再次通過之後，在那之後進入的 commit 就會將它標記為 `merged`，包括 card 被 block 期間進入的 commit。

這讓 agent 保持誠實：當 agent 無法解決問題時，它會停下來詢問，而不是靠猜測硬闖過去。
