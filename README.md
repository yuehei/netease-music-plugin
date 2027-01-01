# Navidrome 网易云音乐元数据插件

本插件为 Navidrome 补充网易云音乐的艺术家资料、专辑信息和同步歌词。安装前请准备一个兼容 [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi) 的服务地址。插件不内置公共服务地址，只有查询相似艺术家需要网易云登录凭据。

本项目基于 Navidrome 官方的 [Apple Music 插件](https://github.com/navidrome/apple-music-plugin) 改造，使用 [Navidrome v0.66.0](https://github.com/navidrome/navidrome/releases/tag/v0.66.0) 对应的 Go 插件开发包，已在该版本完成加载和接口测试。旧版 Navidrome 尚未做回归测试。

[安装与启用](#安装与启用) · [插件设置](#插件设置) · [歌词](#歌词) · [缓存与导出](#缓存与导出) · [工作原理](#工作原理) · [构建与测试](#构建与测试)

## 主要功能

- **艺术家资料**包括主页、简介、头像、热门歌曲和相似艺术家。支持智能、严格和宽松三种匹配模式，也可以为多个别名指定同一个网易云 ID。
- **专辑信息**包括封面、简介和网易云专辑链接。头像和封面均提供 1500 × 1500、600 × 600、300 × 300 三种尺寸。
- **同步歌词**支持原文、中文翻译和罗马音。插件根据歌名、歌手、时长和专辑名区分不同录音，也可以手动指定歌曲 ID。
- **多镜像与缓存**支持在接口故障或限流时切换镜像。元数据和歌词可分别设置缓存时间。

## 安装与启用

1. 从[版本发布页](https://github.com/yuehei/netease-music-plugin/releases/)下载 `netease-music.ndp`，也可以[自行构建](#构建与测试)。
2. 将安装包复制到 Navidrome 的插件目录，默认位置为 `<Navidrome 数据目录>/plugins/`。
3. 在 `navidrome.toml` 的 [`Agents` 配置项](https://www.navidrome.org/docs/usage/configuration/options/#advanced-configuration) 中加入 `netease-music`。Navidrome 按从左到右的顺序尝试各个来源，优先使用排在前面的来源。请保留仍需使用的其他来源。

   ```toml
   Agents = "netease-music,deezer,lastfm"
   ```

   使用环境变量部署时，可改用以下设置。

   ```sh
   ND_AGENTS=netease-music,deezer,lastfm
   ```

4. 如需歌词，请将 `netease-music` 加入 `LyricsPriority`。以下示例优先使用网易云歌词。若想优先使用本地歌词，可将 `netease-music` 移到列表末尾。

   ```toml
   LyricsPriority = "netease-music,.ttml,.yaml,.yml,.elrc,.lrc,.srt,.txt,embedded"
   ```

5. 修改配置文件或环境变量后，重启 Navidrome。进入「设置 → 插件 → 网易云音乐元数据代理」，填写 [API 地址](#api-地址)，按需打开「启用歌词」和「专辑封面」。
6. 至少选择一个音乐库并授予**只读权限**，然后启用插件。使用艺术家映射文件时，请包含默认音乐库（ID 为 `1`）。插件读取映射文件和获取曲目路径都不需要写入权限。

**更新插件**时，替换同名 `.ndp` 文件后，请重新启用插件并按提示授权音乐库。修改插件设置后，请重启 Navidrome 以加载新配置。

## 插件设置

在「设置 → 插件 → 网易云音乐元数据代理」中调整以下选项。

### 按需要开启功能

| 使用场景 | 设置建议 |
|---|---|
| 只补充艺术家资料 | 填写 API 地址，把 `netease-music` 加入 `Agents`，关闭「专辑简介与链接」。如需相似艺术家，还要填写 `MUSIC_U`。 |
| 补充专辑封面 | 在「艺术家与专辑」中开启「专辑封面」，已缓存的封面可能需要在 Navidrome 中手动刷新。 |
| 给只显示一条歌词的播放器使用 | 开启「启用歌词」，选择「双语合并」，并把 `netease-music` 加入 `LyricsPriority`。 |
| 本地歌词优先 | 例如设置 `LyricsPriority = ".lrc,embedded,netease-music"`。如还使用其他格式，请保留对应来源。 |
| 经常匹配到翻唱或其他版本 | 打开「严格匹配歌词」。若中外文别名较多，可以保持关闭以提高命中率。 |

### API 地址

填写兼容服务的基础地址，每行一个。该项默认为空，请将示例中的域名替换为实际服务地址。可使用自建的 [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi) 实例或其兼容版本。

```text
https://api.example.com
https://mirror.example.com/api/
```

地址须以 `http://` 或 `https://` 开头，可包含路径前缀。插件会跳过重复地址以及带有账号、查询参数或片段的地址。如果出现 `api_endpoints not configured`，请检查是否至少有一个有效地址。

#### 主机访问限制

Navidrome v0.66.0 支持在插件设置中限制可访问的主机。开启后，请将所有镜像主机加入允许列表，留空会阻止全部网络请求。使用内网域名时还需放行对应的 IP 地址或网段。也可以在 Navidrome 使用的配置和数据目录下执行以下命令。

```sh
navidrome plugin edit netease-music --restrict-hosts --allowed-hosts api.example.com,mirror.example.com
```

#### 镜像切换与限流退避

- 每次请求随机选择镜像，最多尝试两个。配置多个镜像时，网络错误、HTTP 403、服务端错误或无效响应会使出错的镜像暂时停用 60 秒。若可选镜像都只是暂时故障，插件会随机选一个重试。
- 收到 HTTP 429 或网易云业务码 `405`、`429`、`460`、`462` 时，插件会暂停向该镜像发送请求。等待时间优先采用 `Retry-After` 指定的秒数或日期，缺失或无效时默认等待 60 秒，最长 3600 秒。只配置一个地址时同样生效。
- 只有全部镜像都确认限流，插件才通过 `agent(retry_later:秒数)` 通知 Navidrome 暂停元数据查询，等最早恢复的镜像可用后再试。未尝试的镜像、登录失效或 HTTP 403 都不会单独触发全局退避。歌词请求遵守同一等待时间。

#### 隐私与日志

搜索会把歌手、歌名等查询信息发送到所配置的镜像。插件不会把本地文件路径作为搜索参数发送。Navidrome 的跟踪日志（`Trace`）和反向代理可能记录完整请求地址，分享日志前请移除私人地址、查询信息及凭据。插件配置、缓存数据库及备份可能含登录信息、文件路径或曲目记录，请勿公开。

### 网易云登录凭据（可选）

仅查询相似艺术家需要填写 `MUSIC_U`。留空时插件跳过这项查询。若登录过期，接口返回业务码 `301`，Navidrome 会尝试下一个来源。

在浏览器中登录网易云音乐网页版，打开开发者工具，在「应用 → 存储 → Cookie」下找到 `MUSIC_U`。**只复制该字段的值**，不要粘贴整段请求头。

插件只向 HTTPS 镜像和 HTTP 回环地址（`127.0.0.1`、`[::1]`）发送 `Cookie: MUSIC_U=…` 请求头。请只使用可信镜像。若所有地址均为非回环 HTTP 地址，插件会跳过相似艺术家查询，其他匿名查询仍可用。带登录凭据的请求不会跟随重定向，请填写最终地址，并确认反向代理会转发 `Cookie` 请求头。

### 艺术家与专辑

默认开启艺术家主页、简介、头像、热门歌曲、相似艺术家和专辑简介与链接。专辑封面默认关闭。

插件先解析艺术家 ID，再分页查询专辑。每页最多 200 张，最多查询 10 页。找到同名专辑后立即停止，否则依次比较去掉版本后缀的名称、名称之间的包含关系。只有较短的名称也达到 4 个字符时才使用包含匹配。翻页中断或达到查询上限仍有下一页时，插件不会缓存“未找到”。

#### 艺术家匹配模式

手动映射始终优先。自动搜索比较前 5 个候选人，按下表选择结果。同一优先级命中多个不同 ID 时，插件会交给下一个来源。

| 模式 | 匹配规则 |
| --- | --- |
| 智能（默认，`smart`） | 依次比较同名、规范化名称、网易云返回的别名和译名。未命中时跳过。 |
| 严格（`exact`） | 只接受同名，忽略大小写和首尾空白。 |
| 宽松（`fuzzy`） | 先按智能模式查找，未命中时允许取第一条结果（须有名称和有效 ID）。可能误认相似名称。 |

规范化会折叠全角 ASCII 字符和连续空白，保留标点。插件按完整署名查找。检测到 `&`、`、`、`;`、`•`、`feat.` 等连接符时，宽松模式也会停用首条回退。含歌词时间戳、多行文本或超过宿主 256 字节键长限制的名称会跳过自动查询。

升级前已启用 `artist_exact_match` 的用户继续使用严格模式。关闭「沿用旧版全字匹配」后，可在「艺术家匹配模式」中选择其他模式。旧版关闭全字匹配的用户默认转入智能模式。首次查询旧版自动匹配记录时会重新搜索。不同模式分别缓存专辑封面和简介。

#### 艺术家头像

优先使用 `avatar`，缺失、地址无效或为已知网易云默认头像时尝试 `cover`。两者均无可用图片时交给下一个来源。旧版缓存中已知的默认图会在下次请求头像时触发详情查询，查询简介仍可使用原缓存。

Navidrome 单独保存已经选定的头像。更新插件后，可对需要纠正的单个艺术家运行 `navidrome artwork refresh ar <艺术家ID>`，再用 `navidrome artwork explain ar <艺术家ID>` 查看实际来源。

#### 艺术家 ID 映射文件

在默认音乐库（ID 为 `1`）中创建一个 JSON 文件，在插件设置中填写相对路径，例如 `meta/artist-ids.json`。该选项默认为空。请为插件授予该库的只读权限。

键是艺术家名称，多个别名用英文分号 `;` 分隔。值是网易云艺术家 ID，可以是数字或数字字符串。使用 `_comment` 保存说明文字，其他无效条目会被忽略并记录警告。完整示例见[艺术家映射文件](example/artist-ids.json)。

```json
{
  "_comment": "手动确认的别名",
  "i-dle;G(idle);(G)I-DLE;G(I-DLE)": 14055085,
  "Miyeon;曺薇娟;조미연": 15249075
}
```

- **名称匹配**只忽略大小写和首尾空白。例如 `Miyeon` 与 ` MIYEON ` 视为同名，但 `G(idle)` 与 `(G)I-DLE` 需要分别列出。插件保留标点、括号、内部空格和全角半角差异，也不会拆分 `A • B` 这样的组合名称。
- **自动重载**在下次查询时生效。路径变更会触发重新加载。同一路径下，插件每隔至少 60 秒检查一次修改时间和文件大小，发现变化后重新加载，并在信息日志中记录条目数。各插件实例共享解析结果和上次检查时间。
- **手动纠错**优先于自动搜索和已有缓存。命中映射后，插件会更新艺术家 ID 缓存，并按新 ID 查询专辑封面和简介。删除本版记录的手动映射后，下次解析该艺术家时会重新搜索。旧版缓存若未标记来源，则无法自动区分。

## 歌词

### 启用歌词

歌词默认关闭。请在插件设置中打开「启用歌词」，并按[安装说明](#安装与启用)设置 `LyricsPriority`。两项都要配置。

插件用歌手和歌名搜索歌曲，再通过 `/lyric/new` 获取 LRC 歌词，必要时回退到 `/lyric`。遇到限流时会先等待镜像恢复。作词、作曲等 JSON 格式的署名会转换为标准 LRC 时间标签。找不到歌词时，Navidrome 会尝试下一个歌词来源。

OpenSubsonic 的 `getLyricsBySongId` 接口可通过 `structuredLyrics` 返回多条歌词。支持多条歌词的客户端可选择显示语言。若播放器只显示第一条，建议使用「双语合并」。仅调用旧版 `/rest/getLyrics` 接口的客户端无法获取插件歌词。

### 严格匹配歌词

默认关闭，保留原有的宽松搜索。开启后，歌名和首位歌手必须同时匹配（忽略大小写及首尾空格），缺少歌手时跳过。合唱曲优先使用曲目标签中的首位歌手。两种模式分别缓存搜索结果，切换后无需清理缓存。同一歌手同名的不同录音仍可能混淆。

### 同名歌曲的版本选择

在一次搜索的前 5 个结果中，先找歌名和歌手都吻合的候选，再按原有规则考虑歌手部分匹配。仅在同一级别内比较时长和专辑，平分时保留搜索顺序。宽松模式没有合适候选时仍回退到首个有效结果。

| 比较项 | 分数 |
|---|---|
| 时长差不超过 2、5、10 秒 | 分别加 30、20、10 分，只取一档 |
| 时长差超过 30 秒 | 减 30 分 |
| 专辑全名一致、仅基础名一致 | 分别加 20、10 分，只取一档 |
| 缺少对应数据 | 该项不计分 |

不为评分请求歌曲详情。缓存键包含专辑和四舍五入到秒的时长，升级后有这些标签的歌曲首次查询会重新搜索。未返回的版本无法通过排序找回，可手动指定。

### 歌曲 ID 映射

在「歌词」下的「歌曲 ID 映射」中直接粘贴 [JSON 数组示例](example/song-ids.json)，无需提供文件路径。只需填错配的歌曲。示例中的 ID 是数字。

```json
[
  {"artist":"周杰伦","title":"晴天","album":"叶惠美","id":186016},
  {"libraryId":1,"path":"周杰伦/叶惠美/晴天.flac","id":186016}
]
```

路径规则优先，其次是歌手、歌名和专辑，最后是歌手和歌名。同级取第一条。路径区分大小写，必须是曲目在音乐库中的相对路径。可用 `libraryId` 限制库，路径和库 ID 需要相应库的只读权限。歌手按当前搜索模式取值，严格模式优先使用首位歌手。手动规则优先于搜索缓存，移除后恢复自动结果。格式错误的 JSON 会记录警告并回退到自动查询。

### 歌词显示方式

| 显示方式 | 播放器收到的内容 |
|---|---|
| 原文与译文分开（默认） | 原文排在第一条，中文翻译作为第二条并标记为 `lang=zh`，由客户端选择。 |
| 双语合并 | 按时间轴合并成一条歌词，每行显示为“原文（译文）”。 |
| 仅中文翻译 | 只显示中文译文。没有翻译时回退到原文。 |
| 原文＋罗马音 | 将网易云提供的罗马音（`romalrc`）附在原文后，插件不会自行生成读音。 |
| 原文＋罗马音＋中文翻译 | 在同一行依次追加读音和译文，省略缺失或重复的内容。 |

合并时支持副歌的多个时间标签。没有对应译文或读音的原文行保持不变，只有译文的行会被忽略。旧缓存首次使用罗马音模式时会尝试补取，失败后仍可显示原有歌词。

## 缓存与导出

### 缓存时间

「元数据缓存天数」和「歌词缓存天数」默认均为 7 天，可分别调整。

| 缓存内容 | 保存时间 |
|---|---|
| 同名、规范化名称、别名和译名命中的艺术家 ID | 长期保存，可通过手动映射纠正 |
| 宽松模式的首条回退结果 | 2 小时 |
| 简介、图片地址、相似艺术家、热门歌曲和专辑信息 | 按「元数据缓存天数」设置 |
| 歌曲 ID、歌词、翻译和罗马音 | 按「歌词缓存天数」设置 |
| 搜索未找到艺术家、专辑或歌曲 | 2 小时 |
| 两个歌词接口均成功但内容为空 | 按「歌词缓存天数」设置 |

限流、网络故障和接口报错不会写入“未找到”缓存。插件有相应音乐库的只读权限时，获取歌词还会记录曲目在库内的相对路径，供导出脚本使用。

### 缓存诊断与清理

使用 Python 3 标准库运行 [缓存工具](scripts/cache_tool.py)。请指定本插件的键值存储数据库（`kvstore.db`）。示例中的路径按实际部署修改。

```sh
DB=/data/plugins/netease-music/kvstore.db
python3 scripts/cache_tool.py "$DB" stats
python3 scripts/cache_tool.py "$DB" find 晴天
python3 scripts/cache_tool.py "$DB" find 186016
python3 scripts/cache_tool.py "$DB" delete --key 'lyrics:186016'
python3 scripts/cache_tool.py "$DB" delete --expired
```

`find` 按 `artist:<艺术家名>` 查询时，可查看新记录的候选名称、匹配方式、模式和算法版本。按歌曲键或歌曲 ID 查询时，显示选中版本的歌手、专辑、时长（毫秒）、缓存到期时间及歌词各部分是否存在。旧记录可能缺少匹配详情。开启 Navidrome 调试日志（`Debug`）后，可在新搜索时查看 `song candidate` 的匹配等级和分数。歌词的手动映射不写入自动搜索缓存，可查 `manual song match` 日志。

删除命令默认只预览。**停止 Navidrome 后**，在原命令末尾追加 `--apply` 执行，工具会先在数据库旁创建带时间戳的完整备份。删 `song:` 或 `exact:song:` 的完整键可重新匹配；删 `lyrics:` 键仅重新获取歌词。工具不改音乐文件或镜像健康状态。

### 导出歌词到音乐库

用 [歌词导出脚本](scripts/export_lyrics.py) 读取未过期的歌词缓存，按记录的曲目路径将歌词写入音乐库。请把 `--db` 和 `--library` 分别改为实际的插件数据库路径和音乐库根目录。两项都必填。

```sh
python3 scripts/export_lyrics.py \
  --db /var/lib/navidrome/plugins/netease-music/kvstore.db \
  --library /music \
  --mode lrc --dry-run
```

**使用多个音乐库时，请先核对相对路径。** 脚本会把所有缓存中的曲目路径拼接到同一个 `--library` 目录下，不按音乐库 ID 筛选。不同库中如有相同路径，可能写错歌曲。

先用 `--dry-run` 预览，确认后去掉该参数再执行。预览时不会检查音频文件中是否已有歌词标签。默认跳过已有歌词，添加 `--force` 可覆盖。需要中文翻译时，添加 `--include-translated`，译文会与原文空一行分隔。

| 导出方式 | 写入位置 |
| --- | --- |
| `--mode lrc`（默认） | 与音频文件同名的 `.lrc` 文件 |
| `--mode tags` | 音频文件内的歌词标签 |
| `--mode both` | 同时写入文件和标签 |

写入标签前请运行 `python3 -m pip install mutagen` 安装 [mutagen](https://mutagen.readthedocs.io/)。MP3 使用 `USLT`，FLAC 和 OGG 使用 `LYRICS`，M4A 使用 `©lyr`。

缓存数据库使用 SQLite 的预写日志模式（WAL）。脚本只读访问数据库，可在 Navidrome 运行时导出。缺少曲目路径的旧缓存会被跳过，待缓存过期、插件重新获取歌词后即可导出。

## 工作原理

### 插件接口

插件向 Navidrome 提供七个元数据接口和一个歌词接口。

| 接口 | 功能 |
| --- | --- |
| `GetArtistURL` | 返回艺术家的网易云音乐主页链接 |
| `GetArtistBiography` | 获取艺术家简介 |
| `GetArtistImages` | 获取三种尺寸的艺术家头像 |
| `GetSimilarArtists` | 查询相似艺术家，需要登录凭据 |
| `GetArtistTopSongs` | 获取艺术家的热门歌曲 |
| `GetAlbumImages` | 获取三种尺寸的专辑封面 |
| `GetAlbumInfo` | 返回专辑简介和网易云音乐专辑链接 |
| `GetLyrics` | 匹配歌曲并获取同步歌词、翻译和罗马音 |

### 宿主服务

| Navidrome 服务 | 插件用途 |
| --- | --- |
| `HTTP` | 向配置的镜像发送请求 |
| `KVStore` | 持久化保存匹配结果、元数据和歌词 |
| `Cache` | 在插件实例之间共享已解析的映射文件状态 |
| `Config` | 读取接口地址、登录凭据、缓存时间等设置 |
| `Library` | 以只读方式访问音乐库中的映射文件 |
| `Logging` | 记录调试信息和错误，方便排查问题 |

### 查询流程

1. **查找艺术家**。优先使用手动映射，再查缓存，最后按名称搜索。按[艺术家匹配模式](#艺术家匹配模式)判断候选人。
2. **获取艺术家资料**。简介和头像共用一次详情查询。相似艺术家单独查询，遇到登录失效（状态码 `301`）时跳过该项。
3. **匹配专辑**。按艺术家 ID 分页获取专辑列表，在本地匹配专辑名，再按需获取专辑详情。
4. **获取歌词**。优先使用手动指定的歌曲 ID，否则按歌名和歌手搜索并选择版本。插件优先请求 `/lyric/new`，必要时改用 `/lyric`，将歌词中以 JSON 表示的元信息转换为标准 LRC 格式，再按显示设置返回歌词。

各类查询共用[镜像切换与限流退避](#镜像切换与限流退避)规则。查询成功、未匹配和接口故障的处理方式见[缓存时间](#缓存时间)。

多个 WebAssembly 实例同时首次查询同一艺术家时，可能分别发起搜索。宿主提供的单调时钟是虚拟时钟，`time.Sleep` 无法可靠地等待其他实例完成查询。结果写入共享缓存后，后续请求即可复用。

### 数据接口

以下路径均相对于配置的 [API 地址](#api-地址)。

| 请求路径 | 返回内容 |
| --- | --- |
| `/search?keywords=…&type=100&limit=5` | 艺术家候选列表及 ID |
| `/search?keywords=…&type=1&limit=5` | 歌曲候选列表及 ID |
| `/artist/detail?id=…` | 艺术家简介和头像 |
| `/simi/artist?id=…` | 相似艺术家（需要登录） |
| `/artist/top/song?id=…` | 热门歌曲 |
| `/artist/album?id=…&limit=200&offset=…` | 专辑列表、封面及专辑 ID |
| `/album?id=…` | 专辑简介 |
| `/lyric/new?id=…` | 同步歌词、中文翻译和罗马音 |
| `/lyric?id=…` | 备用歌词来源 |

### 项目文件

| 文件 | 用途 |
| --- | --- |
| [main.go](main.go) | 插件入口和元数据接口实现 |
| [artist.go](artist.go) | 艺术家 ID 查询、缓存与匹配 |
| [album.go](album.go) | 专辑匹配和详情查询 |
| [song_match.go](song_match.go) | 歌曲版本评分、手动匹配规则和缓存键 |
| [lyrics.go](lyrics.go) | 歌曲搜索、歌词获取和 LRC 格式转换 |
| [overrides.go](overrides.go) | 加载艺术家 ID 映射和别名 |
| [helpers.go](helpers.go) | 配置读取、网络请求和缓存读写 |
| [backoff.go](backoff.go) | 镜像限流退避 |
| [scripts/cache_tool.py](scripts/cache_tool.py) | 查看和清理缓存 |
| [scripts/export_lyrics.py](scripts/export_lyrics.py) | 将缓存歌词写入音乐库 |
| [scripts/export_artist_avatars.py](scripts/export_artist_avatars.py) | 导出艺术家头像 |
| [example/artist-ids.json](example/artist-ids.json) | 艺术家 ID 与多别名映射示例 |
| [example/song-ids.json](example/song-ids.json) | 歌曲 ID 映射示例 |
| [manifest.json](manifest.json) | 插件信息和权限声明 |
| [Makefile](Makefile) | 测试、构建和打包命令 |

## 构建与测试

### 准备工作

推荐安装 [TinyGo](https://tinygo.org/getting-started/install/)，生成的模块更小。也可以使用标准 Go 1.25 或更高版本。自动构建需要 `make`，打包需要 `zip`。运行单元测试需要 Go 和 Python 3，端到端测试还需要 Docker。

### 快速构建

在项目根目录运行以下命令。构建时优先使用 TinyGo，未安装时自动使用标准 Go。

```sh
# 运行 Go 测试并检测数据竞争，同时运行 Python 脚本测试
make test

# 使用 Docker 运行端到端测试
make test-docker

# 编译插件模块
make build

# 编译并打包插件
make package
```

Docker 测试使用 `deluan/navidrome:0.66.0` 和 `python:3.13-alpine`，创建独立的临时音乐库、静音音轨和模拟接口。测试期间仅允许容器内回环通信，不对外开放端口，也不挂载本机音乐库。退出时自动删除测试容器和匿名卷。使用 Colima 时可运行 `DOCKER_CONTEXT=colima make test-docker`。

### 手动构建

#### 使用 TinyGo（推荐）

```sh
tinygo build -opt=2 -scheduler=none -no-debug -o plugin.wasm -target wasip1 -buildmode=c-shared .
zip -X -q - plugin.wasm manifest.json > netease-music.ndp
```

#### 使用标准 Go

```sh
GOOS=wasip1 GOARCH=wasm go build -trimpath -buildvcs=false -buildmode=c-shared -o plugin.wasm .
zip -X -q - plugin.wasm manifest.json > netease-music.ndp
```

### 构建产物

- `plugin.wasm` 是编译后的 WebAssembly 模块。
- `netease-music.ndp` 包含 `plugin.wasm` 和 `manifest.json`，可按[安装说明](#安装与启用)直接安装。
