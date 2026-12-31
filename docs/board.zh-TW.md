# 網頁看板

[English](board.md) | 繁體中文

本文件以英文版 board.md 為準。

網頁看板是人類建立、排序、排入佇列並即時追蹤 card 的地方，就在處理這些 card 的 agent 旁邊。

## 開啟看板

執行 `bin/cardout serve`（或 `make run`）後開啟 `http://127.0.0.1:8080`，即可在瀏覽器中處理伺服器上的 card。
加上 `--demo` 啟動即可用示範儲存庫試用；伺服器上還沒有儲存庫時，看板會先請你註冊一個。

## 在看板上工作

- 開啟 [GitHub 登入](modes.zh-TW.md#github-登入)時，看板會請你 **Sign in with GitHub**，並把你的變更記錄為你的
  GitHub login；帳號選單顯示你的頭像、**Sign out** 與 **Sign out and forget my GitHub token**。
  未開啟時不需登入，看板上的每項變更都記錄為人類 `local`。
- Repo 切換器列出伺服器上的儲存庫。看板以同一列的 kanban 欄位呈現 `initial` 到 `merged` 六個狀態；
  `merged` 欄的 card 預設摺疊（欄首顯示「N cards hidden」，點擊即可展開）。筆電寬度的螢幕上六欄平分寬度，
  `merged` 也在畫面內；更窄時看板可左右捲動。可依類型篩選：類型 chip 只顯示圖示，滑過、鍵盤 focus 或長按時
  tooltip 顯示類型名稱；按下的 chip 會凸起並以類型顏色顯示圖示，放開的則是灰色外框。切換篩選會就地更新看板，不需重新載入。
  在同一欄內拖曳 card 可調整順序：可移動的卡片在滑過或 focus 時左緣會出現點狀把手（觸控螢幕上一直淡淡顯示），表示可以拿起，tooltip 也列出
  移動它的快捷鍵。
- 每個狀態名稱在滑過或鍵盤 focus 時都會說明自己：每一欄的欄首、card 的狀態標記，以及 Blocked、Closed 檢視的標題，
  會顯示該狀態代表什麼、誰會移動 card 與下一步，內容依 [生命週期](lifecycle.zh-TW.md)。螢幕閱讀器會把它讀成名稱的描述。
- 鍵盤也能做到：focus 在 card 上時，`Alt+↑`／`Alt+↓` 在同一欄內移動，`Alt+←`／`Alt+→` 在拖放允許時移到旁邊的欄
  （`initial` ⇄ `queued`，空的 epic 或 story 亦同）；不允許的移動不會呼叫 API，並提示原因。移動後 focus 仍在該 card，螢幕閱讀器會讀出新的欄與位置。
  滑過 card 或 focus 在標題上時，tile 的 tooltip 會列出這些快捷鍵。
- `j`／`k` 依欄位由左至右、欄內由上而下把 focus 移到下一張／上一張 card，略過搜尋隱藏的 card；`Enter` 開啟 focus
  所在的 card（focus 在連結或按鈕上時保留它們自己的 `Enter`）。開啟的 card 內按 `c` 開啟留言框。即時重繪後 focus
  仍在同一張 card，`?` 會列出所有快捷鍵。
- 每個檢視都能只用鍵盤操作：Tab 與 Shift+Tab 依閱讀順序走到每個控制項，取得 focus 的控制項一律顯示強調色外框，
  與背景的對比至少 3:1。dialog 開啟時 Tab 不會離開 dialog，關閉後 focus 回到開啟它的控制項。系統設定減少動態效果時，
  頁面上沒有任何動畫或轉場。
- 看板以圖示為主：每個控制項、標記或縮短的值都用同一種 tooltip 說明自己，滑過、控制項取得鍵盤 focus 或在觸控螢幕上
  長按時立即顯示；看板不使用瀏覽器原生的 `title`。設定、管理與帳號頁面也一樣：清單或列上的動作（重試、載入更多、編輯、
  取消、匯出、使用者的登出或停用，停用以警示色顯示）都只有圖示。只有表單的送出（建立、邀請、儲存、重新命名、刪除），以及
  通知或空白處唯一的引導動作（登入、新增卡片、清除篩選）會寫出名稱，並可用同一種 tooltip 提供更多說明。
- 每個 `⋯` menu（card 的操作、More actions 與帳號 menu）都是同一個 WAI-ARIA menu button：Enter、Space 或 `↓`
  開啟並停在第一項（`↑` 停在最後一項），方向鍵、Home、End 在項目間移動，Escape 或選擇項目後收合並回到它的按鈕，
  Tab 離開即收合。card 的 menu 開啟時，看板會等它收合後才即時重繪。
- 看板即時更新：agent 透過 MCP 建立、認領或移動 card 時，不必重新整理就會出現。變更若指出它碰到的每一張 card，
  看板只會重新讀取那些 card 與跟著它們變的 card；其他的變更與每次重新連線，都會重新讀取整個看板。事件串流連線時，
  navbar 的標記顯示「Live」，斷線時顯示「Reconnecting…」，分頁隱藏時顯示「Paused」。每個可見的看板分頁各占一條即時連線，
  而瀏覽器對同一 origin 大約只允許六條 HTTP/1.1 連線，所以同時開啟許多看板視窗時，後續的請求會等待；
  隱藏的分頁會釋出它的連線。
- 回到隱藏過的分頁時，會出現一則簡短提示說明期間的變化（例如「3 cards moved while you were away」，附關閉按鈕），
  移動過的 card 會從你離開時的位置滑到新位置；開啟減少動態效果時改以外框標示。
- 總覽、看板、Repo setup 與 Dependencies、Blocked、Closed 檢視共用同一條固定的 navbar：左側是品牌與 repo 切換器；
  接著是 live 標記，以及 merge checker、鈴鐺、Overview（有兩個以上 repo 時）、Board、[Dependencies](#相依檢視)、
  Blocked、Closed、Repo setup 與 New card；最右側是帳號選單（未開啟登入時是人像圖示）。任何寬度下各檢視與
  New card 都是圖示，名稱在 tooltip 中，讓這一列保持精簡；New card 以強調色標示。Blocked 以紅色徽章顯示該 repo
  被 block 的 card 數，每次即時變更都會重新讀取，讓等待人類處理的工作在每個檢視都看得到。在總覽頁時 repo 切換器顯示 **All repositories**，
  選擇某個 repo 會開啟它的看板。
  切換檢視時 navbar 留在原位，鈴鐺與 merge checker 的倒數不會重設；切換 repo 時留在目前的檢視。目前的檢視以底線標示。
  還沒有任何儲存庫時，Dependencies、Blocked、Closed、Repo setup 與 New card 會變淡且按下無作用，tooltip 提示請先
  新增儲存庫；Board 保持可用，因為它就是新增第一個儲存庫的頁面。新增之後全部恢復可用。
  各檢視自己的控制項放在 navbar 下方：看板的類型篩選與 Blocked、Closed 計數（也是拖放目標）、Dependencies
  檢視的 epic 或 story 選單與已完成切換鈕，以及 Blocked 檢視的 drop rail。
  螢幕變窄時，這一列會逐步讓出空間。寬度 56rem（896px）以下，品牌只顯示 logo，帳號選單不顯示 login 名稱，live 標記的
  「Live」只剩圓點，「Reconnecting…」與「Paused」仍顯示文字。45rem（720px）以下，較前面的圖示收進 More actions，
  Repo setup（或 repo 警告）與 New card 留在列上。40rem（640px）以下，live 標記的每種狀態都只剩圓點。
  品牌連到首頁：有兩個以上 repo 時是總覽頁，否則是目前的看板。
- 總覽頁（`#/overview`）每個 repo 一列：名稱連到它的看板，以及從 `initial`（待整理）到 `merged`（待關閉）再加上 `blocked`
  各狀態的 task 與 bug 數量。點數量會開啟看板上的該欄，或 Blocked 檢視；blocked 數量旁的切換鈕會列出這些 card
  與被 block 的原因。總覽頁即時更新。
- 鈴鐺可選擇在分頁隱藏時接收瀏覽器通知：只有點擊時瀏覽器才會詢問權限，
  選擇接收的分頁在隱藏時會保留即時連線。瀏覽器封鎖通知時鈴鐺會呈灰色停用，瀏覽器不支援通知時則不顯示。
- 卡片顯示類型、簡寫 key 與標題；agent 認領中的 card 會顯示 pick 標記（agent 的 logo），
  滑過可看到「picked at … by …」，並有 `⋯` 動作選單。指定給某個 agent 或 model 的 card 會顯示 agent 的 logo
  （只指定 model 時是晶片圖示），兩者的名稱都在 tooltip 中。card 目前的
  [步驟](repo-rules.zh-TW.md#步驟)有指定而還沒有人持有時，這個標記改為顯示步驟指定的對象，tooltip 說明 card 在等誰；
  位於其他 card 之下的 card 會在 key 旁顯示上層 card 的
  類型圖示（以上層的顏色），tooltip 列出上層的類型、key 與標題，點擊即開啟上層 card；
  依賴其他 card 的 card 會顯示沙漏圖示（依賴多張時附上數量），直到該 card 通過或 merged：
  tooltip 逐一列出「Waiting on `CO-<ID>`」；其中一張既沒通過也沒 merged 就被關閉時，圖示轉為紅色並顯示「… was closed」，
  表示這張 card 不會被派工。底下（任何層級）有被 block 的 card 的 epic 或 story 會以紅色顯示其數量：tooltip 與 Blocked
  連結一樣列出每張的 key、原因與說明，點擊即開啟 Blocked 檢視。
- 看板、card modal、活動紀錄與各個小視窗以簡寫 `CO-<ID>` 顯示 card（`CO-3F9A1B2C-86` 顯示為 `CO-86`）；
  網址仍使用完整 key，modal 會顯示完整 key 並附複製按鈕。`#/card/CO-<ID>` 會在 `?repo=` 指定的 repo、
  否則在你來自的看板的 repo、再否則在唯一有該 ID 的 repo 中開啟該 card，並導向完整 key 的網址；完整 key 的網址照常可用。
- 看板的搜尋平時是放大鏡圖示：點擊、Tab 或 `/` 會展開搜尋框，有內容時保持展開，清空並離開後收回圖示。
  可用 `CO-86`、`86`、`#86`、完整 key 或標題中的字找到 card，輸入時隱藏其他卡片；每一欄改為計算顯示中的卡片，
  所有卡片都被隱藏的欄會顯示沒有符合的卡片。輸入時搜尋會以 `q=` 保存在 URL 中（不新增瀏覽紀錄），重新整理或分享連結
  都會保留；`#/board?q=CO-86` 開啟看板時會預先填入。
- 類型 chip 旁的漏斗圖示開啟其他篩選：**Agent** 只顯示指定給或被某個 agent 認領的 card，**認領** 只顯示已被認領或未被認領的
  card，**位於** 只顯示某個 epic 或 story 與它底下（任何層級）的 card。每個條件都保存在 URL（`agent=`、`picked=yes` 或
  `no`、`parent=<key>`），並與類型和搜尋一起套用。有條件套用時漏斗變為實心並顯示數量，popover 中的 **清除篩選**
  與篩選後看板為空時的 **Clear filter** 都會移除它們。
- 開啟 card 會以 modal 疊在看板上，依重要程度顯示：類型、key 與狀態、subject、有設定時的上層、疊在其上的 card、依賴、holder、
  agent、model、分支、pull request 與 GitHub issue，接著是 summary，
  其後是 acceptance criteria、巢狀 card 與活動紀錄。Epic 與 story 的狀態會標示為取自其巢狀 card；它自己的目標等待驗收時
  顯示 `verifying`，agent 驗收時顯示持有者，驗收發現缺口時顯示 `blocked`。底下還沒有任何 card 的 epic 或 story，
  即[空目標](cards.zh-TW.md#規劃空目標)，則顯示它自己的狀態，不加標示。
- 自己設定了[步驟](repo-rules.zh-TW.md#步驟)的 card，或處於儲存庫所設步驟的 card，還會顯示**目前步驟**：指定給誰、
  設定來自哪裡（card 對這個步驟的設定、card 自己的 agent 與 model，或儲存庫規則），以及要執行的 skill；離開步驟前必須回報的會
  註明。沒有人持有時，**持有者**會說明 card 在等誰；**這張卡片設定的步驟**則列出 card 自己的設定。已通過驗證的 card 不在任何步驟中。
  沒有自己設定步驟的 card，即使處於儲存庫所設的步驟，只要沒有必須回報的 skill，而且以 card 自己的 agent 或 model 為準，
  或該步驟沒有指定 agent 與 model（例如只設定空的 skill 清單），就不顯示**目前步驟**。
- 編輯表單與新增 card 的 **More options** 中都有收合的**各步驟的 agent、模型與 skill**，用來設定 card 自己的步驟。skill 依執行順序
  填寫，以逗號分隔；**這個步驟不執行 skill** 會設定空清單，欄位留空則不會。清空所有欄位，並取消勾選每個步驟的
  **這個步驟不執行 skill**，就會清除 card 的步驟設定。儲存時只會更改你編輯過的設定，其他人同時對其餘設定所做的修改會保留。
  被拒絕的值會在欄位旁說明原因，已輸入的內容會保留。
- modal 底部是 **Comment**，以及一列 toolbar 的 icon 按鈕，對應 card 其他適用的操作，名稱都在 tooltip 中。
  編輯、queue 或 unqueue、建立提議的 card、unblock 與關閉並排顯示；較少用的轉換類型、新增子 card、上移與下移收進
  **More actions** `⋯` menu，在 menu 中寫出名稱。card 的下一步：**File proposed cards**、否則 **Unblock**、否則
  **Queue**，取第一個適用的，放在列尾，是唯一一個強調色圖示，tooltip 說明它的作用。窄螢幕時會換行。**上移**與**下移**
  調整 card 在看板 column 中的順序，和看板卡片 menu 相同，在最前面或最後面時不能按；blocked 或 closed 的 card
  沒有這兩個按鈕。Comment、Unblock 與 Close 會開啟小視窗輸入文字：按 Esc 或 Cancel 關閉不送出，送出後 focus
  回到開啟它的按鈕（menu 中的操作則回到 `⋯` 按鈕）。帶有 `?action=comment`、`close`、`unblock` 或 `convert`
  的連結會直接開啟該小視窗；其他操作（例如 `?action=queue`）會 focus 對應的按鈕，menu 中的操作則 focus `⋯` 按鈕。
- 底部的 **轉換類型** 會透過 [`POST /cards/:key/convert`](api.zh-TW.md#轉換-card-的-type) 把不是 `merged`
  或 `closed` 的 card 改成另一種類型。先選新類型；底下有 card 的還要選 mode，只列出這次轉換允許的 mode。
  每次選擇都會先 dry run，列出 type、parent 或 status 會改變的每張 card；預覽成功前 **轉換** 按鈕不能按。
  被拒絕時顯示伺服器的原因，並連到訊息中提到的每張 card。
- 掛在[層級規則](cards.zh-TW.md#類型與階層)不允許的上層之下的 card，會在看板卡片、詳細頁（附上原因）與巢狀 card
  中標示 **不符層級規則**。
- 活動紀錄把 agent 的[回覆](mcp.zh-TW.md#回覆)顯示為「回覆」，與留言區分；[使用者確認過的編輯](mcp.zh-TW.md#編輯-card)
  則在程式碼區塊中附上舊內容。
- 留言與 summary 以 Markdown 顯示：標題、清單、待辦清單、粗體與斜體、行內程式碼、程式碼區塊、引言、連結與表格。
  原始 HTML 會以純文字顯示，連結在新分頁開啟且只有 `http`、`https` 與 `mailto` 連結可點，圖片以連結顯示而不載入。
  完整 card key 與同一 repo 的簡寫 `CO-<ID>` 會成為連到該 card 的連結（程式碼與連結內除外）。
  解析器為 [marked](https://github.com/markedjs/marked)（MIT），vendored 於 `web/static/vendor/marked/`。
- navbar 的 **New card**，或 `initial` 欄底部的 **Add card**，會開啟表單填寫儲存庫、類型、subject、summary、
  acceptance criteria（每行一項）、上層、agent、model，以及在清單中的位置（頂端或底端，預設底端）。類型、subject、summary
  與 acceptance criteria 先顯示；儲存庫、上層、agent、model、步驟、routine 與位置收在 **More options** 裡，預先指定上層時，
  或 agent、model、步驟需要修正時會自動展開。在任何欄位按 `Ctrl+Enter`（Mac 為 `⌘+Enter`）即可建立。新 card 從 `initial` 開始。
- 卡片的 `⋯` 選單與 card 詳細頁中的 **Queue** 與 **Unqueue**，會將 task、bug 或空的 epic 或 story 在 `initial` 與
  `queued` 之間移動，或移動已有 card 的 epic 或 story 底下所有這樣的 card；詳細頁的說明會指出每個動作將移動幾張 card。
  在這兩欄之間拖放這些 card 效果相同。排入佇列的空目標會等待 agent 將它規劃成 story 或 task。
- 在看板上排入或移出佇列（從卡片選單、拖放或 `Alt+←`／`→`），以及在同一欄內移動（拖放、`Alt+↑`／`↓` 或選單的上移、下移）
  後，通知會附上 **復原** 圖示。復原會撤銷這次變更：呼叫相反的佇列動作，task、bug 或空目標還會移回原本的位置（原本
  在它下方那張 card 之前）。這個通知與 notice 停留一樣久，且只有最新的一個提供復原，因此復原的永遠是最後一次變更；
  復原被拒絕時會以通知說明原因。
- Merged 欄中有 card 時，欄標題會出現封存按鈕「Close all merged cards」。它會先詢問並說明將關閉幾張 card，
  再關閉該儲存庫所有 merged card；merge 紀錄仍保留在每張 card 的活動紀錄中。單張 merged card 則和其他 card 一樣
  從 `⋯` 選單關閉（見[生命週期](lifecycle.zh-TW.md#關閉-merged-card)）。
- `blocked` 與 `closed` 是附計數的獨立檢視。blocked 檢視是給人類的工作佇列：每張 card 顯示被 block 的原因，
  並以主要圖示按鈕 **Reply and unblock…**（達到上限的是 **Retry or close…**）將它移回流程。每組的批次列在勾選 card 前
  只提供 **Select all**；勾選後才顯示已選數量、**Clear selection** 與批次動作。這裡的每個按鈕（包含回覆與重試的表單）
  都是圖示，名稱在 tooltip 中。Blocked 的 epic 或 story 會顯示目標驗收找到的缺口與建議的 task；
  **Unblock…** 可將它移到 `verifying` 重新驗收，或移到 `merged` 直接接受。Blocked 的空目標等待人類審視規劃 agent
  提出的 task；**Unblock…** 可將它移到 `queued`，讓 agent 建立這些 task，或移到 `initial` 稍後再排入佇列。
- **建立提議的 card** 位於 blocked 檢視中 blocked 目標那一列與它的 card 詳細內容，列出它最近一次 block 提議的
  card，每張可勾選，並可編輯 subject、summary 與驗收條件；提議替該 card 設定的 agent、模型、`ref`、例行任務與
  `depends_on` 以唯讀方式列在下方。只會送出視窗顯示的內容，提議中的其他欄位一律捨棄。再透過
  [`POST /cards/:key/tree`](api.zh-TW.md#建立提議的-card) 一次在目標底下建立勾選的 card；勾選
  **開完就 queue** 則建立後一併排入佇列。Card 只能等待完整的 card key，或列在它之前的 card 的 `ref`：
  `depends_on` 中有兩者皆非的項目時，視窗會列出每張這樣的 card 與它等待的對象，並拒絕建立。請 unblock 或重新
  queue 這個目標，讓 agent 寫一份以 `ref` 指稱這些 card 的新提議。
- 看板填滿 navbar 下方的畫面：一欄的卡片超過畫面高度時只在該欄內捲動，頁面、navbar 與其他欄不動；欄位多於畫面寬度時仍可橫向捲動。
- 窄螢幕上看板一次顯示一欄，以一列六個欄位切換：每個欄位只顯示 icon 和卡片數，名稱在 tooltip 中，360px 寬的畫面也放得下。
  搜尋時計數與欄首一樣只算顯示中的卡片。選擇的欄位保存在 URL 的 `column=`（不新增瀏覽紀錄），重新整理或分享連結時會開在該欄。
- `--demo` 的範例儲存庫（URL 在保留網域 `.invalid` 上，永遠無法解析）不會被讀取，因此 navbar 不會出現警告，
  **Repo setup** 會開在 **General**；也只有它會說明 demo 資料來自 `cardout serve --demo`。
- GitHub 拒絕 repo 的 token 時（`repository unreadable: auth`），看板與 **Repo setup** 會在 navbar 下方說明：
  借用 GitHub 登入 token 的 repo 會提供 **Sign in to GitHub again**，它會更新 token、回到原本的頁面，並讓伺服器立刻重新讀取
  repo；使用自己 token 的 repo 則連到 **Repo setup** 更換 token（見 [模式](modes.zh-TW.md#github-拒絕借用的-token-時)）。
- workspace 沒有 GitHub App installation 時，由 workspace 匯入帶進來的 repo 需要重新連結：匯出檔不含 token。repo 選單會
  標上「（需要重新連結）」，navbar 會顯示開啟 **Repo setup** 的警示，看板與 **Connection** 會說明原因；**Connection**
  提供 **Add token**，並對 workspace 的 owner 與 admin 提供 **Link the GitHub App**。伺服器讀取成功後這些提示就會消失。
- **Repo setup** 依用途分成幾個 tab：**General**（名稱、key、card 數量、workspace 的方案與用量、給 owner 與 admin 的 workspace 匯出，以及介面語言）、**Rules**、
  **Agents**（安裝與註冊）、**Tokens**（登入時你自己的 agent token）、**Members**、**Access** 與 **Audit log**
  （只對已登入的 workspace owner 或 admin 顯示）、
  **Connection**（來源與 token）、**Integrations**（GitHub issue，只在可以匯入時出現）、**Data**（匯出與搜尋引擎）與
  **Danger zone**（刪除）。每個 tab 開頭有一行說明這一頁要做什麼，且最多一個主要動作；列上的移除動作（移除成員、
  撤銷 agent token、移除 repo 的 token）收在該列的 `⋯` menu 中，刪除儲存庫只在 **Danger zone**。
  目前的 tab 記在 URL 中（`#/repo/settings/<tab>?repo=<hash>`），
  重新整理或分享連結時會停在同一個 tab；URL 沒有指定時，unreadable、沒有 URL 或需要重新連結的 repo 會開在 **Connection**，
  並在該 tab 上加上提示點，其他 repo 則開在 **General**。tab 採用 WAI-ARIA tabs pattern，可用方向鍵、Home 與 End
  切換；窄螢幕上 tab 列會自行水平捲動。
- **Members** 列出 workspace 的成員與角色：以 GitHub login 邀請為 owner、admin、member 或 viewer，變更角色，或確認一次後移除。
  唯一 owner 的角色與移除按鈕會停用並在旁說明原因；admin 看到的 owner 亦同，admin 也不能指派 owner。**Access** 為每位 member 與
  viewer 逐一設定各 repo 的 **No access**、**Read** 或 **Read and write**（viewer 只能讀取，因此不提供讀寫）；owner 與 admin
  可存取全部 repo。兩者都立即生效（見 [API](api.zh-TW.md#成員)）。
- **Audit log** 由新到舊列出誰在何時變更了 workspace 的成員、角色、授權、agent token、installation、方案、金鑰、規則與 repo；
  **Load more** 讀取下一頁（見 [API](api.zh-TW.md#稽核紀錄)）。
- **Export workspace** 位於 **Repo setup** 的 **General** tab、方案之後，只有 workspace 的 owner 與 admin 看得到（未啟用登入時
  所有人都看得到），會把 workspace 的 repo、規則與 card 下載成一個 `cardout-board` JSON 檔，檔名為
  `cardout-<slug>-<date>.json`，可匯入另一台伺服器；被拒絕或失敗時會說明原因（見 [API](api.zh-TW.md#匯出)）。
- **Import workspace** 緊接在後，顯示對象相同，可匯入另一台伺服器的 `cardout-board` 檔案。選擇檔案後先預覽，不寫入任何
  資料：列出會新增與取代的 repo 及其 card 數、匯入後 workspace 的總數，或被拒絕的原因（hash 屬於其他 workspace、超過方案
  上限、檔案超過 50 MiB），此時 **Import** 無法按下。已存在的 repo 必須勾選 **Replace the repositories that already
  exist** 並輸入 workspace 的 slug 才會被取代，因為取代會刪除它的 card 與 token。匯入結果會列出需要重新連結的 repo，
  各自連到它的 **Connection** tab（見 [API](api.zh-TW.md#匯入)）。
- **Repo setup**（navbar 中的齒輪）顯示該 repo 各狀態的 card 數量、它的 **Source**（URL、預設分支、
  讀取狀態與最近一次的錯誤，以及可新增、替換或移除的 access token）、生效中的規則（唯讀：請在預設分支的
  `.cardout.yaml` 中修改；設定了[步驟](repo-rules.zh-TW.md#步驟)時，每個步驟各有一列並標示來源）與 **Refresh rules**；
  **Export CSV** 依看板順序下載該 repo 的 card；
  **Add repository** 會開啟有兩個分頁的對話框：**From GitHub** 可挑選並匯入你的帳號能存取的儲存庫
  （未啟用 GitHub sign-in 時顯示但無法使用），**Manual** 則以 git URL 註冊儲存庫，可選填 GitHub access token
  （在審核新儲存庫的伺服器上，兩個分頁都會先說明它需要等待，見[等待核准](#等待核准)）；
  **Install for agents** 可一鍵複製安裝提示與依看板位址產生的 `claude mcp add` 那一行；**Search engines**
  顯示該 repo 的 `seo.visibility`，連到 `robots.txt`、sitemap，公開時還有 `/w/<slug>/r/<hash>`，並提供可複製到
  `.cardout.yaml` 的 `seo:` 片段。版本資訊位於帳號選單中。
- **Name** 位於 **Repo setup** 的 **General** tab，不論 repo 的讀取狀態都會顯示，可修改 repo 在看板上的名稱；hash 與 card
  key 不變。欄位留空再按 **Save name** 會回到 `owner/repo`；超過 200 個字元的名稱會在欄位旁顯示錯誤且不送出。
  navbar 的 repo 選單、總覽與其他開著的看板會立刻顯示新名稱。`.cardout.yaml` 的 `repo.name` 會在下次讀取時取代它。
- **Delete repository** 位於 **Repo setup** 的 **Danger zone** tab，不論 repo 的讀取狀態都會顯示（包括 unreadable 的 repo），
  會把 repo 從 CardOut 永久移除：它列出會刪除的內容（card 與其留言和歷程、card 的連結與依賴關係、run 報告、規則與
  儲存的 token），建議先用 **Export CSV** 匯出，並且要完全照樣輸入 repo 名稱後 **Delete repository** 才能按下。
  git 儲存庫本身不受影響。刪除後頁面會回到首頁（repo 多時為總覽，否則為看板），其他開著的看板也會立刻移除該 repo
  （見 [Card API](api.zh-TW.md#儲存庫)）。
- 開啟 GitHub 登入時，`github.com` 儲存庫的 **Repo setup** 有 **Import GitHub issues**：以該 repo 的 token
  把它的 open issue 建成 `initial` card，並說明匯入了幾個、因已有 card 連結而跳過了幾個；未登入時則改為顯示
  **Sign in to import**。repo 沒有 token 或 GitHub 拒絕時，會說明原因且不建立任何 card
  （見 [Card API](api.zh-TW.md#github-issue)）。連結 issue 的 card 在詳細頁顯示 **GitHub issue**，以 `#12` 連到該 issue；
  它的留言、回覆與結束（`merged` 或 `closed`）會寫回該 issue，同步失敗時這個欄位會說明原因與下次重試的時間
  （見 [Card API](api.zh-TW.md#同步到-issue)）。repo 的 `github.issue_sync` 為 `all` 時，新 card 的這個欄位在 issue 建立之前
  顯示「等待建立」，或說明尚未建立的原因與下次嘗試的時間（見 [Card API](api.zh-TW.md#建立-issue)）。**Rules** 在
  「GitHub issue 同步」顯示目前的模式。

## 相依檢視

相依檢視（Dependencies）畫出一個儲存庫的 task 與 bug 中，哪張 card 在等哪張 card。從 navbar 的 **相依**、按 `g d`，
或以 `#/deps?repo=<hash>` 開啟；加上 `&parent=<key>` 則只看某個 epic 或 story 底下。

card 由左至右分欄排列：畫面上沒有相依的 card 在第一欄，其他 card 都在它所相依的每張 card 右邊。箭頭從被相依的 card
指向等待它的 card。每張 card 顯示 subject、類型、簡寫 key 與狀態；有 N 張相關的 card 未顯示時，會標示 `+N`。滑過或鍵盤
focus 時，tooltip 另外列出完整 key，並逐行說明每個相依，找不到的相依也會列出。

這個檢視是唯讀的：card 沒有動作選單，箭頭也不能編輯。點擊 card 會在 card modal 中開啟它，相依可以在那裡修改；modal 的
breadcrumb 以 **相依** 開頭，點它就回到這裡。檢視會即時更新，並保留捲動位置與 focus；在這裡按 `n` 也能新增 card，
和在看板、Blocked 與 Closed 檢視及 Repo setup 中一樣。

線條說明這個相依對箭頭所指的 card 代表什麼（見[生命週期](lifecycle.zh-TW.md#相依)）：

| 線條     | 意義                                                                                   |
| -------- | -------------------------------------------------------------------------------------- |
| 淡色實線 | 已完成：相依的 card 已通過驗證或 merged。                                              |
| 深色實線 | 等待中：相依的 card 尚未完成，而這張 card 是 `initial`、`queued` 或 `blocked`。        |
| 紅色虛線 | 相依的 card 既沒通過也沒 merged 就被關閉：這張 `initial` 或 `queued` card 不會被派出。 |
| 灰色點線 | 沒有擋住這張 card：它已經開始或結束，或是它為 `blocked` 而相依的 card 已關閉。         |

已經開始的 card 不會被尚未完成的相依擋住，所以那條線是點線，不是深色實線。對已開始、blocked 或已結束的 card，這個檢視無法
分辨已關閉的相依在關閉前是否通過或 merged：兩種情況都是點線，tooltip 也只說明它已關閉。

- **已完成的 card。** `merged` 或 `closed` 的 card，只有在未完成的 card 直接相依於它，或它直接相依於未完成的 card 時
  才會畫出。navbar 下方的 **顯示已完成的卡片（N）** 會把略過的 N 張也畫出來，再按一次則隱藏。
- **沒有相依的 card。** 不相依於任何 card、也沒有 card 相依於它的未完成 task 與 bug，會收合在圖的下方並顯示數量，
  點擊即可展開。
- **單一 epic 或 story。** navbar 下方的選單只保留某個 epic 或 story 底下（任何層級）的 card，並在 URL 設定 `parent=`。
  在這個範圍外、但與其中 card 直接相連的 card 仍會畫出，以虛線外框顯示並標示 **範圍外**。看板的其他篩選在這裡不套用，
  但會留在 URL 中，回到看板時仍然有效。
- **單一鏈。** 滑過 card 或以鍵盤 focus 它時，會突顯它直接或間接等待的每張 card，以及直接或間接等待它的每張 card，
  其餘變淡。

沒有東西可畫時，檢視會說明是沒有任何 card 相依於其他 card，還是所有相依都已完成，並在適用時提供 **清除篩選** 或
**顯示已完成的卡片（N）**。

## 等待核准

在[審核新儲存庫](modes.zh-TW.md#審核新的儲存庫)的伺服器上，你新增的儲存庫要等 CardOut 管理員核准，除非你自己就是管理員。
看板會在之前與之後說明：

- **之前。** **Add repository** 的兩個分頁，以及 **Repo setup** 中為舊儲存庫加上第一個網址的表單，都會說明每個新的
  儲存庫需要 CardOut 管理員核准，以及在那之前有哪些功能無法使用。
- **之後。** toast 會說明儲存庫正在等待。它的看板、card 與 **Repo setup** 會顯示提示：這個儲存庫正在等待 CardOut
  管理員核准，或 CardOut 管理員拒絕了它；兩種情況下伺服器都不會讀取它，也無法新增 card、排入佇列或認領 card，
  但 agent 已認領的 card 仍可完成。被拒絕的儲存庫還會說明管理員之後仍可核准它。
- **標示。** 導覽列的儲存庫選單會在名稱後標出狀態，導覽列的警示圖示連到 **Repo setup**，**Source** 會在原本顯示讀取狀態
  的位置顯示**等待核准**或**已拒絕**。
- **停用的功能。** **New card**、排入佇列、**Refresh rules** 與 GitHub issue 匯入都會停用，並各自說明 CardOut 管理員
  尚未核准這個儲存庫。
- **Import workspace。** 預覽會顯示每個儲存庫的網址，並說明哪些需要等待 CardOut 管理員核准、哪些維持被拒絕。

頁面會即時跟著決定更新：管理員核准儲存庫後，提示消失、功能恢復，讀取狀態顯示伺服器的第一次讀取。

## 外觀

看板跟隨系統的淺色或深色設定，採石墨色系：看板是冷灰色的桌面，欄位比桌面深一階，每張 card 是純白的，
因此 card 是畫面上最亮的東西。夜間桌面變成近黑色，card 則是浮在上面、較亮的石墨灰。文字與主要按鈕是近黑色（夜間為淺灰），
不使用品牌色；彩色只留給狀態的意義，所以被 block 的 card 是畫面上最醒目的東西。

Card 移動時帶著陰影。滑鼠移到 card 上時它會離開桌面浮起，陰影拉長；拿起拖曳時它會稍微放大、微微轉動，
投下被拿在桌面上方的長陰影，原位留下空的印痕。即時變更移動的 card 會被「搬」到新位置，放下的 card 會先壓到桌面上再靜止。
系統設定減少動態效果時，這些都不會播放動畫。

## CardOut 管理面板

在 [service 模式](modes.zh-TW.md#cardout-管理員)下，CardOut 管理員的帳號選單有 **CardOut 管理**，開啟位於 `#/admin`
的管理面板。它屬於整台伺服器而不屬於任何 workspace：navbar 的 repo 與 workspace 都不適用於它，其他人開啟這個網址會被送回
看板（伺服器也會拒絕他們）。service 模式以外沒有這個項目與面板。面板的各部分是 tab，各以一行說明用途開頭，並寫在 URL 中
（`#/admin/<users|repos|workspaces|audit|alerts>`；**總覽**就是 `#/admin`），與 **Repo setup** 一樣依 WAI-ARIA tabs
模式操作。每個 tab 第一次開啟時才讀取伺服器；讀取失敗時說明原因並提供 **再試一次**。

- **總覽**列出伺服器的使用者數（與其中停用的人數）、workspace 數（超出方案而在寬限期中的、以及唯讀的數量）、儲存庫數
  （無法讀取的數量與等待核准的數量，各自連到它們）、card、登入中的 session 與有效的 agent token。需要注意的數字以警告或警示色標示。
- **使用者**列出所有登入過的人，以 **載入更多** 讀下一頁，可依 login 或名稱搜尋並依狀態篩選。每列顯示第一次與最後一次
  登入、session 與 agent token 數，以及是否停用、由誰在何時停用；展開後列出他的 workspace 與借用他登入的儲存庫。
  **從所有地方登出**、**停用**與**重新啟用**（各帶上使用者的 login）都會先詢問；停用前會列出將失去 token 的儲存庫，
  以及會沒有未停用 owner 的 workspace。CardOut 管理員與伺服器的擁有者不能被停用，該列會說明。
- **儲存庫**列出所有 workspace 的儲存庫，含 URL、workspace、讀取狀態（無法讀取時附上次的錯誤）、上次讀取時間與讀取所用
  的憑證，絕不顯示它們的 card、token 或規則；可依名稱或 URL 搜尋，並依 workspace、讀取狀態與核准狀態篩選，篩選條件寫在 URL 中。
  這裡也是[審核新儲存庫](modes.zh-TW.md#審核新的儲存庫)的地方：只要有儲存庫在等待，這個 tab 就會先顯示等待中的儲存庫並
  說明有幾個，通知中的連結（`#/admin/repos`）也會到這裡。等待中的列以純文字顯示完整的 URL、誰在何時提出，並有**核准**
  與**拒絕**；被拒絕的列保留**核准**，並列出誰在何時做的決定。兩者都會先詢問並顯示這次決定所針對的 URL，開啟時焦點在
  **取消**上，動作按鈕稍後才能按，所以連按兩下不會做出任何決定。決定是針對那個 URL 送出的：屆時儲存庫的 URL 若已不同，
  或儲存庫已不存在，就不會做任何決定，該列會重新讀取並說明原因。沒有 URL 的等待中儲存庫沒有按鈕，並說明它需要先有 URL。
- **Workspace** 列出每個 workspace 的方案、用量、狀態與 owner；它的方案選單會立即換成另一個方案。下方的**方案**列出各
  方案的限制與使用它的 workspace 數：**新增方案**定義一個方案，自訂方案的**編輯**開啟以清單內容填好的表單（內建方案不能
  修改）。
- **稽核紀錄**是全伺服器的紀錄，由新到舊：定義與指派方案、刪除 workspace、停用、重新啟用或登出使用者、核准或拒絕儲存庫，以及傳送測試通知
  （見 [API](api.zh-TW.md#稽核紀錄)）。
- **通知**列出 Slack 與 Telegram 兩個[通知管道](modes.zh-TW.md#通知)，各標示已開啟或未開啟，以及開啟它所需的環境變數；
  設定值不會離開伺服器，所以這個 tab 一個也不顯示。沒有開啟任何管道時，會說明這點以及要設定什麼。**傳送測試**向每個已
  開啟的管道傳送一則註明你名字的訊息；測試進行中按鈕會停用，結束後把各管道的結果寫在它那一列（已送達，或未送達的原因：
  遭到拒絕、被管道限制頻率、沒有在時限內回應或無法連線），並讀出有幾個管道送達。伺服器每 10 秒只接受一次測試，不論是哪位
  管理員：太快再試會說明還要等幾秒。

## Run 報告

coordinator 不持有 card，所以 run 停下或結束時寫的報告改存到看板，透過 MCP 工具 `run_report`
（見 [MCP](mcp.zh-TW.md#run-報告)）。Blocked 與 Closed 清單下方的 **最近的 run** 依新到舊顯示該 repo 最新的十筆報告：
每筆有 run 的名稱、存入的時間（滑鼠移上去可看到確切時間）、結束原因、Markdown 內文，以及它處理過的每張 card 的鍵值
（連到該 card）、結果與原因。新的報告不需重新整理就會出現。

## 語言

看板提供英文與繁體中文（`zh-TW`）。只有看板本身的文字會改變：card 的 subject、summary、acceptance criteria
與留言一律照原本寫下的內容顯示；日期與時間則依所選語言格式化。

- **第一次造訪：** 由瀏覽器語言清單中第一個 `zh` 或 `en` 語言決定：`zh-*`（`zh-TW`、`zh-HK`、`zh-CN`……）顯示
  `zh-TW`，`en-*` 顯示英文；兩者皆無時顯示英文。
- **切換：** 在帳號選單（navbar 最右側的頭像或 `⋯`）或 **Repo setup** 的 **General** tab 中的 **語言** 選擇語言。
  看板會立即以該語言重繪，不需重新整理，`<html lang>` 也會跟著改變。
- **記住選擇：** 選擇會存在這個瀏覽器（`localStorage` 的 `cardout.locale`），之後每次造訪都優先於瀏覽器語言。
  清除網站資料後會回到瀏覽器語言。

### 新增語系

字串放在 `web/static/js/locales/`，每個語言一個 ES module，內容是以點分隔 key 的扁平物件，例如
`"board.add": "Add card"`。`{name}` 標示執行時填入的值，數量的兩種形式以 `.one` 與 `.other` 結尾，
依該語言的複數規則選用。以新增日文為例：

1. 把 `web/static/js/locales/en.js` 複製成 `web/static/js/locales/ja.js`，翻譯每個值，key 與每個 `{name}` 保持不變。
2. 在 `web/static/js/lib/i18n.js` 匯入它，並加進 `LOCALES`，名稱用該語言本身書寫：
   `ja: { name: "日本語", messages: ja }`。
3. 在同一檔案的 `detectLocale` 加上對應的瀏覽器語言（日文為 `ja` 與 `ja-*`）。
4. 執行 `make test`：`web/tests/lib/i18n.test.js` 會拿 `LOCALES` 中每個語言與 `en.js` 比對，任一邊缺少 key 或
   `{name}` 時測試就會失敗。
   這些檔案會和 `web/static` 其他檔案一起嵌入執行檔，不需要 build 步驟。
