# 地图分组、进度和工坊图库

## 资源站受限视图

可选的 `/api/share/` 分支要求在 Manager 数据目录单独配置 `share-hidden.json`，内容为 VPK 文件名匹配模式数组，忽略大小写，显式 `[]` 表示不再额外隐藏。文件缺失或格式错误返回 503。此配置与资源站分发服务的 `SHARE_HIDDEN_FILES` 保持一致，不能替代原有同步白名单。

匿名 `GET /api/share/maps?library=v1` 在公开清单中过滤隐藏和缺失文件后再分组，附带文件名、大小和 `library` 展示字段。`maps/:id/detail` 返回逐关信息和缓存工坊详情，`maps/:id/thumbnail`、`maps/:id/preview` 读取图片，`maps/progress` 和 `server/status` 复用公开轮询缓存。反代只开放这六类 GET 路径。原 `/api/public/` 同步参数、快照和删除清单不变。

点击工坊图片使用 `WorkshopLightbox.vue` 在抽屉之上查看原图。点击图片左右两侧、方向键或滑动可循环翻页；放大后可拖动，用两侧按钮继续切换。关闭后保留所选图片。与资源站复用同一组件，图片仍通过本项目的鉴权接口请求。

地图管理默认展开战役分组，按文件保留选择、锁定和管理权限。打开详情可以查看章节、游玩记录、工坊信息与截图。上传、下载任务和同步保护沿用原接口。当前页的摘要与实时地图在可见时按 15 秒周期刷新，切回前台立即读取；`/maps/summary` 的 `play_progress_available` 区分无记录和数据读取失败。

## 手动上传的地图与封面

Next 管理端 `/maps/library` 和 Share `/api/share/maps` 使用后台索引识别本地分卷和纯配乐包。分卷按完整 mission 文件集合和互不重复的 BSP 归组。配乐包需在 `addoninfo.txt` 描述开头明确指向唯一战役。关系包含 `map_id`。同名歧义或重复 BSP 时保持独立。原同步和删除清单沿用原关系。

后台先查 VPK 根目录 `addonimage.jpg/jpeg/png`，再查备用拼法 `addoninfo.jpg/jpeg/png`，然后尝试 `addonimage.vtf`。可游玩的 VPK 若只有一套可识别的加载画面，会先尝试宽屏版，再尝试普通版。只解析 `materials/vgui/loadingscreen_*.vmt` 的 `$basetexture` 或同名 `.vtf`，纹理必须来自同一个 VPK，不读其他包、文件系统或网络。候选有歧义时不会随机取图。

图片和材质条目先校验 VPK CRC。VTF 支持 7.x 的单帧二维纹理，包括 DXT1/3/5 和常见 RGB/BGR(A) 格式；不支持的纹理或读图失败会继续回退。有效图片转成最大 512×288 的 JPEG，缓存于 `data/map-library/covers/`。没有独立封面的主卷仍可复用同组可见分卷上的图片。外层压缩包图片不作为图源。旧地图索引会在后台自动升级，不必重新上传地图。

本地封面的展示条目包含 `local_cover`、`preview_url` 和 `thumbnail_version`。管理端通过鉴权后的 `/maps/gallery?name=Map.vpk` 读取。Share 使用可见地图的 `thumbnail` 或 `preview` 路径。两个路径都读同一份处理后的封面。带 `index` 的本地图请求返回 404。后台每轮轮询间隔 45 秒，索引完成后重新加载地图页即可看到封面。

缺图的分卷和配乐包优先借用同组主卷的图片，主卷无图时使用可见分卷的图片。已有封面的文件保留自己的图片。配乐包不向其他文件提供封面。

## 同步清单与分组

`GET /api/public/maps` 继续支持旧客户端的 `sync_mode=allowlist-v1&sync_protection=v1`。原有五个字段、删除清单 `/api/public/maps/deleted`、白名单和同步保护的升级要求不变。新版在相同请求上追加 `library=v1`，每项才有 `library`；展示信息和后台生成的 SHA-256 不参与旧 `snapshot_id` 计算。仅更新图片、作者或展示分组不会产生删除记录。

