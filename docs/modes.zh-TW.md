# 模式

[English](modes.md) | 繁體中文

本文件以英文版 modes.md 為準。

CardOut 預設以 standalone（單機）模式執行：伺服器在你自己的電腦上，供你與這台電腦上的 agent 使用。
[Service 模式](#service-模式)把它放到伺服器上，憑 token 或 GitHub 登入即可從任何地方存取：供擁有者一人使用，或在
[團隊 service 模式](#團隊-service-模式)下供多個團隊使用，每個團隊在自己的 workspace 中工作，有成員、角色、儲存庫授權與
agent token。

## Standalone

Standalone 是最簡單的 CardOut。伺服器在你的電腦上執行，只接受來自這台電腦的連線，
因此你的看板與 card 都留在本機、保持私密。啟動它、讓 agent 連上，你就有了一份待辦清單。
由於 card 鍵值帶有儲存庫 hash，一台伺服器就能容納你所有儲存庫的 card。

## 公開模式

公開模式讓搜尋引擎找得到你標為 `public` 的儲存庫（見[搜尋引擎](repo-rules.zh-TW.md#搜尋引擎)），
看板、API 與 agent 工具則仍不對其他電腦開放。告訴伺服器它對外的 URL，它就可以監聽任何位址：

```sh
cardout serve --listen 0.0.0.0:80 --public-url http://cards.example.com
```

| 路徑                 | 遠端用戶端得到的內容                                                                    |
| -------------------- | --------------------------------------------------------------------------------------- |
| `/robots.txt`        | `Disallow: /`，每個公開儲存庫各一行 `Allow: /w/<slug>/r/<HASH>$`，以及一行 `Sitemap:`。 |
| `/sitemap.xml`       | sitemaps.org 格式的 `urlset`，每個公開儲存庫一個 `/w/<slug>/r/<HASH>` URL。             |
| `/sitemap.txt`       | 同樣的 URL，一行一個。                                                                  |
| `/w/<slug>/r/<HASH>` | 公開儲存庫的入口頁面：名稱與各狀態的 card 數量。                                        |
| `/r/<HASH>`          | 以 `301` 轉址到該公開儲存庫的 `/w/<slug>/r/<HASH>`。                                    |
| `/healthz`           | Liveness probe（見 [Probe](#probe)）。                                                  |
| `/readyz`            | Readiness probe（見 [Probe](#probe)）。                                                 |
| 其他路徑             | `404 not found`：看板、`/api/*`、`/mcp`、`/skill/*` 與 `/metrics`。                     |

從其他電腦、`Host` 為公開 host 的任何用戶端，或帶有轉送 header（`X-Forwarded-For`、`X-Forwarded-Host`、
`X-Forwarded-Proto`、`Forwarded` 或 `X-Real-IP`）的任何請求，只能以 `GET` 與 `HEAD` 存取上述路徑。

這台 host 自己的 loopback 能否完整存取，取決於公開 URL：同一台 host 上的 proxy 若送出 loopback `Host` 且不帶轉送
header，每位訪客看起來都像本機。在 service 模式以外由 `CARDOUT_LOCAL_OWNER` 決定（service 模式會忽略它並記錄警告）：

| `CARDOUT_LOCAL_OWNER` | 帶 loopback `Host`、不帶轉送 header 的 loopback 用戶端                                |
| --------------------- | ------------------------------------------------------------------------------------- |
| 未設定                | 沒有公開 URL，或它是 loopback（`localhost`、`*.localhost`、`127.0.0.0/8`、`[::1]`）時 |
|                       | 可完整存取；其他公開 URL 只能存取上述路徑。                                           |
| `1`                   | 不論公開 URL 為何都可完整存取。只用於這台 host 上沒有 proxy 會隱藏訪客時。            |
| `0`                   | 只能存取上述路徑。                                                                    |

其他值會讓伺服器在啟動時停止。loopback 不是擁有者時，沒有人能存取看板、API、`/mcp` 或 `/metrics`，伺服器會在啟動時
記錄一則說明此事的警告：要在公開 URL 後方使用看板，請改用 [service 模式](#service-模式)。

檔案中的 URL 與入口頁面的 canonical 連結以 `--public-url` 開頭；未設定這個旗標時則使用請求的 `Host`。
`<slug>` 是擁有該儲存庫的 workspace 的 slug，預設 workspace 為 `default`。小寫 hash 會轉址到大寫的
`/w/<slug>/r/<HASH>`；未知或私有的 hash，或 `<slug>` 不是該儲存庫所屬的 workspace，都回應 `404`。

`--public-url` 的規則：

- 必須是絕對的 `http` 或 `https` URL，有 host，且沒有路徑、query、fragment 或使用者資訊，
  例如 `https://cards.example.com`。值不合法時，伺服器啟動即失敗。
- 未設定時，`--listen` 必須是 loopback 位址。設定之後，請求的 `Host` 必須是公開 host（或 loopback 位址）。
- 伺服器只說純 HTTP，沒有內建 TLS。`https` 的公開 URL 需要在伺服器前方終結 TLS。
- 前方的 TLS 終結器或 proxy，無論是否在同一台電腦上，都必須把 `Host` 設為公開 host、應拒絕其他 host 的請求，
  並且必須加上 `X-Forwarded-For` 等轉送 header（多數預設即會加上）。
  帶有這類 header 的請求只能存取上述路徑；伺服器從不採信 header 的值。
- `private` 儲存庫不會出現在這些檔案與入口頁面中，但 `private` 不是存取控制。API 與 agent 工具之所以安全，
  只因為它們至多只回應本機；看板的 [GitHub 登入](#github-登入)同樣只限本機，並不改變這一點。
  要從其他電腦存取它們，請使用 [service 模式](#service-模式)。

## Service 模式

Service 模式把 CardOut 放到伺服器上，供擁有者（owner），以及在[團隊 service 模式](#團隊-service-模式)下供其 workspace
的成員使用：你可以從任何電腦存取看板、API 與 agent 工具，而除了 probe、給搜尋引擎的頁面與登入之外，每個請求都必須
證明自己是誰。告訴伺服器它的公開 URL，並設定
[GitHub 登入](#service-模式下的登入)、靜態 token 或兩者，它就可以監聽任何位址。開啟 GitHub 登入時，Claude Code
這類 agent 以 OAuth 登入（見[以 OAuth 登入的用戶端](#以-oauth-登入的用戶端)）；token 只留給無法登入的用戶端：

```sh
echo "CARDOUT_TOKEN=$(openssl rand -hex 32)" >> .env   # 開啟 GitHub 登入時可省略
echo "CARDOUT_ADMINS=<你的 GitHub login>" >> .env        # 沒有登入時改為 CARDOUT_REPO_REVIEW=0
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32
```

伺服器仍然沒有內建 TLS：請在前方放一個 TLS proxy（見[在 TLS proxy 後方](#在-tls-proxy-後方)）。
要與團隊共用伺服器，見[團隊 service 模式](#團隊-service-模式)。讓其他人使用之前，請先逐項確認
[上線 production 前檢查清單](#上線-production-前檢查清單)。

| 設定                    | 值                                                                                      |
| ----------------------- | --------------------------------------------------------------------------------------- |
| `--mode`                | `standalone`（預設）或 `service`。其他值會讓伺服器在啟動時停止。                        |
| `--public-url`          | `--mode service` 時必要：用戶端存取的 origin，規則與公開模式相同。                      |
|                         | 必須是 `https://`；只有 `localhost`、`127.0.0.1` 或 `[::1]` 可用 `http://`。            |
| `--trusted-proxy`       | 一個 peer 範圍，例如 `10.0.0.0/8` 或 `127.0.0.1/32`，採信它送來的 `X-Forwarded-Proto`。 |
|                         | 可重複。只限 service 模式：在 standalone 或公開模式下，這個旗標會讓伺服器停止。         |
| `CARDOUT_TOKEN`         | 選用的靜態 bearer token，至少 32 bytes；未開啟 GitHub 登入時必要。                      |
|                         | 讀取後即從環境變數中移除。                                                              |
| `CARDOUT_OWNER`         | 擁有者的 email 地址，須在其 GitHub 帳號上已驗證，比對時不分大小寫。                     |
|                         | 開啟 GitHub 登入時必要，未開啟時不使用。                                                |
| `CARDOUT_TRUSTED_PROXY` | 以逗號分隔的範圍，未給 `--trusted-proxy` 旗標時代替它。只在 `--mode service` 時讀取，   |
|                         | 其他情況下忽略。                                                                        |

這些變數和 `CARDOUT_SECRET` 一樣從環境變數或 `.env` 讀取，從不來自旗標，因此 token 不會出現在行程清單中。
設定不正確時，伺服器會在啟動時以下列錯誤之一停止：

- `--mode service needs --public-url`
- `--mode service needs an https:// --public-url (http:// only on a loopback host such as localhost), got <url>`
- `--trusted-proxy needs --mode service`
- `--trusted-proxy "<value>" is not a CIDR (e.g. 10.0.0.0/8)`，旗標與變數皆同
- `--mode service needs GitHub sign-in (clients then sign in with OAuth) or CARDOUT_TOKEN (e.g. openssl rand -hex 32)`
- `CARDOUT_TOKEN must be at least 32 bytes (e.g. openssl rand -hex 32)`
- `GitHub sign-in in service mode needs CARDOUT_OWNER (the owner's email, verified on their GitHub account)`
- `CARDOUT_OWNER must be the owner's email address (verified on their GitHub account), not a GitHub login`
- `CARDOUT_GITHUB_CALLBACK_URL must be an http(s):// URL with path /auth/github/callback`
- `CARDOUT_GITHUB_CALLBACK_URL must be on the public host <host>`
- `CARDOUT_GITHUB_CALLBACK_URL must be https:// (http:// only on a loopback host such as localhost)`
- `GitHub sign-in on an https:// --public-url needs --trusted-proxy (or CARDOUT_TRUSTED_PROXY): …`：
  伺服器不提供 TLS，因此 `https` 的 origin 一定代表前方有 proxy，而該 proxy 必須受信任

成功啟動的伺服器會在日誌中記下 `service mode configured`，包含模式、公開 URL、callback、擁有者與受信任的 proxy，
從不包含 token。

### 誰能進入

請求帶有下列任一憑證，即視為已驗證：

- `Authorization: Bearer <agent token>`，成員自己的 agent token（見 [API](api.zh-TW.md#agent-token)），或成員
  核准的 OAuth access token，它也是 agent token（見[以 OAuth 登入的用戶端](#以-oauth-登入的用戶端)）。API、`/mcp`
  與 `/skill/` 接受它，範圍限於該 token 的 workspace、儲存庫與權限；`/metrics` 回 `forbidden`。
- `Authorization: Bearer <token>`，且在有設定時與 `CARDOUT_TOKEN` 相同。API、`/mcp`、`/skill/` 與 `/metrics`
  都接受它，供 script、agent 與 scraper 使用。
- 看板的 session cookie（https 下為 `__Host-cardout_session`，純 http 下為 `cardout_session`），且該 session 是
  service 模式以擁有者的 email 准許的登入。`__Host-` 前綴讓瀏覽器只以 Secure、路徑 `/`、不帶 domain 保存它，因此其他
  host 或純 http 的網頁都無法設定它；登入用的 state cookie 同樣是 `__Host-cardout_oauth_state`。https 下不讀取舊名稱的
  cookie，所以在加上前綴之前（或伺服器改用 https 之前）登入的瀏覽器需要再登入一次。
  看板需要 [GitHub 登入](#github-登入)，因為瀏覽器無法送出 bearer token。每個請求都會檢查擁有者，而不只在登入時，
  因此其他任何 session，例如在 standalone 模式下留下的，或在升級為以 email 識別擁有者之前建立的，
  在擁有者重新登入前一律視為未登入。

`Authorization` header 若既不是該 token、也不是有效的 agent token，除了 `/api` 以外的開放頁面之外，在每條路徑上都回應 `401`；
這些開放頁面在檢查任何憑證之前就會放行。Cookie 帶不帶
`Origin` 都有效；若帶了 `Origin`，它必須是公開 origin 或伺服器 port 上的 loopback origin，`Host` 也一樣，
否則請求會以 `403 forbidden` 拒絕。

沒有憑證的請求只能存取開放的部分：

| 路徑                                            | 開放內容                                     |
| ----------------------------------------------- | -------------------------------------------- |
| `/healthz`、`/readyz`                           | `GET`、`HEAD`：[probe](#probe)。             |
| `/robots.txt`、`/sitemap.xml`、`/sitemap.txt`   | `GET`、`HEAD`，與[公開模式](#公開模式)相同。 |
| `/w/<slug>/r/<HASH>`、`/r/<HASH>`               | `GET`、`HEAD`，與[公開模式](#公開模式)相同。 |
| `/auth/github/login`、`/auth/github/callback`   | 登入；callback 只讓擁有者與成員進入。        |
| `/auth/logout`                                  | `POST`，遵循它原本的 `Origin` 規則。         |
| `/.well-known/oauth-*`, `/oauth/*`              | 開啟登入時，供 agent 以 OAuth 登入。         |
| `/api/v1/session`                               | `GET`、`HEAD`，回應未登入。                  |
| `/` 與看板的檔案，例如 `/index.html`、`/app.js` | `GET`、`HEAD`：看板，讓它能顯示登入畫面。    |

其他一切都需要憑證：

| 路徑                                     | 沒有憑證時                                                      |
| ---------------------------------------- | --------------------------------------------------------------- |
| `/api/*`                                 | `401` JSON，`{"error":{"code":"unauthorized","message":"…"}}`。 |
| `/mcp`、`/skill`、`/skill/*`、`/metrics` | `401 unauthorized`。                                            |
| 其他路徑                                 | `404 not found`。                                               |

`/api/version` 同樣在 `/api` 之下。看板的檔案是內建在執行檔中的那些；其他路徑都不開放。
每個 `401` 都帶有 `WWW-Authenticate: Bearer`；開啟 GitHub 登入時還帶有
`resource_metadata="<origin>/.well-known/oauth-protected-resource"`（bearer 錯誤時另加 `error="invalid_token"`），
讓 OAuth 用戶端找到登入入口。伺服器會以 warn 等級將它記錄為 `unauthenticated request refused`，
包含 `reason`（`missing` 表示沒有憑證，`bad_bearer` 表示 token 錯誤）、method、路徑，以及來自受信任 proxy 時的
`forwarded_for`；從不記錄收到的 token。看板收到 `401` 時只顯示登入畫面；
GitHub 登入未開啟時，該畫面會說明看板是私有的，且不提供登入連結。

**Loopback 也需要憑證。** 在 service 模式下，沒有任何請求因為來自同一台電腦而免於驗證，無論它的 peer、`Host`
或 header 為何。同一台 host 上以單純 `proxy_pass` 轉送的 proxy 會送出 loopback `Host` 且不帶轉送 header，
它的請求看起來和本機用戶端完全一樣：信任 loopback 就等於把看板開放給所有連得到該 proxy 的人。
在 host 上也請送出 bearer：

```sh
curl -H "Authorization: Bearer $CARDOUT_TOKEN" http://127.0.0.1:8080/api/v1/repos
```

映像檔的 `HEALTHCHECK` 探測的是 `/readyz`，它保持開放。

**寫入記錄為某個人。** 每個已驗證的寫入都以 GitHub login 記錄為人類：session 以它自己的 login 寫入，可能是擁有者或成員；
bearer 以擁有者最近一次登入的 login 寫入，尚未有任何登入或未開啟登入時為 `owner`；agent token 在 API 上以它自己的名稱、
代表其成員寫入（見 [API](api.zh-TW.md#agent-token)）。Service 模式下不會有任何記錄為 `local` 的寫入。MCP 的寫入工具仍記錄
傳入的 `agent`，使用 agent token 時旁邊附上其成員。伺服器會把 `GET`、`HEAD`、`OPTIONS` 以外的每個已驗證請求記錄為
`authenticated request`，包含 `cred`（`bearer`、`agent`（agent token 或 OAuth access token）或 `session`）、actor、
method、路徑、狀態碼，以及來自受信任 proxy 時的 `forwarded_for`。

### 以 OAuth 登入的用戶端

開啟 GitHub 登入時，CardOut 也依 MCP authorization 規格，作為自己 `/mcp` 的 OAuth authorization server，
因此 agent 不帶 header 也能連線，並在瀏覽器中登入：

```sh
claude mcp add --transport http cardout https://cards.example.com/mcp
```

接著在 Claude Code 執行 `/mcp`，選 `cardout` 進行驗證。用戶端讀取 `401` 的 `resource_metadata` 與
`/.well-known/oauth-authorization-server` 的 metadata，在 `/oauth/register` 註冊自己，並在瀏覽器開啟
`/oauth/authorize`。瀏覽器沒有 session 時，成員先以 GitHub 登入，接著在同意頁選擇自己所屬的一個 workspace（**Switch** 切換）、該處能存取
的全部或部分儲存庫，以及讀取或寫入權限（viewer 只能給讀取），再選 **Allow** 或 **Deny**。
Allow 會把一次性的 code 送回用戶端，用戶端再以 PKCE verifier 在 `/oauth/token` 換得 access token。

- 只接受 redirect 為 `http` loopback（`localhost`、`127.0.0.1` 或 `[::1]`，任何 port）的 public client，
  因此 code 只能送到成員電腦上的程式；必須使用 PKCE `S256`。Code 有效 5 分鐘，只能使用一次。
- Access token 是同意者的 agent token，不是 session：只能用在所選的 workspace、儲存庫與權限，且不超過該成員在那裡的
  權限；有效 30 天，資料庫只存它的 SHA-256，並列在看板上該成員的 token 中，可在那裡撤銷。任何 workspace 成員都能同意；
  換發 code 時伺服器會再確認對方仍是成員、仍能存取所選的儲存庫。不提供 refresh token：過期後用戶端會要求重新登入。
  版本 20 之前發出的 access token 是 session，升級後即失效。
- 瀏覽器的部分在 session cookie 所在的公開 origin 上進行；protected-resource metadata 指向用戶端所用 host 的 `/mcp`。

Access token 無法安裝 skill：agent 的 web fetch 無法登入。沒有 `CARDOUT_TOKEN` 時，請從本儲存庫的 checkout 安裝
（`cp -R skill/cardout ~/.claude/skills/`），或以 token 讀取 `/skill/`。

### 使用 bearer token 的用戶端

Script、agent 與 scraper 把 token 放在 `Authorization` header 中送出。在用戶端也請把它放在 `CARDOUT_TOKEN`，
而不是寫進指令裡：

```sh
curl -H "Authorization: Bearer $CARDOUT_TOKEN" https://cards.example.com/api/v1/repos
claude mcp add --transport http cardout https://cards.example.com/mcp \
  --header "Authorization: Bearer $CARDOUT_TOKEN"
curl -H "Authorization: Bearer $CARDOUT_TOKEN" https://cards.example.com/metrics
```

Service 模式下的 `/skill/` 以公開 URL 作為 origin；設定了 `CARDOUT_TOKEN` 時，其中的 `curl` 與 `claude mcp add`
指令會送出 `Authorization: Bearer $CARDOUT_TOKEN`。它從不包含 token 本身，而是請你先在 agent 的環境中設定 `CARDOUT_TOKEN`。
Agent 讀取 `/skill/` 本身也需要這個 token（見 [MCP](mcp.zh-TW.md#安裝)）。

要輪替 token，請修改 `CARDOUT_TOKEN` 並重新啟動伺服器；之後每個用戶端都需要新的 token。同一時間只有一個 token。
看板的登入在重新啟動後依然有效。

### Service 模式下的登入

Service 模式下的 [GitHub 登入](#github-登入)在公開 origin 上進行，讓擁有者與其 [workspace](#workspace) 的成員進入：

- Callback 預設為 `<--public-url>/auth/github/callback`，例如 `https://cards.example.com/auth/github/callback`；
  請在 OAuth App 上註冊這個 URL，並以公開 URL 作為 **Homepage URL**。`CARDOUT_GITHUB_CALLBACK_URL` 可以覆寫它，
  但只能在公開 host 與 port 上，使用 `https://`（只有 loopback host 可用 `http://`），路徑為 `/auth/github/callback`，
  且沒有 query、fragment 或使用者資訊。
- `CARDOUT_OWNER` 為必要，且是擁有者的 email 地址，而不是 GitHub login：login 可以改名後被他人取走，
  已驗證的 email 則不行。Callback 會向 GitHub 讀取該帳號的 email，其中一個等於 `CARDOUT_OWNER`
  （比對時不分大小寫）且已驗證時，以擁有者身分准許登入。擁有者永遠是 `default` workspace 的 owner，登入時會把他列入成員。
- 其他帳號只要至少屬於一個 workspace、可以自行建立 workspace（PostgreSQL，且 `CARDOUT_WORKSPACES_PER_USER` 大於
  service 模式的預設值 `0`），或列在 `CARDOUT_ADMINS` 中（見 [CardOut 管理員](#cardout-管理員)）就能登入；否則得到
  `403 forbidden: this account is not a member of any workspace on this server`，此時尚未儲存任何 token 或 session。
  每個請求都會重新檢查，因此把成員從他最後一個 workspace 移除，他就會被登出。預設情況下，
  擁有者沒有加入任何成員的伺服器只讓擁有者與列出的管理員登入。
- 登入只會在 callback 的 origin 上開始。在 TLS proxy 後方，伺服器看到的是純 HTTP，因此只有在
  [受信任的 proxy](#在-tls-proxy-後方) 送來 `X-Forwarded-Proto: https` 時，它才認定 origin 是 `https`。
  因此公開 URL 為 `https`、開啟登入卻沒有 `--trusted-proxy` 時，伺服器會在啟動時停止；proxy 在同一台 host 上時，
  請加上 `--trusted-proxy 127.0.0.1/32`。
- 公開 URL 為 `https` 時，state、session 與 logout 的 cookie 一律帶有 `Secure`（並加上 `__Host-` 前綴），不論請求
  看起來以哪種 scheme 送達：瀏覽器位於公開 URL 上。經由 TLS 送達（伺服器本身不提供 TLS），或受信任的 proxy 送來
  `X-Forwarded-Proto: https` 的請求，也會得到 `Strict-Transport-Security: max-age=31536000`。第一個看起來是純 `http`
  的請求會記錄一則警告，指出 `--trusted-proxy`（`CARDOUT_TRUSTED_PROXY`）以及 Compose 下的 `CARDOUT_PROXY_TRUSTED`：
  這類請求不會得到 HSTS，也無法在其上開始登入，因為它的 origin 不是 callback 的。
- 升級為以 email 識別擁有者之前建立的 session，在 service 模式下會被拒絕；擁有者需要再登入一次。

在 service 模式下，登入就是存取控制：看板與它的讀取、寫入都需要擁有者或成員的 session，每個 workspace 只回應它的成員，
[登入是身分，不是存取控制](#登入是身分不是存取控制)中的規則並不適用。MCP 與 skill 接受擁有者的憑證與成員的
agent token；metrics 仍只屬於擁有者：成員的 session 在那裡會得到 `forbidden`。

### 在 TLS proxy 後方

讓伺服器在 loopback 上執行，由同一台 host 上的 TLS proxy 連到它。Proxy 必須傳遞公開的 `Host`、應拒絕其他 host 的請求，
並應設定 `X-Forwarded-Proto` 與 `X-Forwarded-For`；把它的位址交給 `--trusted-proxy`。只有 TCP peer 位於受信任的
範圍內時，`X-Forwarded-Proto: https` 才會被採信：它讓登入的 origin 成為 `https`，並加上
`Strict-Transport-Security`（公開 URL 為 `https` 時 cookie 無論如何都帶有 `Secure`）。開啟 GitHub 登入時，`https` 的公開 URL 沒有受信任的 proxy 會讓伺服器在啟動時停止。
`X-Forwarded-For` 只寫入日誌。來自其他 peer 時兩個 header 都會被忽略，且不讀取 `Forwarded` 與 PROXY protocol。

```sh
cardout serve --mode service --listen 127.0.0.1:8080 --public-url https://cards.example.com \
  --trusted-proxy 127.0.0.1/32
```

[Caddy](https://caddyserver.com) 會自行取得憑證、保留 `Host`，並預設設定這兩個 header：

```text
cards.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

使用 nginx 時請自行設定這些 header，並關閉 buffering，讓看板的事件串流與 `GET /mcp` 能持續傳送：

```nginx
server {
    listen 443 ssl;
    server_name cards.example.com;
    ssl_certificate     /etc/ssl/cards.example.com.pem;
    ssl_certificate_key /etc/ssl/cards.example.com.key;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

在其他電腦上的 proxy 也一樣：以 `--trusted-proxy` 列出它的位址範圍，並讓伺服器監聽它連得到的位址。
[`deploy/`](../deploy/README.zh-TW.md#service-模式) 提供一份 systemd 設定。

### 改用 tunnel

Service 模式把擁有者、token 與登入都留在 CardOut 之內。如果你已經在使用 tunnel 或存取 proxy，例如 Tailscale 或
Cloudflare Access，也可以讓 CardOut 維持 standalone 模式，把 tunnel 放在前方，以 loopback `Host`（例如
`127.0.0.1:8080`）轉送到 loopback 位址。這樣 CardOut 不需要 token 或擁有者，但誰能進入就交由該服務商決定。

## 上線 production 前檢查清單

Service 模式的伺服器開放給你以外的人使用之前，請確認以下各項。每一項只是摘要，細節在它連到的段落。
[以 Compose 全新安裝](#以-compose-全新安裝)會依序完成它們。

1. **前方有 TLS proxy。** 伺服器不提供 TLS，所以請在它前方放 Caddy、nginx 或其他 TLS proxy，並給 `--public-url`
   一個 `https://` origin。在 Compose 下，內附的 Caddy 只在 port 8080 提供純 HTTP：請把 TLS proxy 放在它前方，並把該
   proxy 的位址範圍列入 `CARDOUT_PROXY_TRUSTED`。見[在 TLS proxy 後方](#在-tls-proxy-後方)與 [Compose](#compose)。
2. **`CARDOUT_TRUSTED_PROXY` 指定了這個 proxy。** 只有來自這個範圍（或 `--trusted-proxy`）的對端，
   `X-Forwarded-Proto: https` 才會被採信。它讓登入的 origin 成為 `https` 並加上 `Strict-Transport-Security`；開啟 GitHub
   登入且公開 URL 為 `https://` 時，少了它伺服器會拒絕啟動。只列出 proxy 連線來源的位址：proxy 在同一台主機上時用
   `127.0.0.1/32`，Compose 下用 Docker 網路的範圍。見 [Service 模式](#service-模式)與 [Compose](#compose)。
3. **PostgreSQL 以非 superuser 的 role 連線。** PostgreSQL 永遠不會對 superuser 或具 `BYPASSRLS` 的 role 套用
   workspace 之間的 row-level security，以這種 role 連線時 service 模式會拒絕啟動。在 Compose 下請以 `cardout_app`
   連線，而不是 `cardout`。見[非 superuser 的 role](#非-superuser-的-role)。SQLite 沒有 row-level security，也只有
   `default`，因此這項不適用。
4. **兩個 PostgreSQL 密碼都是你自己的。** 在 Compose 下，`POSTGRES_PASSWORD`（管理者 `cardout`）或
   `CARDOUT_APP_DB_PASSWORD`（`cardout_app`）未設定或仍是 `change-me` 時，`make up` 會拒絕啟動。使用其他地方的
   PostgreSQL 時只需要前者，供仍會啟動的內附 service 使用。映像檔只在建立
   `pg-data-19` volume 時讀取它們；之後要更改，還要在 `psql` 中執行 `ALTER ROLE <role> PASSWORD '<password>'`。見
   [Compose](#compose)。
5. **`CARDOUT_ADMINS` 列出了管理員。** 在 service 模式下，只有他們可以建立 workspace，每個新的儲存庫也要等其中一位核准，
   除非你設定了 `CARDOUT_WORKSPACES_PER_USER` 或 `CARDOUT_REPO_REVIEW`。開啟審核卻沒有列出管理員時，伺服器會拒絕啟動。
   請檢查每個 login 的 `admin pinned` 日誌。見 [CardOut 管理員](#cardout-管理員)與[審核新的儲存庫](#審核新的儲存庫)。
6. **Secret 是私密的，且 `CARDOUT_SECRET` 另有一份放在別處。** `.env` 與 `secrets/` 中的檔案只有擁有者能讀取（不是的話，
   `make up` 會逐一警告）。請把 `CARDOUT_SECRET` 的副本放在這台 host 之外，並與備份分開：沒有它，備份中的 token 無法打開。
7. **每晚備份有在執行，並寫到另一顆磁碟或另一台 host。** 從未啟用的 timer 不會有任何東西告訴你：請以
   `systemctl list-timers` 檢查。見[每晚備份](../deploy/README.zh-TW.md#compose-部署的每晚備份)。

### 以 Compose 全新安裝

在內附的 PostgreSQL 上以 service 模式執行，位於同一台 host 的 TLS proxy 後方。需要 Docker、`git`、`make`、`curl` 與
`openssl`。

1. 註冊一個 [GitHub OAuth App](#service-模式下的登入)，callback 為
   `https://cards.example.com/auth/github/callback`，並建立一個 client secret。
2. Clone 儲存庫並寫入 `.env`，只有你能讀取：

   ```sh
   git clone https://github.com/cmj0121/cardout.git && cd cardout
   install -m 600 /dev/null .env
   app=$(openssl rand -hex 24)
   cat > .env <<EOF
   CARDOUT_MODE=service
   CARDOUT_PUBLIC_URL=https://cards.example.com
   CARDOUT_HOST_BIND=127.0.0.1
   CARDOUT_PROXY_TRUSTED=172.16.0.0/12
   CARDOUT_TRUSTED_PROXY=172.16.0.0/12
   CARDOUT_SECRET=$(openssl rand -hex 32)
   CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
   CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
   CARDOUT_OWNER=<你在 GitHub 上已驗證的 email>
   CARDOUT_ADMINS=<你的 GitHub login>
   CARDOUT_DB_DRIVER=postgres
   CARDOUT_DB_DSN=postgres://cardout_app:$app@postgres:5432/cardout?sslmode=disable
   CARDOUT_APP_DB_PASSWORD=$app
   POSTGRES_PASSWORD=$(openssl rand -hex 24)
   EOF
   ```

   `CARDOUT_PROXY_TRUSTED` 與 `CARDOUT_TRUSTED_PROXY` 填入 Docker 網路的範圍：host 上的 proxy 從該網路的 gateway 連到
   內附的 Caddy，Caddy 則從網路內連到 CardOut。第一次啟動之後，`docker network inspect <project>_default` 會顯示實際
   使用的範圍；不在 `172.16.0.0/12` 內時請改設為該範圍。Proxy 在其他電腦上時，把 `CARDOUT_HOST_BIND` 設為它連得到的位址，
   以防火牆只放行該 proxy，並把 proxy 的位址加入 `CARDOUT_PROXY_TRUSTED`。

3. 只有一個 CPU 的 host 還要把 `CARDOUT_CPUS` 與 `CARDOUT_PG_CPUS` 設為 `1` 或更小。記憶體上限見
   [Host 設定](#host-設定)。
4. 執行 `make up`，並讓 TLS proxy 指向 `127.0.0.1:8080`（見[在 TLS proxy 後方](#在-tls-proxy-後方)）。
5. 檢查伺服器如何說明誰可以註冊什麼，以及每位管理員是哪個 GitHub 使用者：

   ```sh
   deploy/compose.sh dc logs cardout-blue | grep -E 'registration:|admin pinned'
   ```

6. 在公開 URL 上以擁有者登入，把 `CARDOUT_SECRET` 複製到這台 host 之外，並設定
   [每晚備份](../deploy/README.zh-TW.md#compose-部署的每晚備份)。

### 已知限制

- **`cardout_app` 擁有資料表。** Row-level security 與只能附加的稽核紀錄防的是 CardOut 本身的錯誤，而不是持有資料庫密碼的人：
  資料表的擁有者可以把兩者都關掉。
- **`audit_log` 與 `activity` 只會增長。** CardOut 從不刪除其中的資料。請留意 `cardout_table_rows`（見
  [Metrics](#metrics)）。
- **登入預設要求 GitHub 的 `repo` scope**，它也能寫入。`CARDOUT_GITHUB_SCOPE=public_repo` 或 GitHub App 可以縮小它（見
  [GitHub 登入](#github-登入)）。
- **Dump 與備份都不加密**，也不會上傳到任何地方；排程工作只支援 systemd，沒有對應的 launchd 設定。
- **沒有任何步驟會檢查磁碟剩餘空間**，dump、備份與還原之前都不會。
- **容器的資源上限只是起始值**，未在負載下量測。

## 伺服器如何讀取你的程式碼

CardOut skill 在你的程式碼所在之處執行：也就是你自己的電腦上。它在你的本機 clone 中建置、commit 與 push。
伺服器則從 remote 讀取每個儲存庫，但只讀它需要的內容：預設分支上的 `.cardout.yaml`，
以及進入預設分支的 commit，供 [merge 檢查](lifecycle.zh-TW.md#merged-來自-git)使用。

| 項目       | 存放位置                                        |
| ---------- | ----------------------------------------------- |
| 你的程式碼 | 你的儲存庫，在你的電腦與 remote 上。            |
| 你的規則   | `.cardout.yaml`，在你的儲存庫中；由伺服器讀取。 |
| 你的 card  | CardOut 伺服器。                                |

| Host           | 伺服器如何讀取                                           | 私有儲存庫                        |
| -------------- | -------------------------------------------------------- | --------------------------------- |
| **github.com** | GitHub REST API。                                        | 有 GitHub access token 就能讀取。 |
| **其他 host**  | 透過 `https` 使用 `git` 執行檔，最小化 fetch，不 clone。 | 無法讀取：伺服器不送出任何憑證。  |

非 GitHub 的 host 需要伺服器所在的機器安裝 `git`，且必須位於公開網際網路上。在任何模式下，host 解析到私有或保留位址時，
伺服器都以 `unsupported` 拒絕，並記錄
`git host refused: private address; set CARDOUT_GIT_PRIVATE=1 to read repositories on a private network`。被拒絕的有：

- `10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`100.64.0.0/10`、`fc00::/7` 與 `fec0::/10`；
- 保留的 `192.0.0.0/24`、`192.0.2.0/24`、`198.18.0.0/15`、`198.51.100.0/24`、`203.0.113.0/24`、`240.0.0.0/4`、
  `2001::/32` 與 `2001:db8::/32`；
- 內含上述 IPv4 位址的 IPv6 位址（NAT64、6to4、ISATAP）。

`CARDOUT_GIT_PRIVATE=1` 會允許它們，供你自己網路上的 git 伺服器使用；`0` 或未設定則拒絕，其他值會讓伺服器在啟動時停止。
Loopback、link-local 與雲端 metadata 位址無論如何都會被拒絕。開啟之後，任何可以新增儲存庫的人都能讓伺服器連到那個網路，
所以 `CARDOUT_GIT_HOSTS` 請只列必要的 host。

伺服器把 fetch 快取放在 `--data-dir` 指定的目錄，
預設為目前目錄下的 `cardout-data`，建立時只有擁有者能讀取。伺服器無法讀取儲存庫時，agent 會傳送它自己讀到的規則，
而在伺服器能再次讀取之前，不會計入任何 merge 檢查。

所有 GitHub REST API 呼叫，從讀取儲存庫到 GitHub App 的 installation token、pull request 與 commit status，都送往
`https://api.github.com`。`CARDOUT_GITHUB_API_URL` 可以改送到別處，主要用於測試時的假 GitHub，或 GitHub Enterprise
Server：

| 變數                     | 值                                                |
| ------------------------ | ------------------------------------------------- |
| `CARDOUT_GITHUB_API_URL` | REST API 的 base；預設 `https://api.github.com`。 |
| `CARDOUT_GITHUB_URL`     | 登入使用的網頁 base；預設 `https://github.com`。  |

兩者都必須是有 host 的 `http://` 或 `https://` URL，不可帶帳密、query 或 fragment，結尾的 `/` 會被去掉；不合法時伺服器
在啟動時停止並說明原因。`CARDOUT_GITHUB_API_URL` 只改變 API；[GitHub 登入](#github-登入)把使用者帶到
`<CARDOUT_GITHUB_URL>/login/oauth/authorize`，並在 `<CARDOUT_GITHUB_URL>/login/oauth/access_token` 換取 code，所以
GitHub Enterprise Server 兩個都要設。

## 憑證

伺服器保存的是 GitHub access token：在看板上為私有 GitHub 儲存庫輸入的 token，以及開啟
[GitHub 登入](#github-登入)後，每個登入過的帳號的 token。它們以 `CARDOUT_SECRET` 加密儲存；
`CARDOUT_SECRET` 是至少 32 bytes 的密鑰，伺服器從環境變數或目前目錄下的 `.env` 檔案讀取它（格式見 `.env.example`）：

```sh
echo "CARDOUT_SECRET=$(openssl rand -hex 32)" > .env
```

沒有 `CARDOUT_SECRET` 時伺服器仍能執行，但無法儲存任何 token，也無法開啟 GitHub 登入。
短於 32 bytes 的密鑰會讓伺服器在啟動時停止。重新啟動時請沿用同一個密鑰：以其他密鑰加密的 token 無法讀取，
看板會要求重新輸入。

### 資料金鑰

每個 workspace 都有自己的 data key，在建立 workspace 時產生，以 `CARDOUT_SECRET` 封裝後儲存（前綴為格式版本
`v1:`）。儲存庫的 token 以所屬 workspace 的 data key 加密，並綁定該 workspace 與儲存庫，因此複製到其他儲存庫或
workspace 的 token 無法解開。帳號 token 屬於個人而非 workspace，仍以 `CARDOUT_SECRET` 加密。workspace 連結的
GitHub App installation 不儲存任何 secret。刪除 workspace 時，它的 data key 與其儲存庫的 token 一併刪除。

伺服器每次啟動、開始服務前，會更新儲存的金鑰並記錄變更的數量，從不記錄金鑰或 token：沒有 data key 的 workspace
會得到一把，舊版（data key 之前）儲存的 token 會以所屬 workspace 的 data key 重新加密（升級後即 `default`
workspace 的）。沒有 `CARDOUT_SECRET` 時，這一步會等到帶著它啟動時才進行；密鑰打不開的 token 保持原樣，並記錄為
無法讀取。

要輪替 `CARDOUT_SECRET`，以新密鑰設定 `CARDOUT_SECRET`、舊密鑰設定 `CARDOUT_SECRET_PREVIOUS`，啟動伺服器一次。
伺服器會以當初加密的密鑰打開 data key 與帳號 token，再以新密鑰重新封裝；儲存庫的 token 保持不變，因為只有它們的
data key 被重新封裝。之後移除 `CARDOUT_SECRET_PREVIOUS`；它和 `CARDOUT_SECRET` 一樣，讀取後即從環境變數中移除。

```sh
CARDOUT_SECRET=<新密鑰>
CARDOUT_SECRET_PREVIOUS=<舊密鑰>
```

## GitHub 登入

GitHub 登入讓看板有真實的身分：你以 GitHub 帳號登入，看板在帳號選單中顯示你的頭像與 login，
你在看板上的變更會記錄為你的 GitHub login 而不是 `local`，而 **From GitHub** 可以匯入你的帳號能存取的儲存庫。
沒有開啟時，看板和以前一樣不需登入，每項變更都記錄為人類 `local`。

要開啟它，先註冊一個 GitHub OAuth App（只需一次）。在 GitHub 開啟 **Settings → Developer settings → OAuth Apps →
New OAuth App**（[github.com/settings/developers](https://github.com/settings/developers)），填入：

| 欄位                           | 值                                                                            |
| ------------------------------ | ----------------------------------------------------------------------------- |
| **Homepage URL**               | 看板的位址，例如 `http://127.0.0.1:8080`。                                    |
| **Authorization callback URL** | `http://127.0.0.1:8080/auth/github/callback`，port 換成你的 `--listen` port。 |

在 app 頁面建立一個 client secret，再把兩個值與 `CARDOUT_SECRET` 一起放進 `.env`：

```sh
CARDOUT_SECRET=<64 個十六進位字元>
CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
```

| 變數                           | 值                                                               |
| ------------------------------ | ---------------------------------------------------------------- |
| `CARDOUT_GITHUB_CLIENT_ID`     | App 的 client ID。須與 secret 一起設定；只設其一會讓伺服器停止。 |
| `CARDOUT_GITHUB_CLIENT_SECRET` | App 的 client secret，讀取後即從伺服器的環境變數中移除。         |
| `CARDOUT_GITHUB_CALLBACK_URL`  | 選填：在 app 上註冊的 callback URL。預設值見下文。               |
| `CARDOUT_GITHUB_SCOPE`         | 選填：`repo`（預設）或 `public_repo`。見下文。                   |
| `CARDOUT_SECRET`               | 必要：帳號 token 以它加密。開啟登入卻沒有它，伺服器會停止。      |

Callback URL 必須與 OAuth App 上註冊的完全一致。預設為 `http://127.0.0.1:<port>/auth/github/callback`，
port 取自 `--listen`（伺服器監聽 `[::1]` 時為 `http://[::1]:<port>/…`）。伺服器啟動時會在日誌中記下它使用的 URL。
只有要註冊其他 loopback 名稱時才需設定 `CARDOUT_GITHUB_CALLBACK_URL`，例如
`http://localhost:8080/auth/github/callback`。在 service 模式以外，無論哪種，這個 URL 都必須：

- 使用 `http://`：伺服器不提供 TLS，`https` 的 callback 會讓它在啟動時停止；
- 指向 loopback host（`127.0.0.1`、`localhost` 或 `[::1]`）與 `--listen` 的 port，因為登入只限本機，
  即使在[公開模式](#公開模式)下也一樣；
- 路徑為 `/auth/github/callback`，且沒有 query 或 fragment。

`--listen` 不是 loopback 時，例如公開模式下 compose 容器的 `0.0.0.0:8080`，伺服器會略過登入並記錄一則警告，
在沒有登入的情況下執行。在 service 模式下，callback 改在公開 URL 上；見 [Service 模式下的登入](#service-模式下的登入)。

在 service 模式以外，開啟登入時 `--listen` 需要固定的 port：port `0` 會讓伺服器在啟動時停止。登入一律在 callback 的 host 上完成，
因此在 `http://localhost:8080` 開啟的看板，登入時會被導向 `http://127.0.0.1:8080` 的登入頁；
在那裡再按一次 **Sign in with GitHub**，看板之後便停留在該 host。

按下 **Sign in with GitHub** 時，GitHub 會請你授權這個 app 使用 `repo`、`read:user` 與 `user:email` scope。
`read:user` 讓看板取得你的 login、名稱與頭像；`repo` 讓伺服器讀取你匯入的私有儲存庫；
`user:email` 讓 [service 模式](#service-模式下的登入)檢查擁有者的 email。
一次登入維持 7 天，伺服器重新啟動後依然有效。進行到一半的登入則不然：伺服器只在記憶體中保留它 10 分鐘，
所以重新啟動後或超過 10 分鐘，看板會說登入連結已過期；請重新開始登入。

`repo` 的權限比讀取更大，但在 OAuth App 上沒有更窄、又能讀取私有儲存庫的 scope：GitHub 沒有針對私有儲存庫的唯讀 scope，
`public_repo` 只涵蓋公開儲存庫（而且同樣可寫入）。伺服器需要它讀取你匯入的私有儲存庫的內容、分支與 commit，
**From GitHub** 需要它列出這些儲存庫；伺服器只用它寫入 [issue 同步](api.zh-TW.md#同步到-issue)的內容：留言、關閉，以及
在設定了 [`github.issue_sync: all`](repo-rules.zh-TW.md#github-issue-同步) 的儲存庫建立新的 issue。

`CARDOUT_GITHUB_SCOPE=public_repo` 以 `public_repo` 取代 `repo`。登入便無法讀取私有儲存庫，所以請為每個私有儲存庫設定
自己的 token，或連結 GitHub App installation。它只影響新的登入：先前儲存的 token 會保有 `repo`，直到該使用者再次登入。
`repo` 與 `public_repo` 以外的值會讓伺服器在啟動時停止。

若要給看板更少的權限、又能讀取私有儲存庫，請改用 GitHub App 登入
（見 [以 App 的 client ID 登入](#以-app-的-client-id-登入)）：GitHub 會忽略 App 要求的 scope，它的使用者 token
只能存取 App 的權限（contents 與 metadata 的讀取）及其安裝範圍所允許的內容。

開啟登入時，看板會從 `https://avatars.githubusercontent.com` 載入你的頭像，這是它的內容安全政策唯一允許的外部位址。
這個政策也只讓表單送往伺服器本身（`form-action 'self'`；OAuth 同意頁另外加上 client 的 loopback callback），並要求
Trusted Types，所以看板不會經由 `innerHTML` 之類的 DOM sink 寫入標記或 script。

### 登入是身分，不是存取控制

在 standalone 與公開模式下，登入標示的是誰在使用看板，而不決定誰可以做什麼：

- 讀取仍然開放。`/api/v1` 下的每個 `GET`，包括事件串流，都不需登入；只有 **From GitHub** 的儲存庫清單需要。
- 寫入只有在帶有 `Origin` header 時才需要登入，而每個瀏覽器請求都會帶。不送 `Origin` 的 script 或 `curl`
  不需登入即可寫入，無論帶了什麼 cookie，都記錄為人類 `local`；這就是給 script 使用的途徑。
- `/mcp` 上的 agent 工具與 `/skill/` 下的 skill 安裝都不需登入。
- Session cookie `cardout_session` 會送往同一台 host 上的每個伺服器：瀏覽器不以 port 區分 cookie，
  因此 `127.0.0.1` 上的其他本機伺服器也看得到它。由其他 port 提供的網頁也能設定這個 cookie，
  讓你的瀏覽器以它選定的帳號登入看板。

讓看板保持私密的，仍然是它只回應本機：standalone 模式信任這台機器上的每個程序與每個使用者帳號。即使設定了登入，
任何本機程式都能不經 session 經由 API 讀取整個看板，並以 `local` 寫入。在與其他使用者共用的機器上，或執行不受信任的
本機軟體時，請設定 `CARDOUT_REQUIRE_SESSION=1`（需要 GitHub 登入；預設 `0` 維持上述規則）。此後 `/api/v1` 的每個
請求，無論讀寫、是否帶 `Origin`，都需要看板的 session，否則回 `401`；`GET /api/v1/session` 與登入路由仍然開放。
Script 必須改送 session cookie，而 `/mcp` 與 `/skill/` 對本機 agent 仍然開放，所以這個設定收緊的是 API，而不是
整個伺服器。在 [service 模式](#service-模式)下，每個請求改為需要憑證，而每個 workspace 只回應自己的成員
（見[團隊 service 模式](#團隊-service-模式)）；這個設定在那裡沒有作用。

### 從 GitHub 匯入儲存庫

**Add repository** 對話框（位於 **Repo setup**，以及空的看板上）的 **From GitHub** 分頁，依最近 push 的順序列出你的帳號能存取的
儲存庫，並匯入你選取的那些。匯入的儲存庫無論公開或私有，都以登入帳號的 token 讀取 GitHub，因此讀取次數算在你的
rate limit 上。它連結的是帳號而不是複製 token：當你再次登入、GitHub 核發新的 token 時，儲存庫就會使用新的。

GitHub 觸及 rate limit 或無法連線時，選擇器會顯示原因，你可以再試一次；某個儲存庫匯入失敗不會影響其他儲存庫。

### 忘記與撤銷 token

帳號選單有兩種登出方式：

- **Sign out** 結束看板的 session。伺服器保留你的 token，匯入的儲存庫仍可繼續讀取。
- **Sign out and forget my GitHub token** 還會從伺服器刪除 token，並從每個由 GitHub 匯入的儲存庫解除連結。
  私有儲存庫在你重新連結它（見[沒有 token 的儲存庫](#沒有-token-的儲存庫)）或於 **Repo setup** 為它加上 token
  之前都無法讀取。

在伺服器上忘記 token 並不會在 GitHub 撤銷它。要撤銷，請開啟 **Settings → Applications → Authorized OAuth Apps**
（[github.com/settings/applications](https://github.com/settings/applications)）並撤銷這個 app。
之後連結到這個帳號的儲存庫，無論公開或私有，都無法讀取，直到你再次登入，**From GitHub** 的儲存庫清單也會把你送回登入頁；
再次登入會重新授權這個 app，連結的儲存庫便會使用新的 token。

### GitHub 拒絕借用的 token 時

GitHub 可能在看板不知情的情況下撤銷 token：例如如上所述撤銷了 app，或同一個 OAuth app 對你的帳號核發了太多 token
（GitHub 大約只保留十個，會丟掉最舊的）。此時連結到這個帳號的儲存庫會顯示無法讀取，錯誤是 `repository unreadable: auth`，
它的規則與 merge check 都會停住，已通過的 card 會一直停在 `verifying`。

看板與 **Repo setup** 這時會說明原因，並顯示 **Sign in to GitHub again** 按鈕。它會走一次一般的 GitHub 登入，不需要先登出，
儲存該帳號的新 token，並帶你回到原本的頁面。伺服器會立刻重新讀取所有連結到這個帳號的儲存庫：可讀的會回到 `ok`，
並排定下一次 merge check；仍然無法讀取的會顯示新的錯誤。其他原因（`not_found`、`network`、`rate_limited` 等）
不會提供重新登入，因為換新 token 也沒有幫助。

儲存庫使用自己的 token 而被 GitHub 拒絕時，則會提示到 **Repo setup** 更換那個 token。
若私有儲存庫需要不論誰登入都能持續被看板讀取，請給它自己的 token（只需對內容有讀取權限的 fine-grained token）：
這樣它就不依賴你的登入。

### 登入 token 過期時

透過 GitHub App 登入（見 [以 App 的 client ID 登入](#以-app-的-client-id-登入)）拿到的使用者 token，GitHub 會在
8 小時後讓它過期，另外發一個有效 6 個月的 refresh token。伺服器會保存兩者和各自的過期時間，跟 token 本身一樣用
`CARDOUT_SECRET` 加密；兩者都不會出現在任何 API 回應或 log 裡。

- **過期之前：** 借用這個登入的儲存庫，會在到期前最多 5 分鐘以 `POST /login/oauth/access_token`、
  `grant_type=refresh_token` 換新 token，繼續讀取，不需要任何人重新登入。GitHub 用過一次就作廢 refresh token，
  所以同一個帳號一次只換一次：期間需要它的 request 會等待，並使用那次換到並存下的 token。
- **GitHub 仍回 `401` 時**（token 被提早撤銷），儲存庫的讀取會換一次 token 再試一次。
- **refresh token 被拒或已過期時**（App 的授權被撤銷，或 6 個月沒用）：伺服器會丟棄它並記錄
  `github refused the refresh token: sign in again`，儲存庫顯示無法讀取，錯誤是 `repository unreadable: auth`，
  處理方式同 [GitHub 拒絕借用的 token 時](#github-拒絕借用的-token-時)；重新登入會存下新的一組。
- **換 token 時連不上 GitHub：** 尚未過期的 token 照常使用；已過期的會顯示 `repository unreadable: network`，
  直到下一次檢查換到新 token。

不會過期的 token（用 OAuth App 登入，或 App 關閉了 **Expire user authorization tokens**）不帶 refresh token，
行為跟以前一樣。儲存庫的讀取、issue 匯入與 issue 同步會換 token；**From GitHub** 的清單與連結 App 的頁面直接使用 session 的 token，
過期後會請你重新登入。

### 沒有 token 的儲存庫

既沒有自己的 token、也沒有連結帳號的儲存庫，會不帶 token 讀取 GitHub。私有儲存庫在這種情況下，GitHub 會回應得像它不存在，
因此顯示無法讀取，錯誤是 `repository unreadable: not_found`，它的規則與 merge check 都會停住，已通過的 card 會一直停在
`verifying`。最常見的情況是用 `make import` 搬過來的看板：[匯出檔](#compose)不含 token，所以私有儲存庫匯入後沒有任何 token。

看板與 **Repo setup** 這時會說明私有儲存庫需要 token，並顯示 **Use my GitHub sign-in** 按鈕。伺服器會先用你登入的 token
讀一次這個儲存庫；那個 token 也讀不到時，不會建立連結，並由看板說明原因。讀得到時，儲存庫會連結到你的帳號，就像從 GitHub
匯入的一樣，並立刻重新讀取：可讀的會回到 `ok` 並排定下一次 merge check，trailer 已落地的已通過 card 會被標成 `merged`。
以 `POST /api/v1/github/import` 再次匯入它，也會以同樣方式連結。已有自己 token
的儲存庫永遠不會被改成連結；失效的 token 請改在 **Repo setup** 更換。只有看板的 session 能建立連結：透過 `/mcp`
的 agent 沒有這個工具，token 也從不顯示、寫入 log 或出現在回應中。

沒有開啟 GitHub 登入時，提示會改為請你在 **Repo setup** 加上 access token。

### 以 GitHub App 取代個人 token

Workspace 可以透過安裝在其帳號或組織上的 GitHub App 讀取 repo，不再需要 repo 自己的 token 或成員的登入。註冊一個
GitHub App，給它 contents 與 metadata 的讀取權限，由組織安裝時再給 organization members 的讀取權限（要同步
[GitHub issue](api.zh-TW.md#同步到-issue) 時再加 issues 的寫入權限；要用[規則檔防線](#規則檔防線)時再加 pull requests 的讀取權限與 commit statuses 的寫入權限），把
**Setup URL** 設成 `<看板 origin>/github/app/setup`、**Callback URL** 設成上面的登入 callback，並產生 private
key。三個變數必須一起設定；只設部分時伺服器停止並指出缺少哪些：

| 變數                            | 值                                                                |
| ------------------------------- | ----------------------------------------------------------------- |
| `CARDOUT_GITHUB_APP_ID`         | App 的數字 id。                                                   |
| `CARDOUT_GITHUB_APP_KEY`        | App 的 PEM private key；`\n` 代表換行。讀取後即移除。             |
| `CARDOUT_GITHUB_APP_KEY_FILE`   | 取代 key 本身：GitHub 給你的 `.pem` 檔路徑。不可與 key 同時設定。 |
| `CARDOUT_GITHUB_WEBHOOK_SECRET` | App 的 webhook secret。讀取後即移除。                             |

key 檔和 key 一樣只在啟動時讀取一次。使用 docker compose 時，在 repository 根目錄的 `compose.override.yaml`
（git 會忽略它，`make up` 會自動讀取）掛載檔案，並讓變數指向容器內的路徑：

```yaml
services:
  cardout-blue: &app-key
    volumes:
      - ./secrets/github-app.pem:/run/secrets/github-app.pem:ro
  cardout-green: *app-key
```

```sh
CARDOUT_GITHUB_APP_KEY_FILE=/run/secrets/github-app.pem
```

容器以 uid 10001 執行，因此請把檔案交給這個使用者且只給它：
`sudo chown 10001 secrets/github-app.pem && sudo chmod 0400 secrets/github-app.pem`。讀不到時伺服器會停止並指出是哪個變數；
群組或其他人可讀時，伺服器照常啟動但會記錄警告，提示 `chmod 600`。
`.dockerignore` 會把 `secrets/` 與 `compose.override.yaml` 排除在映像建置之外。

連結時會檢查連結者自己能存取的 installation，所以 GitHub 登入必須使用 App 自己的 client ID 與 secret
（`CARDOUT_GITHUB_CLIENT_ID`、`CARDOUT_GITHUB_CLIENT_SECRET`）。owner 或 admin 在 **Repo 設定 → 成員 → GitHub
App** 按 **安裝或連結 GitHub App**：GitHub 完成安裝後把瀏覽器導回看板，帶著綁定該 session 與 workspace 的一次性
state，看板在確認這個人自己的登入能存取該 installation、而且管理它所在的帳號後才連結。state 過期、已用過、屬於
其他 session 或 workspace，或這個人無法存取的 installation，都不會連結（`forbidden`）。一個 installation 只服務
一個 workspace：再連到第二個會回 `conflict`。

連結後的 installation 能讀取它涵蓋的每一個 repo，但只要能存取其中一個 repo，GitHub 就會把該 installation 列給這個
人，所以能存取還不夠。連結需要：

- **組織的 installation：** 該組織的有效 admin（`GET /user/memberships/orgs/{org}` 回 `state` `active` 且 `role`
  `admin`）。一般成員、billing manager、尚未接受的邀請或外部協作者，即使能存取其中部分 repo，都不會連結
  （`forbidden`）。GitHub 拒絕顯示成員身分時，多半是 App 缺少 organization members 的讀取權限，連結同樣回
  `forbidden`。
- **使用者的 installation：** 該使用者本人登入。
- **其他帳號**（例如 enterprise）：都不能連結；請改連結它底下各組織的 installation。

installation 涵蓋的 repo 之後以短效的 installation token 讀取規則、commit 與 issue；token 只存在記憶體，從不儲存、
記錄或回傳。未涵蓋的 repo 退回 repo 自己的 token，再退回借用的登入；只有帳號是該 repo 所屬 workspace 的成員時
（或在沒有成員的 default workspace）才會借用，而且在有多個 workspace 的伺服器上，已連結 installation 的
workspace 不借用任何登入。

#### 以 App 的 client ID 登入

同時設定 App 與 GitHub 登入時，伺服器啟動時會以 App 的 JWT 向 GitHub 讀取 App（`GET /app`），比對它的 `client_id`
與 `CARDOUT_GITHUB_CLIENT_ID`。用另一個獨立的 OAuth App（`Ov23…` 開頭的 client ID）登入，雖然能登入，但它的 token
存取不到 App 的任何 installation，於是 workspace 永遠連結不了 installation，repo 只能一直退回借用登入。

- **client ID 不同：** 伺服器不啟動。錯誤訊息以前綴寫出兩個 client ID，並指向 `docs/modes.md` 的這一段；
  把 `CARDOUT_GITHUB_CLIENT_ID` 設為 App 的 **Client ID**、`CARDOUT_GITHUB_CLIENT_SECRET` 設為在 App 設定頁產生的
  client secret，把登入 callback 加到 App 的 **Callback URL**，再重新啟動。
- **是 App 自己的：** 伺服器照常啟動，log 寫 `GitHub sign-in uses the GitHub App's client ID`。
- **連不上 GitHub**（網路錯誤、5xx，或 JWT 被拒）：伺服器照常啟動，只記一筆 `WRN`；之後 owner 或 admin 開啟
  **Repo 設定 → 成員 → GitHub App** 時會再檢查，最多每分鐘一次。屆時發現不一致會記成 error。

該區塊會顯示結果：client ID 不同時列出上述修正步驟，且不提供安裝按鈕；workspace 尚未連結 installation 時，列出安裝
並連結的步驟。

#### Webhook

把 App 的 **Webhook URL** 設成 `<看板 origin>/webhooks/github`、secret 設成 `CARDOUT_GITHUB_WEBHOOK_SECRET`，並訂閱
**Push** 與 **Pull request** 事件。推送到 repo 預設分支（或其 `git.default_branch`）後會立即觸發該 repo 的 merge
check，trailer 已合入的 card 在一分鐘內就變成 `merged`，不必等下一次 polling。polling merge check 仍保留為備援，
間隔為 `merge.interval_minutes`。pull request 開啟、同步（synchronize）、重新開啟或改指向另一個 base branch 時，
會得到它的 `cardout/guard` status（見[規則檔防線](#規則檔防線)）。

- 只有 `X-Hub-Signature-256` 等於以 secret 對原始 body 計算的 HMAC-SHA256（constant-time 比較）時才接受；缺少或錯誤
  的簽章、或只有 SHA-1 的 `X-Hub-Signature`，回 `401` 且不觸發任何工作。body 超過 1 MiB 回 `413`。簽章正確的
  delivery 從不受 rate limit；同一個位址（service 模式下經受信任的 proxy 讀取）每分鐘送來超過 600 個簽章錯誤的
  webhook 時，該位址改回 `429` 並帶 `Retry-After`，而不是 `401`；所有位址合計每分鐘超過 3000 個時，每個位址都改回
  `429`。
- 每個 `X-GitHub-Delivery` id 在 24 小時內只處理一次：重放回 `200` `duplicate`，不觸發任何工作。delivery id 不在簽章
  範圍內，因此會一併記錄已簽章 body 的 SHA-256：同一個 body 換上新的 delivery id 也算重放。兩者都只在事件處理完成後
  才記錄，因此以 `500` 失敗的 delivery 在 GitHub 重新送出時會再處理一次。
- `X-GitHub-Event` 也不在簽章範圍內，因此 payload 必須符合它宣稱的事件：`push` 要有 `ref` 與 `after`，
  `pull_request` 要有 `action` 與 `pull_request` 物件。不符合的回 `400`，不觸發任何工作。
- webhook 只是觸發訊號。它只觸發 `installation.id` 所連結 workspace 中、URL 指向被推送 repo 的那些 repo；同一個 URL
  在其他 workspace 的副本由各自 installation 的 webhook 或 polling 處理。merge check 自己以 installation token 向
  GitHub 讀取 commit，且只計算帶有自身 repo hash 的 trailer，因此不信任 payload 的任何內容。
- `push` 回 `202` `{"status": "accepted", "checks": n}`。action 為 `opened`、`synchronize` 或 `reopened`，或為帶有
  `changes.base`（base branch 已變更）的 `edited` 的 `pull_request` 回 `202` `{"status": "accepted", "guards": n}`：
  設了 status 時 `n` 為 `1`，repo 未連結或 installation 未涵蓋它時為 `0`；其他 action 回 `202` `{"status": "ignored"}`。payload 不是 JSON 回 `400`。呼叫
  GitHub 失敗回 `500` 且不記錄 delivery，GitHub 重新送出時會再試一次；遇到 rate limit 時該 installation 也會暫停
  （見[背景工作公平分配](#背景工作公平分配)）。
- `ping` 回 `200`；其他事件回 `202` 且不做任何事。

service mode 下這個路徑不需要 bearer token；public mode 下只要設定了 App，遠端也能連到。在本機請用 tunnel 把 webhook
轉送到 loopback listener。

#### 規則檔防線

改到 `.cardout.yaml` 或 `.cardout.yml` 的 pull request 會改變每個 agent 遵守的規則，因此不論 `agents.auto_merge`
怎麼設，都要等人 review。有兩層防線不讓 agent 自行 land 它：

| 防線   | 在哪裡執行                      | 做什麼                                               |
| ------ | ------------------------------- | ---------------------------------------------------- |
| Skill  | agent 在 merge 或結束 land 之前 | 讀檔案清單；絕不 merge，以 `rules_change` block card |
| Server | App 的 `pull_request` webhook   | 在 head commit 上設定 `cardout/guard` commit status  |

skill 端防線一定會執行。server 端防線只在設定了 GitHub App 與其 webhook 時才執行：沒有它們時，skill 端的檢查是
唯一的防線，GitHub 上沒有任何東西會擋下 merge。

兩層防線的判斷方式相同。pull request 變更的檔案中（改名的檔案看新舊兩個檔名），只要有檔名（任何目錄、不分大小寫）是
`.cardout.yaml` 或 `.cardout.yml`（`config/.CardOut.YML` 也算），防線就判定失敗。變更超過 3000 個檔案（GitHub
最多只列出這麼多）的 pull request 也判定失敗，因為無法排除其中有規則檔。server 以 installation token 向 GitHub
讀取 head 與檔案，從不採信 payload，並把 `cardout/guard` 設為：

- `failure`：指出第一個規則檔（還有更多時加上 `+N`）並要求人 review，或說明變更超過 3000 個檔案；
- `success`：`No .cardout.yaml changed`，其他情況皆是。

pull request 每次有新的推送，都會在新的 head 上重新設定 status；改變它的 base branch 時，也會依它相對於新 base
變更的檔案，在同一個 head 上重新設定 status。

要讓 GitHub 強制執行，請為預設分支加上 branch protection rule（或 ruleset），開啟 **Require status checks to pass
before merging**，並把 `cardout/guard` 加為 required check。App 在任一個 pull request 上設過它之後，它才會出現在
清單中。之後 `cardout/guard` 失敗的 pull request 沒有 bypass 就無法 merge，不論經按鈕或 API。

這個檢查套用到每個 pull request，包括人自己為了修改規則而開的 pull request。這類 pull request 請用 bypass merge：
由 repo admin 勾選 **Merge without waiting for requirements to be met** 後 merge（保持 **Do not allow bypassing the
above settings** 關閉），或在 ruleset 中指定允許 bypass 的人或團隊。bypass 只給人，絕不給 App 或 agent 使用的帳號。

skill 端防線擋下的 pull request，其 card 會以 `rules_change` 原因 block，出現在 Blocked 頁的 **需要人決定** 區。
review 該 pull request 後在 GitHub 上 merge（使用 bypass），merge check 會自動把 card 標成 `merged`（見
[規則變更等人審](lifecycle.zh-TW.md#規則變更等人審)）。

#### 背景工作公平分配

merge check 與 issue sync 會並行處理各 workspace 的 repo，每個 workspace 同時最多 `CARDOUT_WORKER_SHARE`（預設
`2`，至少 `1`）個 merge check，issue sync 與[建立 issue](api.zh-TW.md#建立-issue) 也各有同樣的名額；
repo 很多或很慢的 workspace 只佔用自己的名額，其他 workspace 的 merge check 仍會按時執行。
正在執行的 check 不會重複啟動；執行期間收到該 repo 的 webhook 時，結束後會再執行一次。
GitHub 對某個 installation token 回 rate limit 時，只有該 installation 的 repo 暫停到 `Retry-After` 或
`X-RateLimit-Reset` 指定的時間，期間不呼叫 GitHub；其他 installation 與 token 照常進行。

## 儲存

伺服器將 card 保存在資料庫中，由你選擇使用哪一種：

| 儲存           | 是什麼                           | 最適合                     |
| -------------- | -------------------------------- | -------------------------- |
| **SQLite**     | 伺服器旁的單一檔案，預設選項。   | 大多數情況。               |
| **PostgreSQL** | 你自行架設或既有的資料庫伺服器。 | 已有自己備份與工具的環境。 |

儲存的選擇不會改變 CardOut 的任何行為。Card、狀態、順序與活動紀錄在兩者中完全相同，
也都能將 card 匯出為 CSV。儲存方式在伺服器啟動時選定。

由兩個變數選擇，從環境變數或 `.env` 讀取（格式見 `.env.example`）：

| 變數                | 值                                                                          |
| ------------------- | --------------------------------------------------------------------------- |
| `CARDOUT_DB_DRIVER` | `sqlite`（預設）或 `postgres`。其他值會讓伺服器在啟動時停止。               |
| `CARDOUT_DB_DSN`    | `sqlite` 時為資料庫檔案，預設 `cardout.db`；`postgres` 時必填，為它的 DSN。 |

使用 SQLite 時，`cardout serve` 將 card 存放在目前目錄下的 `cardout.db`，或 `CARDOUT_DB_DSN` 指定的檔案，
並在首次啟動時建立該檔案。

```sh
CARDOUT_DB_DSN=cards.db bin/cardout serve
CARDOUT_DB_DRIVER=postgres CARDOUT_DB_DSN='postgres://cardout:change-me@localhost:5432/cardout?sslmode=disable' \
  bin/cardout serve
```

`--db` 旗標已移除：`cardout serve --db cards.db` 改為 `CARDOUT_DB_DSN=cards.db cardout serve`，
或在 `.env` 中寫入 `CARDOUT_DB_DSN=cards.db`。預設檔案 `cardout.db` 不變。

要使用 PostgreSQL，請建立一個空的資料庫與可在其中建立資料表的使用者，再讓伺服器指向它。用於 service 模式時，
這個使用者應是非 superuser 的 role（見[非 superuser 的 role](#非-superuser-的-role)）：

```sh
CARDOUT_DB_DRIVER=postgres
CARDOUT_DB_DSN=postgres://cardout:change-me@localhost:5432/cardout?sslmode=disable
```

- 伺服器在啟動時建立並升級資料表。在 PostgreSQL 上升級時會持有 lock，因此對同一資料庫同時啟動的多個伺服器不會互相競爭。
- 與 `CARDOUT_SECRET` 一樣，DSN 讀取後即從伺服器的環境變數中移除，日誌中顯示的 DSN 會遮蔽密碼。
  但移除並不能隱藏你在啟動伺服器的 shell 中 export 的密碼：作業系統仍會向同一使用者與 root 顯示行程啟動時的環境變數
  （Linux 上為 `/proc/<pid>/environ`）。請將密碼放在 `.env`，或不寫進 DSN 而改放在
  [`PGPASSFILE`](https://www.postgresql.org/docs/current/libpq-pgpass.html)，不要放在 shell 環境變數中。
- 連線 10 秒後放棄，因此無法連上的資料庫會讓伺服器在啟動時停止，而不是卡住。DSN 中非零的 `connect_timeout`（秒）可覆寫此值；
  `connect_timeout=0` 視同未設定。
- 伺服器最多保持 10 個連線，其中最多 5 個閒置；閒置 5 分鐘的連線會被關閉，滿 30 分鐘的連線會被換掉。以下設定可以更改；
  leader lock 另外占用一個連線。
- 對同一儲存庫的寫入會鎖定該儲存庫，因此會逐一進行，與 SQLite 檔案相同。對不同儲存庫的寫入則平行進行。
  等待 lock 超過 30 秒的寫入會放棄，並以 `503` 與錯誤代碼 `busy` 回應；請重試。

| 變數                       | 值                                                                                    |
| -------------------------- | ------------------------------------------------------------------------------------- |
| `CARDOUT_DB_MAX_OPEN`      | 最多開啟的連線數；1 以上的整數，預設 `10`。                                           |
| `CARDOUT_DB_MAX_IDLE`      | 其中保持閒置的數量；從 0 到 `CARDOUT_DB_MAX_OPEN`，預設 `5`，開啟數更小時則與它相同。 |
| `CARDOUT_DB_CONN_LIFETIME` | 連線滿多久後換掉，例如預設的 `30m`；`0` 表示不限。                                    |

`serve`、`export` 與 `import` 會讀取它們。不正確的值會讓指令停止；在 SQLite 上，正確的值會被忽略並記錄警告。

切換儲存方式會從空的資料庫開始：CardOut 不會把 card 從 SQLite 複製到 PostgreSQL。伺服器不會在升級資料表前備份
資料庫：請先備份（見[備份與還原](#備份與還原)）。SQLite volume 與內附的 PostgreSQL 則由 `make up` 代勞。

若也想留一份看板檔，請在安裝新版之前，用舊的 binary 執行 `cardout export`。在 Compose 以外，新 binary 的
`cardout export` 會拒絕較舊的 schema，直到它的 `cardout serve` 完成 migrate 為止（見[從原始碼建置](build.zh-TW.md)）。
`make export` 在正在服務的那一色裡執行，因此不受影響。

每個資料庫只執行一個版本的 CardOut。內建資料表版本與資料庫不同的伺服器會回報未就緒（見 [Probe](#probe)），
因此不支援跨資料表版本的 rolling upgrade：請先停止舊的伺服器，再啟動新的伺服器。

要升級到資料表版本 6，請先停止舊的伺服器。新的伺服器會在啟動時升級資料表：在 SQLite 上，它會在持有寫入 lock 的
期間重建 cards 資料表；在 PostgreSQL 上，它會替換狀態的 constraint，短暫鎖住 `cards` 資料表。版本 6 加入 `queued`
狀態，並將每一張在 `initial` 時已被 agent 持有的 card 移到 `queued`。

要退回較舊的版本，須先把資料庫降回它的資料表版本，因為舊的執行檔在較新的版本上會回報未就緒。
請停止伺服器，以與伺服器相同的 `CARDOUT_DB_DRIVER` 與 `CARDOUT_DB_DSN` 執行 `cardout migrate down-to <version>`，
再啟動舊的執行檔。`cardout serve` 仍會在啟動時升級資料表，因此再次啟動新的執行檔就會把它升回來。
`queued` 狀態之前的版本，資料表版本為 5；降到 5 會將每一張 `queued` 的 card 移回 `initial`。版本 7 為 card 加上
[agent 與 model](cards.zh-TW.md#agent-與-model) 欄位，`down-to 6` 會連同其值一併刪除：

```sh
bin/cardout migrate down-to 6
```

版本 15 加入 workspace：每個儲存庫都移入 `default` workspace，儲存庫 URL 改為在所屬 workspace 內唯一。
其他都不變：card key 與儲存庫 hash 維持原樣。`down-to 14` 會刪除 workspace：

```sh
bin/cardout migrate down-to 14
```

`queued` 狀態之前的版本請降到 5：

```sh
bin/cardout migrate down-to 5
```

版本 5 為 service 模式的 session 加上擁有者 email；要退回它之前的版本，請降到 4，這只會刪除該欄位：

```sh
bin/cardout migrate down-to 4
```

[GitHub 登入](#github-登入)之前的版本，資料表版本為 3：

```sh
bin/cardout migrate down-to 3
```

降到 3 會刪除 GitHub 帳號、session，以及匯入的儲存庫與帳號之間的連結，因此由 GitHub 匯入的儲存庫會失去 token。
請在 **Repo setup** 為每個私有儲存庫重新加上 token。

目前的資料表版本為 44。版本 8 起各自加入欄位、資料表或 policy，或改寫已儲存的值；降到它之前，會連同其值刪除它加入的
內容。要退回版本 N 之前的版本，請降到 N − 1。下表列出到 25 為止的版本（另見 [Workspace](#workspace)），以及 40 到 44；
降到 40 之前會一併刪除停用紀錄：`down-to 39` 之後，已停用的使用者可以再次登入；`down-to 40` 則會刪除每個儲存庫的審核狀態，
請先依照[審核新的儲存庫](#審核新的儲存庫)中的順序處理；版本 42 到 44 的順序見下方。使用的 PostgreSQL 不是內附的那一個時，每次升級前請先備份
資料庫（`pg_dump`，見[備份與還原](#備份與還原)），因為 `make up` 不會 dump 它。

| 版本 | 加入的內容                                             |
| ---- | ------------------------------------------------------ |
| 8    | Card 匯入來源的 GitHub issue。                         |
| 9    | Card 與其 GitHub issue 的同步狀態。                    |
| 10   | 交給 card 持有者的 pick token 的 hash。                |
| 11   | Card 的分支所疊在其上的 card。                         |
| 12   | Card 所相依的 card。                                   |
| 13   | Coordinator 的執行報告。                               |
| 14   | 儲存庫的規則來源，以及是否在其上找到 `.cardout.yaml`。 |
| 15   | Workspace；每個儲存庫移入 `default`。                  |
| 16   | Workspace 的成員。                                     |
| 17   | PostgreSQL 上的 row-level security（SQLite 無變化）。  |
| 18   | 每個帳號與成員的 GitHub user id。                      |
| 19   | 儲存庫授權。                                           |
| 20   | Agent token。                                          |
| 21   | 隨 `repo_sync` 送來的家目錄預設規則。                  |
| 22   | Epic 與 story 的目標驗收。                             |
| 23   | 規則紀錄中 agent 旁的成員。                            |
| 24   | 方案。                                                 |
| 25   | 每個 workspace 連結的 GitHub App installation。        |
| 40   | 所有登入過的人、他們是否停用，以及管理員的 user id。   |
| 41   | CardOut 管理員是否核准了每個儲存庫；既有的都是已核准。 |
| 42   | Card 自己在各步驟的 agent、model 與 skill。            |
| 43   | 儲存庫的 GitHub issue 同步模式；既有的為 `linked`。    |
| 44   | 哪些 card 正在等待建立 GitHub issue。                  |

```sh
bin/cardout migrate down-to 7
```

**升級到版本 42，以及退回。** 版本 42 加入了[步驟](repo-rules.zh-TW.md#步驟)。舊版本不認得 `agents.steps`，會拒絕含有它的
檔案，所以請先升級每一台會讀這個檔案的伺服器，再到儲存庫的 `.cardout.yaml` 或 home 檔案設定步驟。要退回版本 42 之前的
版本時，也要依照下方版本 43 的順序：

1. 這個版本仍在運作時，把 `agents.steps` 從每個儲存庫的 `.cardout.yaml` 與每個 home 檔案中移除。只要其中一處還留著，
   舊版本的每次 `repo_sync` 都會失敗。
2. 對每個儲存庫執行一次 `repo_sync`，讓伺服器存下不含它的規則與 home 全域預設。
3. 停止伺服器，用這個版本的執行檔執行 `cardout migrate down-to 41`。這會刪除 card 自己的步驟設定。
4. 啟動舊版本。這個版本匯出的 board 檔案，只要其中有 card 帶有步驟設定，或有儲存庫帶有規則，舊版本就會拒絕匯入；請改用
   舊版本重新匯出。

**升級到版本 43 或 44，以及退回。** 這兩個版本加入了 [GitHub issue 同步模式](repo-rules.zh-TW.md#github-issue-同步)。舊版本
不認得 `github.issue_sync`，會拒絕含有它的檔案，所以請先升級每一台會讀這個檔案的伺服器，再設定這個鍵。要退回版本 43 之前的
版本時：

1. 這個版本仍在運作時，把 `github` 從每個儲存庫的 `.cardout.yaml` 與每個 home 檔案中移除。只要其中一處還留著，舊版本的每次
   `repo_sync` 都會失敗。
2. 對每個儲存庫執行一次 `repo_sync`，讓伺服器存下不含它的規則與 home 全域預設。這會讓每個儲存庫回到 `linked`，也就是舊版本
   唯一的模式：等待 issue 的 card 不會有 issue，儲存庫為 `off` 期間發生的事也不會送出。
3. 停止伺服器，用這個版本的執行檔執行 `cardout migrate down-to 42`；要退回更舊的版本時，請一併依照它的順序，再降到更低的
   版本。對步驟 2 沒有處理到的儲存庫，它的效果相同：等待中的 card 不會有 issue，`off` 期間發生的事也會略過。已經建立的
   issue 仍與 card 保持連結。
4. 啟動舊版本。這個版本匯出的 board 檔案，只要其中有儲存庫帶有規則，舊版本就會拒絕匯入；請改用舊版本重新匯出。

### 非 superuser 的 role

在 PostgreSQL 上，CardOut 以 row-level security 隔開各個 workspace（見 [Workspace](#workspace)）。它的 migration
以 `FORCE ROW LEVEL SECURITY` 開啟這些 policy，所以 policy 也約束擁有資料表的 role，也就是 CardOut 連線用的 role。
但 PostgreSQL 永遠不會對 superuser 或具 `BYPASSRLS` 的 role 套用它們。因此 CardOut 需要一個這樣的 role：

- 可以登入，且既不是 `SUPERUSER` 也沒有 `BYPASSRLS`；
- 擁有資料庫，才能在它的 `public` schema 中建立資料表：伺服器啟動時以 `CARDOUT_DB_DSN` 中的 role 建立並升級資料表，
  因此也擁有它們。

在 service 模式下，伺服器在 migrate 任何東西之前檢查這個 role；policy 約束不了它，或無法判斷時，就拒絕啟動。
`CARDOUT_ALLOW_RLS_BYPASS=1` 會記錄警告後照常啟動；`0` 或未設定則拒絕，其他值在任何模式下都會讓伺服器停止。其他模式只記錄警告。

**使用 Compose 時**，這個 role 會自動建立。`postgres` service 設定新的 `pg-data-19` volume 時，會以
`CARDOUT_APP_DB_PASSWORD` 中的密碼建立 `cardout_app`，並把資料庫 `cardout` 交給它。請以它連線：

```sh
CARDOUT_APP_DB_PASSWORD=<app password>
CARDOUT_DB_DSN=postgres://cardout_app:<app password>@postgres:5432/cardout?sslmode=disable
```

請選一個在 URL 中不需跳脫的密碼，例如以 `openssl rand -hex 24` 產生。它沒有預設值；未設定或仍是 `change-me` 時，
`make up` 會拒絕啟動，volume 已經存在時也一樣。只有 `postgres` 容器會取得這個變數；CardOut 從 DSN 取得密碼。管理者
`cardout`（`POSTGRES_PASSWORD`）是 superuser：請留作 `psql` 與備份之用。`make up` 也會拒絕以它執行 service 模式，除非設定
`CARDOUT_ALLOW_RLS_BYPASS=1`。

Volume 只設定一次，所以之後在 `.env` 更改密碼時，資料庫中的也要一併更改：

```sh
deploy/compose.sh dc --profile pg exec postgres psql -U cardout -d postgres -c '\password cardout_app'
```

**使用你自己的 PostgreSQL 時**，以 superuser 建立這個 role 與屬於它的空資料庫，並在 `CARDOUT_DB_DSN` 中指定兩者：

```sql
CREATE ROLE cardout_app LOGIN PASSWORD '<app password>' NOSUPERUSER NOBYPASSRLS;
CREATE DATABASE cardout OWNER cardout_app;
```

要檢查一個 role，`SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = 'cardout_app'` 兩欄都是 `f`。

### 備份與還原

備份就是整個資料庫：card、activity、rules、member 與 grant，也包含 [`cardout export`](#compose) 不會匯出的 agent
token、登入 session、加密保存的 repository token 與 workspace 金鑰。請像保管 `CARDOUT_SECRET` 一樣保管備份，也要保留
那份 secret：備份中加密的 token 只能用寫入它的伺服器的 secret（或 `CARDOUT_SECRET_PREVIOUS` 中的前一把）打開。請把 secret
放在這台 host 之外，並與備份分開：同時擁有兩者的人就擁有那些 token，而只放在 host 上的 secret 會隨 host 一起遺失。

使用 Compose 時，SQLite 與內附的 PostgreSQL 都用 `make backup` 與 `make restore`（見[使用 Compose](#使用-compose)），並
排程執行（見[每晚備份](../deploy/README.zh-TW.md#compose-部署的每晚備份)）。

**SQLite。** 映像檔裡沒有 `sqlite3`，因此由 `cardout` 執行檔處理，`CARDOUT_DB_DRIVER` 與 `CARDOUT_DB_DSN` 與伺服器相同：

```sh
cardout backup --file cardout-backup.db      # serve 運作中也能安全執行
cardout restore --file cardout-backup.db     # 先停止 serve
cardout snapshot --dir snapshots --keep 5    # 帶時間戳記的備份，只保留最新 5 份
```

- `cardout backup --file <path>` 以 `VACUUM INTO` 複製資料庫，只用一個讀取 transaction，因此伺服器寫入時也能執行，
  也不需要 leader lock。它先在 `<path>` 旁寫暫存檔，以 `PRAGMA integrity_check` 檢查通過後才放到 `<path>`，權限
  `0600`。`<path>` 已存在時會拒絕。`--file -` 把備份寫到 stdout，會先暫存在資料庫旁邊。
- `cardout restore --file <path>` 不等待地取得 leader lock，因此伺服器運作中會拒絕：
  `the server holds the database lock; stop it before restore`。它只讀取備份一次，複製到資料庫旁的暫存檔，
  再檢查這份要換上的副本（`PRAGMA integrity_check`、有 CardOut schema、資料表版本不比執行檔新），
  把要被取代的資料庫備份成 `<db>.pre-restore-<time>`，刪除該資料庫的 `-wal` 與 `-shm` 檔，再把備份換上。
  `--file -` 從 stdin 讀取備份。資料表版本較舊的備份會在下次 `cardout serve` 時升級。
  要撤銷一次還原，用同樣方式還原那份 `.pre-restore-` 檔即可。
- `cardout restore --file <path> --replace-damaged` 用於已損壞的 SQLite 資料庫：一般的 `restore` 無法為它做備份，因此會
  拒絕取代它。資料庫正常時請不要加這個旗標，才會留下檢查過的備份。它同樣會檢查備份檔並取得 leader lock，但完全不開啟舊
  資料庫，只把它的檔案移到 `<db>.pre-restore-<time>.damaged`，`-wal`、`-shm` 與 `-journal` 若存在也用同樣的名稱，並記錄
  這些路徑。請把這些檔案放在一起；`sqlite3` 的 `.recover` 或許還能讀出部分資料。某個步驟失敗時會全部復原。若指令中途被
  強制終止，資料庫可能不在原位，也可能還在原位但少了 `-wal`：啟動伺服器前請先重新執行同一個指令，否則 `cardout serve` 會
  建立一個空的資料庫，或在不完整的資料庫上執行。此時舊檔案可能帶有兩個不同的 `.damaged` 時間。SQLite 會忽略名稱不相符的
  `-wal` 而不回報錯誤，因此開啟舊資料庫或執行 `.recover` 之前，請先把它的 `-wal`、`-shm` 與 `-journal` 改名為主檔名稱加上
  該字尾。若 `<db>` 是 symlink，移動的是連結本身，它指向的檔案留在原處。PostgreSQL 會像拒絕
  `restore` 一樣拒絕這個旗標。
- `cardout snapshot` 在 `--dir`（預設為資料庫旁的 `snapshots`，以 `0700` 建立）寫入 `cardout-<UTC time>.db`，並只保留
  該目錄中最新的 `--keep` 份（預設 5）。還沒有資料庫時不做任何事。

**你自己的 PostgreSQL。** 請使用 PostgreSQL 本身的工具；`cardout backup`、`restore` 與 `snapshot` 會拒絕 `postgres`
driver，`make backup` 與 `make restore` 會拒絕位於其他 host 的資料庫。`pg_dump` 在伺服器運作中也能取得一致的副本：

```sh
(umask 077; pg_dump -Fc --enable-row-security -d "$CARDOUT_DB_DSN" -f cardout.dump)
```

`--enable-row-security` 讓 `pg_dump` 能以受 policy 約束的 role 執行（見[非 superuser 的 role](#非-superuser-的-role)）。
少了它，`pg_dump` 會以 `query would be affected by row-level security policy` 停止。`pg_dump` 不設定 workspace，
所以 dump 仍包含每個 workspace 的資料列。

還原前先停止所有 CardOut 伺服器，再以伺服器連線用的使用者還原到資料庫，讓資料表維持原本的擁有者，workspace 之間的
row-level security 也繼續生效：

```sh
pg_restore --clean --if-exists --no-owner -d "$CARDOUT_DB_DSN" cardout.dump
```

#### 使用 Compose

```sh
make backup FILE="$HOME/cardout-backup.dump"     # CardOut 運作中即可執行；SQLite 慣用 .db
make restore FILE="$HOME/cardout-backup.dump"
```

`make backup` 以 `0600` 權限寫出 `FILE`，而且完整之後才會出現。在 PostgreSQL 上它是 `pg_dump -Fc` 的 archive，從頭到尾讀回
一次才算數；`postgres` service 必須在執行，空的資料庫不會產生備份。請把備份放在 repository
之外。`.dockerignore` 會把 `cardout-data/`、所有 `*.dump` 與根目錄的 `*.db` 排除在映像建置之外，但使用其他名稱的備份，或其他
目錄中的 `.db`，會在下一次 `make up` 時隨 build context 送給 Docker。

以下情況會拒絕：

- `FILE` 已經存在；
- 目錄可由 group 或其他人寫入，或屬於其他使用者。以 umask `002` 建立的 checkout 就是前者：請執行 `chmod go-w .`，或把
  `FILE` 指定到其他目錄；
- `CARDOUT_DB_DSN` 位於其他 host，或在內附的 PostgreSQL 中使用 `cardout` 以外的資料庫名稱。

`make backup`、`make up`、`make rollback`、`make restore` 與 `put-back`（見下文）彼此互斥。備份最多等待 15 分鐘；其他的會立刻
停止，並說明 `nothing was changed`。

**還原 SQLite。** `make restore` 會停止兩個顏色、還原，再啟動原本在服務的顏色。被取代的資料庫留在 volume 中，名為
`cardout.db.pre-restore-<time>`。在新的 host 上請先執行一次 `make up`：還原是在它建置的映像檔中執行的。

volume 中的資料庫已損壞時，`make restore FILE=cardout-backup.db REPLACE_DAMAGED=1` 會傳入 `--replace-damaged`，舊檔案留在
volume 中，名為 `cardout.db.pre-restore-<time>.damaged`。若失敗或被中斷，兩個顏色都會保持停止：請先重新執行，再執行
`make up`。若原本沒有顏色在執行（例如因資料庫損壞而不斷重啟），還原後不會啟動任何顏色；輸出會說明這一點，請執行 `make up`
啟動。

**還原 PostgreSQL。** `make restore` 只會填入空的資料庫 `cardout`，從不刪除或覆寫資料庫：其中有任何東西時，它不做任何變更，
並印出把它改名保留的指令。`postgres` 沒在執行時它會啟動它，先檢查整份 dump，再於單一 transaction 中還原，身分是
`CARDOUT_DB_DSN` 中的 role，還原後的一切都歸它所有。

在新的 host 與新的 volume 上，資料庫本來就是空的。Checkout 寫出 dump 的版本或更新的版本，放回含有相同 `CARDOUT_SECRET`
的 `.env`，再執行：

```sh
make restore FILE="$HOME/cardout-backup.dump"
make up
```

資料庫正在使用時，先執行一次 `make restore`，再執行它印出的指令，看起來像這樣：

```sh
deploy/compose.sh dc --profile green stop cardout-blue cardout-green
deploy/compose.sh dc --profile pg exec -T postgres psql -U cardout -d postgres \
  -v ON_ERROR_STOP=1 -c 'ALTER DATABASE cardout RENAME TO cardout_aside_<date>_<time>' </dev/null
deploy/compose.sh dc --profile pg exec -T postgres createdb -U cardout -O cardout_app cardout </dev/null
make restore FILE="$HOME/cardout-backup.dump"
make up
```

其中任何一個失敗時，`put-back` 會把舊資料庫的名稱改回來：

```sh
deploy/compose.sh put-back cardout_aside_<date>_<time>
```

`put-back` 只會刪除空的 `cardout`，已還原的會拒絕。還原成功之後要退回，請以同樣的 `stop` 與 `ALTER DATABASE` 指令把還原出的
資料庫改成另一個新名稱，再執行 `put-back`。

保留下來的資料庫會一直存在，直到你刪除它，占用的磁碟空間與使用中的相當；沒有任何步驟會檢查空間是否放得下兩份。以下列出
它們，並刪除不再需要的：

```sh
deploy/compose.sh dc --profile pg exec -T postgres psql -U cardout -d postgres -l </dev/null
deploy/compose.sh dc --profile pg exec -T postgres dropdb -U cardout cardout_aside_<date>_<time> </dev/null
```

**資料遺失之後，先停止每晚備份**，執行 `sudo systemctl disable --now cardout-backup.timer`。CardOut 一旦在新的、幾乎空白的
資料庫上執行，每晚的備份都是有效的，並會擠掉一份較舊的，直到完好的備份一份也不剩。還原之後再重新啟用。

**升級之前。** `make up` 在建置之後、新版本 migrate 資料庫之前保存它；做不到時就停止，並保留執行中的版本：

| 資料庫                | 副本                                                                                   |
| --------------------- | -------------------------------------------------------------------------------------- |
| SQLite                | `cardout-data` volume 中的 `/data/snapshots/cardout-<UTC time>.db`。                   |
| 內附的 PostgreSQL     | Host 上 `CARDOUT_SNAPSHOT_DIR` 中的 `cardout-<UTC time>-schema<N>.dump`，權限 `0600`。 |
| 其他地方的 PostgreSQL | 沒有。每次升級之前請自行執行 `pg_dump`。                                               |

保留最新的 `CARDOUT_SNAPSHOT_KEEP` 份（預設 5）。在 PostgreSQL 上，CardOut 停止時也會保存；只有還沒有資料表的資料庫不會。
這些副本與資料在同一台 host 上，所以不能取代備份。使用其他地方的 PostgreSQL 時，只有在有顏色執行中時，`make up` 才會警告它不保存
副本；CardOut 停止時，它會直接 migrate 資料庫，不給任何警告。

`CARDOUT_SNAPSHOT_DIR` 預設為 `./cardout-data/snapshots`，由 `make up` 建立，只有你能存取。自行指定的目錄必須屬於你，且不得讓
group 或其他人寫入（`chmod 700`）。不論目錄在哪裡，其中的 dump 都會依檔名排除在映像建置之外。

PostgreSQL 的 dump 依上文以 `make restore FILE=<dump>` 還原。SQLite 的 snapshot 要先從 volume 複製出來：

```sh
(umask 077; deploy/compose.sh dc run --rm --no-deps -T --entrypoint cat cardout-blue \
  /data/snapshots/<name>.db > snapshot.db)
make restore FILE=snapshot.db
```

## 團隊 service 模式

一台 [service 模式](#service-模式)的伺服器可以容納多個團隊。每個團隊在一個 workspace 中工作：有自己的儲存庫與 card、
自己的成員與他們的 agent token，與其他 workspace 互相隔離。從未建立第二個 workspace 的伺服器，會像以前一樣只供它的
擁有者使用（見[從單一擁有者的伺服器升級](#從單一擁有者的伺服器升級)）。各部分如何搭配，見
[架構](architecture.zh-TW.md#workspace)。

| 部分                                    | 是什麼                                                                  |
| --------------------------------------- | ----------------------------------------------------------------------- |
| [Workspace](#workspace)                 | 收納儲存庫與 card；`default` 一定存在，更多 workspace 需要 PostgreSQL。 |
| [角色](#成員)                           | 每個 workspace 中的 `owner`、`admin`、`member` 或 `viewer`。            |
| [授權](#授權)                           | 給 member 與 viewer 的單一儲存庫 `read` 或 `write` 權限。               |
| [Agent token](#agent-token)             | 每位成員自己的 bearer token，用於某一個 workspace 的 MCP 與 API。       |
| [OAuth 登入](#以-oauth-登入的用戶端)    | Claude Code 從瀏覽器登入；同意頁面選擇 workspace、儲存庫與權限。        |
| [方案與 rate limit](#方案與-rate-limit) | 儲存庫、成員與 card 數量的上限；每分鐘請求數。                          |
| [執行](agents.zh-TW.md#多個儲存庫)      | 一次 agent 執行可處理 token 所屬 workspace 中多個儲存庫的 card。        |
| [GitHub App][app]                       | Workspace 以它自己的 App installation 讀取儲存庫。                      |
| [公開頁面](#公開模式)                   | 公開儲存庫的頁面位於 `/w/<slug>/r/<HASH>`。                             |

[app]: #以-github-app-取代個人-token

### 設定團隊

1. 以 [GitHub 登入](#service-模式下的登入)在 PostgreSQL 上執行 service 模式（見[儲存](#儲存)），並使用擁有自身資料表、
   不是 superuser 的 role，row-level security 才會生效（見[非 superuser 的 role](#非-superuser-的-role) 與
   [上線 production 前檢查清單](#上線-production-前檢查清單)）。
2. 在 `CARDOUT_ADMINS` 指定 CardOut 管理員，並以 `CARDOUT_WORKSPACES_PER_USER` 決定誰可以建立 workspace。為 `0`（service
   模式的預設值）時，只有列出的管理員可以建立，也只有擁有者、管理員與你加入的成員可以登入。大於 `0` 時，任何 GitHub
   帳號都可以登入並建立一個 `free` 方案的 workspace。先把自架 git 的 host 加入 `CARDOUT_GIT_HOSTS`（見
   [Workspace](#workspace) 與[方案與 rate limit](#方案與-rate-limit)）。
3. 已登入的帳號以 `POST /api/v1/workspaces`（見 [API](api.zh-TW.md#workspace)）建立 workspace，並成為它的 owner；看板沒有
   這個功能。需要時由 CardOut 管理員把它換到更大的方案。它的新儲存庫會等待 CardOut 管理員，除非設定
   `CARDOUT_REPO_REVIEW=0`（見[審核新的儲存庫](#審核新的儲存庫)）。
4. 它的 owner 與 admin 註冊儲存庫，在 **Repo setup → Members** 以 GitHub login 加入成員，並在 **Repo setup → Access**
   把儲存庫授權給 member 與 viewer（見[網頁看板](board.zh-TW.md)）。設定了 GitHub App 時，他們在
   **Repo setup → Members → GitHub App** 連結它的 installation，workspace 便不需任何人的個人 token 就能讀取儲存庫（見
   [以 GitHub App 取代個人 token](#以-github-app-取代個人-token)）。
5. 每位成員連接自己的 agent：`claude mcp add --transport http cardout <公開 URL>/mcp`，再於 Claude Code 執行 `/mcp`
   登入，並選擇 workspace、儲存庫與權限（見[以 OAuth 登入的用戶端](#以-oauth-登入的用戶端)）；或使用看板 **Tokens**
   分頁建立的 agent token，以 `Authorization: Bearer` 送出。
6. 之後 agent 處理該 workspace 的 card，一次執行可處理一個或多個儲存庫，各自在 `~/.config/cardout/repos.yaml` 記錄的
   本機 clone 中進行（見 [Agent](agents.zh-TW.md#多個儲存庫) 與[本機 clone](agents.zh-TW.md#本機-clone)）。

### 從單一擁有者的伺服器升級

升級方式與任何版本相同（見[儲存](#儲存)）：備份資料庫、停止舊伺服器、啟動新的執行檔或映像檔；`cardout serve` 啟動時
會把 migration 執行到目前的資料表版本。只要 `default` 是唯一的 workspace，看板就照舊運作：

- 每個儲存庫與 card 都移入 `default` workspace。Card key、儲存庫 hash、分支、commit trailer 與 pull request 都維持
  原樣，merge check 也是。
- `default` 使用 `unlimited` 方案，所以升級後的伺服器不會超過任何上限。
- 擁有者（`CARDOUT_OWNER`）是 `default` 的 owner，登入方式不變；`CARDOUT_TOKEN` 仍可存取一切、在 `default` 中工作，
  並以擁有者的身分寫入。只要 `default` 是唯一的 workspace，看板就不顯示 workspace 切換器，網址也不變。
- Agent 照常工作：只指定單一 `repo` 的 skill 與以前一樣可用，屬於 `default` 的 `/api/v1/...` 路由也是。重新安裝 skill
  才能一次執行多個儲存庫（見 [MCP](mcp.zh-TW.md#skill-版本)）。
- 版本 20 之前發出的 OAuth access token 是 session；它們隨升級結束，agent 需以 `/mcp` 重新登入。owner email 之前
  （版本 5）的 session 也會結束。
- Rate limit 預設開啟（每個憑證每分鐘 600 個請求）；負載重的 script 請調高 `CARDOUT_RATE_LIMIT_TOKEN`，或設為 `0`。
  在 service 模式以外，被視為本機的用戶端從不受限。
- 儲存庫照舊以自己的 token 或連結的登入讀取，不需要 GitHub App。只有帳號是該儲存庫所屬 workspace 的成員，或 `default`
  沒有成員時，才會借用它的登入；把成員加入 `default` 之後，連結到非成員登入的私有儲存庫，請給它自己的 token，或連結
  GitHub App installation。
- Standalone 與公開模式不變：伺服器放行的每個人都是 `default` 的 owner。

建立第二個 workspace 或加入成員之前，請先檢查[設定團隊](#設定團隊)中的項目：使用非 superuser role 的 PostgreSQL、
`github.com` 以外的 host 要加入 `CARDOUT_GIT_HOSTS`，以及以 `CARDOUT_WORKSPACES_PER_USER` 決定誰可以登入。在 SQLite
上伺服器維持單一 workspace，但擁有者仍可把成員加入 `default` 並授權儲存庫給他們。

要回復，請停止伺服器，再執行較舊版本所需的 `cardout migrate down-to <version>`（見[儲存](#儲存)中的表格）；
`down-to 14` 會完全移除 workspace。往下降會刪除每個版本加入的內容，所以請在 workspace 有你想保留的成員、授權或
agent token 之前進行。

## Workspace

Workspace 收納儲存庫，供一個團隊或組織使用。每台伺服器都有 `default` workspace，workspace 出現之前的儲存庫，以及
註冊時未指定其他 workspace 的儲存庫，都屬於它。已登入的 GitHub 帳號可用 `POST /api/v1/workspaces` 建立更多
workspace（見 [API](api.zh-TW.md#workspace)）並成為 owner；看板接著會顯示 workspace 切換器，網址帶上目前的
workspace（`#/w/<slug>/board`）。只有 `default` 的伺服器不顯示切換器，網址也不變。

多個 workspace 需要 PostgreSQL：在 SQLite 上建立會回 `conflict`。以下兩個設定與其他設定一樣，從環境變數或 `.env` 讀取：

| 設定                          | 值                                                                      |
| ----------------------------- | ----------------------------------------------------------------------- |
| `CARDOUT_WORKSPACES_PER_USER` | 每個帳號最多擁有幾個 workspace；service 模式預設 `0`，其他模式 `3`。    |
|                               | `0` 時只有列在 `CARDOUT_ADMINS` 的 login 可以建立。                     |
| `CARDOUT_GIT_HOSTS`           | 以逗號分隔、workspace 共用時儲存庫 URL 可用的 host；預設 `github.com`。 |

伺服器有多個 workspace 時，以及在 `default` 以外註冊儲存庫時，儲存庫 URL（來自看板、API 或 `repo_register`）必須是
`CARDOUT_GIT_HOSTS` 其中之一；其他 host 會在伺服器讀取任何內容之前回 `invalid`，並列出允許的 host。workspace 匯入也受同樣的 host 限制；
`default` 以外、host 不被允許的儲存庫（例如在匯入檢查 host 之前匯入的），伺服器不會讀取，而是以該原因標為無法讀取。這可避免某個
workspace 的成員讓伺服器連到他任選的 host；位於私有網路的 host 另外也會被拒絕（見
[伺服器如何讀取你的程式碼](#伺服器如何讀取你的程式碼)）。只有 `default` 的伺服器沿用原本的 URL 規則，自架的 git 伺服器照常可用；
建立第二個 workspace 之前，請先把它的 host 加入 `CARDOUT_GIT_HOSTS`。翻閱 GitHub API 的分頁時，只會跟隨 API
本身 host 上的連結。

每個請求只在一個 workspace 中運作：看板的請求由網址（`/api/v1/w/<slug>/...`）決定，agent token（包括 OAuth access
token）的請求在 token 自己的 workspace，bearer token 的請求，以及 service 模式以外所有 agent 的請求，都在 `default`。
在 PostgreSQL 上，版本 17 為儲存庫、card、活動紀錄、規則、規則紀錄與執行報告加上 row-level security：
每個請求的交易都會設定 `app.workspace_id`，PostgreSQL 便會隱藏其他 workspace 的資料列，即使查詢忘了過濾也一樣。
merge check 與 issue sync 會列出所有 workspace 的儲存庫，再在各自的 workspace 中處理每一個。superuser 或具
`BYPASSRLS` 的 role 會略過這些 policy，所以 service 模式會拒絕以它啟動：請給 CardOut 一個擁有自身資料表的專用 role，
見[非 superuser 的 role](#非-superuser-的-role)。
SQLite 沒有 row-level security，也只有 `default`。

版本 16 加入 workspace 的成員；`down-to 15` 會刪除它們，請只在建立 workspace 之前這麼做。`down-to 16` 會移除
row-level security。

### 成員

每個 workspace 都有成員，各自是 `owner`、`admin`、`member` 或 `viewer`。它的 owner 與 admin 以 GitHub login 加入成員
（見 [API](api.zh-TW.md#成員)）：伺服器向 GitHub 查出該帳號的數字 user id 並保存，成員下次登入就看得到該 workspace，
不需要接受的步驟。成員以這個 id 識別，而不是 login：改名的帳號仍是同一位成員，註冊別人放棄的 login 的人也不會因此成為
成員。顯示的 login 會隨每次登入更新。Workspace 永遠保留一位 owner，admin 可以管理 owner 以外的所有人。被移除的成員
對該 workspace 的下一個請求會回 `not_found`，他開啟中的事件串流也會結束。

在 service 模式以外，伺服器放行的每個人都是 `default` 的 owner，與先前相同；在 service 模式下，`default` 與其他
workspace 一樣有自己的成員，而擁有者（`CARDOUT_OWNER`）永遠是它的 owner 之一。

版本 18 保存每個帳號與成員的 GitHub user id。在它之前加入的成員，會在其 login 下次登入時取得 id，除非該 login 在這之間
已以另一個帳號登入過。`down-to 17` 會刪除這些 id；若某個 workspace 有兩位同 login 的成員（一位改名、一位新的），它會失敗。

### 授權

owner 與 admin 看得到 workspace 中的每個儲存庫。`member` 或 `viewer` 只看得到 owner 或 admin 授權給他的儲存庫，每筆為 `read`
或 `write`（見 [API](api.zh-TW.md#授權)）；viewer 只能讀。其他儲存庫不會出現在他的清單、搜尋、數量、匯出與串流中，直接存取回
`not_found`。每個請求都會重新讀取授權，所以撤銷後下一個請求就生效。事件串流依 workspace 分開，並依 workspace 與成員設定上限，
一個 workspace 的串流既收不到、也擠不掉其他 workspace 的串流。

版本 19 新增授權；`down-to 18` 會刪除它們。

### Agent token

每位成員在看板的 **Tokens** 分頁建立自己的 agent token（見 [API](api.zh-TW.md#agent-token)）：名稱、唯讀或讀寫、
他能存取的全部儲存庫或其中幾個，以及 1 到 365 天的效期（預設 90 天）。Token 只顯示一次；伺服器只保存它的 SHA-256，
以 constant-time 比對，並記錄最後使用時間。每個請求它最多只能存取成員當下能存取的範圍，所以撤銷授權、降級或移除成員
（同時撤銷他的 token）都立即生效，它的寫入也會在 agent 旁記錄成員。Agent token 是獨立的一種憑證：它不是看板 session，
session 的值也不能當 bearer 憑證。

版本 20 新增 agent token；`down-to 19` 會刪除它們，並使之後發出的 OAuth access token 失效。

### 目標驗收

版本 22 為 epic 與 story 加入[目標驗收](cards.zh-TW.md#目標驗收)。底下 card 全部結束且至少一張 merged 的 epic 或 story，
以前顯示為 `merged`；升級時會把它存成 `merged`，所以它維持 merged，不會再被驗收一次。`down-to 21` 會刪除所有儲存的
驗收結果：每個 epic 與 story 回到和以前一樣，由底下的 card 推導狀態。

### 方案與 rate limit

每個 workspace 都有一個方案，限制它的儲存庫、成員與 card 數量（見 [API](api.zh-TW.md#方案)）：新 workspace 使用
`free`（3 個儲存庫、1 位成員、1,000 張 card），`default` 使用 `unlimited`。版本 24 加入方案；`down-to 23` 會移除它們。
CardOut 管理員可以定義更多方案並更換 workspace 的方案；請求則依每分鐘次數限制。以下設定從環境變數或 `.env` 讀取：

| 設定                           | 值                                                                                  |
| ------------------------------ | ----------------------------------------------------------------------------------- |
| `CARDOUT_ADMINS`               | 以逗號分隔的 [CardOut 管理員](#cardout-管理員) GitHub login；未設定時，服務模式為   |
|                                | 伺服器的擁有者，本機模式則沒有管理員。審核新儲存庫時（service 模式預設）必填。      |
| `CARDOUT_GRACE_DAYS`           | 超出方案的 workspace 在變成唯讀前仍可寫入的天數；預設 `14`，`0` 表示沒有寬限期。    |
| `CARDOUT_RATE_LIMIT_TOKEN`     | 每個憑證（agent token、bearer token 或 session 的帳號）每分鐘的請求數；預設 `600`。 |
| `CARDOUT_RATE_LIMIT_WORKSPACE` | service 模式下每個 workspace 每分鐘的請求數；預設 `3000`。                          |
| `CARDOUT_RATE_LIMIT_IP`        | 每個未帶憑證的位址每分鐘的請求數；預設 `120`。                                      |

設為 `0` 關閉該項限制。每項限制都是在一分鐘內平均補充的 bucket，保存在伺服器記憶體中；超過時回 `429` 並帶
`Retry-After`。service 模式下，因缺少或錯誤的憑證而回 `401` 的請求也計入其位址，因此猜 token 會在位址額度用完後
得到 `429`。IPv6 位址與同一個 `/64` 的其他位址共用一份額度。開始 GitHub 登入（`/auth/github/login`）限制更緊：在這份額度內
每個位址每分鐘 20 次，且每個位址最多保留 4 個進行中的登入（先丟掉自己最舊的），因此不斷開始登入的用戶端不會擠掉別人的登入。probe 與看板本身的檔案一律不受限制；在 service 模式以外，
本機用戶端也不受限制：loopback 是擁有者時（見[公開模式](#公開模式)），不是請求公開 URL 的 host、且沒有帶 forwarding
header 的 loopback peer。在受信任的 proxy（`--trusted-proxy`）之後，位址取 proxy 加在 `X-Forwarded-For` 的最後一個。
管理員路由只接受在看板上登入的管理員，不接受 bearer 或 agent token，每次管理員操作都寫入稽核紀錄（見[稽核紀錄](api.zh-TW.md#稽核紀錄)）。

### CardOut 管理員

CardOut 管理員照管整個伺服器：它的[方案](#方案與-rate-limit)，以及在 service 模式下的使用者、儲存庫與 workspace；他們
透過管理員 API 讀取這些資料、停用使用者並[審核新的儲存庫](#審核新的儲存庫)（見 [API](api.zh-TW.md#cardout-管理員)）。管理員是 `CARDOUT_ADMINS` 中的
GitHub login，未設定時為伺服器的擁有者；設定後，擁有者只有列在其中才是管理員。

在 service 模式下，列出的管理員一律可以登入，不屬於任何 workspace 也行；`CARDOUT_WORKSPACES_PER_USER` 為 `0` 時他們仍可
建立 workspace，擁有者則只有列在其中才可以。管理員身分不給予任何 workspace 的存取權：
它的儲存庫與 card 仍只屬於它的成員。

login 可以改名後被他人取走，所以每個列出的 login 會釘選到一個 GitHub user id，存在資料庫中；只有那位使用者是管理員，
不論他之後叫什麼。伺服器在第一次列出該 login 的啟動時向 GitHub 詢問 id，並記錄 `admin pinned to a GitHub user id`，
含 `login`、`user` id 與它的 `source`：

- **GitHub 沒有這個帳號：** 沒有人因這個 login 成為管理員，伺服器記錄警告，之後的啟動會再詢問。
- **GitHub 在 5 秒內沒有回應，或拒絕回應（rate limit）：** 沒有人因這個 login 成為管理員，以它登入也不會，伺服器記錄
  一筆指名該 login 的錯誤，之後的啟動會再詢問。這裡以該 login 儲存的帳號不會代替 GitHub 的回答：它可能已經改名，login
  也已被他人取走。
- **企業的 managed user**（`name_shortcode`）：GitHub 可能隱藏這個帳號，伺服器分不出是被隱藏還是打錯。GitHub 顯示沒有
  這個帳號或沒有回應時，釘選這裡以該 login 儲存的帳號，沒有時則釘選第一個以它登入的帳號。請確認 shortcode 正確（只有
  你的企業能持有它），並把該行日誌的 `user` id 與本人的核對：打錯的 login 會釘選到第一個以它登入的人。

把 login 從清單移除後，下次啟動會刪除它的釘選，他便不再是管理員。

#### 停用使用者

停用使用者會立刻把他擋在整個伺服器之外，包括每個 workspace：

- 他的 session 結束，再次登入會回到登入頁，並說明帳號已停用。
- 他的 agent token（包括 OAuth access token）回 `401`，他開啟中的事件串流與 `card_wait` 呼叫也會結束。
- 借用他 GitHub 登入的儲存庫改為不帶 token 讀取。公開的照常運作，私有的變成無法讀取，直到它的 workspace 為它設定自己的
  token、連結 GitHub App installation，或以另一位成員的登入取代他的。不帶 token 的讀取由整個伺服器共用一份 GitHub
  rate limit（每個位址每小時 60 個請求），所以請優先使用 GitHub App 或儲存庫自己的 token，不要讓多個儲存庫沒有 token。

不會刪除任何資料：恢復使用者後，他的 token 與借出的登入都會回來，他再次登入即可取得新的 session。忘記 GitHub token 或在
GitHub 上改名都繞不過停用，因為使用者以 GitHub user id 識別。他仍是各 workspace 的成員，包括只有他一位 owner 的
workspace，那個 workspace 便暫時沒有可用的 owner；停用前，單一使用者的資料會列出這些 workspace 與借用他登入的儲存庫。
伺服器本身的 bearer token（`CARDOUT_TOKEN`）不屬於任何使用者，照常運作。

管理員與伺服器的擁有者不能被停用：請先把管理員從 `CARDOUT_ADMINS` 移除。擁有者登入過一次之前，任何人都不能被停用，因為
伺服器還不知道擁有者是誰。登出使用者的所有裝置只會結束他的 session。

版本 40 加入使用者與釘選的 id，並列出在它之前就有帳號或 agent token 的所有人；`down-to 39` 會移除它們，連同所有停用紀錄。

#### 審核新的儲存庫

在 service 模式下，每個新的儲存庫先等 CardOut 管理員核准，伺服器才會開始處理它。`CARDOUT_REPO_REVIEW` 從環境變數或 `.env`
讀取，在該模式下為 `1`，除非你設為 `0`；其他的值會讓伺服器在啟動時停止。在 service 模式以外審核是關閉的，設為 `1` 會記錄
警告，因為那裡沒有可以核准的管理面板。

必須有人能核准，所以開啟審核而 `CARDOUT_ADMINS` 為空時伺服器不會啟動，`make up` 也會在建置之前停止：

```text
repository review is on but CARDOUT_ADMINS is empty: no one could approve a repository; set CARDOUT_ADMINS=<login> or CARDOUT_REPO_REVIEW=0
```

管理員以 GitHub 登入後才能核准。只有 `CARDOUT_TOKEN`、沒有 GitHub 登入的伺服器會記錄警告後啟動，但沒有人能在那裡核准：請設定
`CARDOUT_REPO_REVIEW=0`。

伺服器啟動時以 `registration: …` 記錄這兩項設定，欄位為 `workspaces_per_user`、`repo_review` 與 `admins`。

每個儲存庫都有三種狀態之一，也就是它的 `review`：

| 狀態       | 意義                                                                   |
| ---------- | ---------------------------------------------------------------------- |
| `pending`  | 等待管理員決定。                                                       |
| `approved` | 伺服器會處理它。版本 41 之前就有的，或審核關閉時新增的，都是這個狀態。 |
| `rejected` | 管理員拒絕了它。之後仍可核准；已核准的則不能再拒絕。                   |

`pending` 或 `rejected` 的儲存庫是關閉的：

- **伺服器不從它的 remote 讀取任何東西。** 新增時會跳過原本先做的那次讀取，所以打錯的網址或伺服器讀不到的網址，要到核准
  之後才看得出來。merge check 與 webhook 會略過它，**Refresh rules**、issue 匯入與 `repo_sync` 回 `not_approved`，
  它的讀取狀態維持 `unknown`。它的 card 的 [issue 同步](api.zh-TW.md#同步到-issue)會等待，不算失敗，核准後才送出。
  把成員的 GitHub 登入連結到它時，只儲存連結，不會詢問 GitHub；核准後的第一次讀取才看得出那個登入是否讀得到儲存庫。
  只有 **From GitHub** 的匯入（`POST /github/import`）仍會向 GitHub 詢問：對收到的每個名稱各問一次，用的是成員自己的
  GitHub 登入，即使那個網址已經以 `pending` 或 `rejected` 的儲存庫存在於看板上也一樣，之後才儲存連結。那只讓成員知道
  儲存庫存在，伺服器不會從中取得任何東西。
- **不能新增、排入佇列或認領它的 card。** 建立 card（包括整棵樹、issue 匯入，以及會把 card 包進一張新 card
  的轉換）、排入佇列、unblock 到 `queued` 與認領都回 `not_approved`（HTTP `423`），`card_wait` 也不會回傳它的 card。
  不建立 card 的轉換仍然可用。
- **不會出現在任何公開頁面**，不論它的規則設定的可見性為何。

其餘照常：看板會顯示這個儲存庫並說明它為何關閉，它的 card 可以讀取、留言與關閉，agent 已認領的 card 仍可完成，
儲存庫也可以改名或刪除。它仍計入 workspace 的方案。

**誰不必審核。** CardOut 管理員登入後在看板上新增的儲存庫，以及用伺服器自己的 bearer token（`CARDOUT_TOKEN`）新增的，
會直接核准。其他人新增的都要等待；用 agent token 或 OAuth access token 新增的也一樣，即使是管理員自己的 token，
因為 agent 行動時沒有人在旁邊看著。新增儲存庫仍需要是該 workspace 的 owner 或 admin。

**進入的途徑。** 需要審核時，以下每一種都會讓儲存庫成為 `pending`：

| 途徑                               | 回應                                                               |
| ---------------------------------- | ------------------------------------------------------------------ |
| 看板的 **Add repository**          | 兩個 tab 都會事先說明它需要等待；之後看板顯示它正在等待。          |
| `POST /repos`                      | `review` 為 `pending` 的儲存庫，尚未讀取。                         |
| `POST /github/import`              | 每個 `created` 的儲存庫 `review` 都是 `pending`。                  |
| `repo_register`（MCP）             | `review` 為 `pending` 的儲存庫，尚未讀取。                         |
| 第一個網址（`PATCH /repos/:hash`） | 沒有網址的儲存庫無從審核，所以是已核准；取得網址時變成 `pending`。 |
| Workspace 匯入                     | 見下方；檔案自己的 `review` 會被忽略。                             |
| `cardout import`                   | 保留檔案的 `review`：管理者的匯入不需要任何人核准。                |

[Workspace 匯入](#匯出與匯入-workspace)會忽略檔案中的 `review`，所以檔案無法把核准帶進來。它新增的、有網址的儲存庫要
等待，和手動新增的一樣。它取代的儲存庫只有在網址不變時才保留原本的狀態；網址不同時，若匯入者新增的儲存庫需要審核，或
被取代的那個尚未核准，就變成 `pending`。它的 card 會跟著匯入，並和它一起維持關閉。預覽會在寫入之前列出每個狀態。

`cardout export` 會把每個儲存庫的 `review` 寫進 `cardout-board` 版本 4 檔案（已核准時省略），`cardout import` 會保留它，
所以搬移伺服器時每個決定都還在。版本 1 到 3 的檔案沒有這個欄位，匯入後視為已核准。

**核准。** 管理員在管理面板的**儲存庫** tab（見[網頁看板](board.zh-TW.md#cardout-管理面板)）或以管理員 API（見
[API](api.zh-TW.md#cardout-管理員)）核准或拒絕。每個決定都會在 workspace 的稽核紀錄與全伺服器的稽核紀錄各留下一列
`repo.approve` 或 `repo.reject`。核准後，伺服器會在背景開始第一次讀取這個儲存庫。

**核准涵蓋的範圍。** 只有一個網址，也就是管理員看到的那一個：送出決定時儲存庫的網址若已不同，會回 `conflict`，不做任何
變更。儲存庫的網址一旦設定就不能更改；唯一能讓它換網址的是取代它的 workspace 匯入。匯入者新增的儲存庫需要
審核，或它原本尚未核准時，那會讓它重新等待；已核准的儲存庫若由 CardOut 管理員自己的匯入取代，或在設定關閉時被任何匯入
取代，則在新網址下維持已核准。核准並不代表
網址背後的內容：儲存庫的內容（包括它的 `.cardout.yaml`）之後仍可能改變，所以
[規則檔的限制](repo-rules.zh-TW.md#檔案格式)對已核准的儲存庫仍然適用。

**設定關閉時**，新的儲存庫會直接核准，但已儲存的狀態仍然有效：正在等待或已被拒絕的儲存庫會維持關閉，直到管理員做出
決定。仍有兩種變更會讓儲存庫等待：尚未核准且沒有網址的儲存庫取得第一個網址，以及 workspace 匯入以另一個網址取代尚未
核准的儲存庫。伺服器不會記住被拒絕的網址：被拒絕的儲存庫刪除後，它的網址可以重新新增，設定關閉時直接核准，設定開啟時
則是一次新的申請。

**通知。** 每次有儲存庫變成 `pending`，管理員都會收到一則[通知](#通知)，附上儲存庫的網址與管理面板的連結。沒有設定
通知頻道時，只有管理面板會顯示有哪些儲存庫在等待。

**搬移伺服器之前。** `cardout import` 會讓每張 card 的 issue 同步從它最後一個事件之後開始，所以還在等待核准的留言與
關閉，永遠不會從新伺服器送到 GitHub。請在匯出之前核准那些儲存庫，或先完成它們的 card。檔案也不會記錄哪些 card 正在等待
GitHub issue（[`github.issue_sync: all`](repo-rules.zh-TW.md#github-issue-同步)），所以請先等它們建立完成：到了新伺服器，
它們就不會有 issue。

**退回版本 41 之前的版本。** `down-to 40` 會刪除所有狀態，而 `migrate down-to` 不會為此提出警告。之後舊版本會像對待
其他儲存庫一樣對待原本在等待或已被拒絕的儲存庫：讀取它、把它的 card 排入佇列並讓人認領、送出先前被擋下的 issue 同步，
規則寫著 `visibility: public` 時也會提供它的公開頁面。請依照這個順序：

1. 這個版本仍在運作時，列出等待中與已被拒絕的儲存庫：**儲存庫** tab 的篩選，或 `GET /admin/repos?review=pending` 與
   `GET /admin/repos?review=rejected`（`review=` 留空會列出所有儲存庫）。清單是分頁的，預設 50 列、最多 200 列，請用
   `offset` 一路讀到 `total`。核准可以讀取的，其餘請它們的 workspace 刪除。
2. 停止伺服器的前一刻再確認一次，沒有儲存庫在等待，也沒有被拒絕的：`GET /admin/overview` 的 `pendingRepos` 為 `0`，
   `GET /admin/repos?review=rejected` 的 `total` 為 `0`。在列出清單到停止之間，成員仍可能新增儲存庫。
3. 停止伺服器。
4. 用這個版本的執行檔執行 `cardout migrate down-to 40`。
5. 啟動舊版本。它會拒絕版本 4 的 board 檔案，所以在這個版本匯出的檔案無法在那裡匯入。

再次升級時，每個儲存庫都會標為已核准。

#### 通知

在 service 模式下，伺服器可以透過 Slack、Telegram 或兩者，把原本要到面板查看的事告訴管理員。每個事件會以一則訊息送到
每個設定的頻道：

- 管理員登入（未設定 `CARDOUT_ADMINS` 時為擁有者）；
- 新使用者第一次登入（版本 40 之前就有帳號的人不算）；
- 新的儲存庫：在看板或 API 新增、以 MCP 工具 `repo_register` 註冊，或由 GitHub 匯入、workspace 匯入建立；一次匯入
  不論帶進多少個，都只有一則訊息；
- 等待[審核](#審核新的儲存庫)的儲存庫，取代上面那則訊息：每次有儲存庫變成 `pending` 時，包括取得第一個網址，或被匯入
  取代；
- 使用者被停用或恢復，並附上執行的管理員；
- workspace 超出方案且寬限期已過，變成唯讀。

新使用者、新儲存庫、等待審核的儲存庫與變成唯讀的 workspace 會等 5 秒，讓同類的事件併入同一則訊息，所以一陣大量事件既不會洗版，也不會把
其他事件擠出佇列。每則訊息以伺服器的 `--public-url` 開頭，方便分辨多台伺服器。login、workspace slug、儲存庫與 agent
名稱來自使用者，因此每個都放在雙引號中，且不含連結、mention 或 bot 指令：`http:` 或 `https:` scheme 寫成 `hxxp`、
`://` 寫成 `[:]//`、每個點或形似點的字元（例如 `。`）寫成 `[.]`、`@` 寫成 `[@]`、位於字首的 `/` 寫成 `[/]`。
審核訊息的內容為 `N repositories wait for review in workspace "<slug>" by "<login>": <URLs>`：名稱由成員自訂，可能
誤導，所以列出的是以同樣方式處理過的網址，並指名成員，而不是 agent 自己取的名字。第二行
`Review: <public URL>/#/admin/repos` 是伺服器自己產生的，也是訊息中唯一可以點的連結。超過 150 個字元的網址在訊息中
會被截短，後面加上 `(cut from N characters)`；管理面板會顯示完整的網址。

| 設定                           | 意義                                                                              |
| ------------------------------ | --------------------------------------------------------------------------------- |
| `CARDOUT_ALERT_SLACK_WEBHOOK`  | Slack incoming webhook 的 `https://` URL                                          |
| `CARDOUT_ALERT_TELEGRAM_TOKEN` | Telegram bot 的 token（向 @BotFather 取得）；需搭配 `CARDOUT_ALERT_TELEGRAM_CHAT` |
| `CARDOUT_ALERT_TELEGRAM_CHAT`  | bot 發送訊息的 chat id（例如 `-1001234567890`）或 `@channel`                      |

它們只從環境變數或 `.env` 讀取。webhook URL 與 bot token 是機密：伺服器啟動時會把它們從自己的環境中移除，它們不會出現
在任何日誌、錯誤或 API 回應中；發送失敗只記錄頻道與原因（`refused`、`rate_limited`、`timeout` 或 `unreachable`）。
只設定 Telegram token 而沒有 chat、只有 chat 而沒有 token、token 不是 @BotFather 給的 `<bot id>:<secret>` 形式，
或 webhook 不是 `https://`，伺服器都會在啟動時停止。
service 模式以外它們不會生效，並記錄警告。管理面板的**通知** tab 會顯示哪些頻道已開啟，並以**傳送測試**向每個頻道傳送
一則測試訊息（見[網頁看板](board.zh-TW.md#cardout-管理面板)）。

訊息含有 login、workspace slug、儲存庫名稱與網址（包括私有儲存庫的），因此會離開伺服器送到 Slack 或 Telegram：只在允許
這些資料送達的地方設定頻道。

發送不會拖住任何請求：訊息在有上限的佇列中等待唯一的背景發送者，它給每個請求 10 秒、失敗時重試兩次、遵守 `429` 最多
30 秒的 `Retry-After`，送不出去的訊息會丟棄並記錄。佇列滿時新的事件會丟棄，並最多每分鐘記錄一次丟棄的數量。停止時，
發送者在 HTTP 伺服器之後、資料庫關閉且 leader lock 釋放後，最多有 4 秒送出剩下的訊息。

### 匯出與匯入 workspace

workspace 的 owner 與 admin 可以自己把 workspace 搬到另一台伺服器，例如從代管服務搬到自架伺服器或反過來，不必透過
伺服器管理者：在一台伺服器匯出，再把檔案匯入另一台伺服器上的 workspace。把匯出檔以 replace（見下方）匯回原本的
workspace 就是還原。同一台伺服器上不支援複製 workspace：一個 repository hash 只屬於一個 workspace，因此檔案中的
hash 若已由同一台伺服器上的另一個 workspace 持有，不論是否 replace 都會拒絕
（`repository <hash> cannot be imported here`），且訊息不會說出 hash 屬於另一個 workspace，更不會說出是哪一個。

- **誰能用。** workspace 的 owner 與 admin；未啟用登入時所有人都能用，因為此時所有人都是 workspace 的 owner。
  member、viewer 與 agent token（含 OAuth access token）會得到 `forbidden`。
- **入口。** **Repo setup** 的 **General** tab、方案之後：**Export workspace** 下載 `cardout-<slug>-<date>.json`，
  **Import workspace** 匯入這樣的檔案（見[看板](board.zh-TW.md)）。Repo setup 以 repository 為單位開啟，沒有任何
  repository 的 workspace 會被帶回看板：要匯入空的 workspace，請用 API，或在伺服器上執行 `cardout import`。
- **API。** `GET /api/v1/export` 與 `POST /api/v1/import`；`default` 以外的 workspace 用 `/api/v1/w/<slug>/export`
  與 `/api/v1/w/<slug>/import`（見[匯出](api.zh-TW.md#匯出)與[匯入](api.zh-TW.md#匯入)）。
- **檔案。** 與 `cardout export` 相同的 `cardout-board` 版本 4 檔案，只含這個 workspace 的 repository、它們的規則，
  以及 card 與其 activity。檔案不含 token、session 或其他 secret，也不含 member、grant 或 installation。唯讀的
  workspace 仍可匯出，方便搬走。
- **不帶入。** 匯入不會帶入 card 的 pick（檔案沒有可釋放它的 pick token），也不會帶入它的 GitHub issue 連結，因此
  [issue 同步](api.zh-TW.md#同步到-issue)絕不會對檔案指定的 issue 留言或關閉它：card 保留原本的狀態，但沒有持有者、
  也沒有連結，也不會為它建立新的 issue。要求為每張新 card 建立 issue 的規則（`github.issue_sync: all`）會以 `linked` 匯入，
  直到伺服器讀取 repository 預設分支上的 `.cardout.yaml`。讓 repository 公開的規則會照樣以公開匯入，並在稽核紀錄寫一筆以匯入者為 actor 的 `repo.visibility`
  （`source` 為 `import`）。
- **預覽。** 選擇檔案後會先 dry run（`dry_run=true`），不寫入任何東西：列出會新增與取代的 repository 及其 card 數、
  匯入後 workspace 的總數，或所有拒絕的原因。只要有任何拒絕原因，**Import** 就無法按下。
- **取代。** 已在這個 workspace 的 repository 會被拒絕，除非選擇取代（`on_conflict=replace`）：先刪除這裡的那個
  repository，連同它的 card、activity 與 token，再匯入檔案中的版本。取代需要輸入 workspace 的 slug
  （`confirm=<slug>`，default workspace 為 `default`）；看板會在勾選 **Replace the repositories that already exist**
  之後要求輸入。
- **審核。** 檔案中的 `review` 會被忽略。伺服器[審核新的儲存庫](#審核新的儲存庫)時，匯入新增的、有網址的 repository
  要等 CardOut 管理員核准，被取代的 repository 只有在網址不變時才保留原本的狀態；預覽會顯示每個狀態。
- **上限。** 匯入後 workspace 的 repository 或 card 數會超過方案上限時（`quota`，見[方案與 rate
  limit](#方案與-rate-limit)）、workspace 為唯讀時，或檔案超過 50 MiB 時（`413 too_large`），整份匯入都會拒絕，
  不寫入任何東西；更大的檔案請在伺服器上用 `cardout import` 匯入。不論檔案的 `workspace` 寫什麼，每個 repository
  都會進入接收匯入的 workspace。
- **稽核。** 每次匯出，以及 dry run 以外的每次匯入（不論是否被拒絕），都會在 workspace 的
  [稽核紀錄](api.zh-TW.md#稽核紀錄)留下一列。

檔案不含 token，因此匯入後每個 repository 都需要重新取得讀取 GitHub 的方式。workspace 沒有
[GitHub App](#以-github-app-取代個人-token) installation 時，匯入新增或取代的每個 repository 都會帶 `needsRelink`：
匯入結果會列出它們，各自連到它的 **Connection** tab，看板與 repository 選單也會標示。在那裡設定 token、使用
**Use my GitHub sign-in**（見[沒有 token 的儲存庫](#沒有-token-的儲存庫)），或把 GitHub App 連結到 workspace；
伺服器第一次成功讀取該 repository 後就會清除標示。在那之前，private repository 會顯示無法讀取，merge check 也會等待。

管理者用的 [`cardout export` 與 `cardout import`](#compose)（`make export` 與 `make import` 執行的就是它們）差異如下。
兩者都會拒絕已由另一個 workspace 持有的 repository hash。

|            | Workspace 匯出與匯入                        | `cardout export` 與 `cardout import`           |
| ---------- | ------------------------------------------- | ---------------------------------------------- |
| 誰能用     | workspace 的 owner 與 admin                 | 伺服器管理者，在伺服器 host 上                 |
| 從哪裡執行 | 看板或 API，伺服器運作中                    | shell；匯入需要先停止 `serve`                  |
| 匯出內容   | 一個 workspace                              | 伺服器上所有 workspace                         |
| 匯入到     | 接收匯入的 workspace                        | 各 repository 的 `workspace`，沒有則 `default` |
| 取代       | `on_conflict=replace` 加上 `confirm=<slug>` | `--on-conflict=replace`                        |
| 預覽       | 先 dry run                                  | 無                                             |
| 方案上限   | 會檢查                                      | 不檢查                                         |
| 檔案大小   | 最多 50 MiB                                 | 無上限                                         |
| 重新連結   | 沒有 GitHub App 時標示 `needsRelink`        | 不標示                                         |
| `review`   | 忽略；由這台伺服器決定                      | 保留檔案中的值                                 |
| 稽核紀錄   | 每次匯出與匯入各一列                        | 無                                             |

## Probe

兩個 endpoint 讓 load balancer 或 orchestrator 得知伺服器的狀態。兩者都回應 `GET` 與 `HEAD`，
在[公開模式](#公開模式)與 [service 模式](#service-模式)下也都能不帶憑證從其他電腦存取。

| Probe      | 回應                                                                       |
| ---------- | -------------------------------------------------------------------------- |
| `/healthz` | 行程仍在服務時回應 `200 {"status":"ok"}`。從不存取資料庫。                 |
| `/readyz`  | 資料庫在 2 秒內回應時為 `200 {"status":"ready","checks":{"db":"ok"}}`。    |
|            | 未回應或版本不同時為 `503 {"status":"not_ready","checks":{"db":"fail"}}`。 |
|            | 伺服器開始[停止](#停止)後為 `503 {"status":"draining"}`。                  |

`/readyz` 失敗的原因會以 warn 等級寫入伺服器日誌，從不放在回應中。伺服器大約每秒最多檢查一次資料庫：
同時到達的 probe 共用一次檢查，結果（無論就緒與否）會沿用約一秒，因此大量 probe 無法耗盡資料庫連線。

## 停止

第一個 `SIGINT` 或 `SIGTERM` 會開始為期 5 秒的 drain，讓輪詢 `/readyz` 的 load balancer 能在伺服器離開前先將它移出輪替：

- `/readyz` 立即回應 `503 {"status":"draining"}`；`/healthz` 維持 `200`。
- 其他請求照常服務，但新的事件串流與 `GET /mcp` 串流會以 `503` 拒絕。
- Merge check 停止。在 drain 期間匯入的儲存庫會錯過它的第一次背景讀取。

5 秒後，或收到第二個訊號時立即，開啟中的事件串流與 `GET /mcp` 串流會被取消；HTTP 伺服器關閉時，
執行中的請求（包括 MCP 工具呼叫）最多有 5 秒可以完成，接著關閉資料庫並釋放 leader lock。仍在佇列中的[管理員通知](#通知)再有最多 4 秒。
強制終止前請預留 15 秒：`deploy/compose.yaml` 設定了 `stop_grace_period: 15s`；直接使用 `docker run` 時，
請加上 `--stop-timeout 15` 或使用 `docker stop -t 15`，因為 Docker 預設的 10 秒恰好等於 drain 加上關閉的時間。
Drain 只在輪詢 `/readyz` 的 load balancer 後方才有幫助；映像檔每 30 秒一次的 `HEALTHCHECK` 不會察覺到它。
在終端機中，Ctrl-C 會等完 drain；按兩次即可跳過。

## 單一服務行程

同一個資料庫同一時間只由一個 `cardout serve` 行程提供服務。每個行程在開啟資料庫、以及在 `--listen` 上監聽之前，
都會先取得 leader lock：在 Linux 與 macOS 上，SQLite 對 `<dsn>.leader.lock` 做 `flock`；PostgreSQL 則在專用連線上做
`pg_advisory_lock`。在同一個資料庫上啟動的第二個行程是 standby：它關著 `--listen` port 等待 lock，設定
`--standby-listen` 時，等待期間在該位址以 `200` 回應 `/healthz`、以 `503 {"status":"standby"}` 回應 `/readyz`。
服務中的行程結束，或因 PostgreSQL 持有 lock 的連線中斷而停止時，standby 取得 lock、開啟資料庫並開始服務。

在 Windows 上，SQLite 不取得任何 lock：沒有東西會讓第二個行程等待，它會直接開啟同一個資料庫檔案，也不是 standby。
在 Windows 上絕對不要對同一個 SQLite 檔案啟動第二個 `cardout serve`。

不支援在同一個資料庫上同時執行兩個提供服務的行程。PostgreSQL 上可能有短暫的重疊：lock 在它的連線結束時就釋放，
而舊行程要到下一次 ping 該連線時才會發現（每 5 秒一次，timeout 5 秒），因此有數秒的時間舊行程仍在回應，而 standby
已開始服務。這段時間內舊行程的每次寫入都會被拒絕，回應 `503`（`busy`，`this process is no longer the leader`）；
之後它不經 drain 直接停止。Card、session 與 token 都在資料庫裡，但下表的狀態只存在於服務中行程的記憶體：
不與 standby 共用，也不會交接。重新啟動與 failover 失去的東西相同，而且都不需要手動復原。

| 記憶體中的狀態           | 重新啟動或 failover 之後                                                             |
| ------------------------ | ------------------------------------------------------------------------------------ |
| 即時事件串流             | 看板的串流與 `GET /mcp` 串流關閉。看板會自行重新連線並重新載入資料；變更不會重播     |
|                          | 給串流。                                                                             |
| MCP session              | 使用中以及閒置 30 分鐘內保留。帶舊 `Mcp-Session-Id` 的請求回 `404`；用戶端必須重新   |
|                          | initialize。Agent token 已儲存，仍然有效。                                           |
| 進行中的 GitHub 登入     | 保留 10 分鐘。看板會說登入連結已過期；請重新開始。已完成的登入已儲存，不受影響。     |
| OAuth authorization code | 保留 5 分鐘。尚未兌換的 code 回 `invalid_grant`；用戶端必須重新授權。已發出的 token  |
|                          | 已儲存，不受影響。                                                                   |
| 進行中的 GitHub App 安裝 | 保留 10 分鐘。連結會被拒絕；請在看板上重新開始安裝。已連結的 installation 已儲存，   |
|                          | 不受影響。                                                                           |
| Installation token       | 每個 installation 的下一次讀取會向 GitHub 取得新的 token 與它涵蓋的儲存庫。          |
| GitHub 回應快取與暫停    | 每項資源的第一次讀取是完整請求而非條件式請求；因 GitHub rate limit 而暫停的 token 或 |
|                          | installation 會立即再次詢問 GitHub。                                                 |
| 建立 issue 的額度        | 每個 token 或 installation 的[新 issue](api.zh-TW.md#建立-issue) 計數從零開始。      |
|                          | 已延後的 card 仍會等到原定時間。                                                     |
| Rate limit 的 bucket     | 每個 bucket 從全滿開始。                                                             |
| `card_wait` 名額         | 等待中的呼叫結束，計數從零開始；agent 再呼叫一次即可。                               |
| `card_edit` 的問題       | 未回答的問題結束，不寫入任何東西，計數從零開始。                                     |
| 背景工作                 | 排隊中與執行中的工作直接捨棄。Merge check 與 issue sync 在下一個 tick 重新開始。     |
| Metrics 計數器           | `cardout_*` 計數器從零開始。                                                         |

## Metrics

`/metrics` 以文字格式向 `GET` 與 `HEAD` 提供 [Prometheus](https://prometheus.io) metrics。它一律啟用，且只回應
loopback 用戶端，且僅限 loopback 是擁有者時（見[公開模式](#公開模式)）；其他一律得到 `404`。同一台電腦上的 scraper 必須送出伺服器 port 上的
`127.0.0.1`、`localhost` 或 `[::1]` 作為 `Host`，以 `127.0.0.1:8080` 為 target 即符合。
在 [service 模式](#service-模式)下，它回應任何送出 bearer token 的用戶端（包括 loopback 用戶端），其餘一律 `401`；
在 Prometheus 中，請以 `credentials_file` 把 scrape job 的 `authorization` 設為該 token。

| Metric                                   | 衡量內容                                                             |
| ---------------------------------------- | -------------------------------------------------------------------- |
| `go_*`、`process_*`                      | Go runtime 與行程。                                                  |
| `cardout_build_info`                     | 一律為 `1`；label `version` 與 `commit` 標示建置版本。               |
| `cardout_http_requests_total`            | 已服務的請求，依 `method`、`route`（route template）與 `code` 分類。 |
| `cardout_http_request_duration_seconds`  | 依 `method` 與 `route` 的延遲；不含事件串流與 `GET /mcp`。           |
| `cardout_sse_streams`                    | 開啟中的事件串流。                                                   |
| `cardout_mcp_waiters`                    | 進行中的 MCP `card_wait` 呼叫。                                      |
| `cardout_merge_checks_total`             | 儲存庫讀取與 merge check，依 `result`：`ok`、`unreadable`、`error`。 |
| `cardout_draining`                       | 伺服器開始[停止](#停止)後為 `1`，否則為 `0`。                        |
| `cardout_db_connections`                 | 資料庫連線池的連線，依 `state`：`in_use`、`idle`。                   |
| `cardout_db_max_open_connections`        | 連線池最多開啟的數量（`CARDOUT_DB_MAX_OPEN`；SQLite 為 1）。         |
| `cardout_db_wait_count_total`            | 查詢等待連線的次數。                                                 |
| `cardout_db_wait_duration_seconds_total` | 查詢等待連線的秒數。持續上升時請調高 `CARDOUT_DB_MAX_OPEN`。         |
| `cardout_table_rows`                     | 只會增長的資料表的列數，依 `table`：`audit_log`、`activity`。        |
|                                          | 最多每 10 分鐘讀取一次；在 PostgreSQL 上為估計值。                   |
| `cardout_github_api_errors_total`        | 失敗的 GitHub API 請求，依 `class`：`rate_limited`、`unauthorized`、 |
|                                          | `not_found`、`server`、`network`、`other`。                          |
| `cardout_github_rate_limit_pauses_total` | 因 GitHub rate limit 而開始的暫停次數。                              |
| `cardout_admin_alert_failures_total`     | 放棄送出的[通知](#通知)，依 `channel`：`slack`、`telegram`。         |
| `cardout_issue_creates_total`            | [建立 issue](api.zh-TW.md#建立-issue) 的結果，依 `result`：          |
|                                          | `created`、`found`（先前那次已成功）、                               |
|                                          | `failed`（每張記錄失敗的 card 計一次）、                             |
|                                          | `held`（儲存庫每次因 rate limit 或額度用完而延後計一次）。           |
| `cardout_issues_waiting`                 | `github.issue_sync` 為 `all` 的儲存庫中等待 issue 的 card 數；       |
|                                          | 至少每分鐘讀取一次。                                                 |

被 loopback 或 `Host` 檢查拒絕的請求不會計入，`/metrics` 本身也不計入。

## 日誌

伺服器把日誌寫到 standard error，每個事件一行，格式由 `CARDOUT_LOG_FORMAT`（環境變數或 `.env`）決定：

| `CARDOUT_LOG_FORMAT` | 輸出                                                                           |
| -------------------- | ------------------------------------------------------------------------------ |
| 未設定或 `console`   | 人類可讀的文字行，在終端機上有顏色。這是預設值。                               |
| `json`               | 每行一個 JSON 物件，含 `level`、`time`、`message` 與各欄位，供日誌收集器使用。 |

其他值會讓 `cardout` 在啟動時停止。兩種格式下 `-v` 都會加上 debug 日誌。

每個回應都帶 `X-Request-ID` header，處理該 request 期間的每行日誌（`request` 那行、recover 的 panic、拒絕紀錄與
各 handler 自己的日誌）都以 `request_id` 帶同一個值，方便把同一個 request 的日誌串起來。服務模式下，來自
`--trusted-proxy`（或 `CARDOUT_TRUSTED_PROXY`）範圍內對端的 `X-Request-ID`，若由 1 到 128 個
`A-Z a-z 0-9 . _ : -` 組成就會沿用，讓 proxy 自己的日誌能對上 CardOut 的；其他 request，以及非服務模式下的每個
request，都會換成新產生的隨機 ID。背景工作（merge check、issue sync）不屬於任何 request，日誌不帶這個欄位。

背景工作（merge check、匯入儲存庫後的首次讀取、issue sync、workspace 結算迴圈、訊號與 leader 監看）發生 panic
不會讓 process 結束：它會記成一行 `error`，訊息為 `recovered a panic in a background goroutine`，欄位 `goroutine`
（哪項工作）、`panic` 與 `stack`，迴圈在下一個 tick 繼續執行。唯一的例外是 PostgreSQL leader lock 的 ping 發生 panic：
lock 已無法確認，因此視同 lock 遺失：伺服器以同樣方式記下 panic，然後不經 drain 停止並以非零值結束，
與 lock 的連線中斷時相同，由它的 supervisor 重新啟動。

## 以服務執行

[`deploy/`](../deploy/README.zh-TW.md) 提供 Linux 的 systemd unit 與 macOS 的 launchd LaunchAgent，在 `127.0.0.1:8080`
上執行 `cardout serve`、失敗時自動重啟，並預留 15 秒停止時間。安裝、升級與移除步驟請見該目錄的 README，
其中也有一份在 TLS proxy 後方執行的 [service 模式](../deploy/README.zh-TW.md#service-模式)設定。

## Docker

映像檔預設以[公開模式](#公開模式)執行 CardOut。在公開模式下，看板、`/api` 與 `/mcp` 只回應 loopback 用戶端，
而來自容器外的請求永遠不會從 loopback 進來，因此公開模式的容器無法註冊儲存庫或新增 card：它啟動時是空的，
之後也一直是空的。要透過容器使用看板、API 與 agent 工具，請以 [service 模式](#service-模式)執行。

建置並執行：

```sh
docker build -f deploy/Dockerfile -t cardout:dev .
docker run --stop-timeout 15 -p 8080:8080 -v cardout-data:/data cardout:dev \
  serve --listen 0.0.0.0:8080 --public-url http://localhost:8080
```

在 service 模式下，從 host 的環境變數傳入 token。沒有 GitHub 登入就沒有管理員能核准儲存庫，所以請關閉
[審核](#審核新的儲存庫)：

```sh
docker run --stop-timeout 15 -p 8080:8080 -v cardout-data:/data -e CARDOUT_TOKEN -e CARDOUT_REPO_REVIEW=0 \
  cardout:dev \
  serve --mode service --listen 0.0.0.0:8080 --public-url http://localhost:8080
curl -H "Authorization: Bearer $CARDOUT_TOKEN" http://localhost:8080/api/v1/repos
```

映像檔的預設指令是 `serve --listen 0.0.0.0:8080`，需要加上 `--public-url` 才能啟動。映像檔將 SQLite 存在
`/data/cardout.db`（`/data` 是 volume），以使用者 `cardout`（uid 10001）執行，並內含供非 GitHub host 使用的 `git`。
若以 bind mount 取代 volume，該目錄必須能讓這個使用者寫入：請先在 host 上執行 `chown 10001:10001 <dir>`，
或以 `--user` 指定該目錄的擁有者來啟動容器。

- **Port 與 `Host`。** 伺服器接受容器 port 上的 `127.0.0.1`、`localhost` 或 `[::1]` 作為 `Host`，或 `--public-url` 的 host。
  請將 host 的 8080 port 對應到容器的 8080 port，或把 `--public-url` 設為請求實際到達的外部 origin；其他 `Host` 一律拒絕。
  映像檔的 `HEALTHCHECK` 探測 `http://127.0.0.1:8080/readyz`，因此假設伺服器監聽 8080，且只有資料庫有回應時容器才算 healthy。
  `/readyz` 在 service 模式下保持開放，因此這項檢查不需要 token。
- **`--demo` 只是 smoke test。** 它會在空的資料庫中填入示範儲存庫與 card，但沒有一個是公開的，
  因此 sitemap 是空的，每個 `/w/<slug>/r/<hash>` 與 `/r/<hash>` 都回應 `404`。它們的 remote 位於 `example.invalid`，
  所以 merge loop 會為每個儲存庫記錄 fetch 錯誤；這是預期中的行為。
- **`/metrics`。** 在公開模式下，來自 host 的請求經由 Docker 的 NAT 而非 loopback 進入容器，因此會得到 `404`；
  請在容器內讀取 metrics，例如
  `deploy/compose.sh dc --profile green exec cardout-blue wget -qO- http://127.0.0.1:8080/metrics`
  （正在服務的若是 `cardout-green`，就改對它執行）。
  在 service 模式下，可從 host 帶著 bearer token 讀取。
- **GitHub 登入只在 service 模式下可用。** 在公開模式下，[登入](#github-登入)只限 loopback，因此容器的
  `--listen` 不是 loopback 時，伺服器會略過登入並記錄一則警告；公開模式不儲存任何 token，因此 `CARDOUT_SECRET` 為選填。在 service 模式下，看板需要登入，
  callback 位於 `<--public-url>/auth/github/callback`；API 與 agent 工具接受 token 或 OAuth access token。

### Compose

這個 stack 是 `deploy/compose.yaml`，以 repository 根目錄作為 project directory 執行，因此 `.env`、
`compose.override.yaml` 與 volume 都是根目錄的。make target 沒有涵蓋的 compose 指令，從根目錄用
`deploy/compose.sh dc <args>` 執行：它就是對該檔案執行 `docker compose`，並加上根目錄的 override。

以 `make up` 啟動這個 stack。它會建置 `cardout:local`，在 host 的 `CARDOUT_HOST_PORT`（預設 8080）啟動 Caddy
與一個 CardOut 顏色，並等到 `http://127.0.0.1:<host port>/readyz` 回 200 後才印出看板網址（`CARDOUT_PUBLIC_URL`，否則為
`http://localhost:<host port>`）。`make down` 停止並移除容器。它不加 `-v`，因此 `cardout-data` 與 `pg-data-19`
volume 都保留，下一次 `make up` 時 board 仍在。兩者都會移除 orphan 容器，例如舊版 `compose.yaml` 單一的 `cardout`
service，否則它會一直占著 host 的 8080 port。Proxy 以 label 帶著 `Caddyfile` 的 checksum，因此 `Caddyfile` 改變後
`make up` 會重建它，沒改變時則讓它繼續執行。

```sh
make up
make down
```

Caddy 聽 8080，不需要額外的 capability。映像裡的執行檔仍帶有 `cap_net_bind_service`，`cap_drop: ALL` 會拒絕執行該檔。
Proxy 把它複製到 tmpfs 再執行，複本沒有 file capability，並保留 `read_only`、`cap_drop: ALL` 與 `no-new-privileges`。
Caddy 把流量轉給 `cardout-blue` 與 `cardout-green`。`cardout-green` 屬於 `green` profile，因此單純的
`docker compose up` 不會同時啟動兩個寫入者。每個行程在開啟資料庫、以及在 8080 上監聽之前，都會先取得 leader lock：
SQLite 對 `<dsn>.leader.lock` 做 `flock`，PostgreSQL 則在專用連線上做 `pg_advisory_lock`。拿到 lock 之前，
它只在 8081 監聽，`/healthz` 為 200、`/readyz` 為 503。Caddy 對關閉的 8080 會重試 40 秒（`lb_try_duration`），
並以 `Host: 127.0.0.1:8080` 檢查 `/readyz`，因此切換時不會把非寫入者的 503 交給用戶端。等待超過這個時間的請求（例如
migration 很久時）會得到 `502`；`CARDOUT_READY_WAIT` 不會改變這一點。Caddy 每 500 ms 探測一次，連續三次失敗才移除一個
顏色，因此一次緩慢的回應不會讓唯一的顏色下線。它轉送請求的 `Host` 時保留
埠號。Guard 允許容器內的監聽埠（`127.0.0.1:8080` 或 `localhost:8080`），所以即使 `CARDOUT_HOST_PORT` 不是 8080，
`make up` 仍用這個 `Host` 探測。瀏覽器若走別的發佈埠，要把 `CARDOUT_PUBLIC_URL` 設成那個 origin。

預設在 `127.0.0.1` 上發佈這個埠，只有本機連得到：同一台 host 上的 TLS proxy 可以，其他 host 不行。要讓它們連入，請把
`CARDOUT_HOST_BIND` 設為它們連得到的 host 位址，或以 `0.0.0.0` 代表每個 IPv4 位址；`::1` 這類 IPv6 literal 也可以。`make up`
在該位址上檢查是否就緒，並在它未設定而 `CARDOUT_PUBLIC_URL` 不是 loopback 時發出警告；位於同一台 host 的 proxy 後方時，
設為 `127.0.0.1` 即表示這是刻意的。`CARDOUT_HOST_PORT` 仍是埠號。每個 service
的日誌都用 Docker 的 `json-file` driver，滿 10 MB 輪替，保留三個檔案。

Caddy 預設不信任任何 peer：它把 `X-Forwarded-For` 設為連線來源位址、`X-Forwarded-Proto` 設為它收到的 scheme（`http`），
並丟掉用戶端送來的值。前面還有另一個終止 TLS 的 proxy 時，請把 `CARDOUT_PROXY_TRUSTED` 設為那個 proxy 的位址範圍，
以空白分隔（例如 `CARDOUT_PROXY_TRUSTED=10.0.0.0/8`）。Caddy 便把 `X-Forwarded-For` 只設為 client
位址：不屬於受信任 proxy 的最右邊一筆（strict 模式），peer 不受信任時則是 peer 本身。它讓受信任 peer 的
`X-Forwarded-Proto` 原樣通過，讓它的 `X-Forwarded-Proto: https` 傳到 CardOut。CardOut 仍只在 peer 屬於
`CARDOUT_TRUSTED_PROXY`（Caddy 容器的網段）時才採信，與以往相同。

已經有一個顏色在跑時，`make up` 會重新建置，並以 restart policy `no` 啟動閒置的那一色。它等待該色的
`8081/healthz`。若失敗，就移除新色、留下正在跑的那一色，並印出
`make up: new version failed its healthcheck; the running version was left in place`。若通過，就停止舊色。
舊行程會 drain、關閉資料庫並放開 lock，新行程才開啟 8080。若新的 `/readyz` 沒有通過，`make up` 會印出
`make up: new version did not become ready; rolling back to the previous version` 並自動 rollback（見
[Rollback](#rollback)）：移除新色、把 schema 降回先前那一色使用的版本，再啟動那一色。切換成功後，新色的 restart policy 改為
`unless-stopped`。`make up` 在啟動新色之前會先保存資料庫（見[備份與還原](#備份與還原)）。切換成功之後要退回，見
[Rollback](#rollback)。

以下情況 `make up` 會在建置之前停止，不啟動也不更改任何東西：

- `CARDOUT_DB_DRIVER` 為 `postgres`，而 `POSTGRES_PASSWORD` 未設定或仍是 `change-me`；DSN 指向其他地方的 PostgreSQL
  時也一樣，因為內附的 `postgres` service 仍會以它啟動；
- 使用內附的 PostgreSQL 時，`CARDOUT_APP_DB_PASSWORD` 未設定或仍是 `change-me`、DSN 指定 `cardout` 以外的資料庫，或
  service 模式會以 superuser `cardout` 連線（見[非 superuser 的 role](#非-superuser-的-role)）；
- 在 service 模式下，會審核新的儲存庫而 `CARDOUT_ADMINS` 為空（見[審核新的儲存庫](#審核新的儲存庫)）；
- `CARDOUT_READY_WAIT` 不是 1 以上的整數，或 CPU 上限超過 host 擁有的數量；
- 備份，或另一個 `make up`、`make rollback`、`make restore` 正在執行。

`.env` 與 `secrets/` 中可由 group 或其他人讀取的檔案，會逐一警告後繼續：
`make up: warning: .env is readable by other users; chmod 600 .env`。

`make up`、`make import` 或 `make export` 失敗或被中斷（Ctrl-C 或 `SIGTERM`）時，結束前會先復原：移除新色、啟動原本
在服務的那一色，並刪除匯出的暫存檔。再按一次 Ctrl-C 也不會打斷這個步驟。舊色無法再啟動時，會印出
`make: could not start the previous version again; run docker start <id>` 並以非零值結束。

兩個顏色執行 `serve --mode ${CARDOUT_MODE:-standalone} --listen 0.0.0.0:8080 --standby-listen 0.0.0.0:8081
--public-url ${CARDOUT_PUBLIC_URL:-http://localhost:8080} --demo=${CARDOUT_DEMO:-false}`，從環境變數或 `.env` 讀取
（`.env.example` 列出這些變數），因此除非設定了 `CARDOUT_MODE`，`make up` 仍維持公開模式。設定 `CARDOUT_DEMO=true`
即可執行上述 smoke test。

`make export FILE=board.json` 從正在服務的顏色寫出一份 `cardout-board` 版本 4 的 JSON 檔。檔案含有 repositories、
cards（activity、rank 與儲存的狀態）與 rules。不在 default workspace 的 repository 帶有 `workspace` 欄位，值為其
workspace 的 slug；在 default workspace 的則沒有。它不含 token、session 或其他 secret，也不含 member、grant 或
installation，並以 `0600` 權限建立。`make import FILE=board.json` 會先停止兩個顏色，執行一次 `cardout import`，再啟動
原先正在服務的顏色。每個 repository 會回到 `workspace` 指定的 workspace，沒有指定則進 default。匯入絕不建立
workspace：檔案指定了資料庫沒有的 workspace 時會拒絕，訊息為 `unknown workspace <slug>; create it first`，且不寫入
任何東西。workspace 推出前的版本 2 檔案仍可匯入到 default workspace；目標驗收推出前的版本 1 檔案也可以：底下 card
全部結束且至少一張 merged 的 epic 或 story 會以 `merged` 匯入。這兩種版本都不得帶 `workspace`。
repository 的 `review` 狀態推出前的版本 3 檔案仍可匯入，其 repository 視為已核准；只有版本 4 可帶 `review`，`cardout import` 會為每個 repository 保留它
（`pending`、`approved` 或 `rejected`；沒有則視為已核准，其他的值會讓整個檔案被拒絕）。
Agent 能夠[回覆](mcp.zh-TW.md#回覆)之前的版本，會拒絕 card 的 activity 含有 `reply` 事件的檔案，訊息為
`card <key> has activity kind reply`，即使檔案是版本 4 也一樣。
檔案中數值類的 rules 必須符合 `.cardout.yaml` 允許的範圍（例如 `handleTimeMinutes` 為 5 到 1440），`defaultBranch` 必須由
`[A-Za-z0-9._/-]` 組成，card 的 `branch` 必須由 `[A-Za-z0-9._/-]` 組成、不以 `-` 開頭且不含 `..`，`pr` 必須是
http(s) URL，`rank` 必須在 ±2^52 之內。這些比現行的 branch 檢查寬鬆，因此先前版本儲存的 default branch（如 `x..y`）或 card branch
（如 `feature.lock`）仍可匯入。若 repository 的 hash 已存在，或 URL 在同一個 workspace 內屬於另一個 hash，
匯入會拒絕並說明衝突。`make import FILE=board.json ON_CONFLICT=replace` 會刪除 hash 已存在的 repository 再匯入；URL 若屬於這次
沒有一併取代的 hash，仍然拒絕。hash 已屬於另一個 workspace 時，兩種模式都會拒絕
（`repository <hash> belongs to workspace <a>, file says <b>`）：replace 絕不會把 repository 移到別的 workspace。
replace 會丟掉那些 repository 已儲存的 token，因為檔案裡沒有 token。在 host 上的同一組
CLI 是 `cardout export --file` 與 `cardout import --file`（`--file -` 代表 stdout 或 stdin）。見
[從原始碼建置](build.zh-TW.md)。workspace 的 owner 與 admin 則可以從看板自行搬移自己的 workspace（見
[匯出與匯入 workspace](#匯出與匯入-workspace)）。

要以 [service 模式](#service-模式)執行，請在 `.env` 中設定 `CARDOUT_MODE=service`，以及 GitHub 登入、token 或兩者；
兩者皆無時容器會拒絕啟動。開啟 GitHub 登入時 agent 以 OAuth 登入，token 可省略；host 上的 `curl` 與其他無法登入的
用戶端需要 token。看板需要 GitHub 登入，因為瀏覽器無法送出 bearer token：
註冊一個 callback 為 `<CARDOUT_PUBLIC_URL>/auth/github/callback` 的 OAuth App（只在 host 上使用時，
例如 `http://localhost:8080/auth/github/callback`），並設定它的 client ID 與 secret、`CARDOUT_SECRET` 與
`CARDOUT_OWNER`（你在 GitHub 上已驗證的 email）。其他 `http://` 的公開 URL 會被拒絕，而開啟登入時 `https://` 的
公開 URL 需要 `CARDOUT_TRUSTED_PROXY`：

```sh
CARDOUT_MODE=service
CARDOUT_TOKEN=<64 個十六進位字元，選用>
CARDOUT_PUBLIC_URL=https://cards.example.com
CARDOUT_TRUSTED_PROXY=172.16.0.0/12
CARDOUT_SECRET=<64 個十六進位字元>
CARDOUT_GITHUB_CLIENT_ID=<app 的 client ID>
CARDOUT_GITHUB_CLIENT_SECRET=<app 的 client secret>
CARDOUT_OWNER=<你在 GitHub 上已驗證的 email>
CARDOUT_ADMINS=<你的 GitHub login>
```

`CARDOUT_ADMINS` 或 `CARDOUT_REPO_REVIEW=0` 必須設定其一（見[審核新的儲存庫](#審核新的儲存庫)）。

在 TLS proxy 後方時，`CARDOUT_TRUSTED_PROXY` 填入 proxy 連線來源的範圍（以逗號分隔），例如 Docker 網路的範圍；
compose 無法只在設定時才加上 `--trusted-proxy`，因此伺服器在 service 模式下讀取這個變數，在公開模式下則忽略它。

容器只會從中取得 `deploy/compose.yaml` 的 `x-cardout.environment` 所列的變數，也就是伺服器讀取的全部變數，而非整個
`.env`：除了 DSN 中的那一個，PostgreSQL 的密碼都不會進入容器。GitHub 登入的變數在兩種模式下都會傳入容器。
在公開模式下，容器監聽 `0.0.0.0`，因此伺服器會略過登入並記錄一則警告；client ID 與 secret 仍須一起設定，
且需要 `CARDOUT_SECRET`。
它以唯讀的 root filesystem 執行（`/tmp` 是 tmpfs，`/data` 是 volume），移除所有 Linux capability，並設定 `no-new-privileges`。

#### Host 設定

以下設定由 `make`、備份工作與 Compose 本身從環境變數或 `.env` 讀取；伺服器看不到它們。請在 `.env` 中寫成單純的
`KEY=value`，因為 script 不支援 `export`、`${VAR}`、跳脫字元或跨行的值。

| 設定                             | 預設                       | 說明                                          |
| -------------------------------- | -------------------------- | --------------------------------------------- |
| `CARDOUT_HOST_BIND`              | `127.0.0.1`                | 發佈埠所在的 host 位址。                      |
| `CARDOUT_HOST_PORT`              | `8080`                     | 發佈的埠。                                    |
| `CARDOUT_PROXY_TRUSTED`          | 無；共用時為 gateway       | Caddy 前方 proxy 的位址範圍，以空白分隔。     |
| `CARDOUT_MEM_LIMIT`              | `1g`                       | 一個顏色的記憶體。                            |
| `CARDOUT_CPUS`                   | `2`                        | 一個顏色的 CPU。                              |
| `CARDOUT_PIDS_LIMIT`             | `512`                      | 一個顏色的行程數，包括它的 `git` 行程。       |
| `CARDOUT_PG_MEM_LIMIT`           | `1g`                       | `postgres` 的記憶體。                         |
| `CARDOUT_PG_CPUS`                | `2`                        | `postgres` 的 CPU。                           |
| `CARDOUT_READY_WAIT`             | `60`                       | 等待新版本 `/readyz` 的秒數。                 |
| `CARDOUT_SNAPSHOT_DIR`           | `./cardout-data/snapshots` | `make up` 在升級前 dump PostgreSQL 的位置。   |
| `CARDOUT_SNAPSHOT_KEEP`          | `5`                        | 保留幾份這類副本，SQLite 也適用。             |
| `CARDOUT_STATE_DIR`              | `./cardout-data/deploy`    | `make rollback` 所用紀錄的位置。              |
| `CARDOUT_COMPOSE_FILE`           | 無                         | [共用 project][shared] 的上層檔案。           |
| `CARDOUT_SUBNET`                 | `172.31.250.0/28`          | CardOut 在那裡的網路的 subnet。               |
| `CARDOUT_GATEWAY`                | `172.31.250.1`             | 該網路的 gateway。                            |
| `CARDOUT_PROXY_ADDRESS`          | `172.31.250.2`             | `proxy` 在該網路中的固定位址。                |
| `CARDOUT_IP_RANGE`               | `172.31.250.8/29`          | 該網路其他位址的來源範圍。                    |
| `CARDOUT_BACKUP_DIR`             | 無，備份工作必填           | [每晚備份][nightly]寫入的位置。               |
| `CARDOUT_BACKUP_KEEP`            | `14`                       | 保留幾份每晚備份。                            |
| `POSTGRES_PASSWORD`              | 無                         | 管理者 `cardout` 的密碼。                     |
| `CARDOUT_APP_DB_PASSWORD`        | 無                         | `cardout_app` 的密碼。                        |
| `CARDOUT_ALLOW_WEAK_PG_PASSWORD` | 關閉                       | `1` 允許 `POSTGRES_PASSWORD` 為 `change-me`。 |

[nightly]: ../deploy/README.zh-TW.md#compose-部署的每晚備份
[shared]: #共用的-compose-project

`make up` 切換時兩個顏色同時執行，所以 host 需要單一顏色上限的兩倍。Proxy 的上限與 `postgres` 的行程數是固定的。預設值只是
起始值：請在你自己的負載下觀察 `docker stats`。Migration 超過一分鐘時請調高 `CARDOUT_READY_WAIT`，否則 `make up` 會把新版本
當成失敗；它也會延長對 `/healthz`、`postgres`，以及失敗後對先前版本的等待時間。

`make up` 也會讀取 `CARDOUT_MODE`、`CARDOUT_PUBLIC_URL`、`CARDOUT_ADMINS`、`CARDOUT_REPO_REVIEW`、
`CARDOUT_ALLOW_RLS_BYPASS` 與選擇資料庫的兩個 `CARDOUT_DB_*`，用於上述檢查。

#### Compose 中的 PostgreSQL

要使用 PostgreSQL，`pg` profile 會加入一個 `postgres:19.0-alpine3.24` 服務。在 `.env` 中設定下列變數，再執行 `make up`：

```sh
CARDOUT_DB_DRIVER=postgres
CARDOUT_DB_DSN=postgres://cardout_app:<app password>@postgres:5432/cardout?sslmode=disable
CARDOUT_APP_DB_PASSWORD=<app password>
POSTGRES_PASSWORD=<另一個密碼>
```

只有 `CARDOUT_DB_DRIVER` 為 `postgres` 時，`make up` 才會加上 `pg` profile（shell 的值優先於 `.env`）。
`make down` 一律帶上該 profile 與 `green` profile，並且仍然保留 volume。

兩個密碼都沒有預設值。`CARDOUT_APP_DB_PASSWORD` 就是 DSN 中的那一個：它屬於 CardOut 連線用的 role `cardout_app`（見
[非 superuser 的 role](#非-superuser-的-role)）。`POSTGRES_PASSWORD` 屬於管理者 `cardout`，它是 superuser。任何一個未設定或
仍是 `change-me` 時，`make up` 會在建置或啟動任何東西之前停下，以非 0 結束，並說明要設定什麼。資料庫必須名為 `cardout`，
也就是 `make up`、`make backup` 與 `make restore` 所 dump 與還原的那一個。

DSN 指向其他地方的 PostgreSQL 時，`postgres` service 仍會啟動，也仍需要 `POSTGRES_PASSWORD`；但不會檢查
`CARDOUT_APP_DB_PASSWORD` 與資料庫名稱。

只限用完即丟的本機開發資料庫：`CARDOUT_ALLOW_WEAK_PG_PASSWORD=1`（設在 shell 或 `.env`）讓 `make up` 在
`POSTGRES_PASSWORD` 為 `change-me` 時印出警告後照常啟動；它不會讓 postgres 在完全沒有密碼時啟動，也不涵蓋
`CARDOUT_APP_DB_PASSWORD`。其他值或未設定時仍會拒絕。別人也
會使用的伺服器上絕對不要設定它。

這個 profile 把資料存在 `pg-data-19` volume。PostgreSQL 18 起資料位於 `/var/lib/postgresql/<major>/docker`，
因此 volume 掛載在 `/var/lib/postgresql`。

### Rollback

有兩種：`make up` 會自行復原失敗的切換，`make rollback` 則在切換成功之後退回。

#### `make up` 失敗時

新色一拿到 leader lock 就會升級資料表，而舊 binary 遇到較新的 schema 只會回 not ready。所以切換前 `make up` 會用新
image 讀出 schema 版本（`cardout migrate version`，不 migrate 也不取 lock）；新色沒有變成 ready，或舊色停下後
`make up` 被中斷時，它會復原這次切換，並印出每個步驟：

```text
make up: new version did not become ready; rolling back to the previous version
make up: rollback: removing the new version (cardout-green)
make up: rollback: migrating the schema down from version 34 to 33
make up: rollback: the schema is back at version 33
make up: rollback: starting the previous version (cardout-blue)
make up: rollback: the previous version (cardout-blue) is ready again
```

1. 停止並移除新色，放開 leader lock。
2. schema 超過切換前讀到的版本時，用新 image 執行一次 `cardout migrate down-to <version>`；只有新 binary 帶著它新增
   的那些版本的 down migration。往下降會保留切換前寫入的每一筆資料，只刪除較新版本加入的內容。新色沒有 migrate
   時，會印出 `the schema is still at version <n>; nothing to migrate back` 並略過這一步。
3. 啟動先前的容器，最多等一分鐘（`CARDOUT_READY_WAIT` 更長時以它為準）讓它的 `/readyz` 回 ready。

新版本沒有上線，所以 `make up` 仍以非零值結束；服務由先前的版本提供。SQLite 與 PostgreSQL 都適用。切換前讀不到
schema 版本時，`make up` 會停下並印出 `make up: could not read the schema version; the running version was left in
place`，不會啟動新色。

**自動 rollback 也失敗時。** 讀不到 schema 或無法降回時，`make up` 會讓先前那一色維持停止（啟動了也只會回 not
ready），並印出手動完成的步驟：

```text
make up: rollback failed; the previous version is stopped and nothing serves. To finish by hand:
  1. deploy/compose.sh dc run --rm --no-deps -T cardout-blue migrate down-to 33 </dev/null
     (on SQLite, if that fails: deploy/compose.sh dc run --rm --no-deps cardout-blue restore --file /data/snapshots/<newest>.db)
  2. docker start <id>
See Rollback in docs/modes.md.
```

1. 先看訊息上方的錯誤，再以訊息中的版本執行 `migrate down-to`。`cardout-blue` 用的是剛建置的 image，帶有 down
   migration。
2. 使用 SQLite 時，若 down migration 失敗，改為還原 `make up` 在切換前留下的 snapshot。用
   `deploy/compose.sh dc run --rm --no-deps --entrypoint ls cardout-blue /data/snapshots` 列出並選最新的一份。該 snapshot
   之後到切換之間寫入的資料會遺失；被取代的資料庫會保留為 `cardout.db.pre-restore-<time>`。使用內附的 PostgreSQL 時，
   以 `make restore FILE=<dump>` 還原 `CARDOUT_SNAPSHOT_DIR` 中最新的 dump，它是 `make up` 在切換前留下的（見
   [使用 Compose](#使用-compose)）；使用你自己的 PostgreSQL 時，還原最近一次的 `pg_dump`。
3. 以 `docker start <id>` 啟動先前的容器，並確認
   `curl -H 'Host: 127.0.0.1:8080' http://127.0.0.1:8080/readyz` 回 `{"status":"ready"}`。先前那一色啟動後沒有變成 ready 時，`make up` 會印出
   `the previous version (<color>) did not become ready; see Rollback in docs/modes.md`；請用 `docker logs <id>`
   查看它預期的 schema 版本。

#### 以 `make rollback` 退回

每次切換成功後，`make up` 會在 `CARDOUT_STATE_DIR` 的 `rollback` 中記下目前服務的映像檔與資料表版本，以及先前的那一組。它把
每次建置標為 `cardout:<commit>`（有未 commit 的變更時加上 `-dirty`）與 `cardout:local`，並保留目前與先前的 tag。
`make rollback` 退回先前的那一個。單獨執行時不做任何變更：它印出計畫與確認方式，並以非零值結束：

```sh
make rollback
make rollback CONFIRM=cardout:<commit>
```

以先前的映像檔作為 `CONFIRM` 時：

1. 停止兩個顏色。從這裡到步驟 3 完成為止，CardOut 無法使用。
2. 先前版本的資料表版本較舊時，以目前的映像檔執行 `cardout migrate down-to <version>`。切換之後寫入的資料列會保留；較新版本
   加入的內容則連同其值一併消失。
3. 把先前的映像檔標為 `cardout:local`、啟動它，並最多等待 `CARDOUT_READY_WAIT` 秒讓 `/readyz` 就緒。

它只能退回一個版本：之後就沒有先前的版本，直到下一次 `make up`。Checkout 維持原樣，所以請一併 checkout 較舊的 commit，
否則下一次 `make up` 會再次建置並安裝較新的版本。

沒有紀錄、紀錄中沒有先前的版本、映像檔已不存在（例如執行過 `docker image prune -a`），或其他人可以寫入 state 目錄、或該目錄
屬於其他使用者時，它會拒絕且不做任何變更；最後一種情況請先以 `chown` 把它改為屬於你、再 `chmod 700`，並檢查紀錄。`make up` 不會在這樣的目錄中寫入紀錄，並會以警告說明。

**Down migration 失敗時**，CardOut 維持停止。輸出會指出 `make up` 在升級前留下的最新副本，以及還原它的指令：SQLite 為對
volume 中的 snapshot 執行 `cardout restore`；內附的 PostgreSQL 為把資料庫改名保留的指令，再執行
`make restore FILE=<dump>`（見[使用 Compose](#使用-compose)）。其他地方的 PostgreSQL 沒有這樣的副本：請以 `pg_restore`
還原你自己的備份。該副本之後寫入的資料列會遺失。接著再執行一次相同的 `make rollback CONFIRM=…`，它會發現資料表版本已是較舊的
那一個，並啟動先前的映像檔。被中斷的執行也以同樣方式完成。

### 共用的 compose project

Host 上已有一個 compose project 在執行其他服務時，CardOut 可以加入那個 project，而不自成一個：上層 compose 檔以 include
納入 `deploy/compose.yaml`，並在其上疊加 [`deploy/compose.shared.yaml`](../deploy/compose.shared.yaml)，CardOut 的 `.env`
則以 `CARDOUT_COMPOSE_FILE` 指向上層檔案。在這個共用模式下，`make up` 執行發行的映像檔
`ghcr.io/cmj0121/cardout:<version>`，絕不建置 checkout；WUD 看到新的發行版時，host 也能自行安裝（見
[自動升級](../deploy/README.zh-TW.md#共用-compose-project-的自動升級)）。`CARDOUT_COMPOSE_FILE` 未設定或為空時一切不變：
CardOut 如上自成一個 project。

範例使用 checkout `/opt/cardout`、上層檔案 `/srv/docker-compose/all-in-one.yml` 與公開 URL
`https://cards.example.com`；請換成你自己的。

#### 納入 CardOut

1. 把 checkout 交給 root，因為[升級的 unit](../deploy/README.zh-TW.md#共用-compose-project-的自動升級)以 root 執行其中的
   script；並讓 group `docker` 可以讀取 `.env`，讓其成員仍能對上層檔案執行 `docker compose`：

   ```sh
   sudo chown -R root:root /opt/cardout
   sudo chmod -R go-w /opt/cardout
   sudo chown root:docker /opt/cardout/.env
   sudo chmod 640 /opt/cardout/.env
   ```

   共用模式下，`make up` 預期 group 會讀取 `.env`，只在其他人也能讀取時才警告（`chmod 640 .env`）。

2. 在 `/opt/cardout/.env` 加入共用模式的設定，與 [service 模式](#compose)的設定以及通知管道
   （`CARDOUT_ALERT_SLACK_WEBHOOK`，或 `CARDOUT_ALERT_TELEGRAM_TOKEN` 搭配 `CARDOUT_ALERT_TELEGRAM_CHAT`）並列：

   ```sh
   CARDOUT_COMPOSE_FILE=/srv/docker-compose/all-in-one.yml
   CARDOUT_MODE=service
   CARDOUT_DB_DRIVER=sqlite
   CARDOUT_PUBLIC_URL=https://cards.example.com
   CARDOUT_HOST_BIND=127.0.0.1
   CARDOUT_HOST_PORT=8090
   CARDOUT_SUBNET=172.31.250.0/28
   CARDOUT_GATEWAY=172.31.250.1
   ```

   `CARDOUT_HOST_PORT` 請選 host 上沒有其他服務占用的埠，subnet 則選 host 的路由都不涵蓋的範圍（`ip route`）；見
   [網路](#網路)。

3. 只在沒有 `.env.image` 時建立一次空的 `.env.image`。Include 會讀取它，它不存在時，對上層檔案的每個指令都會失敗。
   之後由 `make up` 寫入；不要手動編輯。

   ```sh
   cd /opt/cardout
   [ -e .env.image ] || sudo install -m 0644 /dev/null .env.image
   ```

4. 把 CardOut 加入上層檔案。後面的 env file 優先，所以 `.env.image` 放在 `.env` 之後：

   ```yaml
   include:
     - path:
         - /opt/cardout/deploy/compose.yaml
         - /opt/cardout/deploy/compose.shared.yaml
       project_directory: /opt/cardout
       env_file:
         - /opt/cardout/.env
         - /opt/cardout/.env.image
   ```

5. 安裝一個發行版，並查看正在執行的服務：

   ```sh
   cd /opt/cardout
   sudo make up RELEASE=0.1.0
   sudo deploy/compose.sh dc ps
   ```

   第一次安裝失敗時沒有需要復原的東西：排除原因後再執行一次。

共用模式對上層 project 的要求：

- **絕對路徑。** `CARDOUT_COMPOSE_FILE` 必須是一個存在的檔案的絕對路徑，且位於 checkout 以外的目錄。否則每個指令都會拒絕，
  不做任何變更。
- **上層旁不放 `CARDOUT_*`。** Compose 讓上層檔案旁的 `.env` 優先於 include 的 env file，而 `compose.sh` 只讀
  `/opt/cardout/.env`。那個 `.env` 設定任何 `CARDOUT_*` key 時，每個指令都會拒絕並指出該 key：請把它移到
  `/opt/cardout/.env`。
- **只支援 SQLite。** `CARDOUT_DB_DRIVER` 必須是 `sqlite` 或未設定；共用模式不支援 PostgreSQL。
- **保留的名稱。** Service `proxy`、`postgres`、`cardout-blue`、`cardout-green` 與網路 `cardout` 會成為上層 project 的，
  所以上層檔案與它的其他 include 不得定義它們。
- **Profile `cardout`。** `proxy` 與兩個顏色都屬於它，所以對上層檔案單純執行 `docker compose up -d`，既不會啟動第二個寫入者，
  也不會在沒有 `Caddyfile` checksum 的情況下重建 proxy。請以 `make` 與 `deploy/compose.sh dc <args>` 操作 CardOut；後者就是
  在上層檔案的目錄執行 `docker compose -f <parent> --profile cardout <args>`，與在那裡手動輸入的指令屬於同一個 project。
- **其他服務保留。** 共用模式絕不移除 orphan。`make down` 只停止並移除 `proxy`、`cardout-blue` 與 `cardout-green`；
  volume、網路與其他每個服務都保留。
- **沒有 override。** 不會納入 checkout 的 `compose.override.yaml`，所以無法掛載 GitHub App 金鑰。

#### 以發行版取代建置

| 指令                              | 在共用模式下的作用                                               |
| --------------------------------- | ---------------------------------------------------------------- |
| `make up RELEASE=X.Y.Z`           | 拉取 `ghcr.io/cmj0121/cardout:X.Y.Z` 並切換過去。                |
| `make up`                         | 再次套用已儲存的映像檔，例如編輯 `.env` 之後；只在缺少時才拉取。 |
| `make rollback CONFIRM=<image>`   | 退回先前的發行版，並擋下（hold）它離開的那一版。                 |
| `deploy/compose.sh upgrade X.Y.Z` | 升級工作執行的切換，限於下述範圍。                               |
| `deploy/compose.sh recover`       | 完成或復原被中斷的切換（見下文）。                               |

`make up RELEASE=X.Y.Z` 在動到任何執行中的東西之前先拉取，所以拉取失敗不會改變任何東西；拉取也在取得 lock 之前，所以
緩慢的 registry 不會擋住備份；接著如上文的 `make up` 切換顏色，
新版本沒有變成 ready 時自行 rollback。新色開始服務後，它把映像檔存進 `.env.image`（`CARDOUT_IMAGE`，以及
`CARDOUT_WUD_TAGS`，WUD 要找的 tag），因此之後單純的 compose 指令與重新開機都會維持這個版本。不要在 `.env` 設定這兩者：
`compose.sh` 會自己設定。還沒有安裝任何版本時，不帶 `RELEASE` 的 `make up` 會拒絕並提示 `RELEASE=`；比已安裝版本舊的
`RELEASE` 也會被拒絕，並指向 `make rollback`。在共用模式之外，`make up` 建置 checkout，並拒絕 `RELEASE`。

Host 保留目前與先前的發行版映像檔，移除更舊的。`make rollback` 如[上文](#以-make-rollback-退回)運作，
`CONFIRM=ghcr.io/cmj0121/cardout:<先前的版本>`，並直接執行該映像檔，不會把它重新標為 `cardout:local`。

`deploy/compose.sh upgrade X.Y.Z` 是給工作用的 `make up RELEASE=X.Y.Z`：取得 lock 後，版本不比已安裝的新、不在下述範圍內，
或已被擋下時，它先以 3 結束，不做任何變更。它絕不從無到有啟動 CardOut：沒有任何顏色在執行時以 1 結束。它可自行升級的範圍：

- 主版號為 0 時，只限目前 minor 的 patch（`0.1.0` 到 `0.1.4`，不到 `0.2.0`）；
- 從 1.0 起，目前主版號的 patch 與 minor（`1.2.0` 到 `1.3.1`，不到 `2.0.0`）。

其他的都交給操作者，以 `make up RELEASE=X.Y.Z` 進行。`CARDOUT_WUD_TAGS` 跟著已安裝的版本（0.1 時為 `^0\.1\.\d+$`，
1.0 起為 `^1\.\d+\.\d+$`），因此手動升級到新的 minor 之後，WUD 會提供那個 minor 的 patch。

**被擋下**的版本列在 `CARDOUT_STATE_DIR` 的 `held` 檔案中，`upgrade` 會略過它：沒有變成 ready 的發行版，以及
`make rollback` 離開的那一版。對它執行 `make up RELEASE=` 會再試一次，成功時把它移出清單。

共用模式下，`make up`、`upgrade`、`recover` 與 `make rollback` 的結束狀態：

| 狀態 | 意義                                                                                         |
| ---- | -------------------------------------------------------------------------------------------- |
| 0    | CardOut 提供想要的版本。                                                                     |
| 3    | 只限 `upgrade`：沒有要做的事（不比較新、超出範圍，或被擋下）。                               |
| 5    | 新版本沒有變成 ready；先前的版本再次提供服務；新版本被擋下。                                 |
| 6    | Rollback 失敗，沒有任何版本在服務；journal 保留（見下文）。                                  |
| 75   | 另一個指令持有 lock；沒有任何變更。                                                          |
| 其他 | 沒有升級；執行中的版本沒被動過，或再次提供服務（拉取、磁碟、snapshot、schema、設定、signal， |
|      | 或 proxy 沒有回應）。                                                                        |

共用模式下，每個會取得 lock 的指令在 lock 被別人持有時都以 75 結束，`make backup` 也是。

#### 網路

CardOut 有自己的網路 `<project>_cardout`，subnet 為 `CARDOUT_SUBNET`（預設 `172.31.250.0/28`），gateway 為
`CARDOUT_GATEWAY`（預設 `172.31.250.1`）。Host 上的 proxy 從這個 gateway 連到 Caddy，所以共用模式下
`CARDOUT_PROXY_TRUSTED` 預設只有該 gateway（`/32`）。Caddy 本身有固定位址 `CARDOUT_PROXY_ADDRESS`（預設 `172.31.250.2`），
`CARDOUT_TRUSTED_PROXY` 預設只有這個位址（`/32`）：host 上的程序從 gateway 連到顏色，CardOut 不採信它的 header。只在要覆寫時
才設定。Docker 不會保留固定位址，所以顏色與其他容器只從 `CARDOUT_IP_RANGE`（預設 `172.31.250.8/29`）取得位址，不論啟動順序
為何，都拿不到 proxy 的位址。`CARDOUT_PROXY_ADDRESS` 必須是該 subnet 中第一個、最後一個與 gateway 以外的位址；
`CARDOUT_IP_RANGE` 必須是該 subnet 內、不含 gateway 也不含 proxy 位址的範圍。換用其他 subnet 時，兩者也要一併設定。
除非上層檔案設定了 `name:`，project 以上層檔案所在目錄命名：`/srv/docker-compose` 的網路是 `docker-compose_cardout`，
`deploy/compose.sh dc config` 會印出名稱。

Subnet、gateway 或範圍不再相符的網路會被 Compose 取代，讓正在服務的顏色斷線。因此設定與網路不一致時，`make up`、
`make rollback`、`make import`、`make restore`、沒有顏色在執行時的備份、`deploy/compose.sh recover` 與
`deploy/compose.sh dc run|up|create` 都會拒絕，不做任何變更；設定彼此不相容時也會拒絕。舊版 CardOut 建立的網路沒有範圍，
因此在重建之前都會被拒絕。要套用新的 subnet、gateway、範圍或 proxy 位址，或讓舊網路取得範圍，請讓 CardOut 短暫停機：

```sh
cd /opt/cardout
sudo make down
docker network rm docker-compose_cardout   # <project>_cardout
sudo make up
```

#### 在 nginx 後方

Host 上的 nginx 已在為其他網站終止 TLS 時，讓它把流量轉給 `127.0.0.1:8090` 上的 Caddy（即上面的 `CARDOUT_HOST_BIND` 與
`CARDOUT_HOST_PORT`）。它必須傳遞 `Host`、送出 `X-Forwarded-Proto: https`、使用 HTTP/1.1，並讓 event stream 持續流動：

```nginx
server {
    listen 443 ssl;
    server_name cards.example.com;
    ssl_certificate     /etc/letsencrypt/live/cards.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/cards.example.com/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

若還沒有其他 server 這樣做，請把 port 80 轉址到它。不要加上拒絕沒有 `User-Agent` 請求的規則：API 與 webhook 的用戶端可能
不送。nginx 從網路的 gateway 連入，Caddy 預設信任它，所以 Caddy 會把 `X-Forwarded-Proto: https` 與 client 位址傳下去，而
信任 Caddy 位址的 CardOut 會採信。Caddy 分不出 nginx 與 host 上的其他程序，它們都從同一個 gateway `/32` 連入：任何本機程序
都能經由發布的 port 送出 `X-Forwarded-For` 與 `X-Forwarded-Proto`，決定 rate limit 與稽核日誌記下的 client 位址。請讓 port
留在 `127.0.0.1`，並且不要在 host 上執行不受信任的程式。請確認 CardOut 日誌中的位址是真正的 client（`sudo deploy/compose.sh dc logs cardout-blue`，
或 `cardout-green`），以及 `curl -sI https://cards.example.com/` 顯示 `Strict-Transport-Security`。

#### 中斷的切換

共用模式下，切換會留下一份 journal，即 `CARDOUT_STATE_DIR` 中的 `switch` 檔案：從建立新色之前，或 `make rollback` 停止任何
東西之前，一直到切換完成或復原為止。被強制終止、重新開機或斷電時，它可能留下來，而且沒有任何版本在服務，因為 Docker
兩個顏色都不會再啟動。這時：

```sh
cd /opt/cardout
sudo deploy/compose.sh recover
```

新色變成 ready 時它完成切換；否則先前那一色 ready 時保留它，或移除新色、以新映像檔把 schema 降回，再啟動先前的版本。
沒有 journal 時它什麼都不做。`make up`、`make rollback` 與 `upgrade` 會自行先 recover，有 journal 時 `make import`、
`make restore` 與 `make backup` 會拒絕，`cardout-recover.service` 則在開機時執行它。`make down` 會保留 journal，並警告下一次 recover
（包括開機時那一次）會再次啟動 CardOut。

復原失敗時，指令以 6 結束、把 journal 標為 `stuck=1`，並印出該怎麼做：看錯誤訊息、排除原因（拉取、磁碟、Docker），再執行
一次 `sudo deploy/compose.sh recover`。升級工作會把 stuck 的 journal 留給你，並發出通知。先前的版本永遠無法再變成 ready 時，
例如它的映像檔已從 host 與 registry 消失，recover 就無法完成。只有在這種情況下，並且在 CardOut 已提供你要的版本，或你要
安裝一個 schema 與資料庫相符的版本時，才手動移除 journal：

```sh
sudo cat /opt/cardout/cardout-data/deploy/switch      # 這次切換取代了什麼
sudo rm /opt/cardout/cardout-data/deploy/switch
sudo make up RELEASE=X.Y.Z
```

沒有 journal 之後，就再也沒有東西會復原那次切換，它的 schema migration 也會留著。使用 SQLite 時，切換前的 snapshot 可以
帶回較舊的 schema（見[`make up` 失敗時](#make-up-失敗時)）。

#### 會略過防護的指令

`make` 與 `deploy/compose.sh` 在改變任何東西之前會取得 lock、保留 journal 並檢查網路。以下指令這些都不做：

- **手動輸入的 `docker compose -f <parent> --profile cardout run` 或 `up`**：subnet 改過時，它會取代網路、讓正在服務的
  顏色斷線，而 `up` 可能同時啟動兩個顏色，或在沒有 `Caddyfile` checksum 的情況下重建 proxy。請使用 `make up` 或
  `deploy/compose.sh dc run|up`。
- **不帶 service 名稱的 `deploy/compose.sh dc down`、`stop` 或 `rm`**：`dc` 會把它們交給 compose，作用於整個上層 project，
  所以 `down` 會移除其中每個服務與它的網路，`stop` 與 `rm` 也會動到每個服務。請使用 `make down`，或指名 `proxy`、
  `cardout-blue` 與 `cardout-green`。

## CI 與發行

`.github/workflows/ci.yml` 在每次 push 到 `main` 與每個 pull request 時執行：

| Job           | 檢查內容                                                                         |
| ------------- | -------------------------------------------------------------------------------- |
| `test`        | `make test`：pre-commit、`gofmt`、`go vet`、測試與 85% 覆蓋率門檻。              |
| `test-pg`     | 以 `postgres:19.0-alpine3.24` 服務執行 `make test-pg`。                          |
| `e2e`         | 以 Chrome 執行 `make e2e`，SQLite 與同一個 PostgreSQL 映像檔各一次；失敗時把     |
|               | `cardout serve` log 與截圖上傳成 artifact `e2e-<db>`。                           |
| `docker`      | `docker build`，執行容器並確認 `/robots.txt` 有回應，再以 service 模式執行，     |
|               | 確認 `/api/v1/repos` 不帶 bearer token 時回應 `401`、帶上時回應 `200`。          |
| `govulncheck` | 固定版本的 [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck)。 |

Push 以 `v` 開頭的 tag 會執行 `.github/workflows/release.yml`，它先執行上述 CI job 與 SQLite、PostgreSQL 兩種資料庫的
[壓力測試](build.zh-TW.md#壓力測試)，都通過後再以 `.goreleaser.yaml` 執行 [GoReleaser](https://goreleaser.com)，發布一個 GitHub release，內含：

- 六個執行檔，涵蓋 Linux、macOS 與 Windows 的 `amd64` 與 `arm64`，打包為 `tar.gz`（Windows 為 `zip`），
  內附 README 與授權條款；
- `checksums.txt`，以及由 git 歷史產生的 changelog；
- 多架構（`linux/amd64`、`linux/arm64`）映像檔 `ghcr.io/cmj0121/cardout:<version>`，非 prerelease 時另加 `latest` tag。

Base image 以 tag 加 digest 固定，action 以 commit SHA 固定；Dependabot（`.github/dependabot.yml`）
每週開 pull request 更新它們與 Go module。
它不會更新 `ci.yml` 中 `postgres` service 的映像檔；請手動與 `deploy/compose.yaml` 保持一致。

新的 GHCR package 一開始是私有的。第一次發行後，請在 GitHub 上該 package 的設定中手動改為公開一次。
要在本機檢查發行流程而不實際發布，請執行：

```sh
goreleaser release --snapshot --clean
```

## 接下來

| 功能         | 說明                                                                  |
| ------------ | --------------------------------------------------------------------- |
| **Webhook**  | 連結的 GitHub App 的 webhook 送達伺服器，讓它立即回應 push 與 issue。 |
| **寬限期**   | 超過方案上限的 workspace 有一段寬限期，之後轉為唯讀。                 |
| **稽核日誌** | Owner 與 admin 可查看誰變更了 workspace 的成員、授權、token 與設定。  |
