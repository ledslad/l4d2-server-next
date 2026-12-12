# 地图分组、进度和工坊图库

点击工坊图片使用 `WorkshopLightbox.vue` 在抽屉之上查看原图。点击图片左右两侧、方向键或滑动可循环翻页；放大后可拖动，用两侧按钮继续切换。关闭后保留所选图片。与资源站复用同一组件，图片仍通过本项目的鉴权接口请求。

地图管理默认展开战役分组，按文件保留选择、锁定和管理权限。打开详情可以查看章节、游玩记录、工坊信息与截图。上传、下载任务和同步保护沿用原接口。当前页的摘要与实时地图在可见时按 15 秒周期刷新，切回前台立即读取；`/maps/summary` 的 `play_progress_available` 区分无记录和数据读取失败。

## 同步清单与分组

`GET /api/public/maps` 继续支持旧客户端的 `sync_mode=allowlist-v1&sync_protection=v1`。原有五个字段、删除清单 `/api/public/maps/deleted`、白名单和同步保护的升级要求不变。新版在相同请求上追加 `library=v1`，每项才有 `library`；展示信息和后台生成的 SHA-256 不参与旧 `snapshot_id` 计算。仅更新图片、作者或展示分组不会产生删除记录。

- `group_id` 是当前清单中的主图 ID，不是 Share 文件名。`role` 为 `main`、`dependency`、`single` 或 `shared`。在已过滤的清单内按工坊 ID 和依赖关系归组；独立战役不互相合并，共享资源单独列出。分卷标题只提取 `part` 和 `part_total`，不靠标题合并。
- 删除前，在同一把地图生命周期锁下为本批次保存分组快照。主图先移除时，仍在原安装中的依赖可沿用当时的关系，重新安装不会继承。`GET /api/public/maps/deleted` 保留原同步参数，追加 `library=v1` 后才按记录返回可选的 `library`，仅含 `group_id`、`group_title`、`group_workshop_id`、`role`、`part`、`part_total`、`title` 和 `group_size`。仅用于 LytVPK 同步概览展示，不新增已删除入口，不按组扩大清理范围。
- 没有快照的旧记录仅在同一删除时间、存在删除前 6 小时内的工坊直接依赖证据且归属唯一时尝试还原。分页前计算，既不回写历史记录也不触发网络查询；缺少证据时客户端仍按单文件显示。
- `GET /api/public/maps/:id/detail` 读取已缓存详情。`/thumbnail` 取缩略图，`/preview` 取原图；不带 `index` 取封面。只允许当前公开文件，缺少图片返回 404。`thumbnail_version` 可用作缓存版本。
- `GET /maps/library` 需要 Manager 鉴权，供管理页及分发服务读取文件名、标题、章节、依赖、封面版本和摘要。关联自动识别，管理员可从详情右上角刷新工坊数据（`POST /maps/library/refresh`）。在“文件与依赖”中点击主图或关联分卷即可切换详情。展示分组不会授权删除关联文件，机器人操作继续使用独立的依赖核验、保护及锁定检查。
- 服务恢复地图任务后启动两个独立的后台循环，每 45 秒检查清单，退出时随服务上下文取消。哈希循环一次只读一个普通 VPK，校验读取前后的文件身份、时间和字节数；按文件名、大小及修改时间复用 `data/map-library/` 的摘要。缺失摘要表示尚未完成校验。图库循环先补元数据，再补封面和预览；加载慢不阻塞哈希循环。

## 图库与工坊元数据

Next 直接查询工坊详情服务并缓存图片，无需配置或运行 Share。管理端 `GET /maps/gallery` 要求 Manager 身份认证，校验本机 VPK 文件名与 `.meta` 中的工坊编号。客户端不能指定上游地址，Manager 凭据不会转发。

- `?name=Map.vpk&id=123456&kind=detail` 返回兼容原接口的工坊详情 JSON，包括作者、标签、更新时间、订阅数、相册和依赖。
- `?name=Map.vpk&id=123456` 取主封面原图；加 `index=0` 取 `previews` 数组下标 0 的图片。非图片条目不可取图，下标不重新编号。
- 加 `size=thumb` 取等比缩小至 512×288 以内的 JPEG 缩略图。管理端按需补齐当前图片。详情及图片都支持 `ETag` 和 `If-None-Match`，匹配时返回 `304`。

后台先逐个调用 `logic.RefreshMapGallery(ctx, id, force)` 获取元数据，全部完成后再调用 `logic.WarmMapGallery(ctx, id)` 预热主封面和相册。普通刷新复用 6 小时内的详情，强制刷新仅跳过元数据有效期。上游失败仍可读取上次成功记录。普通工坊条目返回的 `required_items` 同时更新内存和持久化依赖记录，明确的空数组会清空依赖，字段缺失和合集不会覆盖已有关系。

详情保存在 `data/map-gallery/`，原图和缩略图保存在其 `images/` 子目录，依赖记录沿用 `data/map-dependencies/`。相同请求合并，图片最多同时处理 3 张，单张上限 8 MiB 和 2000 万像素。仅从允许的 Steam HTTPS 图片域名下载，不跟随重定向。

公开清单调用方须先核验条目可见性，再使用 `logic.CachedMapGallery(id)` 及 `serveLibraryPicture(c, workshopID, index, thumb)`。内部下标 `-1` 表示封面。公开读图未命中返回 `404`，不会触发网络请求、生成缩略图或扩大公开范围。