客户端可独立追加 `display_library=v1`，也可同时请求 `library=v1&display_library=v1`。每项的 `display_library` 只使用当前公开清单内的文件，包含本地分卷和配乐包的 `group_id`、`role`、`dependencies`、`dependency_of`，以及可用的 `local_cover`、`preview_url` 和 `thumbnail_version`。本地关联按引用中的 `map_id` 匹配。此字段仅供展示，不含文件摘要。下载分组与文件校验继续使用原 `library`，删除清单和快照计算不变。旧服务端未返回 `display_library` 时可用 `library` 展示。

- `group_id` 是当前清单中的主图 ID，不是 Share 文件名。`role` 为 `main`、`dependency`、`single` 或 `shared`。在已过滤的清单内按工坊 ID 和依赖关系归组；独立战役不互相合并，共享资源单独列出。分卷标题只提取 `part` 和 `part_total`，不靠标题合并。
- 删除前，在同一把地图生命周期锁下为本批次保存分组快照。主图先移除时，仍在原安装中的依赖可沿用当时的关系，重新安装不会继承。`GET /api/public/maps/deleted` 保留原同步参数，追加 `library=v1` 后才按记录返回可选的 `library`，仅含 `group_id`、`group_title`、`group_workshop_id`、`role`、`part`、`part_total`、`title` 和 `group_size`。仅用于 LytVPK 同步概览展示，不新增已删除入口，不按组扩大清理范围。
- 没有快照的旧记录仅在同一删除时间、存在删除前 6 小时内的工坊直接依赖证据且归属唯一时尝试还原。分页前计算，既不回写历史记录也不触发网络查询；缺少证据时客户端仍按单文件显示。
- `GET /api/public/maps/:id/detail` 读取已缓存详情。`/thumbnail` 取缩略图，`/preview` 取原图；不带 `index` 取封面。只允许当前公开文件，缺少图片返回 404。`thumbnail_version` 可用作缓存版本。
- `GET /maps/library` 需要 Manager 鉴权，供管理页及分发服务读取文件名、标题、章节、依赖、封面版本和摘要。关联自动识别，管理员可从详情右上角刷新工坊数据（`POST /maps/library/refresh`）。在“文件与依赖”中点击主图或关联分卷即可切换详情。展示分组不会授权删除关联文件，机器人操作继续使用独立的依赖核验、保护及锁定检查。
- 服务恢复地图任务后启动两个独立的后台循环，每 45 秒检查清单，退出时随服务上下文取消。哈希循环一次只读一个普通 VPK，校验读取前后的文件身份、时间和字节数；按文件名、大小及修改时间复用 `data/map-library/` 的摘要。缺失摘要表示尚未完成校验。图库循环先补元数据，再补封面和预览；加载慢不阻塞哈希循环。

## 公开游玩进度与实时状态

在所选 Next 的基地址上分别发起以下两个匿名 GET 请求，无需 Manager Token 或同步协议参数。建议页面可见时每 15 秒并行刷新，隐藏时暂停，切换服务器时清空旧状态并丢弃迟到的响应。两个接口各自缓存成功响应 10 秒，合并同时到达的请求；白名单版本变化后重新读取。时间均为 UTC。它们不修改地图同步快照，也不需要重新扫描客户端 VPK 或校验哈希。

### GET /api/public/maps/progress

当前服务器的历史进度，按公开清单 `maps[].id` 匹配，不用文件名、标题或工坊 ID 猜测。响应示例：

```json
{
  "generated_at": "2026-12-12T12:00:00Z",
  "play_progress_available": true,
  "maps": [{
    "id": "forest",
    "play_progress_available": true,
    "play_progress": [{
      "first_map": "forest_1", "status": "interrupted", "current_chapter": "forest_3",
      "completed_chapters": 2, "total_chapters": 5,
      "best_chapter": 4, "best_completed_chapters": 3,
      "last_played_at": "2026-12-12T11:50:00Z", "last_completed_at": null
    }]
  }]
}
```

