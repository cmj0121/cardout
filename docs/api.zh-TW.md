# Card API

[English](api.md) | 繁體中文

本文件以英文版 api.md 為準。

伺服器在 `/api/v1` 底下以 JSON 回應，與看板及 [`/mcp`](mcp.zh-TW.md) 位於同一個位址。看板使用它，任何 script 也可以使用。
伺服器將儲存庫與 card 存放在哪裡，由[儲存](modes.zh-TW.md#儲存)設定決定。

## 第一次使用

先以 git URL 註冊儲存庫，再以伺服器產生的 hash 在其中建立並處理 card：

```sh
curl -s -X POST http://127.0.0.1:8080/api/v1/repos -d '{"url":"https://github.com/me/demo"}'
# {"hash":"772154CE","name":"me/demo","nextId":1,"url":"https://github.com/me/demo","readStatus":"ok",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/repos/772154CE/cards -d '{"type":"task","subject":"Write docs"}'
# {"key":"CO-772154CE-1","type":"task","status":"initial","subject":"Write docs",...}
curl -s -X POST http://127.0.0.1:8080/api/v1/cards/CO-772154CE-1/close -d '{"text":"done"}'
```

## Endpoint

| Endpoint                          | 作用                                                                         |
| --------------------------------- | ---------------------------------------------------------------------------- |
| `GET /overview`                   | 每個 repo 各狀態的 task 與 bug 數量，以及它的 blocked card。                 |
| `GET /repos`                      | 列出儲存庫。                                                                 |
| `POST /repos`                     | 以 git URL 註冊儲存庫：`url`，可選 `name`、`token`。                         |
| `PATCH /repos/:hash`              | 編輯 `name` 或 `token`（`null` 為移除），或為舊的 repo 補上 `url`。          |
| `DELETE /repos/:hash`             | 永久刪除儲存庫與它所有的 card，只能從看板操作。                              |
| `POST /repos/:hash/refresh`       | 重新讀取儲存庫：它的預設分支、規則與 merge。                                 |
| `GET /repos/:hash/cards`          | 依排序分頁列出該 repo 的 card；篩選與分頁見下文。                            |
| `GET /repos/:hash/counts`         | 依狀態統計該 repo 的 card 數量。                                             |
| `GET /repos/:hash/rules`          | 回傳該 repo 生效中的規則（從未讀取則為預設值），附 `sources`。               |
| `GET /repos/:hash/runs`           | 依新到舊列出該 repo 的 run 報告：`?limit=`，1..100，預設 10。                |
| `GET /repos/:hash/events`         | 以 server-sent events 串流該 repo 的變更。                                   |
| `GET /events`                     | 以 server-sent events 串流所有 repo 的變更，供總覽使用。                     |
| `POST /repos/:hash/cards`         | 建立 card：`type`、`subject`，可選 `summary`、`ac`、`parent`、`place`。      |
| `POST /repos/:hash/merged/close`  | 關閉該 repo 所有 merged card，僅限人類：可選 `text`。                        |
| `POST /repos/:hash/issues/import` | 把該 repo 的 open GitHub issue 建成 card，僅限已登入的人（見下方）。         |
| `GET /cards/:key`                 | 回傳單張 card 及其活動紀錄。                                                 |
| `PATCH /cards/:key`               | 編輯 `subject`、`summary`、`type`、`ac`、`parent`、`branch`、`pr` 任一欄位。 |
| `GET /cards/:key/ancestors`       | 沿樹狀結構向上列出 card 的上層，根在最前。                                   |
| `GET /cards/:key/tree`            | 回傳 card 及其巢狀 card：每一層都是 `{card, children}`。                     |
| `POST /cards/:key/tree`           | 在 card 底下一次建立多棵 card 樹，全成或全不成：`roots`，可選 `queue`。      |
| `POST /cards/:key/move`           | 將 card 移到另一張旁：`before` 或 `after` 擇一。                             |
| `POST /cards/:key/convert`        | 轉換 card 的 type 並重整底下的 card：`type`、`mode`、`dryRun`。              |
| `POST /cards/:key/comments`       | 新增留言：`text`。                                                           |
| `POST /cards/:key/close`          | 關閉 card：`text` 為原因。                                                   |
| `POST /cards/:key/unblock`        | 將 `blocked` card 移回流程：`to`（狀態）與 `text`。                          |
| `POST /cards/:key/queue`          | 將 card，或它底下每一個 `initial` 的 card 排入佇列：可選的 `text`。          |
| `POST /cards/:key/unqueue`        | 將 card，或它底下每一個未被認領的 `queued` card 移回 `initial`。             |
| `GET /session`                    | 回報 GitHub 登入是否開啟，以及目前登入的是誰。                               |
| `GET /github/repos`               | 分頁列出登入帳號的 GitHub 儲存庫：`?page=`。                                 |
| `POST /github/import`             | 匯入其中最多 50 個，並連結到該帳號：`repos`，每個為 `owner/name`。           |
| `POST /repos/:hash/link-login`    | 登入帳號的 token 讀得到時，將沒有 token 的儲存庫連結到該帳號。               |
| `GET /workspaces`                 | 列出呼叫者所屬的 workspace 與其角色，`default` 在最前面。                    |
| `POST /workspaces`                | 建立由登入的呼叫者擁有的 workspace：`slug`，可選 `name`。                    |
| `DELETE /w/:slug`                 | 刪除 workspace 與其中的一切，只限其 owner：`confirm`。                       |
| `GET /grants`                     | 列出哪些成員可讀寫哪些 repo；只限 owner 與 admin。                           |
| `PUT /grants`                     | 給成員某個 repo 的 `read` 或 `write`：`subject`、`repo`、`access`。          |
| `DELETE /grants`                  | 撤銷成員對某個 repo 的授權：`subject`、`repo`。                              |

路徑皆位於 `/api/v1` 底下。`GET /repos` 依名稱列出儲存庫。`?status=` 與 `?type=` 可重複；`?q=` 只保留 subject 或
summary 含有該文字（不分大小寫）的 card。`?touched=` 帶 card key，可重複，最多 100 個（超過回應 `invalid`）：只保留這些
key 指到的 card，以及列表內容會跟著它們變的 card，也就是它每一層的上層、它底下的 card、依賴它的 card 與疊在它上面的
card。指不到該儲存庫任何 card 的 key 會被略過；同時給了多個篩選條件時，card 必須全部符合。用戶端就是用它重新讀取
[變更事件](#即時事件)指出的 card。`?parent=` 帶一個 card key，只保留直接在它底下的 card。

`GET /repos/:hash/cards` 回應清單的一頁，仍是 JSON 陣列。`?limit=` 設定一頁的 card 數，1 到 1000（其他值回應
`invalid`）；不帶時一頁 500 張。後面還有 card 時，回應帶 `X-Next-Cursor` header（不透明的 cursor），以及指向下一頁的
`Link` header，保留請求的每個參數並設好 `cursor`：`</api/v1/repos/772154CE/cards?cursor=AYCACAI&limit=2>; rel="next"`。
以相同的篩選條件、把 `?cursor=` 設為該值讀下一頁，直到某頁不帶這個 header 為止；最後一頁可能是空的。cursor 記的是上一頁
最後一張 card 的排序，所以期間移動或移除的 card 不會讓其他 card 被略過或重複；從 cursor 之後移到之前的 card 不會再回傳。
不是伺服器寫出的 cursor 回應 `invalid`。看板會讀完每一頁，顯示整份清單。

`place` 為 `top` 或 `bottom`（預設）。
在 `PATCH` 中傳入 `"parent": null` 即清除上層，
傳入 `"branch": null` 或 `"pr": null` 則清除 branch 或 pull request；`pr` 必須是 `http` 或 `https` URL。
建立 card 與 `PATCH` 也接受 `agent` 與 `model`，即 card 的 [agent 與 model](cards.zh-TW.md#agent-與-model)；
傳入 `null` 或空字串則清除。兩者也接受 `steps`，即 card 自己在各[步驟](repo-rules.zh-TW.md#步驟)的 agent、model 與
skill，例如 `{"plan": {"model": "opus"}, "verify": {"agent": "codex", "skills": ["wisdom:review"]}}`。`PATCH` 會取代
card 的所有步驟設定，所以要保留的也得一併送出；傳入 `null` 則全部清除，每次變更記一筆 `edit` event。其中有未知的鍵或
不合格的值時回應 `invalid`。兩者也接受 `dependsOn`，即 card [相依](lifecycle.zh-TW.md#相依)的 card 鍵值清單；
傳入 `[]` 則清除。`PATCH` 也接受 `stackedOn`，即 task 或 bug [疊著的](lifecycle.zh-TW.md#疊著的-card) card；
傳入 `null` 或空字串則清除，每次變更記一筆 `link` event（`Stack cleared` 或 `Stacked on <key>`）。
建卡與 `PATCH` 也接受 `routine`（`true` 或 `false`），把 task 標成或取消
[routine task](lifecycle.zh-TW.md#routine-task)；在其他類型上設 `routine`、把 routine card 改成其他類型的 `PATCH`、
`"routine": null`，以及 `dependsOn` 指向 routine card 或把被其他 card 相依的 card 設成 routine，都回應 `invalid`。
`PATCH` 不會請任何人確認，與 MCP 的 [`card_edit`](mcp.zh-TW.md#編輯-card) 不同。它對 `merged` 或 `closed` card 回應
`forbidden`；若會把有相依、或被其他 card 相依的 card
改成 epic 或 story，則回應 `invalid`。建卡，以及改了 `parent` 或 `type` 的 `PATCH`，若會違反
[層級](cards.zh-TW.md#類型與階層)，則回應 `invalid` 並說明原因。
`move` 接受一個 card 鍵值，並回傳該 repo 依新順序排列的 card。
`close` 拒絕 `closed` card；`merged` card 只有人類能關閉。它回傳關閉後的 card，並多一個欄位
`stackedBlocked`：疊在它上面、因這次關閉而以 `base_closed` [block](lifecycle.zh-TW.md#疊著的-card) 的 open card
鍵值，依排序列出；沒有時為 `[]`，關閉 `merged` card 或伺服器在預設分支上找到其鍵值的 card 時一定是 `[]`；以及
`stackedRestarted`：疊在這種已落地 card 上、已通過且重新開始 merge 檢查的 card，沒有時為 `[]`。`unblock` 到 `closed`
也以同樣方式檢查 base 是否已落地。`merged/close` 依排序回傳它關閉的 card
（沒有 merged card 時為 `[]`）；未提供 `text` 時，close comment 會說明是隨所有 merged card 一起從看板關閉。
`unblock` 接受 `merged` 與 `blocked` 以外的任一狀態；epic 或 story 只接受 `verifying` 或 `merged`，
底下沒有任何 card 的[空目標](cards.zh-TW.md#規劃空目標)只接受 `queued` 或 `initial`。
`queue` 與 `unqueue` 移動 task、bug 或空目標本身，對已有 card 的 epic 或 story 則移動它底下每一個未被認領的 task、bug 與空目標。
它們回傳被移動的 card；處於其他狀態或已被 agent 持有的 task、bug 或空目標回傳 `forbidden`，
沒有可移動 card 的 epic 或 story 回傳 `invalid`。
`runs` 回傳 `{runs}`，即 agent 以 MCP 工具 `run_report` 存入的報告（見 [MCP](mcp.zh-TW.md#run-報告)）；
看板為每個 repo 保留最新的 100 筆。
`/cards/:key` 路徑中的 `:key` 也可以是簡寫鍵值 `CO-<ID>`，解析方式與 MCP 工具相同（見[簡寫鍵值](mcp.zh-TW.md#簡寫鍵值)），
可用 `?repo=` 指定儲存庫；每張 card 都帶有 `shortKey`。
`overview` 回傳 `{repos}`，依 `GET /repos` 的順序列出每個儲存庫，各有 `hash`、`name`、`counts` 與 `blocked`。
`counts` 是處於 `initial`、`queued`、`planning`、`processing`、`verifying`、`merged` 與 `blocked` 的 task 與 bug 數量，沒有時為 `0`；
epic 與 story 不計入。`blocked` 依排序列出該 repo 被 blocked 的 task 與 bug，各有 `key`、`subject`，
以及最後一次移到 `blocked` 的 `reason` 與 `at`（沒有紀錄時為 `""` 與 `null`）；沒有 blocked card 時為 `[]`。
`session` 回傳 `{"authEnabled": true, "user": {"login", "name", "avatarUrl", "admin"}}`，沒有人登入時 `user` 為 `null`；
`admin` 表示他是不是 [CardOut 管理員](#cardout-管理員)，service 模式以外一律為 `false`。
這個人在看板上新增儲存庫或首次加入網址後，若需等待 CardOut 管理員核准，會多回傳 `"repoReview": true`，否則不含此欄位。
`github/repos` 回傳 `{repos, nextPage}`：每個儲存庫的 `fullName`、`url`、`private`、`description`、`pushedAt` 與
`imported`（已在看板上時為它的 hash，否則為 `null`），最後一頁的 `nextPage` 為 `null`。`github/import` 接受 1 到 50
個不重複的名稱，回傳 `{results}`，每個名稱一筆，含 `fullName`、`status`（`created`、`linked`、`exists` 或 `error`）、
`repo` 與 `message`（失敗原因，否則為 `null`）。伺服器[審核新的儲存庫](#儲存庫)時，`created` 的儲存庫會以 `review`
為 `pending` 回傳，核准之前不會被讀取。

### 建立提議的 card

`POST /cards/:key/tree` 以送出請求的人為 actor，在 goal 底下建立 card，例如被 block 的 goal 所提議的 card。
`roots` 是 card 樹的清單，每棵的欄位與 `card_file_tree` 的 `root` 相同（`type`、`subject`、`summary`、`ac`、
`ref`、`depends_on`、`for_agent`、`model`、`steps`、`routine`、`children`），提議的 JSON 可原樣送入。`depends_on` 接受既有
card 的鍵值，或同一個請求中（任一棵 root）列在前面的 card 的 `ref`：card 一棵 root 接一棵建立，每張都在它的子 card
之前，所以被依賴的 card 要列在依賴它的 card 之前。指向較晚 card 的 `ref`，或 `<T1>` 這類自創的佔位符，都不會建立任何
card。所有 root 在同一個 transaction 裡建立在
該 card 底下：任何一張違反[層級](cards.zh-TW.md#類型與階層)、欄位限制或相依，就回應 `invalid`，一張都不建立。
新 card 為 `initial`；只有 `"queue": true` 才會一併把建立的 task、bug 與空目標排入佇列，並記下這個人的 `queue`
event。在 `blocked` 的 goal 底下建立 card 會重新打開它。回傳 `{"roots": [...]}`，每個都是 `{card, children}`。

### 轉換 card 的 type

`POST /cards/:key/convert` 在同一個 transaction 裡改變 card 的 `type` 與它底下的 card，結果一律符合
[層級](cards.zh-TW.md#類型與階層)。`mode` 決定底下的 card 怎麼處理：

| 轉換                                 | `mode`    | 底下的 card                                                 |
| ------------------------------------ | --------- | ----------------------------------------------------------- |
| 降級（epic 到 story、story 到 task） | `demote`  | 各降一級；已在最底層的往上移到這張 card 底下。              |
| 降級或升級                           | `detach`  | type 不變，移到這張 card 的上層，沒有則為 top-level。       |
| 升級（story 到 epic、task 到 story） | `wrap`    | 移進新建的下一層 card（subject 與這張相同），放在這張底下。 |
| 升級                                 | `promote` | 各升一級。                                                  |
| task 與 bug 互換                     | 不需要    | —                                                           |

底下沒有 card 時不需要 `mode`。這張 card 的上層放不下新 type 時，會往上移到最近一個放得下的上層，沒有則為
top-level。在 task/bug 與 epic/story 之間轉換的 card，除非是 `closed`，status 都回到 `initial`；底下不再有 card 的
goal 成為[空目標](cards.zh-TW.md#規劃空目標)，移到 goal 底下的 card 會重新開啟該 goal，和編輯時相同。每張有變動的
card 都會寫入活動紀錄。

`mode` 缺少或不適用、或結果違反層級時回應 `invalid`；有相依或被其他 card 相依的 card 會變成 epic 或 story 時也回應
`invalid`；這張 card 或底下任一張 card 被認領、處於 `processing`、`verifying` 或 `merged`，或這張 card 是 `closed`
時，回應 `forbidden` 並列出是哪些 card。回傳 `{key, repo, type, mode, dryRun, changes}`：`changes` 依看板順序列出
type、上層或（看板上顯示的）status 有變的每張 card，含 `key`、`subject`、`created`、`fromType`、`toType`、
`fromParent`、`toParent`、`fromStatus` 與 `toStatus`；`wrap` 新建的 card `created` 為 `true`，`from` 各值為空。
`"dryRun": true` 時不做任何變更，回傳轉換將產生的同一份 `changes`，新建的 card 帶著它將取得的鍵值。

## Card

每個回傳 card 的 endpoint 都回傳相同的欄位：

| 欄位                                   | 內容                                                                     |
| -------------------------------------- | ------------------------------------------------------------------------ |
| `key`、`shortKey`、`repo`、`id`        | 完整鍵值、`CO-<ID>`、儲存庫 hash 與 card 編號。                          |
| `type`、`status`、`derived`            | 狀態由底下的 card 推導而來時，`derived` 為 `true`。                      |
| `subject`、`summary`、`ac`             | card 的文字；沒有 acceptance criteria 時 `ac` 為 `[]`。                  |
| `parent`、`rank`                       | 上層的鍵值或 `null`，以及 card 在該 repo 的排序鍵（見下方）。            |
| `hierarchyViolation`                   | 違反[層級](cards.zh-TW.md#類型與階層)的原因，否則為 `null`。             |
| `pick`                                 | agent 持有 card 時為 `{at, agent, model, leaseUntil}`，否則為 `null`。   |
| `branch`、`pr`、`agent`、`model`       | 工作成果的位置與由誰處理；未設定時為 `null`。                            |
| `steps`                                | 它自己在各步驟的 agent、model 與 skill；沒有設定時不帶。                 |
| `step`                                 | 它所處的步驟與由誰處理（見下方）；不在任何步驟時為 `null`。              |
| `issue`                                | 連結的 [GitHub issue](#github-issue)，否則為 `null`。                    |
| `issuePending`                         | 等待[建立 issue](#建立-issue) 時才有，否則不帶。                         |
| `dependsOn`、`waitingOn`、`closedDeps` | 它的[相依](lifecycle.zh-TW.md#相依)：全部、尚未完成的、未完成就關閉的。  |
| `stackedOn`                            | [疊著的](lifecycle.zh-TW.md#疊著的-card) base card，否則為 `null`。      |
| `routine`、`round`                     | 是否為 [routine task](lifecycle.zh-TW.md#routine-task)，與已完成的輪數。 |
| `passedAt`、`verifyFailures`           | 通過驗證的時間（之前為 `null`）；驗證失敗的次數。                        |
| `reviewRounds`                         | 上次離開 `blocked` 後，pull request 被 Request changes 的次數。          |
| `blockCause`                           | 進入 `blocked` 的原因（見下方）；不是 `blocked` 時為 `null`。            |
| `mergeChecks`、`mergeDueAt`            | 已做的 merge 檢查次數，以及下一次檢查的時間。                            |
| `verifyBase`                           | card 第一次進入 `verifying` 時預設分支的 head。                          |
| `createdAt`、`updatedAt`               | 時間戳記。                                                               |
| `lastQueue`                            | 最新的 `queue` 事件 `{at, actor}`；從未排入佇列時不帶。                  |
| `lastBlock`                            | 讓它進入 blocked 的事件 `{at, actor, text}`；不是 `blocked` 時不帶。     |
| `activity`                             | 每一筆事件，由舊到新；只在回傳單張 card 時才有（見下方）。               |

`rank` 是不透明的排序鍵：把同一個儲存庫的 card 依 `rank` 由小到大排，就是它們的順序。它在儲存庫內不重複，可以是
負數，也不連續，所以既不是位置也不是數量；只能拿同一個儲存庫的兩個 `rank` 比大小。移動 card 只會改那張 card 的
`rank`，偶爾才會把整個儲存庫的 card 全部重新給值。

`step` 為 `{name, agent, model, source, skills, enforced}`：`name` 是 `plan`、`process` 或 `verify`；`agent` 與 `model`
是現在誰能認領 card（`null` 表示不限）；`source` 是這兩項的來源（`step`、`card`、`rules` 或 `""`）；`skills` 是這個步驟要
執行的 skill；`enforced` 為 `true` 表示 `skills` 全部回報之後，card 才能離開這個步驟。它在每次讀取時由 card 與生效中的規則算出，不會儲存
（見 [MCP](mcp.zh-TW.md#步驟)）。

`blockCause` 說明 card 怎麼進入 `blocked`：`retry_limit`（驗證失敗達 `maxRetries` 次）、`merge_limit`（`mergeLimit`
次 merge 檢查後仍未落地）、`review_limit`（Request changes 達 `maxReviewRounds` 次）、`missing_ac`（pick 時沒有
acceptance criteria）、`base_closed`（疊著的 base card 在 merge 檢查看到它落地前就關閉）、agent 給 `card_block` 的 `cause`
（`question`、`proposal`、`gaps`、`agent_failed` 或 `rules_change`）或 `unknown`（其他方式，例如不帶 `cause` 的
`card_block`）。card 離開 `blocked` 時清除。

回傳單張 card 的 endpoint（`GET /cards/:key`，以及建立、編輯、留言、關閉或 unblock 一張 card）會回傳它的
`activity`：每筆事件的 `at`、`actor`（`kind`、`name`）、`kind` 與 `text`。回傳 card 清單或樹的 endpoint
（`GET /repos/:hash/cards`、`ancestors`、`tree`、`move`、`queue`、`unqueue`、`merged/close`、`issues/import`）不帶
`activity`：這時由 `lastQueue` 與 `lastBlock` 說明誰把 card 排入佇列、為什麼 blocked，其餘的用 `GET /cards/:key`
讀取。card 移出佇列後 `lastQueue` 仍保留；`lastBlock` 的 `text` 是 card 進入 `blocked` 時給的原因，兩者的 `actor`
都只有 `kind` 與 `name`。

事件的 `actor.kind` 為 `human`、`agent` 或 `system`；`kind` 說明發生了什麼，例如 `comment`、`reply`（沒有持有 card 的 agent
[在上面回覆](mcp.zh-TW.md#回覆)）、`edit`、`status`、`pick`、`merge` 或 `reinit`（routine task 的一輪結束，從 `initial`
重新開始）；狀態移動還帶有 `from` 與 `to`。

`model` 是 card 要求的 model，`pick.model` 是持有者向 MCP 的 `card_pick` 回報的 model，沒回報時為 `null`；有回報時
`pick` 事件的文字為 `Picked (model <model>)`。REST API 沒有認領或等待的路由：它設定與清除 card 的 `model` 與 `steps`，並顯示
`pick.model`，決定哪個 agent 能認領的 [token 比對](mcp.zh-TW.md#輸入)只由 MCP 的 `card_pick` 與 `card_wait` 檢查。
回報的 model 是 agent 對自己的說法，不是安全邊界。

## GitHub issue

`POST /repos/:hash/issues/import` 把 `github.com` 儲存庫的每個 open issue 建成一張 `initial` card，從最舊的 issue 起
依序排在最後：標題成為 subject，內文成為 summary（HTML 註解，例如 issue 範本的隱藏說明，會被移除），
有 `bug` label 的是 `bug`，其餘是 `task`。Pull request 不會匯入。它需要已登入的瀏覽器 session，所以 agent 與
MCP client 無法匯入：沒有開啟 GitHub 登入時回傳 `not_found`，沒有 session 時回傳 `unauthorized`，
儲存庫不在 `github.com` 上時回傳 `invalid`。
它以儲存庫的 token 讀取，即儲存庫自己的 token，或從 GitHub 登入借用的 token；兩者都沒有時回傳 `conflict`，
GitHub 拒絕或無法連線時回傳 `unavailable`（502），都附上白話的 `message`，且不建立任何 card。
它回傳 `{"imported": [cards], "skipped": n}`，`skipped` 是該儲存庫已有 card 連結的 issue 數，
所以再匯入一次只會建立新的 issue。CardOut [為 card 建立的 issue](#建立-issue) 不會再建成另一張 card：它算在 `skipped`，
若它的 card 還在等待，就會連結到它。尚未[核准](#儲存庫)的儲存庫會在詢問 GitHub 之前就回 `not_approved`。

每張 card 都帶有 `issue`：連結 issue 的 card（從 issue 匯入，或 issue 是為它建立的）為
`{"number": 12, "url": "https://github.com/owner/repo/issues/12"}`，
其他為 `null`。MCP 的 `card_get` 與 `card_wait` 回傳同一個欄位，實作該 card 的 agent 會在 commit 與 pull request
中引用這個 issue（見[儲存庫規則](repo-rules.zh-TW.md#引用-issue)）。

### 同步到 issue

除非儲存庫的 [`github.issue_sync`](repo-rules.zh-TW.md#github-issue-同步) 為 `off`，伺服器會在背景把連結 card 上發生的事
單向寫回它的 issue：

| Card 上                           | Issue 上                                    |
| --------------------------------- | ------------------------------------------- |
| 人或 agent 留下的留言             | 一則留言，標明 card key 與留言者。          |
| Agent 的[回覆](mcp.zh-TW.md#回覆) | 同上，在 `merged` card 上也一樣。           |
| 移到 `merged`                     | 以 completed 關閉。                         |
| 移到 `closed`                     | 先留言說明關閉原因，再以 not planned 關閉。 |
| 其他變更，包括編輯                | 不做任何事：issue 的標題與內文維持不變。    |

已經關閉的 issue 不會再被關閉一次。Issue 上的留言不會寫回 card。只有 card 連結之後（或伺服器升級之後）的留言、
回覆與狀態變更會被寫入，且每筆只寫一次：card 的活動紀錄就是佇列，所以重新啟動後會從中斷處繼續。若 issue 是[為 card 建立的](#建立-issue)，
issue 建立之前的留言與結束，會在它建立之後補上。模式為 `off` 期間發生的事永遠不會送出，之後也不會。沒有連結 issue、也沒有
在等待 issue 的 card 不會發出任何 GitHub 請求。

同步以儲存庫的 token 寫入，即儲存庫自己的 token，或從 GitHub 登入借用的 token，因此該 token 需要 issue 的寫入
權限。失敗（沒有 token、被拒絕、rate limit、GitHub 無法連線）不會讓 card 的寫入失敗：同步會在一分鐘後重試，
每次等待加倍，最長一小時；在某次重試成功之前，card 的 `issue` 會帶有
`"sync": {"error": "…", "attempts": n, "nextAt": "…"}`，同步正常時則沒有 `sync`。看板會在 **GitHub issue** 下顯示它。
在尚未[核准](#儲存庫)的儲存庫中，同步則是等待：不送出任何東西、不記錄失敗，也沒有 `sync`；CardOut 管理員核准儲存庫後，
等待中的內容才會送出。
若伺服器在 GitHub 已接受寫入、但尚未記錄之前當掉，該筆事件可能會再寫一次。留言或關閉理由送出前，會在可能 mention 他人或連結 issue 的 `@`、`#` 與 `GH-`
後插入 zero-width joiner，寫入者名稱也放在任何反引號都無法提早結束的 code span 中，所以 card 內容不會以 repo 的
token 或 App 身分通知任何人。

### 建立 issue

設定 `github.issue_sync: all` 時，每張新建立的 card 都會有一個 GitHub issue（哪些 card 會有、誰能開啟它，見
[GitHub issue 同步](repo-rules.zh-TW.md#github-issue-同步)）。在公開儲存庫中，這會公開 card 的 subject、summary 與 acceptance criteria。
Issue 在背景建立，所以建立 card 不會等待 GitHub，也不會因 GitHub 失敗而失敗。Issue 建立之前，`issue` 為 `null`，card 另帶
`issuePending`：一開始為 `{}`，嘗試失敗後為 `{"sync": {"error": "…", "attempts": n, "nextAt": "…"}}`。Issue 建立之後，
`issuePending` 消失、`issue` 有值，並由[同步](#同步到-issue)接手。等待期間就結束的 card 仍會有 issue，建立後隨即關閉。

標題是 card 的 subject。內文包含 card 的鍵值與類型、summary 與 acceptance criteria，最後一行是隱藏標記
`<!-- cardout:<key>:<random> -->`。超過 60,000 bytes 的內文會在標記之前截斷，並註明全文在 card 上。mention 與 issue 引用的
處理方式與留言相同。之後再編輯 card 不會改變 issue。

- **速度。** 同一個儲存庫的 issue 一次建立一個，至少間隔一秒。使用同一個 token 或 GitHub App installation 的所有儲存庫共用一份
  額度：每分鐘 30 個、每小時 300 個新 issue，所以一大批 card 的 issue 會陸續出現，數量很多時要花上數小時。
- **Rate limit。** 這份額度用完，或 GitHub 回應它自己的 rate limit 時，該儲存庫所有等待中的 card 都會等到限制結束。這不算失敗，
  `issuePending` 也不會顯示它。
- **失敗。** 伺服器會在一分鐘後重試，每次等待加倍，最長一小時。GitHub 找不到儲存庫，或儲存庫關閉了 issue 功能時，一小時後再試；
  GitHub 拒絕的是 issue 本身時，則一天後再試。若失敗與整個儲存庫有關，例如 token 被拒絕，其他等待中的 card 也會延到下一次嘗試，
  最長一小時。試過的 card 會在 `sync` 帶有原因，其他的只顯示為等待中。
- **沒收到回應。** GitHub 可能已建立 issue，但伺服器沒有收到回應時，伺服器會至少等一分鐘，再從這段時間新開的 issue 中尋找
  標記，找不到才再建立一個。重複的可能性很小但仍然存在：那時 GitHub 的清單可能還沒列出第一個 issue。若這段時間新開了約 600 個
  以上的 issue 與 pull request，伺服器無法判斷，便不會建立 issue，並在 `sync` 說明原因；若那個 issue 確實存在且仍是 open，
  匯入儲存庫的 issue 就會把它連結起來。這種情況，或尋找逾時，都不會延後其他 card。

[匯入](#github-issue)也用這個標記判斷 issue 是為哪張 card 建立的。Card 還在等待時，只有在伺服器開始為它建立 issue 之後才開的
issue（容許五分鐘誤差），標記才算數；更早的 issue 上的標記會被忽略，匯入時把它建成另一張 card。Card 已有 issue 時，帶有它的
標記的其他 issue 都會被跳過，例如複製內文所開的 issue：刪掉最後那一行，就能把它匯入成 card。

## 儲存庫

`url` 可以是 `https://`、`ssh://` 或 `git@host:owner/repo`；本機路徑與 `file://` 會被拒絕，
儲存庫以 `https://<host>/<path>` 的形式儲存。Hash 由伺服器產生（送出 `hash` 會被拒絕），
伺服器會先讀取儲存庫再回應，因此無法讀取的儲存庫不會被註冊。已註冊的 URL 會回應 `conflict`，並指出它的 hash。
`token` 是 GitHub access token，只接受 `github.com`，並以 `CARDOUT_SECRET` 加密儲存；回應中只會有 `hasToken`。
儲存庫的 URL 一經設定就無法變更。每個儲存庫都帶有 `url`、`hasToken`、`tokenSource`（`none`；`repo` 表示它自己的 token；
`login` 表示借用 GitHub 登入的 token；絕不含 token 或登入名稱）、`defaultBranch`、
`readStatus`（`unknown`、`ok`、`unreadable` 或 `no_url`）、`lastReadError`、`lastReadAt` 與
`rulesHash`（它的 `.cardout.yaml` 中舊版的 `repo.hash`，會被忽略；hash 由 git URL 產生）。`rulesFile` 為 `present` 或
`missing`，表示上次讀取時預設分支上有沒有 `.cardout.yaml`；`rulesSource`（`remote` 或 `agent`）、`rulesSyncedBy` 與
`rulesSyncedAt` 說明生效中的規則從何而來（見[儲存庫規則](repo-rules.zh-TW.md#哪些規則生效)）；尚未得知時皆為 null。
`lastCheckAt` 是
merge checker 最後一次讀取的時間，`nextCheckAt` 是該時間加上規則中的 merge 間隔；伺服器從未檢查或無法讀取該儲存庫時，
兩者皆為 null。`needsRelink` 為 true 表示這個儲存庫是在 workspace 沒有 GitHub App installation 時由
[workspace 匯入](#匯入)帶進來的：匯出檔不含 token，需要設定 token 或連結 App；伺服器第一次讀取成功後就會清除。
`linkDeactivated` 為 true 表示儲存庫連結的是[已停用使用者](modes.zh-TW.md#停用使用者)的 GitHub 登入：此時 `tokenSource`
為 `none`，儲存庫不帶 token 讀取，且這個連結可以被取代。`review` 表示 CardOut 管理員是否已核准這個儲存庫：`pending`、
`approved` 或 `rejected`；從未審核過的儲存庫為 `approved`。

在審核新儲存庫的伺服器上（`CARDOUT_REPO_REVIEW=1`，service 模式的預設值，見[審核新的儲存庫](modes.zh-TW.md#審核新的儲存庫)），`POST /repos`
回 `201`，`review` 為 `pending`、`readStatus` 為 `unknown`：儲存庫未經讀取就儲存，所以伺服器讀不到的 URL 要到核准之後
才看得出來。帶 CardOut 管理員的看板 session 或伺服器自己的 bearer token 的 request 不必審核；帶 agent token 的一律要。
為儲存庫加上第一個 `url` 的 `PATCH /repos/:hash` 也以同樣方式回傳 `pending`。`pending` 或 `rejected` 的儲存庫是關閉的：
會讀取它的 remote，或會新增、排入佇列、認領它的 card 的每個路由都回 `not_approved`（423），也就是
`POST /repos/:hash/refresh`、issue 匯入、`POST /repos/:hash/cards`、`POST /cards/:key/tree`、會建立 card 的
`convert`（把 card 包進一張新 card 的轉換）、`queue`，以及到 `queued` 的 `unblock`。讀取儲存庫與它的 card、留言、
關閉 card、不建立 card 的 `convert`、`unqueue`、改名與刪除仍然可用。CardOut 管理員以
[管理員路由](#cardout-管理員)開放它。

`link-login` 需要看板的 session（沒有時回 `401`，GitHub 登入未開啟時回 `404`），會把沒有 token 的 `github.com`
儲存庫連結到登入的帳號，與匯入相同。它會先用該帳號的 token 讀一次儲存庫：讀不到時回 `invalid`，儲存庫已有自己的 token
時回 `conflict`，那個 token 永遠不會被取代；已連結到另一個未停用的帳號時也回 `conflict`。之後重新讀取儲存庫並回傳它。
檢查憑證期間儲存庫的 URL 若有變動（例如同時有 workspace 匯入取代了它），它也回 `conflict`，設定 `token` 的
`PATCH /repos/:hash` 亦同：不會儲存任何東西，請再試一次。對尚未核准的儲存庫，這兩個路由不會詢問 GitHub：
`token` 與 `link-login` 的連結都不經檢查就儲存，所以登入讀不到儲存庫時，`link-login` 也不會回 `invalid`。核准後的第一次
讀取才見分曉：GitHub 拒絕的憑證會讓儲存庫變成 `unreadable`，原因寫在 `lastReadError`。
以 `POST /github/import` 匯入已在看板上、且沒有 token 的儲存庫時，會把它連結起來，狀態為 `linked`。它會先以成員自己的
GitHub 登入，為收到的每個名稱向 GitHub 各詢問一次；所以網址已經以 `pending` 或 `rejected` 的儲存庫存在於看板上時，
它仍會詢問，之後才儲存連結。

`PATCH /repos/:hash` 帶 `name` 只改儲存庫在看板上的名稱；hash 與 card key 不變。名稱會去掉前後空白，最多 200
個字元；留空則回到 URL 的 `owner/repo`（沒有 URL 的舊 repo 回 `invalid`）。與下方的 `DELETE` 相同，只有看板上的人
能改名：bearer token、OAuth access token 或不帶 `Origin` 的用戶端回 `forbidden`。`.cardout.yaml` 的 `repo.name`
會在下次讀取時取代這個名稱。改名後，該 workspace 中看得到這個儲存庫的每條事件串流都會收到 `repos` 變更。

`DELETE /repos/:hash` 在單一 transaction 中永久移除儲存庫，連同它的 card 與 card 的 activity、連結與依賴關係、
run 報告、從它讀到的規則與儲存的 token；git 儲存庫本身不受影響。成功時回 `204` 且沒有 body，儲存庫不存在時回
`not_found`。只有看板上的人能刪除：service 模式下請求需要擁有者的 session cookie，bearer token 或 OAuth access token
回 `forbidden`；其他模式下需要瀏覽器的 `Origin`（開啟 GitHub 登入時還需要 session），所以不帶 `Origin` 的 `curl`
或 agent 也回 `forbidden`。MCP 沒有對應的工具。刪除後，該 workspace 中看得到它的每條事件串流都會收到 `repos` 變更，merge check 也不會再讀取該儲存庫。

## 即時事件

`events` 是 `text/event-stream`，開頭送出 `retry: 3000` 與 `event: ready`；之後每當該 repo 的 card 或規則變更，
不論來自 API 或 agent 透過 MCP，都會送出 `event: change`，資料例如
`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"]}`。`kind` 為 `cards`、`rules`、`runs`（有新的 run 報告）、`repos`
（有儲存庫註冊、編輯、讀取或刪除，或由 CardOut 管理員核准或拒絕，或呼叫者的 workspace 或授權有變；送到該 workspace 中看得到該儲存庫的每條串流，`repo` 為 `""`）
或 `resync`（用戶端跟不上，應重新取得全部資料）。`keys` 是 `cards` 變更碰到的 card。當這些 key 就是該次寫入建立或
更動的全部 card，而且它沒有刪除其他 card，也沒有改動其他 card 的上層、類型或 `rank` 時，變更才會帶 `"complete":true`
（其餘情況沒有這個欄位）：`{"repo":"772154CE","kind":"cards","keys":["CO-772154CE-1"],"complete":true}`。這時只要用這些
key 讀 `GET /repos/:hash/cards?touched=`：把回傳的每張 card 換掉手上的那一張，拿掉有問卻沒回來的 key，再依 `rank`、
`id` 排序。其他的變更、`ready`（每次重新連線都會再送）與 `resync`，請重新取得你所顯示的內容。會把整個儲存庫的 card
全部重新給 `rank` 的移動，以 `resync` 送出；核准儲存庫時，會在 `repos` 之後再為它送出一則 `resync`。閒置的串流每 25 秒會收到一則
`: ping` 註解。串流依 workspace 分開：一條串流只收到自己 workspace 的變更，而且只有呼叫者看得到的儲存庫的變更（見[授權](#授權)）。
每個 workspace 最多 64 條串流、每位成員 32 條、每個 repo 16 條，全站另有 1024 條的上限，所以一個 workspace 用滿不影響其他
workspace；超過上限，或伺服器正在關閉時，回應 `unavailable`（503）。`GET /events` 是一次涵蓋所有 repo 的同一種串流，看板的總覽
就跟著它；每則變更都帶有所屬 repo，它在每 repo 上限中算作另一個 repo（`""`）。呼叫者不再是 workspace 成員時串流結束；以
session 開啟的串流在該 session 登出後的下一次 ping 結束；某個 repo 的授權被撤銷時，該 repo 的串流也會結束。

### Workspace

Workspace、成員、授權、agent token 與方案如何搭配，見[團隊 service 模式](modes.zh-TW.md#團隊-service-模式)。
Workspace 收納儲存庫；每台伺服器都有 `default`，未指定 workspace 註冊的儲存庫都屬於它。`workspaces` 回傳
`[{slug, name, role, createdAt}]`，`role` 為 `owner`、`admin`、`member` 或 `viewer`；在 service 模式以外，伺服器放行的
每個人都是 `default` 的 owner，在 service 模式下則只有它的成員與擁有者看得到它（見[成員](#成員)）。
`slug` 為 3 到 40 個 `a-z`、`0-9` 與 `-`，以字母開頭、全站唯一且不可更改；`name` 預設為 slug。建立需要
GitHub 登入（沒有時回 `forbidden`）；slug 不合法回 `invalid`、已被使用回 `conflict`；呼叫者已擁有
`CARDOUT_WORKSPACES_PER_USER` 個，或該值為 `0`（service 模式的預設值）時回 `quota_exceeded`（409），但列在
`CARDOUT_ADMINS` 中的 login 在 `0` 時仍可建立；在 SQLite 上回 `conflict`：多個 workspace
需要 PostgreSQL（見 [Workspace](modes.zh-TW.md#workspace)）。`DELETE /w/:slug` 需要等於 slug 的 `confirm`，放在 body
（`{"confirm": "acme"}`）或 query（`?confirm=acme`）；它在同一個交易中移除該 workspace 的儲存庫及其 card、活動紀錄、
規則與執行報告，其他 workspace 不受影響。呼叫者不屬於該 workspace 時回 `not_found`，非 owner 或不是看板上的人回
`forbidden`，`confirm` 不符回 `invalid`，`default` 回 `conflict`。`default` 以外的儲存庫帶有 `workspace`（其 slug），
`default` 的沒有。

上面所有儲存庫、card、總覽、事件與 GitHub 選取器的路由都屬於 `default` workspace；同一路由放在 `/api/v1/w/:slug/...`
之下（例如 `GET /api/v1/w/acme/repos` 或 `GET /api/v1/w/acme/cards/:key`）則屬於 workspace `:slug`，而
`/api/v1/w/default/...` 又是 `default`。請求只看得到自己的 workspace：其他 workspace 的儲存庫 hash、card key、活動
紀錄與事件一律回 `not_found`（不回 `forbidden`），不存在或呼叫者不屬於的 workspace 也是。短 key `CO-<ID>` 在該
workspace 內解析，`GET /events` 只送它的儲存庫的變更。使用 `CARDOUT_TOKEN` 的 MCP 在 `default` 中工作；agent token
在它自己的 workspace 中工作（見 [Agent token](#agent-token)），所以在 API 上它使用該 workspace 的
`/api/v1/w/:slug/...` 路由，只有該 workspace 是 `default` 時才用一般的 `/api/v1/...`。
`POST /repos` 把儲存庫註冊到路由的 workspace；只有 `/api/v1/repos` 仍接受先前的 `workspace`（slug）。呼叫者
必須是該 workspace 的 owner 或 admin，`workspace` 與路由不同時回 `invalid`。`POST /github/import` 依同樣規則匯入到
路由的 workspace。在 PostgreSQL 上，row-level security 也讓每個請求的查詢只留在它的 workspace 內（見
[Workspace](modes.zh-TW.md#workspace)）。

### 成員

`GET /members` 以 `[{userId, login, role}]` 列出 workspace 的成員，owner 在前；`POST /members` 加入
`{"login": "octocat", "role": "admin"}`（`role` 預設為 `member`），回 `201` 與該成員；`PATCH /members/:id` 設定
`{"role": …}`；`DELETE /members/:id` 移除一位（`204`）。`:id` 是成員的 GitHub user id，用來識別成員：login 只在加入時向
GitHub 查詢一次，之後僅供顯示，並隨成員每次登入更新。每個路由在 `/api/v1/w/:slug/...` 下作用於 workspace `:slug`，在
`/api/v1/...` 下作用於 `default`，且只開放給它的 owner 與 admin：`member` 或 `viewer` 得到 `forbidden`，其他人得到
`not_found`。admin 不能加入、變更或移除 owner（`forbidden`）；降級或移除最後一位 owner 回 `conflict`，加入已是成員的人也是。
GitHub 不認得的 login 回 `invalid`，無法連上 GitHub 時回 `unavailable`；GitHub 登入未開啟時，加入成員回 `invalid`。成員
立即生效，不需要接受的步驟：被加入的 login 下次登入就看得到該 workspace，被移除的成員下一個請求就回 `not_found`。移除成員
也會撤銷他的授權。

### 授權

owner 與 admin 看得到 workspace 中的每個儲存庫，也只有他們能註冊、編輯（`PATCH /repos/:hash`、`link-login`）與刪除儲存庫。
`member` 或 `viewer` 只看得到被授權的儲存庫：其他儲存庫不會出現在 `GET /repos`、總覽、短 key `CO-<ID>`、`?q=` 搜尋與事件串流中，
它的 hash、card 與事件都回 `not_found`，與不存在的儲存庫相同。授權的 `access` 為 `read` 或 `write`：`read` 可讀取儲存庫與其
card，對它們的寫入都回 `forbidden`；`write` 還能新增、編輯、留言、排入 queue、排序、解除 blocked 與關閉 card。`viewer`
即使有 `write` 授權也只能讀。

`GET /grants` 以 `[{subjectKind, subject, repo, access}]` 列出 workspace 的授權；`PUT /grants` 給予
`{"subject": "583231", "repo": "772154CE", "access": "read"}` 並回傳該授權，取代該對象對同一儲存庫先前的授權；
`DELETE /grants` 撤銷一筆（`204`），以 body 或 query（`?subject=583231&repo=772154CE`）中的 `subject` 與 `repo` 指定。
`subject` 是成員的 GitHub user id（字串），`subjectKind` 為 `member`（預設；agent token 的儲存庫在建立時選定，
所以這裡的 `token` 回 `invalid`）。與成員路由相同，這些路由在 `/api/v1/w/:slug/...` 或 `/api/v1/...`（`default`）下作用，只開放給 owner 與 admin。
對象不是該 workspace 的成員、或儲存庫不在其中時回 `not_found`；`subjectKind`、`subject` 或 `access` 不合法時回 `invalid`。
每個請求都會重新讀取授權，所以撤銷後呼叫者的下一個請求就失去存取，開著的串流也會立即重新讀取它看得到的內容。

### Agent token

每位成員持有自己的 agent token：service 模式下用於單一 workspace 的 MCP 與 API 的 bearer 憑證。`GET /tokens` 以
`[{id, userId, login, name, access, allRepos, repos, createdAt, expiresAt, lastUsedAt}]` 列出呼叫者自己的 token，
新的在前，已到期的也會列出；`POST /tokens` 以 `{"name": "ci", "access": "write", "allRepos": true}` 或
`{"name": "ci", "access": "read", "repos": ["772154CE"]}` 建立一把，可帶 `expiresInDays`（1..365，預設 90），
回 `201` 與該 token，值放在 `token`（`cot_…`），只顯示這一次：伺服器只保存它的 SHA-256。`DELETE /tokens/:id`
立即撤銷（`204`），它的下一個請求回 `401`。只有看板上的人能管理 token，而且只能管理自己的：bearer token、agent token
或其他成員的 id 會回 `forbidden` 或 `not_found`。成員存取不到的儲存庫回 `not_found`；每位成員在一個 workspace
最多 50 把（`quota_exceeded`）。

Token 只能進它自己的 workspace（其他回 `not_found`），並在其中只能存取「它」與「它的成員」此刻都能存取的範圍：
成員的角色需要授權時取成員的授權，非 `allRepos` 時再取 token 指定的儲存庫。只有 `access` 為 `write`、成員不是
`viewer`、而且沿途每筆授權都是 `write` 時才能寫入，否則寫入回 `forbidden`。撤銷授權、降級或移除成員（同時撤銷他的
token）都在 token 的下一個請求生效。Token 不能管理成員、授權、token 或 workspace，只有 owner 或 admin 的全部儲存庫
token 能註冊儲存庫。在 API 上 token 的寫入以它的名稱代表成員記錄（`hubot / ci`）；在 MCP 上以工具的 `agent` 記錄，
旁邊附上成員（`hubot / claude-1`）。Token 是成員的腳本，從不代表本人：關閉已 merged 的 card、
`POST /repos/:hash/merged/close` 與以 `"queue": true` 建立 card 樹都回 `forbidden`；它排入佇列的 card 記為以
token 名稱命名的 agent 排入，所以 `queued_by` 為 `human` 的 `card_wait` 不會回傳它。Agent token 不能當 session cookie，session 的值也不能當 bearer 憑證：兩者都回
`401`。OAuth access token 是同意授權的成員的 agent token（見[以 OAuth 登入的用戶端](modes.zh-TW.md#以-oauth-登入的用戶端)）。

### 方案

每個 workspace 都有一個方案，限制它的儲存庫、成員與 card（所有類型）數量。新 workspace 從內建的 `free` 方案開始
（3 個儲存庫、1 位成員、1,000 張 card）；`default` 使用內建的 `unlimited` 方案，所以升級後的伺服器不會超額。註冊儲存庫
（看板、API、`repo_register` 或 GitHub picker）、新增成員，或建立、匯入 card、建立 card 樹時超過方案限制，會回
`quota_exceeded`（409）；超額的 card 樹整棵都不會保留。

`GET /plan`（或 `GET /w/:slug/plan`）讓 workspace 的任何成員讀取 `{workspace, plan: {name, maxRepos, maxMembers,
maxCards}, usage: {repos, members, cards}, state, graceUntil}`；限制為 `null` 表示不限。

只有 CardOut 管理員能定義方案、指定 workspace 的方案：`CARDOUT_ADMINS` 中的 GitHub login，未設定時則為服務模式下伺服器的擁有者；本機模式中每位登入者都算擁有者，所以只有
`CARDOUT_ADMINS` 中的 login 是管理員（見[方案與 rate limit](modes.zh-TW.md#方案與-rate-limit)）。`PUT /admin/plans/:name` 以
`{"maxRepos": 10, "maxMembers": 5, "maxCards": 5000}` 定義或變更方案 `:name`（2 到 40 個 `a-z`、`0-9` 與 `-`，以字母
開頭）；限制為 `null` 或省略表示不限，`maxMembers` 至少為 1。內建方案回 `conflict`。`PUT /admin/w/:slug/plan` 以
`{"plan": "pro"}` 指定 workspace `:slug` 的方案，並回傳與 `GET /plan` 相同的內容；不存在的方案或 workspace 回
`not_found`。管理員路由只接受在看板上登入的人（session，`GET` 與 `HEAD` 以外須帶 `Origin`）：bearer token、agent token，以及不是管理員的人
（包括 workspace 的 owner）都回 `forbidden`。每次管理員操作都會寫入稽核紀錄（見下）。

### CardOut 管理員

在 service 模式下，管理員路由還能讀取整個伺服器、停用使用者並審核儲存庫（見 [CardOut 管理員](modes.zh-TW.md#cardout-管理員)）；其他
模式下這些路由回 `not_found`。它們拒絕的對象與方案路由相同，回應中絕不含 token、card、擁有者的 email 或儲存庫的規則。

| Endpoint                           | 作用                                                                    |
| ---------------------------------- | ----------------------------------------------------------------------- |
| `GET /admin/overview`              | 使用者、workspace、儲存庫、card、session 與 agent token 的數量。        |
| `GET /admin/users`                 | 列出所有登入過的人：`?state=active` 或 `deactivated`。                  |
| `GET /admin/users/:id`             | 一位使用者，含他的 workspace 與借用他登入的儲存庫。                     |
| `POST /admin/users/:id/deactivate` | 停用這位使用者。                                                        |
| `POST /admin/users/:id/reactivate` | 復原停用。                                                              |
| `POST /admin/users/:id/signout`    | 結束這位使用者的所有 session：`{"ended": n}`。                          |
| `GET /admin/repos`                 | 列出儲存庫：`?workspace=<slug>`、`?status=` 讀取狀態、`?review=` 審核。 |
| `POST /admin/repos/:hash/approve`  | 核准位於 `{"url": "<看到的 URL>"}` 的儲存庫。                           |
| `POST /admin/repos/:hash/reject`   | 拒絕它，內容相同。                                                      |
| `GET /admin/workspaces`            | 列出 workspace，含方案、用量、狀態與 owner。                            |
| `GET /admin/plans`                 | 列出方案、它們的限制，以及各有多少 `workspaces` 使用。                  |
| `GET /admin/alerts`                | 列出已開啟的通知管道：`{"channels": ["slack", "telegram"]}`。           |
| `POST /admin/alerts/test`          | 向每個管道傳送一次測試訊息，並回傳各管道的結果。                        |

三個清單都回傳 `{"<users|repos|workspaces>": [...], "total": n}`，`total` 是符合篩選條件的總筆數。`?limit=`（1 到 200，
預設 50）與 `?offset=` 選擇頁面；`?q=` 最多 200 個字元，不分大小寫，只留下使用者的 login 或名稱、儲存庫的名稱或 URL、
workspace 的 slug 或名稱中含有該文字的項目。

使用者為 `{userId, login, name, avatarUrl, firstSignInAt, lastSignInAt, deactivatedAt, deactivatedBy, sessions,
agentTokens}`，最後兩項只計有效的；清單與單一使用者另含 `protected`，CardOut 管理員與伺服器的擁有者為 true。`:id` 是
GitHub user id。版本 18 之前建立、之後未再登入的帳號 `userId` 為 `0`，只有清單看得到它。登入時間在版本 40 之後第一次
登入前為 `null`。單一使用者另含 `workspaces`，即 `[{slug, name, role, soleOwner}]`，沒有其他未停用的 owner 時
`soleOwner` 為 true；以及 `borrowing`，即 `[{hash, name, workspace}]`，是以他的登入讀取的儲存庫，或在他恢復後會再次
如此讀取的儲存庫。

`deactivate` 與 `reactivate` 回傳該使用者，已是該狀態時不做任何變更；對受保護的使用者（包括呼叫者自己），以及伺服器的
擁有者從未登入過時對任何人，`deactivate` 都回 `conflict`。不存在的使用者回 `not_found`。

儲存庫為 `{hash, name, url, workspace, readStatus, lastReadError, lastCheckAt, tokenSource, linkDeactivated,
review, reviewRequestedBy, reviewRequestedAt, reviewedBy, reviewedAt}`，意義與
[儲存庫](#儲存庫)相同，預設 workspace 的 `workspace` 為 `default`；最後四個欄位是誰要求審核、誰做出決定，以及各自的時間，
未發生時為 null。`?repo=<hash>` 只留下那一個，`?review=` 只留下 `pending`、`approved` 或 `rejected` 的儲存庫，`GET /admin/overview` 以
`pendingRepos` 計算等待審核的數量。workspace 為它的 `GET /plan` 內容，加上 `name`、
`createdAt` 與 `owners`（login）。方案為 `{name, maxRepos, maxMembers, maxCards, builtin, workspaces}`；`PUT` 方案時省略的
限制會被移除，所以請把列出的限制一併送回。

`approve` 與 `reject` 回傳該儲存庫。決定只針對管理員看到的 URL，核准也只涵蓋那一個 URL：沒有 `url` 時回 `invalid`，
儲存庫現在的 URL 不同或沒有 URL 時（例如被 workspace 匯入取代之後）回 `conflict`，不存在的儲存庫回 `not_found`。
收到 `conflict` 後，請以 `GET /admin/repos?repo=<hash>` 重新讀取儲存庫，再依它現在的樣子決定。被拒絕的儲存庫之後仍可核准，但拒絕已核准的儲存庫回 `conflict`。
已是該狀態時不做任何變更，也不會再寫入紀錄。核准後會在背景開始第一次讀取。唯讀的 workspace 也能審核。

`GET /admin/alerts` 列出已開啟的[通知管道](modes.zh-TW.md#通知)，沒有開啟任何管道時為 `[]`，絕不含它們的設定值。
`POST /admin/alerts/test` 立即向每個管道傳送一次訊息，註明這是測試以及由哪位管理員要求，每個管道最多等 5 秒，並回傳
`{"results": [{"channel", "ok", "reason"}]}`；送達時 `reason` 為 `""`，否則為 `refused`（管道拒絕：webhook、token 或
chat 有誤）、`rate_limited`（管道回 `429`）、`timeout` 或 `unreachable`（沒有回應或伺服器錯誤）。沒有開啟任何管道時回
`conflict`，並列出要設定的項目。伺服器每 10 秒只接受一次測試，不論是哪位管理員要求：10 秒內再次要求會回 `429
rate_limited` 並附 `Retry-After`（秒）。每次測試都會在全伺服器的稽核紀錄寫入一筆 `alerts.test`。

### 稽核紀錄

workspace 的成員與角色、repo 授權、agent token（不含 token 值）、GitHub App installation、方案與方案狀態、資料金鑰、
規則與 repo 的每次變更，都在該變更的同一個 transaction 中寫入稽核紀錄：誰（`actor`：`{kind, name, member?}`，agent
token 記其名稱與所屬成員）、做了什麼（`action` 與 `detail` 物件）、何時（`at`）。紀錄沒有筆數上限且不可修改：資料庫拒絕
更新，只有刪除 workspace 時才移除它的紀錄。

`GET /audit`（或 `GET /w/:slug/audit`）讓 workspace 的 owner 與 admin 讀取 `{entries: [{seq, at, actor, action,
detail}], next}`，由新到舊，最多 `?limit=` 筆（1 到 200，預設 50）；以 `?before=<next>` 讀下一頁，最後一頁的 `next`
為 `null`。member、viewer 與 agent token 回 `forbidden`。action 有 `workspace.create`、`workspace.state`、
`member.add`、`member.role`、`member.remove`、`grant.set`、`grant.remove`、`token.create`（OAuth 同意發出的帶
`via: "oauth"`）、`token.revoke`、`installation.link`（含被取代的 `replaced`）、`plan.assign`、`datakey.create`、
`datakey.rewrap`、`datakey.replace`、`datakey.reseal`、`rules.change`（`changed` 的 key、`source` 與送出的 agent
及成員；完整文字留在規則 log）、`repo.visibility`、`repo.create`、`repo.update`（`changed` 列出改了哪些設定：`url`、
`name`、`token`、`tokenLogin`，從不記值）、`repo.delete`、`repo.approve` 與
`repo.reject`（CardOut 管理員對 `repo` 及其 `url` 的決定）、`workspace.export`（檔案含的 `repos` 與 `cards` 數）與
`workspace.import`（`outcome` 為 `imported` 或 `refused` 並附 `reason`、`onConflict`、檔案含的 `repos` 與 `cards` 數，
以及 `added`、`replaced` 的數量）。
伺服器在啟動或排程時自行做的變更，actor 為 `{kind: "system", name: "cardout"}`。

`GET /admin/audit` 與其他管理員路由一樣只給 CardOut 管理員，以相同格式回傳全伺服器的紀錄：`plan.set`、
`plan.assign`、`repo.approve` 與 `repo.reject`（這三項也在 workspace 自己的紀錄中）與 `workspace.delete`，它們在所指的 workspace 刪除後仍保留；以及
`user.deactivate`、`user.reactivate` 與 `user.signout`（含結束的 `sessions` 數），以及 `alerts.test`（測試的
`results`，不含管道的設定值）。

### 匯出

`GET /export`（或 `GET /w/:slug/export`）讓 workspace 的 owner 與 admin 下載它的 board
（`Content-Disposition: attachment; filename="cardout-<slug>-<date>.json"`）：與 `cardout export` 相同的 `cardout-board`
第 4 版檔案，只含這個 workspace 的 repo（帶 `workspace` slug，預設 workspace 不帶）、規則與 card 及其 activity。與 CLI
的檔案一樣，不含任何 token、session、secret、member、grant 或 installation。member、viewer 與 agent token 回
`forbidden`；不在該 workspace 的人回 `not_found`。唯讀的 workspace 仍可匯出。每次匯出都在 workspace 的稽核紀錄寫一筆
`workspace.export`，記錄誰、何時，以及檔案含多少 repo 與 card。`pending` 或 `rejected` 的 repo 會以 `review` 帶著這個
狀態；已核准的沒有這個欄位。

### 匯入

`POST /import`（或 `POST /w/:slug/import`）讓 workspace 的 owner 與 admin 把 `cardout-board` 檔案（例如另一台伺服器
的匯出）匯入這個 workspace；request body 就是檔案本身，上限 50 MiB。不論檔案寫的 `workspace` 是什麼，每個 repo 都匯入
這個 workspace，hash 與 card 保持不變。檔案不含 token，所以 workspace 沒有 GitHub App installation 時，匯入新增或取代的
每個 repo 都帶 `needsRelink`，直到伺服器第一次讀取成功為止。檔案中的 `review` 會被忽略：每個 repo 的狀態由伺服器自己
決定（見[審核新的儲存庫](modes.zh-TW.md#審核新的儲存庫)），並寫在下面的回應中。query 參數：

- `dry_run=true`：只回傳下面的預覽，不寫入任何資料。
- `on_conflict=refuse`（預設）或 `replace`：`replace` 會先刪除這個 workspace 中與檔案 hash 相同的 repo 及其 card，再匯入
  檔案的版本。必須同時帶 `confirm=<slug>`，值為這個 workspace 的 slug（預設 workspace 為 `default`）。

以下情況整批拒絕，不寫入任何資料：檔案不是有效的 `cardout-board`（`invalid`）；repo 已存在且沒有以正確的 `confirm`
取代，或 URL 已被這裡的其他 repo 使用（`conflict`）；hash 已屬於這台伺服器上的其他 workspace，不論是否 replace
（`conflict`，`repository <hash> cannot be imported here`：同一台伺服器上不支援複製 workspace，訊息不會說出 hash
屬於另一個 workspace，更不會說出是哪一個）；伺服器有多個 workspace 時，repo URL 的 host 不在
[`CARDOUT_GIT_HOSTS`](modes.zh-TW.md#workspace) 之中（`conflict`，與建立該 repo 時一樣會被拒絕）；匯入後 repo 或 card 數超過方案的
`maxRepos` 或 `maxCards`（`quota`，若同時有其他原因則為 `conflict`）；workspace 為唯讀（`read_only`）。超過 50 MiB 的
body 回 `413 too_large`：較大的檔案請在伺服器上用 `cardout import` 匯入。member、viewer 與 agent token 回
`forbidden`；不在該 workspace 的人回 `not_found`。

回應（dry run 的預覽與匯入結果）為 `{dryRun, added, replaced, refused, repos, cards}`：`added` 與 `replaced` 列出
`{hash, name, url, cards, currentCards, review}`（檔案中的 card 數，以及被取代的 repo 目前的 card 數；`url` 為檔案中的
URL，沒有則為 `null`；`review` 為匯入後 repo 的狀態：`pending`、`approved` 或 `rejected`，與檔案所帶的 `review` 無關），
`refused` 為 dry run 會被
拒絕的原因（匯入成功時為空），`repos` 與 `cards` 為匯入後 workspace 的總數。除了 dry run，每次匯入（含被拒絕的）都在
workspace 的稽核紀錄寫一筆 `workspace.import`。

### 超出方案：寬限期與唯讀

workspace 的用量超過方案（例如被換到較小的方案）時有 `state`：在方案內為 `ok`；超過時進入 `grace`，持續
`CARDOUT_GRACE_DAYS` 天（預設 14；見[方案與 rate limit](modes.zh-TW.md#方案與-rate-limit)），`graceUntil` 為結束時間；
寬限期結束仍超過則變成 `read_only`。`grace` 期間功能照常，看板顯示剩餘天數。`read_only` 時，所有屬於該 workspace 的
寫入都回 `read_only`（423），看板、API、MCP（包括 `card_pick`）與 OAuth 發 token 都一樣；讀取與匯出照常。以下仍可執行：

- merge check：不論由排程、webhook 或 refresh 觸發，都照常把 card 標為 `merged`，issue sync 也照常同步，並為仍在等待的 card
  建立 issue；
- owner 或 admin 移除儲存庫（`DELETE /repos/:hash`）或成員（`DELETE /members/:id`）、撤銷 agent token
  （`DELETE /tokens/:id`），以及刪除 workspace；
- CardOut 管理員變更方案（`PUT /admin/plans/:name`、`PUT /admin/w/:slug/plan`）。

透過上述任一方式回到方案限制內時，workspace 立即回到 `ok`；伺服器也每分鐘檢查一次所有 workspace。

### Rate limit

每個憑證（agent token、bearer token 或 session 的帳號）、每個 workspace（service 模式下）以及每個未帶憑證（或 service 模式下憑證被拒）之請求的
位址，每分鐘各有請求額度（見[方案與 rate limit](modes.zh-TW.md#方案與-rate-limit)）。超過時回 `rate_limited`（429）
並帶 `Retry-After`（秒）。IPv6 位址與它的 `/64` 共用額度。在 service 模式以外，本機用戶端（見
[方案與 rate limit](modes.zh-TW.md#方案與-rate-limit)）不受限制；probe 與看板本身的檔案一律不受限制。

### GitHub App

`GET /installation` 回傳 workspace 的 `{"configured": bool, "installation": {installationId, account, createdAt} |
null}`，只限 owner 與 admin；設定了 App 時另含 `clientId`，表示 GitHub 登入是否使用 App 自己的 client ID（`match`、
`mismatch`，或尚未能詢問 GitHub 時的 `unknown`，最多每分鐘再問一次），`mismatch` 時還有兩個 ID 的前綴
`appClientId` 與 `signInClientId`（見[模式](modes.zh-TW.md#以-app-的-client-id-登入)）。
`POST /installation/start` 回傳 `{"url"}`：App 的安裝頁面，帶著綁定呼叫者 session 與 workspace 的一次性
`state`（十分鐘）；GitHub 接著把瀏覽器送到 `GET /github/app/setup`，再把 `installation_id` 與
`state` 交給看板。`POST /installation` 帶 `{"installationId", "state"}` 完成連結，只接受看板 session：state 不是
呼叫者在這個 workspace 的有效 state、呼叫者自己的登入在 `GET /user/installations` 中看不到該 installation，或
呼叫者不管理它所在的帳號（不是該組織的有效 admin，也不是該使用者本人；見
[執行模式](modes.zh-TW.md#以-github-app-取代個人-token)），都回 `forbidden` 且不寫入；已連到其他 workspace 的回
`conflict`。伺服器沒有 GitHub App 或沒有 GitHub 登入時，三者都回 `not_found`。任何 token 都不會回傳。

`POST /webhooks/github`（不在 `/api/v1` 之下）接收 App 的 webhook：沒有有效的 `X-Hub-Signature-256` 回 `401`，超過
1 MiB 回 `413`，超過簽章錯誤的上限（每個位址每分鐘 600 個，所有位址合計 3000 個）時回 `429`，
缺少 `X-GitHub-Delivery` 回 `400`，24 小時內已處理過的 delivery id 或 body 回
`200` `{"status": "duplicate"}`，`ping` 回 `200` `{"status": "pong"}`，`push` 回 `202` `{"status": "accepted",
"checks": n}`，`pull_request` 的 `opened`、`synchronize`、`reopened` 或帶有 `changes.base` 的 `edited` 回 `202`
`{"status": "accepted", "guards": n}`（設定 `cardout/guard` commit status；見[規則檔防線](modes.zh-TW.md#規則檔防線)），
payload 不是 JSON 或不符合宣稱的事件回 `400`，呼叫 GitHub 失敗回 `500`（不記錄 delivery），其他事件或 action 回 `202` `{"status": "ignored"}`。只有設定 GitHub
App 時才提供；見 [Webhook](modes.zh-TW.md#webhook)。

## 身分與錯誤

開啟 GitHub 登入時，帶有 `Origin` header 的寫入（看板的寫入都會帶）需要登入，並記錄為登入的 GitHub login。
其他請求，例如不帶 `Origin` 的 `curl`，記錄為人類 `local`。在 service 模式下，除了 `GET /session`，每個請求都需要
bearer token、agent token（OAuth access token 也是 agent token）、擁有者或成員的 session，每個寫入都記錄為登入的
login（bearer token 則為擁有者；agent token 見 [Agent token](#agent-token)）。`/github/*` 需要登入，登入未開啟時回應 `not_found`。
Body 中的未知欄位會被拒絕。錯誤以 `{"error":{"code":"…","message":"…"}}` 回傳，`code` 為 `invalid` 或
`cross_repo`（400）、`unauthorized`（401，請以 GitHub 登入，在 service 模式下也可送出 bearer token）、`not_found`（404）、
`forbidden`、`conflict` 或 `quota_exceeded`（409）、`read_only`（423，見[超出方案](#超出方案寬限期與唯讀)）、
`not_approved`（423，儲存庫正在等待 CardOut 管理員核准，或已被拒絕）、
`rate_limited`（429，見 [Rate limit](#rate-limit)）之一；
儲存庫因可能會恢復的原因（例如網路失敗、rate limit 或逾時）而無法連線時，則為 `unavailable`（502）；資料庫鎖定太久而無法寫入時為 `busy`（503，請稍後再試）；
其他錯誤為 `internal`（500）。
