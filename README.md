# Navidrome 网易云音乐元数据插件

> 本插件基于 Navidrome 官方的 [apple-music-plugin](https://github.com/navidrome/apple-music-plugin) 改造而来——继承了其成熟的整体机制（艺术家 ID 解析、多级缓存与负缓存、专辑名三段式匹配、能力开关等），并将数据源整体替换为 [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi) 兼容的 HTTP API：原本依赖 HTML 刮削的简介、图片、相似艺术家等能力，全部改为直接调用结构化 JSON 接口，更稳定也更快速。

本版使用 [Navidrome v0.66.0](https://github.com/navidrome/navidrome/releases/tag/v0.66.0) 对应的 Go PDK，已在该版本验证插件加载。旧版 Navidrome 未做回归验证。

This plugin fetches artist and album metadata from Netease Cloud Music (网易云音乐) through a [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi)-compatible HTTP API — no API key required for most endpoints.
It provides artist biographies, images, similar artists, top songs, album artwork, and album editorial notes.

## Features

- Fetches artist biographies via `/artist/detail`
- Retrieves artist images in multiple sizes (1500x1500, 600x600, 300x300) via Netease image resizing (`?param=WxH`)
- Retrieves album artwork in multiple sizes
- Fetches album editorial notes and Netease album URLs
- Discovers similar artists via `/simi/artist` (requires login cookie)
- Fetches artist hot songs via `/artist/top/song`
- Fetches LRC lyrics (with Chinese translation when available) via `/lyric/new`, falling back to `/lyric`
- Provides Netease Cloud Music artist page URLs
- Multiple API endpoints: configure several mirrors — random order per request with one automatic failover when a mirror is down or rate-limited
- **艺术家全字匹配开关**：开启后，搜索不到与艺术家名称完全一致的结果时不再猜测，而是跳过交给下一个 agent（如 last.fm / ListenBrainz）刮削——两个 agent 配合使用匹配更准，也避免缓存错误的艺术家 ID
- **艺术家 ID 映射文件**：在音乐库中维护一个 JSON 文件，手工指定"艺术家名（支持 `;` 分隔的多个别名）→ 网易云 ID"，保存插件配置或修改文件后自动加载进内存，优先级高于自动搜索
- Artist, album and song lookup misses are cached for two hours. Empty lyrics use the lyrics TTL.

## Installation

1. 从 [Releases 页面](https://github.com/yuehei/netease-music-plugin/releases/)下载最新的 `netease-music.ndp`（或自行构建）
2. Copy it to your Navidrome plugins folder. Default location: `<navidrome-data-directory>/plugins/`
3. Add `netease-music` to the `Agents` [configuration option](https://www.navidrome.org/docs/usage/configuration/options/#advanced-configuration). For example:
   ```toml
   # navidrome.toml
   Agents = "netease-music,deezer,lastfm"
   ```
   Or using an environment variable:
   ```
   ND_AGENTS=netease-music,deezer,lastfm
   ```
   The order determines priority — agents are tried in the specified order until one succeeds.
4. Open Navidrome and go to **Settings > Plugins > 网易云音乐元数据代理**
5. Configure the plugin (see [Configuration](#configuration) below)
6. Toggle the plugin to **Enabled**

## Configuration

### 按需要开启功能

| 使用场景 | 设置建议 |
|---|---|
| 只补充艺术家资料 | 填写 API 地址，把 `netease-music` 加入 `Agents`。无需登录网易云。 |
| 补充专辑封面 | 在「艺术家与专辑」中开启「专辑封面」，已缓存的封面可能需要在 Navidrome 中手动刷新。 |
| 给只显示一条歌词的播放器使用 | 开启「启用歌词」，选择「双语合并」，并把 `netease-music` 加入 `LyricsPriority`。 |
| 本地歌词优先 | 例如设置 `LyricsPriority = ".lrc,embedded,netease-music"`。如还使用其他格式，请保留对应来源。 |
| 经常匹配到翻唱或其他版本 | 打开「严格匹配歌词」。若中外文别名较多，可以保持关闭以提高命中率。 |

Access the plugin configuration in Navidrome: **Settings > Plugins > 网易云音乐元数据代理**

### Configuration Fields

#### API 地址
- **默认值**：*（空，安装后必须自行填写）*
- **说明**：NeteaseCloudMusicApi 兼容服务的 Base URL，每行填写一个
- **工作方式**：多个镜像随机分摊请求，每次最多尝试两个。网络错误、403、服务端错误或无效响应会暂避该镜像 60 秒。若剩余镜像都只是暂时故障，随机试一个。
- **限流退避**：HTTP 429 或业务码 405、429、460、462 按镜像冷却。优先读取 `Retry-After` 的秒数或 HTTP 日期，缺失或无效时使用 60 秒，最长 3600 秒。单地址同样生效。只有所有已配置镜像都确认限流，才通过 `agent(retry_later:秒数)` 通知 Navidrome 暂停元数据查询，最早可用时再试。未尝试的镜像、登录失效和 403 不会单独触发整插件退避。歌词请求遵守同一冷却时间。
- **示例**：
  ```
  https://api.example.com
  https://mirror.example.com/api/
  ```
- 地址须以 `http://` 或 `https://` 开头，可包含路径前缀。插件会跳过重复地址以及带有账号、查询参数或片段的地址。
- **v0.66.0 主机限制**可在插件设置中开启。请把所有 API 镜像的主机加入允许列表，启用后留空会阻止全部网络请求。内网域名还需放行对应 IP 或 CIDR。以下示例请按实际主机替换，在 Navidrome 使用的配置及数据目录下执行。
  ```sh
  navidrome plugin edit netease-music --restrict-hosts --allowed-hosts api.example.com,mirror.example.com
  ```
- **自部署**：可以从 [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi) 项目（或其增强分支）部署自己的实例，并把地址填到这里
- **注意**：未配置时插件所有能力都会报错 `api_endpoints not configured`，填写后恢复

#### 隐私与日志

搜索会把歌手、歌名等查询信息发送到所配置的镜像。插件不会把本地文件路径作为搜索参数发送。宿主的 Trace 日志和反向代理可能记录完整请求 URL，分享日志前请移除私人地址、查询信息及凭据。插件配置、缓存数据库及备份可能含登录信息、文件路径或曲目记录，请勿公开。

#### MUSIC_U Cookie
- **默认值**：*（空）*
- **说明**：网易云音乐登录态 Cookie 中 `MUSIC_U` 的值
- **用途**：仅 `/simi/artist`（相似艺术家）使用。未配置时直接跳过，过期返回 `301` 时交给下一个代理。
- **获取方式**：在浏览器登录网易云音乐网页版，打开开发者工具（Application > Cookies）复制 `MUSIC_U` 的值
- **安全提示**：只有 HTTPS 镜像及 HTTP 回环地址（`127.0.0.1`、`[::1]`）可收到 `Cookie: MUSIC_U=…` 请求头，请只配置可信的 HTTPS 地址。仅有非回环 HTTP 地址时跳过相似艺术家，匿名接口仍可用。带 Cookie 的请求不会跟随重定向，请填写最终地址，并确认代理会转发 Cookie 请求头。

#### 元数据缓存天数
- **默认值**：`7`
- **说明**：拉取到的元数据（简介、图片、相似艺术家等）缓存多少天后重新获取；歌词相关缓存（歌曲 ID、歌词）单独由"歌词缓存天数"控制
- **注意**：自动匹配的艺术家 ID 长期缓存，可用手动映射纠正；"未找到"的结果（无匹配的艺术家或专辑）缓存 2 小时，避免重复请求

#### 艺术家全字匹配
- **默认值**：关闭
- **说明**：开启后，`/search?type=100` 的结果中没有与艺术家名称完全一致（忽略大小写）的条目时，不再回退到第一个候选，而是本插件直接跳过（返回"无结果"）
- 切换全字匹配后，下次查询会按新规则重新解析艺术家 ID。两种模式的专辑封面和简介缓存独立。
- **配合使用**：Navidrome 会继续调用 Agents 列表中的下一个 agent（如 `lastfm`、`listenbrainz`），由它们完成这位艺术家的刮削——网易云只提供能精确匹配的 ID，其余交给更擅长的 agent，整体匹配更准，且不会把错误的 ID 永久写进缓存
- **建议**：已映射到错误 ID 的艺术家，可配合下面的"艺术家 ID 映射文件"手工纠正

#### 艺术家 ID 映射文件
- **默认值**：*（空）*
- **说明**：音乐库内一个 JSON 文件的**相对路径**（如 `meta/artist-ids.json`），固定从**默认音乐库**（library id = 1）读取。手工维护"艺术家名 → 网易云 ID"映射。命中的艺术家直接使用配置的 ID 并同步更新缓存，优先级高于自动搜索匹配
- **文件格式**：键为艺术家名称，支持用英文分号 `;` 分隔多个别名（全部指向同一个 ID）；值为网易云艺术家 ID（数字或数字字符串），非法条目忽略。完整示例见 [example/artist-ids.json](example/artist-ids.json)
  ```json
  {
    "i-dle;G(idle);(G)I-DLE;G(I-DLE)": 14055085,
    "Miyeon;曺薇娟;조미연": 15249075
  }
  ```
- **名称匹配规则**：仅做**转小写 + 去首尾空白**两个归一化（`Miyeon` = `MIYEON` = ` miyeon `），**标点/括号/内部空格不归一化**（`G(idle)` ≠ `(G)I-DLE`）——库里标签是什么写法，就在别名里列出什么写法；全角半角、多艺术家组合（`A • B`）也不会拆分或转换
- **动态加载**：Navidrome 插件没有"配置已保存"回调，插件采用等价策略：**保存插件配置**（路径变化）立即重新加载；**直接在音乐库里编辑该文件**后，最迟 60 秒内检测到 mtime/大小变化并自动重载。由于 Navidrome 为**每次插件调用创建新的 wasm 实例**（实例内存不共享），解析结果通过宿主的 Cache 服务（进程内存、按插件隔离、全实例共享，需要 `cache` 权限）保存——60 秒节流跨所有实例生效，正常解析不再重复读文件。检测到变动重载时会写一条 Info 日志（含新旧条目数），便于确认生效
- **权限**：请授予默认音乐库（ID 1）的只读访问权限。若单独授权后读取失败，请先核对文件路径和库 ID
- **纠错**：手动映射生效后，插件按新 ID 查询专辑封面和简介。删除本版已记录的手动映射后，下次解析艺术家时重新搜索。旧版未标记来源的 ID 无法自动区分。

#### 启用歌词
- **默认值**：关闭
- **说明**：通过"歌手 + 歌名"搜索单曲（`/search?type=1`），再经 `/lyric/new`（失败回退 `/lyric`）抓取 LRC 歌词，并自动把网易云混在 LRC 里的 JSON 元信息行（作词/作曲等）转换成标准 LRC 时间标签
- **展示形态**：由"歌词显示方式"决定（见下），默认原文第一条、翻译 `lang=zh` 第二条
- **多端展示说明**：OpenSubsonic `getLyricsBySongId` 的 `structuredLyrics` 本身支持多条（每条独立 `lang`）；支持多歌词的客户端（Navidrome Web UI、Symfonium、Substreamer、Feishin 等）默认取第一条或提供语言切换。仅支持旧版 `/rest/getLyrics` 的老客户端拿不到插件歌词（Navidrome 服务端限制）
- **缓存**：歌曲 ID 与歌词均按"歌词缓存天数"缓存；只有两个歌词接口均成功且内容为空时才缓存“无歌词”。请求失败或接口报错不会写入空歌词缓存
- **记录曲目路径**：缓存歌词时会一并记录该曲目在音乐库内的相对路径（依赖 `library.filesystem` 权限，Navidrome 在请求中提供），供 [scripts/export_lyrics.py](scripts/export_lyrics.py) 写回
- **找不到歌词时**：插件返回"无歌词"，Navidrome 会尝试下一个歌词来源

#### 严格匹配歌词
默认关闭，保留原有的宽松搜索。开启后，歌名和首位歌手必须同时匹配（忽略大小写及首尾空格），缺少歌手时跳过。合唱曲优先使用曲目标签中的首位歌手。两种模式分别缓存搜索结果，切换后无需清理缓存。同一歌手同名的不同录音仍可能混淆。

#### 同名歌曲的版本选择

在一次搜索的前 5 个结果中，先找歌名和歌手都吻合的候选，再按原有规则考虑歌手部分匹配。仅在同一级别内比较时长和专辑，平分时保留搜索顺序。宽松模式没有合适候选时仍回退到首个有效结果。

| 比较项 | 分数 |
|---|---|
| 时长差不超过 2、5、10 秒 | 分别加 30、20、10 分，只取一档 |
| 时长差超过 30 秒 | 减 30 分 |
| 专辑全名一致、仅基础名一致 | 分别加 20、10 分，只取一档 |
| 缺少对应数据 | 该项不计分 |

不为评分请求歌曲详情。缓存键包含专辑和四舍五入到秒的时长，升级后有这些标签的歌曲首次查询会重新搜索。未返回的版本无法通过排序找回，可手动指定。

#### 歌曲 ID 映射

在「歌词」下的「歌曲 ID 映射」中直接粘贴 [JSON 数组](example/song-ids.json)，无需提供文件路径。只需填错配的歌曲。示例中的 ID 是数字。

```json
[
  {"artist":"周杰伦","title":"晴天","album":"叶惠美","id":186016},
  {"libraryId":1,"path":"周杰伦/叶惠美/晴天.flac","id":186016}
]
```

路径规则优先，其次是歌手、歌名和专辑，最后是歌手和歌名。同级取第一条。路径区分大小写，必须是曲目在音乐库中的相对路径。可用 `libraryId` 限制库，路径和库 ID 需要相应库的只读权限。歌手按当前搜索模式取值，严格模式优先使用首位歌手。手动规则优先于搜索缓存，移除后恢复自动结果。格式错误的 JSON 会记录警告并回退到自动查询。

#### 歌词显示方式
- **默认值**：`原文与译文分开（客户端选择）`
- **可选值**：
  - **原文与译文分开**：原文与中文翻译各一条下发（翻译 `lang=zh`），由客户端自行决定显示哪一条
  - **双语合并**：按时间轴把翻译合并进原文，输出单条 LRC，每行为"原文（译文）"；支持副歌多个时间标签，译文与原文相同时不重复显示。时间戳对不齐的行保持原样，翻译独有的行丢弃
  - **仅中文翻译**：仅输出中文翻译这一条
  - **原文＋罗马音**：按时间轴合并网易云提供的 `romalrc`，不自动生成读音。
  - **原文＋罗马音＋中文翻译**：在同一行依次追加读音和译文，省略缺失及重复内容。
- 缺少译文或读音时保留可用内容。旧缓存首次选择罗马音模式时会尝试补取，失败仍可显示旧歌词。

#### 歌词缓存天数
- **默认值**：`7`
- **说明**：歌词相关缓存（单曲搜索结果 `song:*`、`exact:song:*` 与歌词 `lyrics:*`）多少天后重新获取，独立于“元数据缓存天数”；歌词基本不变，可按需调大以减少重复请求

#### 缓存诊断与清理

使用 Python 3 标准库运行 [缓存工具](scripts/cache_tool.py)。请指定本插件的 KVStore。示例中的路径按实际部署修改。

```sh
DB=/data/plugins/netease-music/kvstore.db
python3 scripts/cache_tool.py "$DB" stats
python3 scripts/cache_tool.py "$DB" find 晴天
python3 scripts/cache_tool.py "$DB" find 186016
python3 scripts/cache_tool.py "$DB" delete --key 'lyrics:186016'
python3 scripts/cache_tool.py "$DB" delete --expired
```

`find` 按键或歌曲 ID 查询，显示选中版本的歌手、专辑、时长（毫秒）、缓存到期时间及歌词各部分是否存在。旧记录可能缺少匹配详情。开启 Navidrome Debug 日志后，可在新搜索时查看 `song candidate` 的匹配等级和分数。手动映射不写入自动搜索缓存，可查 `manual song match` 日志。

删除命令默认只预览。**停止 Navidrome 后**，在原命令末尾追加 `--apply` 执行，工具会先在数据库旁创建带时间戳的完整备份。删 `song:` 或 `exact:song:` 的完整键可重新匹配；删 `lyrics:` 键仅重新获取歌词。工具不改音乐文件或镜像健康状态。

#### 导出缓存歌词到音乐库（scripts/export_lyrics.py）

`cachedLyrics` 缓存位于 Navidrome 插件 KVStore（SQLite，每插件一个库）：
`<navidrome数据目录>/plugins/<插件名>/kvstore.db`。`scripts/export_lyrics.py` 读取其中所有歌词缓存，
按缓存里记录的曲目路径写回音乐库——生成同名 `.lrc` 文件或内嵌音频标签：

```sh
python3 scripts/export_lyrics.py \
  --db      /var/lib/navidrome/plugins/<插件名>/kvstore.db \  # KVStore 位置（必填）
  --library /music \                                          # 音乐库根目录（必填）
  [--mode lrc|tags|both]      # 写回方式：lrc=同名 .lrc（默认），tags=内嵌标签，both=两者
  [--include-translated]      # 中文翻译追加在原文后（空行隔开）
  [--dry-run] [--force]       # 只打印计划 / 覆盖已有
```

- `tags` 模式需要 [mutagen](https://mutagen.readthedocs.io/)（`pip install mutagen`）：mp3 → USLT、flac/ogg → LYRICS、m4a → ©lyr
- KVStore 为 SQLite WAL 模式，Navidrome 运行期间也可安全只读导出
- 注意：旧缓存条目（本功能上线前写入的）没有记录路径，会显示为"缺少路径"并跳过，待缓存过期重取后自动补上

#### 艺术家与专辑
专辑按每页最多 200 张查询，找到全名匹配即停止。最多查 10 页，翻页中断或达到上限时不缓存“未找到”。

默认开启艺术家主页、简介、头像、热门歌曲、相似艺术家和专辑简介与链接。专辑封面和歌词需手动开启。未填写 `MUSIC_U` 时自动跳过相似艺术家。

### 安装注意事项（Library 权限与 Lyrics 生效条件）

1. **Library 权限（一次性授权）**：插件需要音乐库文件系统**只读**权限（读取艺术家 ID 映射文件、获取曲目路径）。首次启用时会要求授权音乐库：
   - 按需选择音乐库。v0.66.0 可仅授权一个库加载插件，使用映射文件时应包含默认库（ID 1）
   - **不要**开 "Allow write access"（插件只读，从不写音乐库）
   - 授权一次后永久生效，重启不再提示
   - **更新插件包**（替换 .ndp 文件）后插件会被重置为禁用，需重新启用并重新授权
2. **歌词要生效**，必须把插件名加进 Navidrome 的 `LyricsPriority` 配置（歌词来源优先级），否则 Navidrome 不会调用任何歌词插件：
   ```toml
   # navidrome.toml
   LyricsPriority = "netease-music,.ttml,.yaml,.yml,.elrc,.lrc,.srt,.txt,embedded"
   ```
3. **配置修改需重启**：插件配置（如 API 地址）在插件实例启动时快照，改配置后需重启 Navidrome 才对新实例生效。

## How It Works

### Plugin Capabilities

The plugin implements seven metadata provider capabilities plus a lyrics capability:

| Capability             | Purpose                                                              |
|------------------------|----------------------------------------------------------------------|
| **GetArtistURL**       | Returns the Netease Cloud Music artist page URL                      |
| **GetArtistBiography** | Fetches artist biography via `/artist/detail`                        |
| **GetArtistImages**    | Retrieves artist images in three sizes                               |
| **GetSimilarArtists**  | Discovers similar artists via `/simi/artist` (login cookie required) |
| **GetArtistTopSongs**  | Fetches hot songs via `/artist/top/song`                             |
| **GetAlbumImages**     | Retrieves album artwork in three sizes via `/artist/album`           |
| **GetAlbumInfo**       | Returns album editorial notes and the Netease album URL              |
| **GetLyrics**          | Resolves the song by artist:title, fetches LRC lyrics (+ translation)|

### Host Services

| Service     | Usage                                                                       |
|-------------|-----------------------------------------------------------------------------|
| **HTTP**    | NeteaseCloudMusicApi calls against the configured endpoints                 |
| **KVStore** | Cache artist ID mappings and fetched metadata to reduce external requests   |
| **Cache**   | Share the parsed overrides file state across plugin instances (in-memory) |
| **Config**  | User-configurable API endpoints, MUSIC_U cookie, and cache TTL              |
| **Library** | Read-only access to the artist ID overrides file inside the music library   |
| **Logging** | Debug and error logging for troubleshooting                                 |

### Flow

1. **Artist lookup** — Searches `/search?type=100` by artist name and caches the Netease artist ID. The manual overrides file (if configured) takes precedence and refreshes the cache; with **exact-match-only** enabled a fuzzy miss skips the plugin so the next agent takes over. 并发的首次解析各自搜索一次（Navidrome 的 wasm 实例无法真实等待——宿主仅提供真实墙钟，单调时钟为虚拟，`time.Sleep` 不消耗真实时间），结果幂等写入 KVStore，后续调用全部命中缓存，重复上限为 Navidrome 的调用并发度（实测 ≤2）
2. **Artist detail** — Fetches `/artist/detail?id=…` for biography and images (one call serves both capabilities)
3. **Similar artists** — Fetches `/simi/artist?id=…` with the configured cookie; degrades gracefully on `301`
4. **Album lookup** — Resolves the artist ID, lists the artist's albums via `/artist/album?id=…&limit=200`, then matches the album name locally
5. **Lyrics** — Resolves the song via `/search?type=1` (title+artist), fetches `/lyric/new?id=…` (fallback `/lyric?id=…`), normalizes embedded JSON meta lines into standard LRC, and returns the translation as a second entry when available
6. **Endpoint selection** — Up to 2 endpoints are tried in random order per request (first pick + one failover); when a mirror is unreachable (transport error, non-200 status) or rate-limited (API code 405/429/460/462) one other mirror is tried automatically, and an error is returned when the attempt budget is exhausted
7. **Caching** — Stores results in KVStore with configurable TTL; caches artist, album and song lookup misses for two hours. Empty lyrics use the lyrics TTL. Rate limiting and other API-level failures are NOT cached, so the next scan retries them

### Data Sources

| Source                       | Path                                    | Data                                   |
|------------------------------|-----------------------------------------|----------------------------------------|
| `{endpoint}/search`          | `?keywords=…&type=100`                  | Artist ID resolution                   |
| `{endpoint}/search`          | `?keywords=…&type=1`                    | Song ID resolution (lyrics)            |
| `{endpoint}/artist/detail`   | `?id=…`                                 | Biography, images                      |
| `{endpoint}/simi/artist`     | `?id=…` (login required)                | Similar artists                        |
| `{endpoint}/artist/top/song` | `?id=…`                                 | Top songs                              |
| `{endpoint}/artist/album`    | `?id=…&limit=200&offset=…`                       | Album artwork, album ID                |
| `{endpoint}/album`           | `?id=…`                                 | Album editorial notes                  |
| `{endpoint}/lyric/new`       | `?id=…` (fallback `/lyric?id=…`)        | LRC lyrics, Chinese translation        |

### Files

| File                           | Description                                       |
|--------------------------------|---------------------------------------------------|
| [main.go](main.go)             | Plugin implementation — all metadata capabilities |
| [artist.go](artist.go)         | Artist ID resolution, caching, and matching       |
| [song_match.go](song_match.go) | 歌曲版本评分、手动规则及缓存键 |
| [album.go](album.go)           | Album matching and detail fetching                |
| [lyrics.go](lyrics.go)         | Song search, lyric fetching, and LRC normalization |
| [overrides.go](overrides.go)   | Artist ID overrides file loading (with aliases)   |
| [helpers.go](helpers.go)       | Config, HTTP, and KV store helpers                |
| [scripts/export_lyrics.py](scripts/export_lyrics.py) | 把缓存的歌词导出并写回音乐库（.lrc/标签） |
| [example/artist-ids.json](example/artist-ids.json) | 艺术家 ID 映射文件示例（多别名写法） |
| [manifest.json](manifest.json) | Plugin metadata and permission declarations       |
| [Makefile](Makefile)           | Build automation                                  |

## Building

### Prerequisites
- **Recommended**: [TinyGo](https://tinygo.org/getting-started/install/) (produces smaller binary size)
- **Alternative**: Standard Go 1.25+ (larger binary but easier setup)

### Quick Build (Using Makefile)
```sh
# Go race tests and Python cache-tool tests (requires Python 3)
make test

# End-to-end test with Docker
make test-docker

# Build plugin.wasm
make build

# Create distributable plugin package
make package
```

The `make package` command creates `netease-music.ndp` containing the compiled WebAssembly module and manifest.

Docker 测试使用 `deluan/navidrome:0.66.0` 和 `python:3.13-alpine`，创建独立的临时库、静音音轨和模拟 API。测试期间仅允许容器内回环通信，不发布端口，不挂载本机音乐库。退出时删除测试容器及匿名卷。使用 Colima 时可运行 `DOCKER_CONTEXT=colima make test-docker`。

### Manual Build Options

#### Using TinyGo (Recommended)
```sh
# Install TinyGo first: https://tinygo.org/getting-started/install/
tinygo build -opt=2 -scheduler=none -no-debug -o plugin.wasm -target wasip1 -buildmode=c-shared .
zip netease-music.ndp plugin.wasm manifest.json
```

#### Using Standard Go
```sh
GOOS=wasip1 GOARCH=wasm go build -trimpath -buildvcs=false -buildmode=c-shared -o plugin.wasm .
zip netease-music.ndp plugin.wasm manifest.json
```

### Output
- `plugin.wasm`: The compiled WebAssembly module
- `netease-music.ndp`: The complete plugin package ready for installation