- 服务器需有 `clist` 进度库。顶层或单项 `play_progress_available=false` 表示不可用或不适用，不能判定为未游玩。两者均为 `true` 且数组为空才表示该文件暂无记录。无章节的依赖包不显示进度，按清单 `library.group_id` 在主图上展示即可。
- 每场战役按 `first_map` 区分。`status` 是最近一轮记录（`playing`、`interrupted`、`skipped`、`completed`），不代表现在有人。`best_chapter` 是历史最远关卡，`best_completed_chapters` 是对应轮次已完成数；`last_completed_at` 非空表示历史通关，后续中断不抹掉通关记录。

### GET /api/public/server/status

```json
{
  "generated_at": "2026-12-12T12:00:00Z", "online": true,
  "players": 2, "max_players": 8, "map": "forest_3", "map_id": "forest",
  "map_title": "森林", "campaign_first_map": "forest_1", "chapter": 3, "chapter_count": 5
}
```

- `players` 只统计真人。只有 `online` 且 `players > 0`，并且 `map_id` 匹配当前地图时，才给地图标注“正在游玩”。同一文件内有多个战役时按 `campaign_first_map` 对应上面的 `first_map`。关卡从 1 开始，0 表示未知。官方战役返回章节信息但 `map_id` 为空。未公开或归属不唯一的地图不返回地图标识和关卡详情。
- 需要配置游戏服 RCON。状态查询失败或返回内容不完整时为 HTTP 503，不能据此断定空服。两路请求独立处理，任一路失败都不应阻塞地图列表、下载或另一路刷新。不要对外开放管理接口替代公开接口。
- 部署后逐个服务器从公网验证两条路径返回 JSON，反向代理不能只放行原有地图清单 URL。浏览器静态站点可用同源代理，桌面客户端直接按所选服务器基地址请求。

## 图库与工坊元数据

Next 直接查询工坊详情服务并缓存图片，无需配置或运行 Share。管理端 `GET /maps/gallery` 要求 Manager 身份认证，校验本机 VPK 文件名与 `.meta` 中的工坊编号。客户端不能指定上游地址，Manager 凭据不会转发。

- `?name=Map.vpk&id=123456&kind=detail` 返回兼容原接口的工坊详情 JSON，包括作者、标签、更新时间、订阅数、相册和依赖。
- `?name=Map.vpk&id=123456` 取主封面原图；加 `index=0` 取 `previews` 数组下标 0 的图片。非图片条目不可取图，下标不重新编号。
- 加 `size=thumb` 取等比缩小至 512×288 以内的 JPEG 缩略图。管理端按需补齐当前图片。详情及图片都支持 `ETag` 和 `If-None-Match`，匹配时返回 `304`。

后台先逐个调用 `logic.RefreshMapGallery(ctx, id, force)` 获取元数据，全部完成后再调用 `logic.WarmMapGallery(ctx, id)` 预热主封面和相册。普通刷新复用 6 小时内的详情，强制刷新仅跳过元数据有效期。上游失败仍可读取上次成功记录。普通工坊条目返回的 `required_items` 同时更新内存和持久化依赖记录，明确的空数组会清空依赖，字段缺失和合集不会覆盖已有关系。

详情保存在 `data/map-gallery/`，原图和缩略图保存在其 `images/` 子目录，依赖记录沿用 `data/map-dependencies/`。相同请求合并，图片最多同时处理 3 张，单张上限 8 MiB 和 2000 万像素。仅从允许的 Steam HTTPS 图片域名下载，不跟随重定向。

公开清单调用方须先核验条目可见性，再使用 `logic.CachedMapGallery(id)` 及 `serveLibraryPicture(c, workshopID, index, thumb)`。内部下标 `-1` 表示封面。公开读图未命中返回 `404`，不会触发网络请求、生成缩略图或扩大公开范围。
